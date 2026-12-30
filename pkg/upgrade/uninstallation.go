package upgrade

import (
	"context"
	"fmt"
	"time"

	corev1 "k8s.io/api/core/v1"
	k8serr "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/wait"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	"github.com/opendatahub-io/opendatahub-operator/v2/api/common"
	dscApi "github.com/opendatahub-io/opendatahub-operator/v2/api/datasciencecluster/v3"
	dsciv2 "github.com/opendatahub-io/opendatahub-operator/v2/api/dscinitialization/v2"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster/gvk"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/metadata/labels"
)

const (
	// DeleteConfigMapLabel is the label for configMap used to trigger operator uninstall
	// TODO: Label should be updated if addon name changes.
	DeleteConfigMapLabel = "api.openshift.com/addon-managed-odh-delete"

	odhOperatorPackage   = "opendatahub-operator"
	rhoaiOperatorPackage = "rhods-operator"
)

// uninstallDeletionBackoff matches the pause used while owned custom resources
// finish their finalizers. The setup controller retries when this wait expires,
// so a slow finalizer does not cause the operator to delete itself.
var uninstallDeletionBackoff = wait.Backoff{
	Duration: 2 * time.Second,
	Factor:   2.0,
	Steps:    7,
}

// OperatorUninstall deletes all the externally generated resources.
// This includes DSCI, namespaces created by the operator (but not workbench or MR's),
// Subscription/CSV (OLM v0), and matching Catalog ClusterExtension (OLM v1).
func OperatorUninstall(ctx context.Context, cli client.Client, platform common.Platform) error {
	log := logf.FromContext(ctx)

	if err := removeDSC(ctx, cli); err != nil {
		return err
	}

	if err := removeDSCI(ctx, cli); err != nil {
		return err
	}

	// Delete generated namespaces by the operator
	generatedNamespaces := &corev1.NamespaceList{}
	nsOptions := []client.ListOption{
		client.MatchingLabels{labels.ODH.OwnedNamespace: "true"},
	}
	if err := cli.List(ctx, generatedNamespaces, nsOptions...); err != nil {
		return fmt.Errorf("error getting generated namespaces : %w", err)
	}

	// Return if any one of the namespaces is Terminating due to resources that are in process of deletion. (e.g. CRDs)
	for _, namespace := range generatedNamespaces.Items {
		if namespace.Status.Phase == corev1.NamespaceTerminating {
			return fmt.Errorf("waiting for namespace %v to be deleted", namespace.Name)
		}
	}

	for _, namespace := range generatedNamespaces.Items {
		if namespace.Status.Phase == corev1.NamespaceActive {
			if err := cli.Delete(ctx, &namespace); err != nil {
				return fmt.Errorf("error deleting namespace %v: %w", namespace.Name, err)
			}
			log.Info("Namespace deleted as a part of uninstallation", "namespace", namespace.Name)
		}
	}

	// give enough time for namespace deletion before proceed
	time.Sleep(10 * time.Second)

	// We can only assume the subscription is using standard names
	// if user install by creating different named subs, then we will not know the name
	// we cannot remove CSV before remove subscription because that need SA account
	operatorNs, err := cluster.GetOperatorNamespace()
	if err != nil {
		return err
	}

	log.Info("Removing operator subscription which in turn will remove installplan")
	subsName := "opendatahub-operator"
	if platform == cluster.SelfManagedRhoai {
		subsName = "rhods-operator"
	}
	if err := cluster.DeleteExistingSubscription(ctx, cli, operatorNs, subsName); err != nil {
		return err
	}

	// CSV (OLMv0) and ClusterExtension (OLMv1) both tear down the operator
	// Deployment and its SA/RBAC. Keep them last, CE after CSV, so earlier
	// uninstall steps still have a live operator identity.
	log.Info("Removing the operator CSV in turn remove operator deployment")
	if err := removeCSV(ctx, cli); err != nil {
		return err
	}

	if err := removeClusterExtension(ctx, cli, platform, operatorNs); err != nil {
		return err
	}

	log.Info("All resources deleted as part of uninstall.")
	return nil
}

func removeDSCI(ctx context.Context, cli client.Client) error {
	instance := &dsciv2.DSCInitialization{}

	if err := cli.DeleteAllOf(ctx, instance, client.PropagationPolicy(metav1.DeletePropagationForeground)); err != nil {
		return fmt.Errorf("failure deleting DSCI: %w", err)
	}

	// Foreground deletion keeps DSCInitialization until Platform and Monitoring
	// are gone. Both set blockOwnerDeletion. Their finalizers run in this
	// operator and in the observability operator, so namespaces and the
	// operator CSV must not be removed while DSCInitialization still exists.
	return waitForDeletion(ctx, cli, func() client.ObjectList {
		return &dsciv2.DSCInitializationList{}
	}, "DSCI")
}

func removeDSC(ctx context.Context, cli client.Client) error {
	instance := &dscApi.DataScienceCluster{}

	// Foreground waits for DSC-owned module CRs, whose finalizers need their
	// module operators. Platform waits for owned trackers; tracker finalizers
	// keep operators running until their module CRs are absent.

	if err := cli.DeleteAllOf(ctx, instance, client.PropagationPolicy(metav1.DeletePropagationForeground)); err != nil {
		return fmt.Errorf("failure deleting DSC: %w", err)
	}

	// The DSCI validating webhook denies DSCI deletion while any DSC still exists.
	// Wait for all DSC objects to be fully removed before returning.
	return waitForDeletion(ctx, cli, func() client.ObjectList {
		return &dscApi.DataScienceClusterList{}
	}, "DSC")
}

// waitForDeletion polls until list is empty. A missing API is treated as
// already deleted so uninstall can continue on a cluster that never installed
// that custom resource.
func waitForDeletion(ctx context.Context, cli client.Client, newList func() client.ObjectList, kind string) error {
	log := logf.FromContext(ctx)

	var remainingNames []string

	if err := wait.ExponentialBackoffWithContext(ctx, uninstallDeletionBackoff, func(ctx context.Context) (bool, error) {
		list := newList()
		if err := cli.List(ctx, list); err != nil {
			if meta.IsNoMatchError(err) || k8serr.IsNotFound(err) {
				remainingNames = nil
				return true, nil
			}
			return false, err
		}

		names, err := objectNames(list)
		if err != nil {
			return false, err
		}
		if len(names) == 0 {
			remainingNames = nil
			return true, nil
		}

		remainingNames = names
		log.Info("Waiting for objects to be deleted", "kind", kind, "remaining", remainingNames)
		return false, nil
	}); err != nil {
		return fmt.Errorf("failure waiting for %s deletion, remaining objects %v: %w", kind, remainingNames, err)
	}

	return nil
}

func objectNames(list client.ObjectList) ([]string, error) {
	objs, err := meta.ExtractList(list)
	if err != nil {
		return nil, err
	}

	names := make([]string, 0, len(objs))
	for _, obj := range objs {
		accessor, err := meta.Accessor(obj)
		if err != nil {
			return nil, err
		}
		names = append(names, accessor.GetName())
	}

	return names, nil
}

// HasDeleteConfigMap returns true if delete configMap is added to the operator namespace by managed-tenants repo.
// It returns false in all other cases.
func HasDeleteConfigMap(ctx context.Context, c client.Client) bool {
	// Get watchNamespace
	operatorNamespace, err := cluster.GetOperatorNamespace()
	if err != nil {
		return false
	}

	// If delete configMap is added, uninstall the operator and the resources
	deleteConfigMapList := &corev1.ConfigMapList{}
	cmOptions := []client.ListOption{
		client.InNamespace(operatorNamespace),
		client.MatchingLabels{DeleteConfigMapLabel: "true"},
	}

	if err := c.List(ctx, deleteConfigMapList, cmOptions...); err != nil {
		return false
	}

	return len(deleteConfigMapList.Items) != 0
}

func removeCSV(ctx context.Context, c client.Client) error {
	log := logf.FromContext(ctx)
	// Get watchNamespace
	operatorNamespace, err := cluster.GetOperatorNamespace()
	if err != nil {
		return err
	}

	operatorCsv, err := cluster.GetClusterServiceVersion(ctx, c, operatorNamespace)
	if k8serr.IsNotFound(err) {
		ctrl.Log.Info("No clusterserviceversion for the operator found.")
		return nil
	}

	if err != nil {
		return err
	}

	log.Info("Deleting CSV", "name", operatorCsv.Name)
	err = c.Delete(ctx, operatorCsv)
	if err != nil {
		if k8serr.IsNotFound(err) {
			return nil
		}

		return fmt.Errorf("error deleting clusterserviceversion: %w", err)
	}
	log.Info("Clusterserviceversion deleted as a part of uninstall", "name", operatorCsv.Name)

	return nil
}

// removeClusterExtension deletes Catalog ClusterExtensions for the platform operator package
// that target installNamespace (spec.namespace). Matching mirrors
// odh-platform-utilities cluster.ClusterExtensionInstallsPackage scoping so an
// unrelated CE for the same package in another namespace is left alone.
// Skipped when platform is empty (unknown package).
// Absent ClusterExtension CRD is treated as success.
func removeClusterExtension(ctx context.Context, cli client.Client, platform common.Platform, installNamespace string) error {
	if platform == "" {
		return nil
	}

	packageName := odhOperatorPackage
	if platform == cluster.SelfManagedRhoai {
		packageName = rhoaiOperatorPackage
	}

	log := logf.FromContext(ctx)
	list := &unstructured.UnstructuredList{}
	list.SetGroupVersionKind(gvk.ClusterExtension)

	if err := cli.List(ctx, list); err != nil {
		if meta.IsNoMatchError(err) || k8serr.IsNotFound(err) {
			return nil
		}
		return fmt.Errorf("list ClusterExtensions: %w", err)
	}

	for i := range list.Items {
		ext := &list.Items[i]
		if !clusterExtensionMatchesPackage(ext, packageName, installNamespace) {
			continue
		}

		log.Info("Deleting ClusterExtension as a part of uninstall",
			"name", ext.GetName(), "package", packageName, "namespace", installNamespace)
		if err := cli.Delete(ctx, ext); client.IgnoreNotFound(err) != nil {
			return fmt.Errorf("delete ClusterExtension %s: %w", ext.GetName(), err)
		}
	}

	return nil
}

// clusterExtensionMatchesPackage reports whether ext is a Catalog ClusterExtension
// for packageName installed into installNamespace. Same filter as
// odh-platform-utilities' unexported clusterExtensionInstallsPackage when
// installNamespace is non-empty.
func clusterExtensionMatchesPackage(ext *unstructured.Unstructured, packageName, installNamespace string) bool {
	if installNamespace != "" {
		ns, found, err := unstructured.NestedString(ext.Object, "spec", "namespace")
		if err != nil || !found || ns != installNamespace {
			return false
		}
	}

	sourceType, found, err := unstructured.NestedString(ext.Object, "spec", "source", "sourceType")
	if err != nil || !found || sourceType != "Catalog" {
		return false
	}

	pkg, found, err := unstructured.NestedString(ext.Object, "spec", "source", "catalog", "packageName")
	if err != nil || !found || pkg != packageName {
		return false
	}

	return true
}
