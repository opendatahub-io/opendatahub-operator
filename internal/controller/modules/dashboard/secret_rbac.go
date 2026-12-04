package dashboard

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/hashicorp/go-multierror"
	operatorv1 "github.com/openshift/api/operator/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	k8serr "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/sets"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	dscApi "github.com/opendatahub-io/opendatahub-operator/v2/api/datasciencecluster/v3"
)

const (
	// The chart defaults serviceAccount.name to dashboard-operator. The
	// platform handler clears namePrefix when rendering the chart.
	dashboardOperatorServiceAccount = "dashboard-operator"
	operatorSecretGrantLabel        = "dashboard.opendatahub.io/platform-secret-rbac"
	operatorSecretGrantName         = "dashboard-operator-target-secrets"
	secretGrantRetryInterval        = time.Minute
	secretGrantDriftInterval        = 15 * time.Minute
)

// Match notebooksRBACRules and modelRegistryRBACRules in the Dashboard
// operator's namespaced_rbac.go so its Role writes pass RBAC escalation checks.
var secretGrantTargets = []struct {
	field string
	verbs []string
}{
	{"notebooksNamespace", []string{"create", "get", "update"}},
	{"modelRegistryNamespace", []string{"create", "delete", "get", "list", "patch"}},
}

// SyncOperatorSecretGrants provisions installer-owned Roles and RoleBindings
// for projected DSC targets and drops any target without a confirmed grant.
// A live client reaches namespaces outside the manager's RBAC cache.
func SyncOperatorSecretGrants(
	ctx context.Context,
	cli client.Client,
	owner *dscApi.DataScienceCluster,
	applicationsNamespace string,
	dashboardCR *unstructured.Unstructured,
) (time.Duration, error) {
	desired, pending, errs := desiredSecretGrants(ctx, cli, owner, applicationsNamespace, dashboardCR)
	if err := pruneSecretGrants(ctx, cli, owner, desired); err != nil {
		errs = multierror.Append(errs, err)
	}
	for namespace, rules := range desired {
		if rules == nil {
			continue
		}
		if err := syncSecretGrant(ctx, cli, owner, namespace, applicationsNamespace, rules); err != nil {
			errs = multierror.Append(errs, err)
			for _, target := range secretGrantTargets {
				value, _, _ := unstructured.NestedString(dashboardCR.Object, "spec", target.field)
				if value == namespace {
					unstructured.RemoveNestedField(dashboardCR.Object, "spec", target.field)
				}
			}
		}
	}
	if err := errs.ErrorOrNil(); err != nil || pending {
		return secretGrantRetryInterval, err
	}
	if len(desired) != 0 {
		return secretGrantDriftInterval, nil
	}
	return 0, nil
}

func pruneSecretGrants(ctx context.Context, cli client.Client, owner client.Object, desired map[string][]rbacv1.PolicyRule) error {
	var bindings rbacv1.RoleBindingList
	var roles rbacv1.RoleList
	// Find grants by their reserved name so cleanup still works if their
	// informational label has been removed. Verify the DSC owner before deleting.
	selector := client.MatchingFields{"metadata.name": operatorSecretGrantName}
	if err := cli.List(ctx, &bindings, selector); err != nil {
		return fmt.Errorf("listing dashboard Secret RoleBindings: %w", err)
	}
	if err := cli.List(ctx, &roles, selector); err != nil {
		return fmt.Errorf("listing dashboard Secret Roles: %w", err)
	}
	for i := range bindings.Items {
		binding := &bindings.Items[i]
		if _, keep := desired[binding.Namespace]; !keep && metav1.IsControlledBy(binding, owner) {
			if err := deleteSecretGrant(ctx, cli, binding); err != nil {
				return err
			}
		}
	}
	for i := range roles.Items {
		role := &roles.Items[i]
		if _, keep := desired[role.Namespace]; !keep && metav1.IsControlledBy(role, owner) {
			if err := deleteSecretGrant(ctx, cli, role); err != nil {
				return err
			}
		}
	}
	return nil
}

func syncSecretGrant(ctx context.Context, cli client.Client, owner client.Object, namespace, applicationsNamespace string, rules []rbacv1.PolicyRule) error {
	role := &rbacv1.Role{ObjectMeta: metav1.ObjectMeta{Name: operatorSecretGrantName, Namespace: namespace}}
	if err := reconcileSecretGrant(ctx, cli, owner, role, func() {
		role.Rules = rules
	}); err != nil {
		return err
	}
	binding := &rbacv1.RoleBinding{ObjectMeta: metav1.ObjectMeta{Name: operatorSecretGrantName, Namespace: namespace}}
	roleRef := rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "Role", Name: role.Name}
	if err := replaceDriftedSecretBinding(ctx, cli, owner, binding, roleRef); err != nil {
		return err
	}
	if err := reconcileSecretGrant(ctx, cli, owner, binding, func() {
		binding.RoleRef = roleRef
		binding.Subjects = []rbacv1.Subject{{
			Kind: rbacv1.ServiceAccountKind, Name: dashboardOperatorServiceAccount, Namespace: applicationsNamespace,
		}}
	}); err != nil {
		return err
	}
	return nil
}

// desiredSecretGrants narrows the desired Dashboard CR to targets for which the
// installer can provide the required Secret permissions. Kubernetes already
// authorized the DSC write. Platform administrators must reserve DSC write
// access for principals trusted to select namespaces for these Secret grants.
// Namespace eligibility checks do not authorize callers.
func desiredSecretGrants(
	ctx context.Context,
	cli client.Reader,
	owner *dscApi.DataScienceCluster,
	applicationsNamespace string,
	dashboardCR *unstructured.Unstructured,
) (map[string][]rbacv1.PolicyRule, bool, *multierror.Error) {
	desired := map[string][]rbacv1.PolicyRule{}
	if dashboardCR == nil {
		return desired, false, nil
	}

	eligible := owner.Spec.Components.Dashboard.Standard.ManagementState == operatorv1.Managed
	operatorNamespace := os.Getenv("OPERATOR_NAMESPACE")
	pending := false
	var errs *multierror.Error
	available := sets.New[string]()
	for _, target := range secretGrantTargets {
		namespace, _, err := unstructured.NestedString(dashboardCR.Object, "spec", target.field)
		if err != nil {
			errs = multierror.Append(errs, fmt.Errorf("reading Dashboard target %s: %w", target.field, err))
			unstructured.RemoveNestedField(dashboardCR.Object, "spec", target.field)
			continue
		}
		if !eligible || isProtectedSecretNamespace(namespace, operatorNamespace) {
			unstructured.RemoveNestedField(dashboardCR.Object, "spec", target.field)
			continue
		}
		if namespace == applicationsNamespace {
			// The Dashboard chart owns the applications namespace grant.
			continue
		}

		if !available.Has(namespace) {
			ns := &corev1.Namespace{}
			err := cli.Get(ctx, client.ObjectKey{Name: namespace}, ns)
			switch {
			case k8serr.IsNotFound(err), err == nil && !ns.DeletionTimestamp.IsZero():
				pending = true
				unstructured.RemoveNestedField(dashboardCR.Object, "spec", target.field)
				continue
			case err != nil:
				errs = multierror.Append(errs, fmt.Errorf("reading Dashboard target namespace %s: %w", namespace, err))
				unstructured.RemoveNestedField(dashboardCR.Object, "spec", target.field)
				// Preserve existing grants on transient reads. Do not reconcile
				// a grant for this namespace until its availability is known.
				if _, exists := desired[namespace]; !exists {
					desired[namespace] = nil
				}
				continue
			}
			available.Insert(namespace)
		}
		desired[namespace] = append(desired[namespace], rbacv1.PolicyRule{
			APIGroups: []string{""}, Resources: []string{"secrets"}, Verbs: target.verbs,
		})
	}
	return desired, pending, errs
}

func isProtectedSecretNamespace(name, operatorNamespace string) bool {
	return name == "" || name == operatorNamespace || name == "default" || name == "openshift" ||
		strings.HasPrefix(name, "kube-") || strings.HasPrefix(name, "openshift-")
}

func replaceDriftedSecretBinding(
	ctx context.Context,
	cli client.Client,
	owner client.Object,
	desired *rbacv1.RoleBinding,
	roleRef rbacv1.RoleRef,
) error {
	existing := &rbacv1.RoleBinding{}
	if err := cli.Get(ctx, client.ObjectKeyFromObject(desired), existing); err != nil {
		if k8serr.IsNotFound(err) {
			return nil
		}
		return fmt.Errorf("reading dashboard Secret RoleBinding %s: %w", client.ObjectKeyFromObject(desired), err)
	}
	if existing.RoleRef == roleRef || !metav1.IsControlledBy(existing, owner) {
		return nil
	}
	// Kubernetes RoleBinding RoleRef is immutable.
	return deleteSecretGrant(ctx, cli, existing)
}

func deleteSecretGrant(ctx context.Context, cli client.Client, obj client.Object) error {
	uid, version := obj.GetUID(), obj.GetResourceVersion()
	if err := client.IgnoreNotFound(cli.Delete(ctx, obj, client.Preconditions{UID: &uid, ResourceVersion: &version})); err != nil {
		return fmt.Errorf("revoking dashboard Secret grant %s: %w", client.ObjectKeyFromObject(obj), err)
	}
	return nil
}

func reconcileSecretGrant(ctx context.Context, cli client.Client, owner, obj client.Object, mutate func()) error {
	_, err := controllerutil.CreateOrUpdate(ctx, cli, obj, func() error {
		if obj.GetResourceVersion() != "" && !metav1.IsControlledBy(obj, owner) {
			return errors.New("existing object is not owned by this DataScienceCluster")
		}
		if obj.GetDeletionTimestamp() != nil {
			return errors.New("existing Dashboard Secret grant is terminating")
		}
		if err := controllerutil.SetControllerReference(owner, obj, cli.Scheme()); err != nil {
			return err
		}
		labels := obj.GetLabels()
		if labels == nil {
			labels = map[string]string{}
		}
		labels[operatorSecretGrantLabel] = "true"
		obj.SetLabels(labels)
		mutate()
		return nil
	})
	if err != nil {
		return fmt.Errorf("reconciling dashboard Secret grant %s: %w", client.ObjectKeyFromObject(obj), err)
	}
	return nil
}
