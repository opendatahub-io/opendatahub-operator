package dashboard

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/hashicorp/go-multierror"
	operatorv1 "github.com/openshift/api/operator/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/sets"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/event"
	eventhandler "sigs.k8s.io/controller-runtime/pkg/handler"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	dscApi "github.com/opendatahub-io/opendatahub-operator/v2/api/datasciencecluster/v3"
	dsciv2 "github.com/opendatahub-io/opendatahub-operator/v2/api/dscinitialization/v2"
	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/modules"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster"
)

const (
	namespacedRBACOptInLabel        = "dashboard.opendatahub.io/allow-namespaced-rbac"
	namespacedRBACManagedAnnotation = "dashboard.opendatahub.io/namespaced-rbac-managed-by"
	namespacedRBACManagedValue      = "opendatahub-operator"
	namespacedRBACFinalizer         = "dashboard.opendatahub.io/namespaced-rbac"
)

// SetupNamespacedRBACController reconciles the OpenShift DSC-backed Dashboard
// targets independently of the platform's module deployment. Standalone Dashboard
// installations do not run this controller.
func SetupNamespacedRBACController(mgr ctrl.Manager, enabled bool) error {
	r := &namespacedRBACReconciler{client: mgr.GetClient(), reader: mgr.GetAPIReader(), enabled: enabled}
	return ctrl.NewControllerManagedBy(mgr).
		Named("dashboard-namespaced-rbac").
		For(&dscApi.DataScienceCluster{}, builder.WithPredicates(predicate.Funcs{
			UpdateFunc: func(e event.UpdateEvent) bool {
				return e.ObjectOld.GetGeneration() != e.ObjectNew.GetGeneration() ||
					e.ObjectOld.GetDeletionTimestamp().IsZero() != e.ObjectNew.GetDeletionTimestamp().IsZero()
			},
		})).
		Watches(&corev1.Namespace{}, eventhandler.EnqueueRequestsFromMapFunc(r.namespaceRequests),
			builder.WithPredicates(namespaceMetadataChanged())).
		Watches(&dsciv2.DSCInitialization{}, eventhandler.EnqueueRequestsFromMapFunc(
			func(ctx context.Context, _ client.Object) []reconcile.Request {
				return cluster.WatchDataScienceClusters(ctx, r.client)
			}), builder.WithPredicates(predicate.GenerationChangedPredicate{})).
		Complete(r)
}

type namespacedRBACReconciler struct {
	client  client.Client
	reader  client.Reader
	enabled bool
}

func (r *namespacedRBACReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	var dsc dscApi.DataScienceCluster
	if err := r.reader.Get(ctx, req.NamespacedName, &dsc); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

	var desired sets.Set[string]
	if r.enabled && dsc.DeletionTimestamp.IsZero() {
		dsci, err := cluster.GetDSCI(ctx, r.client)
		if err != nil {
			return ctrl.Result{}, fmt.Errorf("get DSCInitialization for Dashboard namespaced RBAC: %w", err)
		}
		desired = r.targets(&dsc, dsci)
	}
	if len(desired) > 0 && !controllerutil.ContainsFinalizer(&dsc, namespacedRBACFinalizer) {
		before := dsc.DeepCopy()
		controllerutil.AddFinalizer(&dsc, namespacedRBACFinalizer)
		if err := r.client.Patch(ctx, &dsc, client.MergeFromWithOptions(before, client.MergeFromWithOptimisticLock{})); err != nil {
			return ctrl.Result{}, fmt.Errorf("adding Dashboard namespaced RBAC finalizer: %w", err)
		}
	}
	// Use a live list before releasing the finalizer so it cannot miss a
	// namespace whose last opt-in patch has yet to reach the informer.
	var namespaceReader client.Reader = r.client
	if !dsc.DeletionTimestamp.IsZero() {
		namespaceReader = r.reader
	}
	if err := syncNamespacedRBACOptIns(ctx, r.client, namespaceReader, desired); err != nil {
		return ctrl.Result{}, err
	}
	if !dsc.DeletionTimestamp.IsZero() && controllerutil.ContainsFinalizer(&dsc, namespacedRBACFinalizer) {
		before := dsc.DeepCopy()
		controllerutil.RemoveFinalizer(&dsc, namespacedRBACFinalizer)
		if err := r.client.Patch(ctx, &dsc, client.MergeFromWithOptions(before, client.MergeFromWithOptimisticLock{})); err != nil {
			return ctrl.Result{}, client.IgnoreNotFound(err)
		}
	}
	return ctrl.Result{}, nil
}

func (r *namespacedRBACReconciler) targets(dsc *dscApi.DataScienceCluster, dsci *dsciv2.DSCInitialization) sets.Set[string] {
	if !r.enabled || !dsc.DeletionTimestamp.IsZero() {
		return nil
	}
	return namespacedRBACTargets(&modules.DSCContext{DSC: dsc, DSCI: dsci}, &modules.ModuleCRConfig{Release: cluster.GetRelease()})
}

func (r *namespacedRBACReconciler) namespaceRequests(ctx context.Context, obj client.Object) []reconcile.Request {
	var dscs dscApi.DataScienceClusterList
	if err := r.client.List(ctx, &dscs); err != nil {
		logf.FromContext(ctx).Error(err, "listing DSCs for Dashboard namespaced RBAC", "namespace", obj.GetName())
		return nil
	}
	requests := make([]reconcile.Request, 0, len(dscs.Items))
	for i := range dscs.Items {
		dsc := &dscs.Items[i]
		if r.targets(dsc, nil).Has(obj.GetName()) || obj.GetAnnotations()[namespacedRBACManagedAnnotation] == namespacedRBACManagedValue {
			requests = append(requests, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(dsc)})
		}
	}
	return requests
}

func namespaceMetadataChanged() predicate.Predicate {
	return predicate.Funcs{
		UpdateFunc: func(e event.UpdateEvent) bool {
			return e.ObjectOld.GetLabels()[namespacedRBACOptInLabel] != e.ObjectNew.GetLabels()[namespacedRBACOptInLabel] ||
				e.ObjectOld.GetAnnotations()[namespacedRBACManagedAnnotation] != e.ObjectNew.GetAnnotations()[namespacedRBACManagedAnnotation]
		},
		DeleteFunc: func(event.DeleteEvent) bool { return false },
	}
}

// DSC write access authorizes projection of eligible targets. The label
// attests to that decision for the Dashboard operator.
func syncNamespacedRBACOptIns(ctx context.Context, cli client.Client, reader client.Reader, desired sets.Set[string]) error {
	var namespaces corev1.NamespaceList
	if err := reader.List(ctx, &namespaces); err != nil {
		return fmt.Errorf("listing namespaces for Dashboard namespaced RBAC: %w", err)
	}
	var errs *multierror.Error
	for i := range namespaces.Items {
		ns := &namespaces.Items[i]
		if !ns.DeletionTimestamp.IsZero() {
			continue
		}
		if err := syncNamespace(ctx, cli, ns, desired.Has(ns.Name)); err != nil {
			errs = multierror.Append(errs, fmt.Errorf("updating Dashboard namespaced RBAC metadata on namespace %s: %w", ns.Name, err))
		}
	}
	return errs.ErrorOrNil()
}

func syncNamespace(ctx context.Context, cli client.Client, ns *corev1.Namespace, desired bool) error {
	value, hasLabel := ns.Labels[namespacedRBACOptInLabel]
	owner := ns.Annotations[namespacedRBACManagedAnnotation]
	owned := owner == namespacedRBACManagedValue
	if (desired && (owner != "" || hasLabel)) || (!desired && !owned) {
		return nil
	}
	before := ns.DeepCopy()

	if desired {
		// Preserve administrator-set labels. An ownership marker without a
		// positive label records revocation for as long as the DSC targets it.
		if ns.Labels == nil {
			ns.Labels = map[string]string{}
		}
		if ns.Annotations == nil {
			ns.Annotations = map[string]string{}
		}
		ns.Labels[namespacedRBACOptInLabel] = "true"
		ns.Annotations[namespacedRBACManagedAnnotation] = namespacedRBACManagedValue
	} else {
		if value == "true" {
			delete(ns.Labels, namespacedRBACOptInLabel)
		}
		delete(ns.Annotations, namespacedRBACManagedAnnotation)
	}
	return client.IgnoreNotFound(cli.Patch(ctx, ns, client.MergeFromWithOptions(before, client.MergeFromWithOptimisticLock{})))
}

func namespacedRBACTargets(dscCtx *modules.DSCContext, cfg *modules.ModuleCRConfig) sets.Set[string] {
	operatorNamespace := os.Getenv(operatorNamespaceEnv)
	if operatorNamespace == "" || dscCtx == nil || dscCtx.DSC == nil ||
		dscCtx.DSC.Spec.Components.Dashboard.Standard.ManagementState != operatorv1.Managed {
		return nil
	}
	names := sets.New[string]()
	for _, name := range []string{resolveNotebooksNamespace(dscCtx, cfg), resolveAIHubNamespace(dscCtx)} {
		if name != "" && !isProtectedNamespace(name, operatorNamespace, dscCtx) {
			names.Insert(name)
		}
	}
	return names
}

func isProtectedNamespace(name, operatorNamespace string, dscCtx *modules.DSCContext) bool {
	if dsci := dscCtx.DSCI; dsci != nil {
		// ODH can colocate monitoring and applications, including notebooks.
		// Protect the monitoring namespace when it is dedicated to monitoring.
		if name == dsci.Spec.Monitoring.Namespace && name != dsci.Spec.ApplicationsNamespace {
			return true
		}
	}
	return name == operatorNamespace || name == "default" || name == "openshift" ||
		strings.HasPrefix(name, "kube-") || strings.HasPrefix(name, "openshift-")
}
