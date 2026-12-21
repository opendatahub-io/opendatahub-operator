package platformmodules

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/hashicorp/go-multierror"
	appsv1 "k8s.io/api/apps/v1"
	k8serr "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	"github.com/opendatahub-io/opendatahub-operator/v2/api/common"
	configApi "github.com/opendatahub-io/opendatahub-operator/v2/api/config/v1alpha2"
	serviceApi "github.com/opendatahub-io/opendatahub-operator/v2/api/services/v1alpha1"
	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/modules"
	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/status"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster/gvk"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/actions"
	odherrors "github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/actions/errors"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/conditions"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/provision"
	odhtype "github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/types"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/metadata/annotations"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/resources"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/utils/flags"
)

const (
	inventoryCheckpointKey = "odh.io/platformmodule-inventory-checkpoint"
)

// buildModulePlatformContext constructs a modules.PlatformContext scoped to
// a single PlatformModule reconcile. Unlike the Platform controller's own
// context builder, this does not need module enablement data: the presence
// of the PlatformModule CR is itself the deploy signal.
func buildModulePlatformContext(ctx context.Context, rr *odhtype.ReconciliationRequest) (*modules.PlatformContext, error) {
	inputs, err := modules.ResolvePlatformInputs(ctx, rr.Client)
	if err != nil {
		return nil, fmt.Errorf("resolving platform inputs: %w", err)
	}

	var otelOperatorNS string
	var metricsServiceMonitorEnabled bool
	if rr.Instance.GetName() == serviceApi.MonitoringServiceName {
		otelOperatorNS, err = resolveOTelOperatorNamespace(ctx, rr.Client)
		if err != nil {
			return nil, fmt.Errorf("resolving OpenTelemetry Operator namespace: %w", err)
		}
		metricsServiceMonitorEnabled, err = cluster.HasCRD(ctx, rr.Client, gvk.ServiceMonitor)
		if err != nil {
			return nil, fmt.Errorf("checking RHOBS ServiceMonitor CRD availability: %w", err)
		}
	}

	return &modules.PlatformContext{
		ApplicationsNamespace:        inputs.ApplicationsNamespace,
		MonitoringNamespace:          inputs.MonitoringNamespace,
		OTelOperatorNamespace:        otelOperatorNS,
		MetricsServiceMonitorEnabled: metricsServiceMonitorEnabled,
		Release:                      rr.Release,
		ChartsBasePath:               rr.ChartsBasePath,
		ManifestsBasePath:            rr.ManifestsBasePath,
	}, nil
}

// checkPlatformModuleRunlevelGate reads the Platform controller's durable DAG
// checkpoint and skips deployment until this PlatformModule's runlevel is
// opened for the active release.
//
// RequeueAfterError does not stop the action pipeline (the framework
// treats it as "continue, schedule a delayed requeue"), so
// provisionModuleOperator and injectModulePlatformConfig must also check
// rr.SkipDeploy.
func checkPlatformModuleRunlevelGate(ctx context.Context, rr *odhtype.ReconciliationRequest) error {
	if flags.IsDAGOrderingDisabled() {
		return nil
	}

	name := rr.Instance.GetName()

	order, found := provision.DefaultRegistry().LookupOrder(name)
	if !found {
		return nil
	}

	platform := &configApi.Platform{}
	if err := rr.Client.Get(ctx, client.ObjectKey{Name: configApi.PlatformInstanceName}, platform); err != nil {
		return fmt.Errorf("getting Platform DAG status: %w", err)
	}

	version := rr.Release.Version.String()
	if platform.Status.DAG.Release.Version.String() != version || platform.Status.DAG.Release.Name != rr.Release.Name ||
		platform.Status.DAG.ClearedRunlevel < order {
		rr.SkipDeploy = true

		logf.FromContext(ctx).Info("runlevel not cleared, deferring module operator deploy",
			"module", name, "runlevel", order, "version", version,
			"clearedRunlevel", platform.Status.DAG.ClearedRunlevel)

		return odherrors.NewRequeueAfterError(30 * time.Second)
	}

	return nil
}

// provisionModuleOperator renders the module's operator manifests (Helm or
// Kustomize) into rr.HelmCharts/rr.Manifests for the standard render/deploy
// actions that follow in the pipeline.
func provisionModuleOperator(ctx context.Context, rr *odhtype.ReconciliationRequest) error {
	if rr.SkipDeploy {
		return nil
	}

	name := rr.Instance.GetName()

	handler := modules.DefaultRegistry().Lookup(name)
	if handler == nil {
		return fmt.Errorf("no module handler registered for %q", name)
	}

	platformCtx, err := buildModulePlatformContext(ctx, rr)
	if err != nil {
		return err
	}

	// Skip the initial provision when a cross-operator prerequisite (e.g.
	// cert-manager for monitoring) is not yet available. Appending the
	// manifests here would deploy operator resources that reference the
	// missing API — a webhook Deployment mounting a Secret that can never be
	// issued. The module surfaces as NotReady (DependenciesNotReady) on the
	// Platform aggregate; the cert-manager CRD watch requeues the tracker
	// once the dependency appears.
	//
	// An already-running Deployment is still rendered. GC deletes owned
	// objects whose release-version or tracker-generation annotation was not
	// refreshed, so skipping an existing module would uninstall it on the
	// next upgrade or spec change.
	prereqMet, _, prereqReason, prereqErr := modules.CheckModulePrerequisites(ctx, rr.Client, handler)
	if prereqErr != nil {
		return fmt.Errorf("checking prerequisites for module %s: %w", name, prereqErr)
	}
	refreshWithoutPrerequisites := false
	if !prereqMet {
		deployed, deployedErr := modules.ModuleOperatorAlreadyDeployed(ctx, rr.Client, handler, platformCtx.ApplicationsNamespace)
		if deployedErr != nil {
			return deployedErr
		}
		if !deployed {
			logf.FromContext(ctx).Info("deferring module operator deploy, prerequisites not met",
				"module", name, "reason", prereqReason)
			rr.SkipDeploy = true
			return nil
		}
		// Keep the Deployment in the render so its GC annotations are
		// refreshed, but drop the prerequisite APIs. Deploy returns the first
		// resource error even with ContinueOnError, which would skip
		// updatePlatformModuleStatus.
		refreshWithoutPrerequisites = true
		logf.FromContext(ctx).Info("prerequisites not met, refreshing existing module operator without prerequisite APIs",
			"module", name, "reason", prereqReason)
	}

	if err := platformCtx.ResolveModuleOperatorValues(ctx, rr.Client, handler); err != nil {
		return err
	}
	operatorManifests := handler.GetOperatorManifests(platformCtx)
	if refreshWithoutPrerequisites {
		if provider, ok := handler.(modules.ModulePrerequisite); ok {
			omit := modules.OmitRequiredAPIResources(provider.GetRequiredAPIs())
			for i := range operatorManifests.HelmCharts {
				operatorManifests.HelmCharts[i].PostRenderers = append(operatorManifests.HelmCharts[i].PostRenderers, omit)
				operatorManifests.HelmCharts[i].Values = modules.WithPrerequisiteAPIsOmitted(operatorManifests.HelmCharts[i].Values)
			}
		}
	}
	appendModuleEnvInjection(
		rr,
		platformCtx.ApplicationsNamespace,
		platformCtx.MonitoringNamespace,
		platformCtx.Release.Name,
		moduleImagesFor(handler, operatorManifests),
	)

	if len(operatorManifests.HelmCharts) > 0 {
		rr.HelmCharts = append(rr.HelmCharts, operatorManifests.HelmCharts...)
	}
	if len(operatorManifests.Manifests) > 0 {
		rr.Manifests = append(rr.Manifests, operatorManifests.Manifests...)
	}

	return nil
}

// handlePlatformModuleDeletion implements two-phase cleanup as the
// PlatformModule CR's finalizer action.
//
// Returning a plain (non-StopError) error here is intentional: the
// framework's delete() loop only treats odherrors.StopError specially
// (break without failing); any other error propagates up, the finalizer
// is *not* removed, and controller-runtime retries with its standard
// backoff. That gives us "keep operator alive, check back later"
// semantics while the module CR is still deleting.
//
// apiReader confirms cache misses on tracked resources before their references
// are dropped (see deletePlatformModuleResources).
func handlePlatformModuleDeletion(apiReader client.Reader) actions.Fn {
	return func(ctx context.Context, rr *odhtype.ReconciliationRequest) error {
		return finalizePlatformModule(ctx, rr, apiReader)
	}
}

func finalizePlatformModule(ctx context.Context, rr *odhtype.ReconciliationRequest, apiReader client.Reader) (retErr error) {
	pm, ok := rr.Instance.(*configApi.PlatformModule)
	if !ok {
		return fmt.Errorf("finalizing requires PlatformModule instance, got %T", rr.Instance)
	}

	before := pm.DeepCopy()
	// The ODH platform-utilities reconciler does not save status after finalizer
	// actions, so report blocked cleanup here before returning the retry error.
	defer func() {
		if retErr == nil {
			return
		}
		conditions.SetStatusCondition(pm, common.Condition{
			Type: status.ConditionTypeReady, Status: metav1.ConditionFalse, Reason: status.DeletingReason,
			Message: retErr.Error(), ObservedGeneration: pm.Generation,
		})
		if err := rr.Client.Status().Patch(ctx, pm, client.MergeFrom(before)); err != nil && !k8serr.IsNotFound(err) {
			retErr = multierror.Append(retErr, fmt.Errorf("persisting tracker deletion status: %w", err)).ErrorOrNil()
		}
	}()

	log := logf.FromContext(ctx)
	name := pm.GetName()

	handler := modules.DefaultRegistry().Lookup(name)
	if handler == nil {
		return fmt.Errorf("no module handler registered for %q; cannot establish module CR absence", name)
	}

	crState, err := handler.GetModuleCRState(ctx, rr.Client)
	if err != nil {
		return fmt.Errorf("checking module CR state for %s: %w", name, err)
	}

	if crState != modules.CRStateAbsent {
		if crState == modules.CRStateDeleting {
			return fmt.Errorf("module CR for %s still exists and is deleting; waiting for its finalizers before operator cleanup", name)
		}
		// A re-enabled module can have a live CR before the old tracker finishes.
		// Finish cleaning up the old inventory so its replacement can deploy.
		platform := &configApi.Platform{}
		if err := rr.Client.Get(ctx, client.ObjectKey{Name: configApi.PlatformInstanceName}, platform); err != nil && !k8serr.IsNotFound(err) {
			return fmt.Errorf("checking whether module %s was re-enabled: %w", name, err)
		}
		if crState != modules.CRStateAlive || !modules.PlatformOwnsResource(platform, pm) || !platform.DeletionTimestamp.IsZero() ||
			!modules.DefaultRegistry().IsEnabled(name) || !handler.IsEnabled(&platform.Spec.Modules) {
			return fmt.Errorf("module CR for %s still exists; waiting for its deletion before operator cleanup", name)
		}
	}

	log.Info("deleting tracked operator resources", "module", name, "resourceCount", len(pm.Status.Resources))

	return deletePlatformModuleResources(ctx, rr.Client, apiReader, pm, pm.Status.Resources)
}

// cleanupStalePlatformModuleResources compares the checkpoint with the newly
// applied resources. The checkpoint includes interrupted deployment attempts.
func cleanupStalePlatformModuleResources(
	ctx context.Context, cli client.Client, apiReader client.Reader, pm *configApi.PlatformModule, desired []configApi.ResourceRef,
) error {
	desiredSet := make(map[platformModuleResourceKey]struct{}, len(desired))
	for _, ref := range desired {
		desiredSet[resourceKey(ref)] = struct{}{}
	}

	stale := make([]configApi.ResourceRef, 0)
	for _, ref := range pm.Status.Resources {
		if _, found := desiredSet[resourceKey(ref)]; !found {
			stale = append(stale, ref)
		}
	}

	return deletePlatformModuleResources(ctx, cli, apiReader, pm, stale)
}

type platformModuleResourceKey struct {
	group     string
	kind      string
	namespace string
	name      string
}

func resourceKey(ref configApi.ResourceRef) platformModuleResourceKey {
	return platformModuleResourceKey{
		group: ref.Group, kind: ref.Kind, namespace: ref.Namespace, name: ref.Name,
	}
}

func resourceRefs(objects []unstructured.Unstructured) []configApi.ResourceRef {
	refs := make([]configApi.ResourceRef, 0, len(objects))
	seen := make(map[platformModuleResourceKey]struct{}, len(objects))
	for i := range objects {
		gvk := objects[i].GroupVersionKind()
		ref := configApi.ResourceRef{
			Group:     gvk.Group,
			Version:   gvk.Version,
			Kind:      gvk.Kind,
			Namespace: objects[i].GetNamespace(),
			Name:      objects[i].GetName(),
		}
		if _, found := seen[resourceKey(ref)]; found {
			continue
		}
		seen[resourceKey(ref)] = struct{}{}
		refs = append(refs, ref)
	}

	sort.Slice(refs, func(i, j int) bool {
		left, right := resourceKey(refs[i]), resourceKey(refs[j])
		if left.group != right.group {
			return left.group < right.group
		}
		if left.kind != right.kind {
			return left.kind < right.kind
		}
		if left.namespace != right.namespace {
			return left.namespace < right.namespace
		}
		if left.name != right.name {
			return left.name < right.name
		}
		return refs[i].Version < refs[j].Version
	})

	return refs
}

// getPlatformModuleResource resolves a tracked inventory reference to a live
// object. A recorded API version can stop being served (e.g. after a CRD
// storage migration); the same GroupKind, namespace and name identifies the
// same object regardless of version, so the kind is re-resolved through the
// REST mapper, which only knows served versions. A nil object without error
// means the object (or its whole kind) is gone.
func getPlatformModuleResource(ctx context.Context, cli client.Reader, mapper meta.RESTMapper, ref configApi.ResourceRef) (*unstructured.Unstructured, error) {
	key := client.ObjectKey{Name: ref.Name, Namespace: ref.Namespace}
	recordedGVK := ref.GroupVersionKind()
	obj := &unstructured.Unstructured{}
	obj.SetGroupVersionKind(recordedGVK)
	err := cli.Get(ctx, key, obj)
	if err == nil {
		return obj, nil
	}
	if !k8serr.IsNotFound(err) && !meta.IsNoMatchError(err) {
		return nil, err
	}
	// NoMatch means the whole kind is gone; any other mapping failure must
	// surface instead of being mistaken for absence.
	mappings, mapErr := mapper.RESTMappings(recordedGVK.GroupKind())
	if meta.IsNoMatchError(mapErr) {
		return nil, nil
	}
	if mapErr != nil {
		return nil, mapErr
	}
	for _, mapping := range mappings {
		if mapping.GroupVersionKind == recordedGVK {
			continue
		}
		served := &unstructured.Unstructured{}
		served.SetGroupVersionKind(mapping.GroupVersionKind)
		switch servedErr := cli.Get(ctx, key, served); {
		case servedErr == nil:
			return served, nil
		case k8serr.IsNotFound(servedErr), meta.IsNoMatchError(servedErr):
			continue
		default:
			// A failed read must not be mistaken for absence.
			return nil, servedErr
		}
	}
	return nil, nil
}

// deletePlatformModuleResources deletes the given tracker-owned resources,
// retaining user-managed and protected ones.
//
// The cache can miss a tracked object that still exists: label-selected kinds
// (the Dashboard Secret grants outside the operator namespaces) drop out of it
// when their selector label is removed. A cache miss is therefore confirmed
// through apiReader before the reference is treated as gone. apiReader may be
// nil only when cli already reads the API server directly.
func deletePlatformModuleResources(
	ctx context.Context,
	cli client.Client,
	apiReader client.Reader,
	pm *configApi.PlatformModule,
	refs []configApi.ResourceRef,
) error {
	var errs *multierror.Error
	var pending []string
	for _, ref := range slices.Backward(refs) {
		obj, err := getPlatformModuleResource(ctx, cli, cli.RESTMapper(), ref)
		if err == nil && obj == nil && apiReader != nil {
			obj, err = getPlatformModuleResource(ctx, apiReader, cli.RESTMapper(), ref)
		}
		switch {
		case err != nil:
			errs = multierror.Append(errs, fmt.Errorf("getting %s %s/%s before deletion: %w", ref.Kind, ref.Namespace, ref.Name, err))
			continue
		case obj == nil:
			continue
		}

		if isUnremovablePlatformModuleResource(ref) || obj.GetAnnotations()[annotations.ManagedByODHOperator] == "false" {
			// Retained resources must also survive Kubernetes garbage
			// collection. This must not depend on the controller-owner check
			// below: a user-managed object can carry a stale tracker owner
			// reference after controller ownership moved on, and only the
			// current tracker's references are ever detached.
			err := resources.RemoveOwnerReferences(ctx, cli, obj, func(ref metav1.OwnerReference) bool { return ref.UID == pm.GetUID() })
			if err != nil && !k8serr.IsNotFound(err) && !meta.IsNoMatchError(err) {
				errs = multierror.Append(errs, err)
			}
			continue
		}

		if !isCurrentModuleController(metav1.GetControllerOf(obj), pm) {
			continue
		}

		if obj.GetDeletionTimestamp().IsZero() {
			uid, resourceVersion := obj.GetUID(), obj.GetResourceVersion()
			err = cli.Delete(ctx, obj, client.Preconditions{UID: &uid, ResourceVersion: &resourceVersion})
			switch {
			case k8serr.IsNotFound(err), meta.IsNoMatchError(err):
				continue
			case err != nil:
				errs = multierror.Append(errs, fmt.Errorf("deleting %s %s/%s: %w", ref.Kind, ref.Namespace, ref.Name, err))
				continue
			}
		}
		// Confirm absence on the next reconciliation, after the cache can observe deletion.
		resource := fmt.Sprintf("%s %s", obj.GroupVersionKind().GroupKind(), client.ObjectKeyFromObject(obj))
		if finalizers := obj.GetFinalizers(); len(finalizers) > 0 {
			resource += fmt.Sprintf(" (finalizers: %s)", strings.Join(finalizers, ", "))
		}
		pending = append(pending, resource)
	}
	if err := errs.ErrorOrNil(); err != nil {
		return err
	}
	if len(pending) > 0 {
		return fmt.Errorf("operator resources are still deleting: %s: %w", strings.Join(pending, "; "), odherrors.NewRequeueAfterError(30*time.Second))
	}
	return nil
}

func isCurrentModuleController(owner *metav1.OwnerReference, pm *configApi.PlatformModule) bool {
	return owner != nil && owner.APIVersion == configApi.GroupVersion.String() && owner.Kind == configApi.PlatformModuleKind &&
		owner.Name == pm.Name && pm.UID != "" && owner.UID == pm.UID
}

// isUnremovablePlatformModuleResource also protects historical or incorrect
// inventories and owner references. New protected kinds must be excluded from
// dynamic ownership (or the deploy action's ownership handling) as well.
func isUnremovablePlatformModuleResource(ref configApi.ResourceRef) bool {
	switch ref.Kind {
	case gvk.CustomResourceDefinition.Kind, gvk.Namespace.Kind, gvk.Lease.Kind:
		return true
	default:
		return false
	}
}

// updatePlatformModuleStatus is the last reconciliation action: finish stale
// cleanup after a successful apply, then publish inventory and release.
// Deployment availability and module CR readiness are reported separately from that commit.
//
// apiReader confirms cache misses on stale resources (see deletePlatformModuleResources).
func updatePlatformModuleStatus(apiReader client.Reader) actions.Fn {
	return func(ctx context.Context, rr *odhtype.ReconciliationRequest) error {
		return completePlatformModule(ctx, rr, apiReader)
	}
}

func completePlatformModule(ctx context.Context, rr *odhtype.ReconciliationRequest, apiReader client.Reader) error {
	pm, ok := rr.Instance.(*configApi.PlatformModule)
	if !ok {
		return fmt.Errorf("updating status requires PlatformModule instance, got %T", rr.Instance)
	}
	handler := modules.DefaultRegistry().Lookup(pm.GetName())
	if handler == nil {
		return fmt.Errorf("no module handler registered for %q", pm.GetName())
	}
	defer updateModuleCRCondition(ctx, rr, handler)
	defer updateOperatorDeploymentCondition(ctx, rr, pm)

	if rr.SkipDeploy {
		// The runlevel gate already scheduled a retry. Waiting must not mark a
		// healthy existing module unready or publish an unapplied release.
		return nil
	}

	desired := resourceRefs(rr.Resources)
	if err := cleanupStalePlatformModuleResources(ctx, rr.Client, apiReader, pm, desired); err != nil {
		if pending, ok := errors.AsType[odherrors.RequeueAfterError](err); ok {
			// Convert only on apply: finalizers must retain the shared deletion error.
			// Do not wrap the requeue marker; the framework would continue past it.
			return odherrors.NewStopError("operator resource cleanup incomplete: %v", err).
				WithRequeueAfter(pending.After)
		}
		return err
	}

	pm.Status.Resources = desired
	pm.Status.Release = rr.Release
	return nil
}

// recordIntendedInventory persists the union before applying any resources,
// so cleanup can recover an interrupted deployment even if its final status
// write never succeeds.
func recordIntendedInventory(ctx context.Context, rr *odhtype.ReconciliationRequest) error {
	if rr.SkipDeploy {
		// Deployment deferred (e.g. runlevel gate): resources may not be
		// rendered; keep the last recorded inventory.
		return nil
	}
	pm, ok := rr.Instance.(*configApi.PlatformModule)
	if !ok {
		return fmt.Errorf("recordIntendedInventory requires PlatformModule instance, got %T", rr.Instance)
	}

	checkpoint := pm.DeepCopy()
	recorded := make(map[platformModuleResourceKey]struct{}, len(pm.Status.Resources))
	for _, ref := range pm.Status.Resources {
		recorded[resourceKey(ref)] = struct{}{}
	}
	for _, ref := range resourceRefs(rr.Resources) {
		if _, found := recorded[resourceKey(ref)]; !found {
			checkpoint.Status.Resources = append(checkpoint.Status.Resources, ref)
		}
	}
	if err := patchTrackerStatus(ctx, rr.Client, pm, checkpoint); err != nil {
		return fmt.Errorf("recording inventory for PlatformModule %s: %w", pm.Name, err)
	}
	pm.Status.Resources = checkpoint.Status.Resources
	pm.ResourceVersion = checkpoint.ResourceVersion
	if rr.Extensions == nil {
		rr.Extensions = make(map[string]any)
	}
	rr.Extensions[inventoryCheckpointKey] = true
	return nil
}

func patchTrackerStatus(ctx context.Context, cli client.Client, before, after *configApi.PlatformModule) error {
	return cli.Status().Patch(ctx, after, client.MergeFromWithOptions(before, client.MergeFromWithOptimisticLock{}))
}

// The framework force-applies the whole status, even after an action fails or
// status appears unchanged in the cache. That write omits resourceVersion, so
// a stale snapshot can overwrite newer inventory or release. A successful
// checkpoint already validates the version.
func protectPlatformModuleInventory(ctx context.Context, rr *odhtype.ReconciliationRequest, _ bool) error {
	if rr.Extensions[inventoryCheckpointKey] == true {
		return nil
	}
	pm, ok := rr.Instance.(*configApi.PlatformModule)
	if !ok {
		return fmt.Errorf("protectPlatformModuleInventory requires PlatformModule instance, got %T", rr.Instance)
	}
	// resourceVersion covers the whole object. A metadata-only change, such
	// as an updated owner reference, can conflict even when status is identical.
	// Retry from the cache before publishing status.
	if err := patchTrackerStatus(ctx, rr.Client, pm, pm.DeepCopy()); err != nil {
		return fmt.Errorf("checking status version for PlatformModule %s: %w", pm.Name, err)
	}
	return nil
}

// updateOperatorDeploymentCondition checks each Deployment recorded in the
// tracker inventory by exact reference: only the operator that should be
// installed counts, and a missing or unavailable inventoried Deployment
// blocks readiness.
func updateOperatorDeploymentCondition(ctx context.Context, rr *odhtype.ReconciliationRequest, pm *configApi.PlatformModule) {
	var refs []configApi.ResourceRef
	for _, ref := range pm.Status.Resources {
		if ref.GroupVersionKind() == gvk.Deployment {
			refs = append(refs, ref)
		}
	}
	if len(refs) == 0 {
		rr.Conditions.MarkTrue(status.ConditionDeploymentsAvailable)
		return
	}

	ready := 0
	for _, ref := range refs {
		deployment := &appsv1.Deployment{}
		switch err := rr.Client.Get(ctx, client.ObjectKey{Namespace: ref.Namespace, Name: ref.Name}, deployment); {
		case k8serr.IsNotFound(err), meta.IsNoMatchError(err):
			continue
		case err != nil:
			rr.Conditions.MarkUnknown(status.ConditionDeploymentsAvailable,
				conditions.WithReason(status.ConditionDeploymentsNotAvailableReason),
				conditions.WithMessage(err.Error()),
			)
			return
		}
		if deployment.Status.ReadyReplicas == deployment.Status.Replicas && deployment.Status.Replicas != 0 {
			ready++
		}
	}
	if ready != len(refs) {
		rr.Conditions.MarkFalse(status.ConditionDeploymentsAvailable,
			conditions.WithReason(status.ConditionDeploymentsNotAvailableReason),
			conditions.WithMessagef("%d/%d deployments ready", ready, len(refs)),
		)
		return
	}
	rr.Conditions.MarkTrue(status.ConditionDeploymentsAvailable)
}

func updateModuleCRCondition(ctx context.Context, rr *odhtype.ReconciliationRequest, handler modules.ModuleHandler) {
	moduleStatus, err := handler.GetModuleStatus(ctx, rr.Client)
	if err != nil {
		rr.Conditions.MarkUnknown(status.ConditionTypeModuleCRReady,
			conditions.WithReason(status.NotReadyReason),
			conditions.WithMessagef("failed to read module CR status: %v", err),
		)

		return
	}

	if moduleStatus.ObservedGeneration > 0 && moduleStatus.ObservedGeneration < moduleStatus.Generation {
		rr.Conditions.MarkFalse(status.ConditionTypeModuleCRReady,
			conditions.WithReason(status.NotReadyReason),
			conditions.WithMessage("Module status is stale (observedGeneration < generation)"),
		)
		return
	}

	var readyCond, degradedCond *common.Condition
	for i := range moduleStatus.Conditions {
		switch moduleStatus.Conditions[i].Type {
		case status.ConditionTypeReady:
			readyCond = &moduleStatus.Conditions[i]
		case status.ConditionTypeDegraded:
			degradedCond = &moduleStatus.Conditions[i]
		}
	}

	// Lifecycle state comes from the same snapshot as the conditions (CWE-367).
	switch {
	case moduleStatus.Deleting:
		rr.Conditions.MarkFalse(status.ConditionTypeModuleCRReady,
			conditions.WithReason(status.DeletingReason),
			conditions.WithMessage(status.DeletingMessage),
		)
	case degradedCond != nil && degradedCond.Status == metav1.ConditionTrue:
		rr.Conditions.MarkFalse(status.ConditionTypeModuleCRReady,
			conditions.WithReason(degradedCond.Reason),
			conditions.WithMessage(degradedCond.Message),
		)
	case readyCond != nil:
		rr.Conditions.MarkFrom(status.ConditionTypeModuleCRReady, *readyCond)
	default:
		rr.Conditions.MarkFalse(status.ConditionTypeModuleCRReady,
			conditions.WithReason(status.NotReadyReason),
			conditions.WithMessage("module CR has no Ready condition"),
		)
	}
}

// checkModuleUpgradeGates enforces the shared gate barrier just before deploy,
// including for existing trackers when runlevel ordering is disabled.
//
// Discovery failures of sibling modules are deliberately ignored here: the
// barrier applies only to discovered gates, matching the policy documented on
// checkPlatformModuleUpgradeGates — a broken module must not hide healthy
// siblings' gates or block their trackers. The affected module itself cannot
// pass on a partial map: its own gates are extracted from its own render,
// which runs earlier in the chain and fails the reconcile on error.
func checkModuleUpgradeGates(ctx context.Context, rr *odhtype.ReconciliationRequest) error {
	if rr.SkipDeploy {
		return nil
	}
	platform := &configApi.Platform{}
	if err := rr.Client.Get(ctx, client.ObjectKey{Name: configApi.PlatformInstanceName}, platform); err != nil {
		return fmt.Errorf("getting Platform for shared upgrade gates: %w", err)
	}
	gates, _, err := modules.DiscoverModuleUpgradeGates(ctx, rr, platform, rr.Instance.GetName())
	if err != nil {
		return err
	}
	return provision.CheckUpgradeGates(ctx, rr.Client, rr.Release, rr.Conditions, gates)
}
