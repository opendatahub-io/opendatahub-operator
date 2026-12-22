package datasciencecluster

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	k8serr "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/event"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	"github.com/opendatahub-io/opendatahub-operator/v2/api/common"
	configApi "github.com/opendatahub-io/opendatahub-operator/v2/api/config/v1alpha2"
	dscApi "github.com/opendatahub-io/opendatahub-operator/v2/api/datasciencecluster/v3"
	cr "github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/components/registry"
	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/modules"
	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/status"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster"
	odherrors "github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/actions/errors"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/conditions"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/provision"
	odhtype "github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/types"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/resources"
)

// dscFieldManager is the SSA field owner used by the DSC deploy and delete
// actions. Platform ownerReferences are merged and updated separately because
// the Platform is shared with the DSCI controller.
const dscFieldManager = "datasciencecluster"

func isNilInterface(v any) bool {
	return v == nil || (reflect.ValueOf(v).Kind() == reflect.Pointer && reflect.ValueOf(v).IsNil())
}

func checkPreConditions(ctx context.Context, rr *odhtype.ReconciliationRequest) error {
	if _, err := cluster.GetDSCI(ctx, rr.Client); err != nil {
		return fmt.Errorf("failed to get a valid DSCInitialization instance, %w", err)
	}

	if _, err := cluster.GetDSC(ctx, rr.Client); err != nil {
		return fmt.Errorf("failed to get a valid DataScienceCluster instance, %w", err)
	}

	instance, ok := rr.Instance.(*dscApi.DataScienceCluster)
	if !ok {
		return fmt.Errorf("resource instance %v is not a dscApi.DataScienceCluster", rr.Instance)
	}

	ready := conditions.FindStatusCondition(instance, status.ConditionTypeReady)
	if ready != nil && ready.Status == metav1.ConditionFalse && ready.Reason == status.UninstallInProgressReason {
		rr.Conditions.MarkFalse(
			status.ConditionTypeComponentsReady,
			conditions.WithReason(status.UninstallInProgressReason),
			conditions.WithMessage(status.UninstallInProgressMessage),
		)
		return odherrors.NewStopError(status.UninstallInProgressMessage).
			WithRequeueAfter(30 * time.Second)
	}

	return nil
}

// checkGPUOperatorPrerequisite surfaces whether the NVIDIA GPU Operator
// prerequisite is present on the cluster, so administrators can tell whether GPU
// attribution recording rules will produce data (RHAI-49218).
//
// Detection reads the ClusterPolicy CRD from the cached client and never
// queries Prometheus, consistent with the operator egress constraint (port 6443
// only). Both controllers watch the CRD, so the reconcile that follows an
// informer event sees the new object. A missing CRD is event-driven. A
// transient read failure is informational: the action chain continues, and the
// framework requeues only that case.
func checkGPUOperatorPrerequisite(ctx context.Context, rr *odhtype.ReconciliationRequest) error {
	condStatus, reason, message := status.GPUOperatorPrerequisite(ctx, rr.Client)
	opts := []conditions.Option{
		conditions.WithReason(reason),
		conditions.WithMessage(message),
	}
	if condStatus != metav1.ConditionTrue {
		opts = append(opts, conditions.WithSeverity(common.ConditionSeverityInfo))
	}

	rr.Conditions.Mark(status.ConditionGPUOperatorPrerequisiteAvailable, condStatus, opts...)
	if condStatus == metav1.ConditionUnknown {
		return odherrors.NewRequeueAfterError(status.GPUOperatorPrerequisiteRequeueAfter)
	}
	return nil
}

func watchDataScienceClusters(ctx context.Context, cli client.Client) []reconcile.Request {
	return cluster.WatchDataScienceClusters(ctx, cli)
}

// dscsReferencingNamespace returns the DSCs whose module CRs can name the
// namespace: the configured or default Workbenches namespace, or the AI Hub
// instances namespace.
func dscsReferencingNamespace(ctx context.Context, cli client.Client, namespace string) []reconcile.Request {
	list := &dscApi.DataScienceClusterList{}
	if err := cli.List(ctx, list); err != nil {
		logf.FromContext(ctx).Error(err, "listing DataScienceClusters for a namespace event", "namespace", namespace)
		return nil
	}
	var requests []reconcile.Request
	for i := range list.Items {
		components := list.Items[i].Spec.Components
		if slices.Contains([]string{
			components.Workbenches.WorkbenchNamespace,
			components.AIHub.InstancesNamespace,
			cluster.DefaultNotebooksNamespaceODH,
			cluster.DefaultNotebooksNamespaceRHOAI,
		}, namespace) {
			requests = append(requests, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(&list.Items[i])})
		}
	}
	return requests
}

// namespaceReadinessChanged passes namespace creation, deletion and the start
// of termination, which change whether a module CR can name the namespace.
func namespaceReadinessChanged() predicate.Funcs {
	return predicate.Funcs{
		CreateFunc:  func(event.CreateEvent) bool { return true },
		DeleteFunc:  func(event.DeleteEvent) bool { return true },
		GenericFunc: func(event.GenericEvent) bool { return false },
		UpdateFunc: func(e event.UpdateEvent) bool {
			return e.ObjectOld.GetDeletionTimestamp().IsZero() != e.ObjectNew.GetDeletionTimestamp().IsZero()
		},
	}
}

func buildDSCContext(dsc *dscApi.DataScienceCluster) *modules.DSCContext {
	return &modules.DSCContext{DSC: dsc}
}

func syncPlatformCR(ctx context.Context, rr *odhtype.ReconciliationRequest) error {
	instance, ok := rr.Instance.(*dscApi.DataScienceCluster)
	if !ok {
		return fmt.Errorf("resource instance %v is not a dscApi.DataScienceCluster)", rr.Instance)
	}

	platform := modules.NewPlatformCR(buildDSCContext(instance), modules.ConfigFromDSC)
	modules.SetPlatformMetadata(platform, instance, rr.Release, dscFieldManager)
	if err := resources.Apply(ctx, rr.Client, platform, client.FieldOwner(dscFieldManager), client.ForceOwnership); err != nil {
		return fmt.Errorf("failed to apply Platform CR: %w", err)
	}

	if err := modules.EnsurePlatformOwnerReference(ctx, rr.Client, instance, rr.Client.Scheme()); err != nil {
		return fmt.Errorf("failed to update Platform owner reference: %w", err)
	}

	return nil
}

// disableDSCModulesOnDelete is the DSC delete finalizer. It SSA-applies
// Removed for ConfigFromDSC modules only so the Platform controller can
// tear those operators down. modules.monitoring is DSCI-owned and is left
// untouched. The apply action chain does not run during deletion, so this
// cannot fight syncPlatformCR.
func disableDSCModulesOnDelete(ctx context.Context, rr *odhtype.ReconciliationRequest) error {
	instance, ok := rr.Instance.(*dscApi.DataScienceCluster)
	if !ok {
		return fmt.Errorf("resource instance %v is not a dscApi.DataScienceCluster)", rr.Instance)
	}

	platform := modules.NewPlatformCRRemovedForSource(buildDSCContext(instance), modules.ConfigFromDSC)
	if err := resources.Apply(ctx, rr.Client, platform, client.FieldOwner(dscFieldManager), client.ForceOwnership); err != nil {
		return fmt.Errorf("failed to mark DSC modules Removed on Platform: %w", err)
	}

	return nil
}

func cleanupDisabledComponents(ctx context.Context, rr *odhtype.ReconciliationRequest) error {
	return cleanupDisabledComponentsWith(ctx, rr, cr.DefaultRegistry(), provision.DefaultRegistry())
}

func cleanupDisabledComponentsWith(
	ctx context.Context,
	rr *odhtype.ReconciliationRequest,
	componentReg *cr.Registry,
	provisionReg *provision.UnifiedRegistry,
) error {
	instance, ok := rr.Instance.(*dscApi.DataScienceCluster)
	if !ok {
		return fmt.Errorf("resource instance %v is not a dscApi.DataScienceCluster)", rr.Instance)
	}

	log := logf.FromContext(ctx)

	reverseBatches, err := provisionReg.ReverseBatchesAll()
	if err != nil {
		return fmt.Errorf("DAG reverse resolution failed during component cleanup: %w", err)
	}

	var errs []error

	for _, batch := range reverseBatches {
		for _, entry := range provision.ComponentsInBatch(batch) {
			handler := componentReg.Lookup(entry.GetName())
			if handler == nil {
				continue
			}
			if handler.IsEnabled(instance) {
				continue
			}
			if err := deleteComponentCR(ctx, rr.Client, handler, instance); err != nil {
				log.Error(err, "failed to delete component CR", "component", handler.GetName())
				errs = append(errs, err)
			}
		}
	}

	return errors.Join(errs...)
}

func deleteComponentCR(ctx context.Context, cli client.Client, handler cr.ComponentHandler, owner client.Object) error {
	componentGVK := handler.GroupVersionKind()
	list := &unstructured.UnstructuredList{}
	list.SetGroupVersionKind(componentGVK)

	if err := cli.List(ctx, list); err != nil {
		if k8serr.IsNotFound(err) || meta.IsNoMatchError(err) {
			return nil
		}
		return err
	}

	var errs []error
	for i := range list.Items {
		if !isOwnedBy(&list.Items[i], owner) {
			continue
		}
		if err := client.IgnoreNotFound(cli.Delete(ctx, &list.Items[i])); err != nil {
			errs = append(errs, err)
		}
	}

	return errors.Join(errs...)
}

func isOwnedBy(obj, owner metav1.Object) bool {
	uid := owner.GetUID()
	for _, ref := range obj.GetOwnerReferences() {
		if ref.UID == uid {
			return true
		}
	}
	return false
}

func cleanupDisabledModuleCRs(ctx context.Context, rr *odhtype.ReconciliationRequest) error {
	return cleanupDisabledModuleCRsWith(ctx, rr, modules.DefaultRegistry(), provision.DefaultRegistry())
}

func cleanupDisabledModuleCRsWith(
	ctx context.Context,
	rr *odhtype.ReconciliationRequest,
	moduleReg *modules.Registry,
	provisionReg *provision.UnifiedRegistry,
) error {
	instance, ok := rr.Instance.(*dscApi.DataScienceCluster)
	if !ok {
		return fmt.Errorf("resource instance %v is not a dscApi.DataScienceCluster)", rr.Instance)
	}

	if !moduleReg.HasEntries() {
		return nil
	}

	dscCtx := buildDSCContext(instance)

	pm := modules.BuildPlatformModulesForSource(dscCtx, modules.ConfigFromDSC)
	enabledModules := make(map[string]bool)
	for _, name := range pm.EnabledModules() {
		enabledModules[name] = true
	}

	dscOwned := make(map[string]struct{})
	_ = moduleReg.ForConfigSource(modules.ConfigFromDSC, func(handler modules.ModuleHandler, _ bool) error {
		dscOwned[handler.GetName()] = struct{}{}
		return nil
	})

	log := logf.FromContext(ctx)
	reverseBatches, err := provisionReg.ReverseBatchesAll()
	if err != nil {
		log.Error(err, "DAG reverse resolution failed, falling back to alphabetical module CR cleanup")
		return moduleReg.ForConfigSource(modules.ConfigFromDSC, func(handler modules.ModuleHandler, _ bool) error {
			if !enabledModules[handler.GetName()] {
				if delErr := handler.DeleteModuleCR(ctx, rr.Client); delErr != nil {
					log.Error(delErr, "DeleteModuleCR failed", "module", handler.GetName())
					return delErr
				}
			}
			return nil
		})
	}

	var errs []error
	for _, batch := range reverseBatches {
		for _, entry := range provision.ModulesInBatch(batch) {
			handler := moduleReg.Lookup(entry.GetName())
			if handler == nil {
				continue
			}
			if _, owned := dscOwned[handler.GetName()]; !owned {
				continue
			}
			if enabledModules[handler.GetName()] {
				continue
			}
			if err := handler.DeleteModuleCR(ctx, rr.Client); err != nil {
				log.Error(err, "DeleteModuleCR failed", "module", handler.GetName())
				errs = append(errs, err)
			}
		}
	}

	return errors.Join(errs...)
}

func provisionComponents(ctx context.Context, rr *odhtype.ReconciliationRequest) error {
	return provisionComponentsWith(ctx, rr, cr.DefaultRegistry())
}

func provisionComponentsWith(ctx context.Context, rr *odhtype.ReconciliationRequest, componentReg *cr.Registry) error {
	instance, ok := rr.Instance.(*dscApi.DataScienceCluster)
	if !ok {
		return fmt.Errorf("resource instance %v is not a dscApi.DataScienceCluster)", rr.Instance)
	}

	rr.Generated = true
	log := logf.FromContext(ctx)
	var failedComponents []string

	if err := componentReg.ForEach(func(handler cr.ComponentHandler) error {
		name := handler.GetName()
		if !handler.IsEnabled(instance) {
			return nil
		}
		ci, err := handler.NewCRObject(ctx, rr.Client, instance)
		if err != nil {
			log.Error(err, "NewCRObject failed", "component", name)
			failedComponents = append(failedComponents, name)
			return nil
		}
		if isNilInterface(ci) {
			return nil
		}
		obj, ok := ci.(client.Object)
		if !ok {
			log.Error(nil, "component CR does not implement client.Object", "component", name, "type", fmt.Sprintf("%T", ci))
			failedComponents = append(failedComponents, name)
			return nil
		}
		if err := rr.AddResources(obj); err != nil {
			log.Error(err, "AddResources failed", "component", name)
			failedComponents = append(failedComponents, name)
		}
		return nil
	}); err != nil {
		return err
	}

	if len(failedComponents) > 0 {
		rr.Conditions.SetCondition(common.Condition{
			Type:    status.ConditionTypeComponentsReady,
			Status:  metav1.ConditionFalse,
			Reason:  status.ProvisioningFailedReason,
			Message: fmt.Sprintf("Provisioning failed for: %s", strings.Join(failedComponents, ", ")),
		})
		return fmt.Errorf("provisioning failed for components: %s", strings.Join(failedComponents, ", "))
	}

	return nil
}

func provisionModuleCRs(ctx context.Context, rr *odhtype.ReconciliationRequest) error {
	return provisionModuleCRsWith(ctx, rr, modules.DefaultRegistry())
}

func provisionModuleCRsWith(ctx context.Context, rr *odhtype.ReconciliationRequest, moduleReg *modules.Registry) error {
	instance, ok := rr.Instance.(*dscApi.DataScienceCluster)
	if !ok {
		return fmt.Errorf("resource instance %v is not a dscApi.DataScienceCluster)", rr.Instance)
	}

	if !moduleReg.HasEntries() {
		return nil
	}

	dscCtx := buildDSCContext(instance)

	var pm configApi.PlatformModules
	_ = moduleReg.ForConfigSource(modules.ConfigFromDSC, func(handler modules.ModuleHandler, _ bool) error {
		handler.PopulatePlatformModule(&pm, dscCtx)
		return nil
	})
	enabledModules := make(map[string]bool)
	for _, name := range pm.EnabledModules() {
		enabledModules[name] = true
	}

	appNS, err := cluster.ApplicationNamespace(ctx, rr.Client)
	if err != nil {
		return fmt.Errorf("failed to resolve application namespace: %w", err)
	}

	gatewayConfig, err := resources.GetGatewayConfig(ctx, rr.Client)
	if err != nil {
		return fmt.Errorf("get GatewayConfig for module CRs: %w", err)
	}

	crCfg := &modules.ModuleCRConfig{
		ApplicationsNamespace: appNS,
		GatewayConfig:         gatewayConfig,
		Release:               rr.Release,
	}

	return moduleReg.ForConfigSource(modules.ConfigFromDSC, func(handler modules.ModuleHandler, _ bool) error {
		name := handler.GetName()
		if !enabledModules[name] {
			return nil
		}

		moduleCR, err := handler.BuildModuleCR(ctx, rr.Client, dscCtx, crCfg)
		if err != nil {
			return fmt.Errorf("BuildModuleCR failed for module %s: %w", name, err)
		}
		if moduleCR != nil {
			rr.Resources = append(rr.Resources, *moduleCR)
		}
		return nil
	})
}

func updateStatus(ctx context.Context, rr *odhtype.ReconciliationRequest) error {
	instance, ok := rr.Instance.(*dscApi.DataScienceCluster)
	if !ok {
		return fmt.Errorf("resource instance %v is not a dscApi.DataScienceCluster)", rr.Instance)
	}

	instance.Status.Release = rr.Release
	if err := computeComponentsStatus(ctx, rr, cr.DefaultRegistry()); err != nil {
		return err
	}
	return modules.ComputeModulesStatusDetailed(ctx, rr)
}
