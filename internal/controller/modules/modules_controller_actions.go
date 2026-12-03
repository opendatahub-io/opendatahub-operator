package modules

import (
	"context"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"time"

	engineTypes "github.com/k8s-manifest-kit/engine/pkg/types"
	operatorv1 "github.com/openshift/api/operator/v1"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	k8serr "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/util/retry"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	"github.com/opendatahub-io/opendatahub-operator/v2/api/common"
	configApi "github.com/opendatahub-io/opendatahub-operator/v2/api/config/v1alpha2"
	dscApi "github.com/opendatahub-io/opendatahub-operator/v2/api/datasciencecluster/v3"
	cr "github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/components/registry"
	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/status"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster/gvk"
	odherrors "github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/actions/errors"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/conditions"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/dag"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/monitor"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/provision"
	odhtype "github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/types"
	odhan "github.com/opendatahub-io/opendatahub-operator/v2/pkg/metadata/annotations"
	odhl "github.com/opendatahub-io/opendatahub-operator/v2/pkg/metadata/labels"
)

func checkUpgradeGates(ctx context.Context, rr *odhtype.ReconciliationRequest) error {
	reg := DefaultRegistry()
	if !reg.HasEntries() {
		return nil
	}

	platformCtx, err := buildPlatformContext(ctx, rr)
	if err != nil {
		return err
	}

	if !reg.AnyEnabled(platformCtx.Modules) {
		return nil
	}

	return provision.CheckUpgradeGates(ctx, rr.Client, rr.Release, rr.Conditions, rr.GateEntries)
}

// modulesFromInstance derives PlatformModules from the reconcile instance.
// The platform controller's instance is the Platform CR. A DSC instance is
// also accepted so tests and legacy callers can rebuild ConfigFromDSC modules
// from the DSC spec without fetching DSCI.
func modulesFromInstance(_ context.Context, rr *odhtype.ReconciliationRequest) (*configApi.PlatformModules, error) {
	if p, ok := rr.Instance.(*configApi.Platform); ok {
		return &p.Spec.Modules, nil
	}
	if dsc, ok := rr.Instance.(*dscApi.DataScienceCluster); ok {
		pm := BuildPlatformModulesForSource(&DSCContext{DSC: dsc}, ConfigFromDSC)
		return &pm, nil
	}
	return nil, fmt.Errorf("cannot derive PlatformModules from instance type %T", rr.Instance)
}

// NewPlatformCR constructs a Platform CR with module enablement for the given
// config source. DSC and DSCI each apply only their own fields so SSA merge
// does not let one controller overwrite the other's modules.
func NewPlatformCR(dscCtx *DSCContext, source ConfigSource) *configApi.Platform {
	modules := BuildPlatformModulesForSource(dscCtx, source)
	return &configApi.Platform{
		TypeMeta: metav1.TypeMeta{
			APIVersion: configApi.GroupVersion.String(),
			Kind:       configApi.PlatformKind,
		},
		ObjectMeta: metav1.ObjectMeta{
			Name: configApi.PlatformInstanceName,
		},
		Spec: configApi.PlatformSpec{
			Modules: modules,
		},
	}
}

// SetPlatformMetadata restores the standard metadata stamped by the generic
// deploy action for DSC-owned Platform resources. Owner references are
// intentionally not handled here because Platform is shared with DSCI.
func SetPlatformMetadata(platform client.Object, instance client.Object, release common.Release, partOf string) {
	annotations := platform.GetAnnotations()
	if annotations == nil {
		annotations = make(map[string]string)
	}
	annotations[odhan.InstanceGeneration] = strconv.FormatInt(instance.GetGeneration(), 10)
	annotations[odhan.InstanceName] = instance.GetName()
	annotations[odhan.InstanceUID] = string(instance.GetUID())
	annotations[odhan.PlatformType] = string(release.Name)
	annotations[odhan.PlatformVersion] = release.Version.String()
	platform.SetAnnotations(annotations)

	labels := platform.GetLabels()
	if labels == nil {
		labels = make(map[string]string)
	}
	labels[odhl.PlatformPartOf] = odhl.NormalizePartOfValue(partOf)
	platform.SetLabels(labels)
}

// EnsurePlatformOwnerReference adds owner to the shared Platform CR without
// involving server-side apply. OwnerReferences is shared by the DSCI and DSC
// controllers, so each controller must read the current value, merge its
// reference, and update only metadata. Conflicts are retried so one controller
// cannot lose the other controller's reference. Other errors are returned to
// let the controller reconcile again once the cache has caught up.
func EnsurePlatformOwnerReference(ctx context.Context, cli client.Client, owner client.Object, scheme *runtime.Scheme) error {
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		platform := &configApi.Platform{}
		if err := cli.Get(ctx, client.ObjectKey{Name: configApi.PlatformInstanceName}, platform); err != nil {
			return err
		}

		// Never attempt to resurrect a Platform that Kubernetes has already
		// marked for deletion. Its owners may be changing as part of teardown.
		if !platform.GetDeletionTimestamp().IsZero() {
			return nil
		}

		ownerReferences := append([]metav1.OwnerReference(nil), platform.GetOwnerReferences()...)
		if err := controllerutil.SetOwnerReference(owner, platform, scheme); err != nil {
			return fmt.Errorf("failed to merge Platform owner reference: %w", err)
		}
		if reflect.DeepEqual(ownerReferences, platform.GetOwnerReferences()) {
			return nil
		}

		if err := cli.Update(ctx, platform); err != nil {
			return err
		}
		return nil
	})
}

// NewPlatformCRRemovedForSource builds a Platform CR that SSA-applies Removed
// for every module owned by source and leaves other sources' fields unset
// (omitempty). Used by the DSC delete finalizer so ConfigFromDSC operators
// tear down while DSCI-owned modules (monitoring) stay Managed.
func NewPlatformCRRemovedForSource(dscCtx *DSCContext, source ConfigSource) *configApi.Platform {
	platform := NewPlatformCR(dscCtx, source)
	forceManagementStateRemoved(&platform.Spec.Modules)
	return platform
}

func forceManagementStateRemoved(pm *configApi.PlatformModules) {
	v := reflect.ValueOf(pm).Elem()
	for _, fv := range v.Fields() {
		if fv.Kind() != reflect.Struct {
			continue
		}
		ms := fv.FieldByName("ManagementState")
		if !ms.IsValid() || !ms.CanSet() {
			continue
		}
		if ms.String() != "" {
			ms.SetString(string(operatorv1.Removed))
		}
	}
}

// BuildPlatformModules iterates all module handlers to derive their
// management state from DSC/DSCI, producing the PlatformModules struct.
// Empty management states are normalized to Removed so the Platform CR
// always carries valid enum values (prevents CRD validation errors on
// SSA apply where zero-value structs serialize as null).
func BuildPlatformModules(dscCtx *DSCContext) configApi.PlatformModules {
	var pm configApi.PlatformModules
	DefaultRegistry().ForAll(func(handler ModuleHandler, _ bool) error { //nolint:errcheck
		handler.PopulatePlatformModule(&pm, dscCtx)
		return nil
	})
	normalizePlatformModules(&pm)
	return pm
}

// BuildPlatformModulesForSource populates only handlers whose config source
// matches. Unmatched module fields are left zero so omitempty SSA apply does
// not take ownership of another controller's fields.
func BuildPlatformModulesForSource(dscCtx *DSCContext, source ConfigSource) configApi.PlatformModules {
	var pm configApi.PlatformModules
	DefaultRegistry().ForConfigSource(source, func(handler ModuleHandler, _ bool) error { //nolint:errcheck
		handler.PopulatePlatformModule(&pm, dscCtx)
		return nil
	})
	return pm
}

func normalizePlatformModules(pm *configApi.PlatformModules) {
	v := reflect.ValueOf(pm).Elem()
	for _, fv := range v.Fields() {
		if fv.Kind() != reflect.Struct {
			continue
		}
		ms := fv.FieldByName("ManagementState")
		if !ms.IsValid() || !ms.CanSet() {
			continue
		}
		if ms.String() == "" {
			ms.SetString(string(operatorv1.Removed))
		}
	}
}

// buildPlatformContext constructs a PlatformContext for the current reconcile
// cycle. Always reads from Platform CR.
func buildPlatformContext(ctx context.Context, rr *odhtype.ReconciliationRequest) (*PlatformContext, error) {
	appNS, err := cluster.ApplicationNamespace(ctx, rr.Client)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve application namespace: %w", err)
	}

	monitoringNS, err := cluster.MonitoringNamespace(ctx, rr.Client)
	if err != nil {
		logf.FromContext(ctx).V(1).Info("monitoring namespace not available, skipping MONITORING_NAMESPACE injection", "error", err)
	}

	modules, err := modulesFromInstance(ctx, rr)
	if err != nil {
		return nil, err
	}

	var otelOperatorNS string
	var metricsServiceMonitorEnabled bool
	if modules.Monitoring.ManagementState == operatorv1.Managed {
		otelOperatorNS, err = resolveOTelOperatorNamespace(ctx, rr.Client)
		if err != nil {
			return nil, fmt.Errorf("failed to resolve OpenTelemetry Operator namespace: %w", err)
		}

		// The chart defaults metrics.serviceMonitor.enabled to false until the
		// RHOBS CRD exists. Enable it once COO has installed the CRD so webhook
		// admission-path alerts have scrape targets in the default deployment.
		metricsServiceMonitorEnabled, err = cluster.HasCRD(ctx, rr.Client, gvk.ServiceMonitor)
		if err != nil {
			return nil, fmt.Errorf("failed to check RHOBS ServiceMonitor CRD availability: %w", err)
		}
	}

	return &PlatformContext{
		ApplicationsNamespace:        appNS,
		MonitoringNamespace:          monitoringNS,
		OTelOperatorNamespace:        otelOperatorNS,
		MetricsServiceMonitorEnabled: metricsServiceMonitorEnabled,
		Release:                      rr.Release,
		Modules:                      modules,
		ChartsBasePath:               rr.ChartsBasePath,
		ManifestsBasePath:            rr.ManifestsBasePath,
	}, nil
}

// reverseBatchesAll resolves the reverse (cleanup) DAG ordering across all
// modules. It is a package-level seam so tests can force the resolution
// failure that triggers the alphabetical fallback path.
var reverseBatchesAll = provision.ReverseBatchesAll

// cleanupDisabledModules handles operator resource cleanup for disabled modules.
// CR deletion is handled by DSC/DSCI controllers (they own the module CR lifecycle).
// This action only manages operator resources:
//   - CR still deleting (finalizers in progress): keep operator alive so it can
//     process finalizers
//   - CR gone: delete operator Deployment, RBAC, and chart resources
func cleanupDisabledModules(ctx context.Context, rr *odhtype.ReconciliationRequest) error {
	reg := DefaultRegistry()
	if !reg.HasEntries() {
		return nil
	}

	log := logf.FromContext(ctx)
	cleanupRequeueAfter := time.Duration(0)

	platformCtx, err := buildPlatformContext(ctx, rr)
	if err != nil {
		return err
	}

	cleanupOne := func(handler ModuleHandler) error {
		if handler.IsEnabled(platformCtx.Modules) && reg.IsEnabled(handler.GetName()) {
			return nil
		}

		crState, err := handler.GetModuleCRState(ctx, rr.Client)
		if err != nil {
			return err
		}

		appendOperatorManifests := func() {
			operatorManifests := handler.GetOperatorManifests(platformCtx)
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
		}

		switch crState {
		case CRStateAbsent:
			log.Info("module CR gone, cleaning up operator resources", "module", handler.GetName())
			if err := handler.DeleteOperatorResources(ctx, rr.Client, platformCtx); err != nil {
				return err
			}
			config := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{
				Name:      PlatformConfigName(handler.GetName()),
				Namespace: platformCtx.ApplicationsNamespace,
			}}
			if err := rr.Client.Delete(ctx, config); err != nil && !k8serr.IsNotFound(err) {
				return fmt.Errorf("deleting platform config for module %s: %w", handler.GetName(), err)
			}
			return nil

		case CRStateAlive:
			log.Info("module disabled but CR still exists", "module", handler.GetName())
			cleanupRequeueAfter = cleanupPollingInterval(handler, cleanupRequeueAfter)
			appendOperatorManifests()

		case CRStateDeleting:
			log.Info("module CR deleting, keeping operator alive for finalizers", "module", handler.GetName())
			cleanupRequeueAfter = cleanupPollingInterval(handler, cleanupRequeueAfter)
			appendOperatorManifests()
		}

		return nil
	}

	reverseBatches, err := reverseBatchesAll()
	if err != nil {
		logf.FromContext(ctx).Error(err, "DAG reverse resolution failed, falling back to alphabetical cleanup order")
		if forAllErr := reg.ForAll(func(handler ModuleHandler, _ bool) error {
			return cleanupOne(handler)
		}); forAllErr != nil {
			return forAllErr
		}
	} else {
		for _, batch := range reverseBatches {
			for _, entry := range provision.ModulesInBatch(batch) {
				handler := reg.Lookup(entry.GetName())
				if handler == nil {
					continue
				}
				if err := cleanupOne(handler); err != nil {
					return err
				}
			}
		}
	}

	if cleanupRequeueAfter > 0 {
		return odherrors.NewRequeueAfterError(cleanupRequeueAfter)
	}
	return nil
}

func cleanupPollingInterval(handler ModuleHandler, current time.Duration) time.Duration {
	poller, ok := handler.(interface{ GetCleanupRequeueAfter() time.Duration })
	if !ok {
		return current
	}
	interval := poller.GetCleanupRequeueAfter()
	if interval <= 0 || current > 0 && current <= interval {
		return current
	}
	return interval
}

// waitForModuleCRDeletion is the Platform CR finalizer. While it runs, the
// Platform object stays in etcd, so module-operator Deployments owned by
// Platform are not garbage-collected. Module operators can then process
// their CR finalizers — the module contract — during DSC cascade deletion
// (the documented addon uninstall path).
//
// A regular error is returned while CRs remain so the reconciler requeues.
// Do not wrap the wait in a StopError: the framework treats StopError in a
// finalizer as success and will not requeue.
func waitForModuleCRDeletion(ctx context.Context, rr *odhtype.ReconciliationRequest) error {
	reg := DefaultRegistry()
	if !reg.HasEntries() {
		return nil
	}

	log := logf.FromContext(ctx)
	var pending []string

	err := reg.ForAll(func(handler ModuleHandler, _ bool) error {
		name := handler.GetName()

		state, stateErr := handler.GetModuleCRState(ctx, rr.Client)
		if stateErr != nil {
			return fmt.Errorf("getting module CR state for %s: %w", name, stateErr)
		}

		switch state {
		case CRStateAbsent:
			return nil
		case CRStateAlive:
			log.Info("deleting module CR so its operator can process finalizers", "module", name)
			if delErr := handler.DeleteModuleCR(ctx, rr.Client); delErr != nil {
				return fmt.Errorf("deleting module CR %s: %w", name, delErr)
			}
			pending = append(pending, name)
		case CRStateDeleting:
			log.Info("waiting for module operator to process finalizers", "module", name)
			pending = append(pending, name)
		}

		return nil
	})
	if err != nil {
		return err
	}

	if len(pending) > 0 {
		return fmt.Errorf("waiting for module CRs to be deleted: %s", strings.Join(pending, ", "))
	}

	return nil
}

// checkModulePrerequisites evaluates the cross-operator APIs a module declares
// via the optional ModulePrerequisite interface. It returns met=true when the
// handler declares no prerequisites or all declared APIs are usable. When a
// prerequisite is missing or still installing, met=false, condStatus is the
// check result (False when a CRD is unusable, Unknown when it is not yet
// Established), and reason carries the diagnostic. A read error (API server
// failure) is returned as err so the caller can requeue rather than misreport
// a missing dependency.
func checkModulePrerequisites(ctx context.Context, cli client.Client, handler ModuleHandler) (bool, metav1.ConditionStatus, string, error) {
	provider, ok := handler.(ModulePrerequisite)
	if !ok {
		return true, metav1.ConditionTrue, "", nil
	}

	apis := provider.GetRequiredAPIs()
	if len(apis) == 0 {
		return true, metav1.ConditionTrue, "", nil
	}

	result, err := monitor.CheckRequiredAPIs(ctx, cli, apis)
	if err != nil {
		return false, "", "", err
	}

	if result.ConditionStatus() != metav1.ConditionTrue {
		return false, result.ConditionStatus(), result.Message, nil
	}

	return true, metav1.ConditionTrue, "", nil
}

// moduleOperatorAlreadyDeployed reports whether the module operator Deployment
// is already in the applications namespace. A missing prerequisite skips the
// initial provision, but an existing Deployment must keep being rendered so GC
// refreshes its owner annotations instead of deleting it on the next Platform
// generation or operator upgrade.
func moduleOperatorAlreadyDeployed(ctx context.Context, cli client.Client, handler ModuleHandler, namespace string) (bool, error) {
	namer, ok := handler.(DeploymentNamer)
	if !ok || namespace == "" {
		return false, nil
	}
	name := namer.GetDeploymentName()
	if name == "" {
		return false, nil
	}

	err := cli.Get(ctx, client.ObjectKey{Namespace: namespace, Name: name}, &appsv1.Deployment{})
	if k8serr.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("checking deployment %s/%s for module %s: %w", namespace, name, handler.GetName(), err)
	}
	return true, nil
}

// prerequisiteAPIsOmittedHelmKey is set on chart values only while required
// APIs are dropped from the render. The Helm action cache key hashes chart
// name, release name, and values, and ignores PostRenderers. Without this
// key a cached full render is reused after the post-renderer is attached,
// and the omitted render is reused after the prerequisite becomes usable.
const prerequisiteAPIsOmittedHelmKey = "prerequisiteAPIsOmitted"

// withPrerequisiteAPIsOmitted returns chart values that include
// prerequisiteAPIsOmittedHelmKey. The key is not consumed by the chart; it
// only changes the render cache key.
func withPrerequisiteAPIsOmitted(base func(context.Context) (engineTypes.Values, error)) func(context.Context) (engineTypes.Values, error) {
	return func(ctx context.Context) (engineTypes.Values, error) {
		var vals engineTypes.Values
		if base != nil {
			current, err := base(ctx)
			if err != nil {
				return nil, err
			}
			vals = current.Clone()
		}
		if vals == nil {
			vals = engineTypes.Values{}
		}
		vals[prerequisiteAPIsOmittedHelmKey] = true
		return vals, nil
	}
}

// omitRequiredAPIResources drops rendered objects for APIs the module declared
// as prerequisites. Used when an existing Deployment is refreshed while those
// CRDs are absent: applying Issuer/Certificate would make deploy return an
// error (even with ContinueOnError), so updateModuleStatus and GC would not run.
func omitRequiredAPIResources(apis []monitor.RequiredAPI) engineTypes.PostRenderer {
	drop := make(map[schema.GroupVersionKind]struct{}, len(apis))
	for _, api := range apis {
		drop[api.GVK] = struct{}{}
	}
	return func(_ context.Context, objects []unstructured.Unstructured) ([]unstructured.Unstructured, error) {
		kept := make([]unstructured.Unstructured, 0, len(objects))
		for i := range objects {
			if _, skip := drop[objects[i].GroupVersionKind()]; skip {
				continue
			}
			kept = append(kept, objects[i])
		}
		return kept, nil
	}
}

// provisionModules iterates over the unified DAG batches (which contain
// both components and modules) but only provisions entries of KindModule.
// Readiness gating uses a CompositeChecker that spans both registries, so
// a component that hasn't reached Ready blocks advancement to the next
// runlevel just like a module would.
func provisionModules(ctx context.Context, rr *odhtype.ReconciliationRequest) error {
	log := logf.FromContext(ctx)

	reg := DefaultRegistry()
	if !reg.HasEntries() {
		return nil
	}

	platformCtx, err := buildPlatformContext(ctx, rr)
	if err != nil {
		return err
	}

	checker := provision.NewCompositeChecker(
		cr.NewReadinessChecker(cr.DefaultRegistry(), rr.Client, rr.Release.Version.String()),
		NewReadinessChecker(reg, rr.Client, rr.Release.Version.String(),
			WithPlatformModules(platformCtx.Modules)),
	)

	requeueAfter, walkErr := provision.WalkBatches(ctx, checker, moduleStuckTracker, string(rr.Instance.GetUID()), rr.Release.Version.String(), rr.Conditions,
		func(batch []provision.UnifiedNode) error {
			for _, entry := range provision.ModulesInBatch(batch) {
				handler := reg.Lookup(entry.GetName())
				if handler == nil {
					continue
				}
				name := handler.GetName()

				if !handler.IsEnabled(platformCtx.Modules) {
					continue
				}

				// Skip the initial provision when a cross-operator prerequisite (e.g.
				// cert-manager for monitoring) is not yet available. Appending the
				// manifests here would deploy operator resources that reference the
				// missing API — a webhook Deployment mounting a Secret that can
				// never be issued. The module is reported NotReady
				// (DependenciesNotReady) by updateModuleStatus; the cert-manager
				// CRD watch requeues once the dependency appears.
				//
				// An already-running Deployment is still rendered. GC deletes owned
				// objects whose release-version or Platform-generation annotation
				// was not refreshed, so skipping an existing module would uninstall
				// it on the next upgrade or Platform spec change.
				prereqMet, _, prereqReason, prereqErr := checkModulePrerequisites(ctx, rr.Client, handler)
				if prereqErr != nil {
					return fmt.Errorf("checking prerequisites for module %s: %w", name, prereqErr)
				}
				refreshWithoutPrerequisites := false
				if !prereqMet {
					deployed, deployedErr := moduleOperatorAlreadyDeployed(ctx, rr.Client, handler, platformCtx.ApplicationsNamespace)
					if deployedErr != nil {
						return deployedErr
					}
					if !deployed {
						log.Info("skipping module provisioning, prerequisites not met",
							"module", name, "reason", prereqReason)
						continue
					}
					// Keep the Deployment in the render so its GC annotations are
					// refreshed, but drop the prerequisite APIs. Deploy returns the
					// first resource error even with ContinueOnError, which would
					// skip updateModuleStatus.
					refreshWithoutPrerequisites = true
					log.Info("prerequisites not met, refreshing existing module manifests without prerequisite APIs",
						"module", name, "reason", prereqReason)
				}

				log.Info("provisioning module operator", "module", name,
					"runlevel", entry.GetRunlevel())

				operatorManifests := handler.GetOperatorManifests(platformCtx)
				if refreshWithoutPrerequisites {
					if provider, ok := handler.(ModulePrerequisite); ok {
						omit := omitRequiredAPIResources(provider.GetRequiredAPIs())
						for i := range operatorManifests.HelmCharts {
							operatorManifests.HelmCharts[i].PostRenderers = append(operatorManifests.HelmCharts[i].PostRenderers, omit)
							operatorManifests.HelmCharts[i].Values = withPrerequisiteAPIsOmitted(operatorManifests.HelmCharts[i].Values)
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
			}
			return nil
		},
	)

	if walkErr != nil {
		return walkErr
	}

	if requeueAfter > 0 {
		return odherrors.NewRequeueAfterError(requeueAfter)
	}

	return nil
}

var moduleStuckTracker = dag.NewStuckTracker()

const defaultContainerName = "manager"

func containerNameFor(h ModuleHandler) string {
	if cn, ok := h.(ContainerNamer); ok {
		return cn.GetContainerName()
	}
	return defaultContainerName
}

func readyConditionTypeFor(h ModuleHandler) string {
	if rct, ok := h.(ReadyConditionTyper); ok {
		return rct.GetReadyConditionType()
	}
	return h.GetGVK().Kind + status.ReadySuffix
}
func controllerImageFor(h ModuleHandler) string {
	if ci, ok := h.(ControllerImager); ok {
		return ci.GetControllerImage()
	}
	return ""
}

func initContainerNameFor(h ModuleHandler) string {
	if icn, ok := h.(InitContainerNamer); ok {
		return icn.GetInitContainerName()
	}
	return ""
}

func extraEnvFor(h ModuleHandler) map[string]string {
	if ep, ok := h.(ExtraEnvProvider); ok {
		return ep.GetExtraEnv()
	}
	return nil
}

func moduleImagesFor(h ModuleHandler, manifests OperatorManifests) odhtype.ModuleImages {
	return odhtype.ModuleImages{
		DeploymentName:    deploymentNameFor(h, manifests),
		ContainerName:     containerNameFor(h),
		ControllerImage:   controllerImageFor(h),
		InitContainerName: initContainerNameFor(h),
		Images:            h.GetRelatedImages(),
		ExtraEnv:          extraEnvFor(h),
	}
}

func appendModuleEnvInjection(
	rr *odhtype.ReconciliationRequest,
	applicationsNamespace, monitoringNamespace string,
	platformType common.Platform,
	moduleImages odhtype.ModuleImages,
) {
	mei := odhtype.GetModuleEnvInjection(rr)
	if mei == nil {
		mei = &odhtype.ModuleEnvInjection{
			ApplicationsNamespace: applicationsNamespace,
			MonitoringNamespace:   monitoringNamespace,
			PlatformType:          platformType,
		}
	} else if mei.ApplicationsNamespace == "" {
		mei.ApplicationsNamespace = applicationsNamespace
	}
	if mei.MonitoringNamespace == "" {
		mei.MonitoringNamespace = monitoringNamespace
	}
	if mei.PlatformType == "" {
		mei.PlatformType = platformType
	}

	mei.PerModuleImages = append(mei.PerModuleImages, moduleImages)
	odhtype.SetModuleEnvInjection(rr, mei)
}

// deploymentNameFor returns the expected Deployment name for a module.
// Prefer an explicit handler override, otherwise use the Helm release name,
// and finally fall back to the module name for manifest-based modules.
func deploymentNameFor(h ModuleHandler, manifests OperatorManifests) string {
	if dn, ok := h.(DeploymentNamer); ok {
		if deploymentName := dn.GetDeploymentName(); deploymentName != "" {
			return deploymentName
		}
	}
	for _, chart := range manifests.HelmCharts {
		if chart.ReleaseName != "" {
			return chart.ReleaseName
		}
	}
	return h.GetName()
}

func writeDSCLegacyStatusFields(
	ctx context.Context,
	cli client.Client,
	handler ModuleHandler,
	dsc *dscApi.DataScienceCluster,
	enabled bool,
) error {
	if dsc == nil {
		return nil
	}

	writer, ok := handler.(DSCLegacyStatusFieldsWriter)
	if !ok {
		return nil
	}

	return writer.WriteLegacyStatusFields(ctx, cli, dsc, enabled)
}

type perModuleResult struct {
	handler      ModuleHandler
	condition    common.Condition
	enabled      bool
	ready        bool
	degraded     bool
	moduleStatus *ModuleStatus
	submodules   []SubmoduleCondition
}

type modulesEvaluation struct {
	perModule      []perModuleResult
	notReady       []string
	degraded       []string
	crdAbsent      []string
	pendingCleanup []string
	// dependenciesNotReady is the subset of notReady modules blocked solely on
	// an unmet cross-operator prerequisite (e.g. cert-manager). It refines the
	// aggregate ModulesReady reason so the cause is visible on the Platform CR.
	dependenciesNotReady []string
	enabledCount         int
}

// evaluateModulesStatus reads module CRs, checks staleness and readiness,
// and returns structured results without writing any conditions.
// The isEnabled callback lets each caller decide how to resolve enablement.
// When source is non-nil, only handlers registered with that ConfigSource
// are evaluated (DSC status skips ConfigFromDSCI modules such as monitoring).
func evaluateModulesStatus(ctx context.Context, rr *odhtype.ReconciliationRequest, isEnabled func(ModuleHandler) bool, source *ConfigSource) (*modulesEvaluation, error) {
	log := logf.FromContext(ctx)

	reg := DefaultRegistry()
	if !reg.HasEntries() {
		return &modulesEvaluation{}, nil
	}

	eval := &modulesEvaluation{}

	forEach := reg.ForAll
	if source != nil {
		src := *source
		forEach = func(f func(ModuleHandler, bool) error) error {
			return reg.ForConfigSource(src, f)
		}
	}

	err := forEach(func(handler ModuleHandler, registryEnabled bool) error {
		name := handler.GetName()
		condType := readyConditionTypeFor(handler)
		submodules := submoduleConditionsFor(handler)
		enabled := registryEnabled && isEnabled(handler)

		if !enabled {
			eval.perModule = append(eval.perModule, perModuleResult{
				handler: handler,
				condition: common.Condition{
					Type:     condType,
					Status:   metav1.ConditionFalse,
					Reason:   status.RemovedReason,
					Severity: common.ConditionSeverityInfo,
					Message:  fmt.Sprintf("Module ManagementState is set to %s", status.RemovedReason),
				},
				submodules: submodules,
			})

			crState, crErr := handler.GetModuleCRState(ctx, rr.Client)
			if crErr != nil {
				log.V(1).Info("failed to get module CR state for disabled module", "module", name, "error", crErr)
				eval.pendingCleanup = append(eval.pendingCleanup, name)
			} else if crState != CRStateAbsent {
				eval.pendingCleanup = append(eval.pendingCleanup, name)
			}

			return nil
		}

		eval.enabledCount++

		// Report a missing cross-operator prerequisite (e.g. cert-manager for
		// monitoring) explicitly. Without this the module would surface as a
		// vague "has not reported a Ready condition yet" because provisionModules
		// intentionally skips deploying its operator until the dependency exists.
		prereqMet, prereqStatus, prereqReason, prereqErr := checkModulePrerequisites(ctx, rr.Client, handler)
		if prereqErr != nil {
			log.V(1).Info("failed to check module prerequisites", "module", name, "error", prereqErr)
			eval.notReady = append(eval.notReady, name)
			eval.perModule = append(eval.perModule, perModuleResult{
				handler: handler,
				enabled: true,
				condition: common.Condition{
					Type:    condType,
					Status:  metav1.ConditionUnknown,
					Reason:  status.NotReadyReason,
					Message: fmt.Sprintf("Failed to check prerequisites: %v", prereqErr),
				},
				submodules: submodules,
			})

			return nil
		}
		if !prereqMet {
			eval.notReady = append(eval.notReady, name)
			// Unknown means the CRD exists but is not usable yet (for example
			// it is not Established). That is not a confirmed missing dependency,
			// so it stays NotReady/Unknown. DSCI reports the same check as Unknown.
			condStatus := metav1.ConditionFalse
			reason := status.DependenciesNotReadyReason
			message := fmt.Sprintf("Module prerequisites are not available: %s", prereqReason)
			if prereqStatus == metav1.ConditionUnknown {
				condStatus = metav1.ConditionUnknown
				reason = status.NotReadyReason
				message = fmt.Sprintf("Module prerequisites are not ready: %s", prereqReason)
			} else {
				eval.dependenciesNotReady = append(eval.dependenciesNotReady, name)
			}
			eval.perModule = append(eval.perModule, perModuleResult{
				handler: handler,
				enabled: true,
				condition: common.Condition{
					Type:    condType,
					Status:  condStatus,
					Reason:  reason,
					Message: message,
				},
				submodules: submodules,
			})

			return nil
		}

		moduleStatus, err := handler.GetModuleStatus(ctx, rr.Client)
		if err != nil {
			log.V(1).Info("failed to get module status", "module", name, "error", err)
			eval.notReady = append(eval.notReady, name)

			if meta.IsNoMatchError(err) {
				eval.crdAbsent = append(eval.crdAbsent, name)
			}

			eval.perModule = append(eval.perModule, perModuleResult{
				handler: handler,
				enabled: true,
				condition: common.Condition{
					Type:    condType,
					Status:  metav1.ConditionFalse,
					Reason:  status.NotReadyReason,
					Message: fmt.Sprintf("Failed to get module status: %v", err),
				},
				submodules: submodules,
			})

			return nil
		}

		if moduleStatus.ObservedGeneration > 0 && moduleStatus.ObservedGeneration < moduleStatus.Generation {
			log.V(1).Info("module status is stale",
				"module", name,
				"observedGeneration", moduleStatus.ObservedGeneration,
				"generation", moduleStatus.Generation,
			)
			eval.notReady = append(eval.notReady, name+" (stale)")
			eval.perModule = append(eval.perModule, perModuleResult{
				handler: handler,
				enabled: true,
				condition: common.Condition{
					Type:    condType,
					Status:  metav1.ConditionFalse,
					Reason:  status.NotReadyReason,
					Message: "Module status is stale (observedGeneration < generation)",
				},
				submodules: submodules,
			})

			return nil
		}

		ready := false
		degraded := false
		var readyCond *common.Condition

		for i := range moduleStatus.Conditions {
			switch moduleStatus.Conditions[i].Type {
			case status.ConditionTypeReady:
				ready = moduleStatus.Conditions[i].Status == metav1.ConditionTrue
				readyCond = &moduleStatus.Conditions[i]
			case status.ConditionTypeDegraded:
				degraded = moduleStatus.Conditions[i].Status == metav1.ConditionTrue
			}
		}

		result := perModuleResult{handler: handler, enabled: true, ready: ready, degraded: degraded}

		crState, _ := handler.GetModuleCRState(ctx, rr.Client)
		switch {
		case crState == CRStateDeleting:
			result.condition = common.Condition{
				Type:    condType,
				Status:  metav1.ConditionFalse,
				Reason:  status.DeletingReason,
				Message: status.DeletingMessage,
			}
		case readyCond != nil:
			result.condition = common.Condition{
				Type:    condType,
				Status:  readyCond.Status,
				Reason:  readyCond.Reason,
				Message: readyCond.Message,
			}
		default:
			result.condition = common.Condition{
				Type:    condType,
				Status:  metav1.ConditionFalse,
				Reason:  status.NotReadyReason,
				Message: "Module has not reported a Ready condition yet",
			}
		}

		result.moduleStatus = moduleStatus
		result.submodules = submodules

		eval.perModule = append(eval.perModule, result)

		if !ready {
			eval.notReady = append(eval.notReady, name)
		} else if degraded {
			eval.degraded = append(eval.degraded, name)
		}

		return nil
	})

	if err != nil {
		return nil, err
	}

	return eval, nil
}

// writeAggregateCondition writes the ModulesReady aggregate condition
// based on the evaluation results.
func (e *modulesEvaluation) writeAggregateCondition(conditions *conditions.Manager) {
	cleanupSuffix := ""
	if len(e.pendingCleanup) > 0 {
		cleanupSuffix = fmt.Sprintf("; pending deletion: %s", strings.Join(e.pendingCleanup, ", "))
	}

	switch {
	case len(e.notReady) > 0:
		reason := status.NotReadyReason
		msg := fmt.Sprintf("Some modules are not ready: %s", strings.Join(e.notReady, ", "))
		// Precedence: use the specific DependenciesNotReady reason only when every
		// not-ready module is blocked solely on an unmet prerequisite (e.g.
		// cert-manager), so the cause is visible on the Platform CR aggregate. A
		// mix keeps the generic NotReady reason. The prerequisite subset is
		// appended so that cause stays visible alongside the full module list.
		if len(e.dependenciesNotReady) > 0 && len(e.dependenciesNotReady) == len(e.notReady) {
			reason = status.DependenciesNotReadyReason
			msg = fmt.Sprintf("Modules waiting on prerequisites: %s", strings.Join(e.dependenciesNotReady, ", "))
		} else if len(e.dependenciesNotReady) > 0 {
			msg += fmt.Sprintf("; waiting on prerequisites: %s", strings.Join(e.dependenciesNotReady, ", "))
		}
		if len(e.degraded) > 0 {
			msg += fmt.Sprintf("; degraded: %s", strings.Join(e.degraded, ", "))
		}
		conditions.SetCondition(common.Condition{
			Type:    status.ConditionTypeModulesReady,
			Status:  metav1.ConditionFalse,
			Reason:  reason,
			Message: msg + cleanupSuffix,
		})
	case len(e.degraded) > 0:
		conditions.SetCondition(common.Condition{
			Type:    status.ConditionTypeModulesReady,
			Status:  metav1.ConditionFalse,
			Reason:  status.ConditionTypeDegraded,
			Message: fmt.Sprintf("Some modules are degraded: %s", strings.Join(e.degraded, ", ")) + cleanupSuffix,
		})
	case len(e.pendingCleanup) > 0:
		conditions.SetCondition(common.Condition{
			Type:     status.ConditionTypeModulesReady,
			Status:   metav1.ConditionTrue,
			Severity: common.ConditionSeverityInfo,
			Reason:   status.RemovedReason,
			Message:  fmt.Sprintf("Modules pending deletion: %s", strings.Join(e.pendingCleanup, ", ")),
		})
	case e.enabledCount == 0:
		conditions.SetCondition(common.Condition{
			Type:     status.ConditionTypeModulesReady,
			Status:   metav1.ConditionTrue,
			Severity: common.ConditionSeverityInfo,
			Reason:   status.NoManagedModulesReason,
			Message:  "All registered modules have ManagementState Removed or are not configured",
		})
	default:
		conditions.MarkTrue(status.ConditionTypeModulesReady)
	}
}

// ComputeModulesStatusDetailed writes per-module conditions, DSC component
// status, submodule mirroring, and the aggregate ModulesReady condition.
// Called by the DSC controller for ConfigFromDSC modules only. DSCI-configured
// modules (e.g. monitoring) report status on DSCI, matching pre-module behavior.
func ComputeModulesStatusDetailed(ctx context.Context, rr *odhtype.ReconciliationRequest) error {
	log := logf.FromContext(ctx)

	dsc, ok := rr.Instance.(*dscApi.DataScienceCluster)
	if !ok {
		return fmt.Errorf("ComputeModulesStatusDetailed requires DataScienceCluster instance, got %T", rr.Instance)
	}
	dscCtx := &DSCContext{DSC: dsc}
	pm := BuildPlatformModulesForSource(dscCtx, ConfigFromDSC)

	source := ConfigFromDSC
	eval, err := evaluateModulesStatus(ctx, rr, func(h ModuleHandler) bool {
		return h.IsEnabled(&pm)
	}, &source)
	if err != nil {
		return err
	}

	for _, r := range eval.perModule {
		rr.Conditions.SetCondition(r.condition)

		if dsc != nil && r.handler != nil {
			var releases []common.ComponentRelease
			if r.moduleStatus != nil {
				releases = r.moduleStatus.Releases
			}
			r.handler.WriteDSCComponentStatus(dsc, r.enabled, releases)
			if err := writeDSCLegacyStatusFields(ctx, rr.Client, r.handler, dsc, r.enabled); err != nil {
				log.V(1).Info("failed to write legacy status fields", "module", r.handler.GetName(), "error", err)
			}
		}

		if len(r.submodules) > 0 {
			if r.moduleStatus != nil {
				mirrorSubmoduleConditions(rr, dscCtx, r.moduleStatus, r.submodules)
			} else {
				setSubmodulesFallback(rr, dscCtx, r.submodules, !r.enabled,
					r.condition.Reason, r.condition.Message)
			}
		}
	}

	eval.writeAggregateCondition(rr.Conditions)

	if len(eval.crdAbsent) > 0 {
		log.Info("module CRDs not yet available, requesting requeue",
			"modules", strings.Join(eval.crdAbsent, ", "))
		return odherrors.NewRequeueAfterError(30 * time.Second)
	}

	return nil
}

// computeModulesStatusAggregate writes only the aggregate ModulesReady
// condition. Called by the Platform controller — Platform CR status
// reflects DAG orchestration state, not per-module detail.
func computeModulesStatusAggregate(ctx context.Context, rr *odhtype.ReconciliationRequest) error {
	p, ok := rr.Instance.(*configApi.Platform)
	if !ok {
		return fmt.Errorf("computeModulesStatusAggregate requires Platform instance, got %T", rr.Instance)
	}

	eval, err := evaluateModulesStatus(ctx, rr, func(h ModuleHandler) bool {
		return h.IsEnabled(&p.Spec.Modules)
	}, nil)
	if err != nil {
		return err
	}

	eval.writeAggregateCondition(rr.Conditions)

	return nil
}

// updateModuleStatus writes aggregate ModulesReady to Platform CR status.
func updateModuleStatus(ctx context.Context, rr *odhtype.ReconciliationRequest) error {
	return computeModulesStatusAggregate(ctx, rr)
}

func submoduleConditionsFor(h ModuleHandler) []SubmoduleCondition {
	if scp, ok := h.(SubmoduleConditionProvider); ok {
		return scp.GetSubmoduleConditions()
	}
	return nil
}

// mirrorSubmoduleConditions copies declared submodule conditions from the
// module CR's status onto the DSC conditions, preserving severity. These
// conditions are informational only: module readiness is defined solely by the
// module CR's Ready (and Degraded) condition — which the module already
// aggregates severity-aware internally — so mirrored submodule conditions never
// gate ModulesReady. Disabled submodules get a Removed condition.
func mirrorSubmoduleConditions(
	rr *odhtype.ReconciliationRequest,
	dscCtx *DSCContext,
	moduleStatus *ModuleStatus,
	submodules []SubmoduleCondition,
) {
	if len(submodules) == 0 {
		return
	}

	condByType := make(map[string]*common.Condition, len(moduleStatus.Conditions))
	for i := range moduleStatus.Conditions {
		condByType[moduleStatus.Conditions[i].Type] = &moduleStatus.Conditions[i]
	}

	for _, sm := range submodules {
		subEnabled := sm.IsEnabled == nil || sm.IsEnabled(dscCtx)

		writeSubmoduleComponentStatus(dscCtx, sm, subEnabled)

		if !subEnabled {
			rr.Conditions.SetCondition(common.Condition{
				Type:     sm.DSCConditionType,
				Status:   metav1.ConditionFalse,
				Reason:   status.RemovedReason,
				Severity: common.ConditionSeverityInfo,
				Message:  "Submodule ManagementState is set to Removed",
			})

			continue
		}

		source := condByType[sm.SourceConditionType]
		if source == nil {
			rr.Conditions.SetCondition(common.Condition{
				Type:    sm.DSCConditionType,
				Status:  metav1.ConditionFalse,
				Reason:  status.AwaitingReadinessReason,
				Message: "Submodule is enabled (Managed) but the module operator has not reported its status yet",
			})

			continue
		}

		rr.Conditions.SetCondition(common.Condition{
			Type:     sm.DSCConditionType,
			Status:   source.Status,
			Reason:   source.Reason,
			Message:  source.Message,
			Severity: source.Severity,
		})
	}
}

// setSubmodulesFallback writes submodule conditions and component status when
// the parent module cannot provide real submodule status (disabled, error, or
// stale). When parentDisabled is true all submodules are marked Removed
// regardless of their individual IsEnabled state; otherwise each submodule's
// own enablement is checked.
func setSubmodulesFallback(
	rr *odhtype.ReconciliationRequest,
	dscCtx *DSCContext,
	submodules []SubmoduleCondition,
	parentDisabled bool,
	enabledReason string,
	enabledMessage string,
) {
	for _, sm := range submodules {
		subEnabled := !parentDisabled && (sm.IsEnabled == nil || sm.IsEnabled(dscCtx))
		writeSubmoduleComponentStatus(dscCtx, sm, subEnabled)

		if !subEnabled {
			rr.Conditions.SetCondition(common.Condition{
				Type:     sm.DSCConditionType,
				Status:   metav1.ConditionFalse,
				Reason:   status.RemovedReason,
				Severity: common.ConditionSeverityInfo,
				Message:  "Submodule ManagementState is set to Removed",
			})
		} else {
			rr.Conditions.SetCondition(common.Condition{
				Type:    sm.DSCConditionType,
				Status:  metav1.ConditionFalse,
				Reason:  enabledReason,
				Message: enabledMessage,
			})
		}
	}
}

func writeSubmoduleComponentStatus(dscCtx *DSCContext, sm SubmoduleCondition, enabled bool) {
	if dscCtx == nil {
		return
	}
	setDSCComponentField(dscCtx.DSC, sm.StatusFieldName, enabled, nil)
}
