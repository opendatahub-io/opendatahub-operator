package gcloud

import (
	"context"

	extv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	ctrl "sigs.k8s.io/controller-runtime"

	ccmv1alpha1 "github.com/opendatahub-io/opendatahub-operator/v2/api/cloudmanager/gcloud/v1alpha1"
	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/cloudmanager/common"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/actions/cleanup"
	certmanager "github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/actions/dependency/certmanager"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/cloudmanager"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/handlers"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/predicates/resources"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/reconciler"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/metadata/labels"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/operatorconfig"
)

// NewReconciler sets up the GoogleKubernetesEngine controller and registers it with the manager.
func NewReconciler(ctx context.Context, mgr ctrl.Manager, cfg *operatorconfig.CloudManagerConfig) error {
	resourceID := labels.NormalizePartOfValue(ccmv1alpha1.GoogleKubernetesEngineKind)
	bootstrapConfig := certmanager.DefaultBootstrapConfig(certmanager.WithOperatorCert(cfg.RhaiOperatorNamespace))

	_, err := reconciler.ReconcilerFor(mgr, &ccmv1alpha1.GoogleKubernetesEngine{}).
		WithDynamicOwnership(common.OperatorCRGVKPredicates()).
		Watches(
			&extv1.CustomResourceDefinition{},
			reconciler.WithEventHandler(handlers.ToNamed(ccmv1alpha1.GoogleKubernetesEngineInstanceName)),
			reconciler.WithPredicates(resources.CreatedOrUpdatedOrDeletedNamed(common.ServiceMonitorCRDName)),
		).
		ComposeWith(certmanager.Bootstrap[*ccmv1alpha1.GoogleKubernetesEngine](
			ccmv1alpha1.GoogleKubernetesEngineInstanceName,
			bootstrapConfig,
		)).
		WithActionE(cloudmanager.NewReconcileAction(resourceID)).
		// GC must be last: evaluates every CCM resource and removes stale or orphaned ones.
		WithActionE(cloudmanager.NewGCAction(resourceID, cfg.RhaiOperatorNamespace,
			cloudmanager.BootstrapProtectedObjects(bootstrapConfig),
		)).
		WithFinalizer(cleanup.NewFinalizer(
			cloudmanager.FinalizerCleanupTargets()...,
		)).
		WithConditions(cloudmanager.ConditionsTypes...).
		Build(ctx)
	return err
}
