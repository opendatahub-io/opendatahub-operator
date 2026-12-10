package modules

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/hashicorp/go-multierror"
	engineTypes "github.com/k8s-manifest-kit/engine/pkg/types"
	appsv1 "k8s.io/api/apps/v1"
	k8serr "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	"github.com/opendatahub-io/opendatahub-operator/v2/api/common"
	configv1alpha1 "github.com/opendatahub-io/opendatahub-operator/v2/api/config/v1alpha1"
	configApi "github.com/opendatahub-io/opendatahub-operator/v2/api/config/v1alpha2"
	dscApi "github.com/opendatahub-io/opendatahub-operator/v2/api/datasciencecluster/v3"
	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/status"
	odherrors "github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/actions/errors"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/conditions"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/dag"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/monitor"
	odhtype "github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/types"
)

// provisionPlatformModules ensures one PlatformModule CR exists per module
// whose ManagementState is Managed. Each PlatformModule CR is a pure
// status tracker (empty spec) named after the module; its presence on the
// cluster is the deploy signal that the PlatformModule controller acts on.
// Deployment ownership (module operator resources) has moved to that
// controller — this action only creates/updates the tracker CRs.
func provisionPlatformModules(ctx context.Context, rr *odhtype.ReconciliationRequest) error {
	reg := DefaultRegistry()
	if !reg.HasEntries() {
		return nil
	}

	platform, ok := rr.Instance.(*configApi.Platform)
	if !ok {
		return fmt.Errorf("provisionPlatformModules requires Platform instance, got %T", rr.Instance)
	}

	return reg.ForAll(func(handler ModuleHandler, registryEnabled bool) error {
		if !registryEnabled || !handler.IsEnabled(&platform.Spec.Modules) {
			return nil
		}

		pm := &configApi.PlatformModule{
			TypeMeta: metav1.TypeMeta{
				APIVersion: configApi.GroupVersion.String(),
				Kind:       configApi.PlatformModuleKind,
			},
			ObjectMeta: metav1.ObjectMeta{
				Name: handler.GetName(),
			},
		}

		return rr.AddResources(pm)
	})
}

// cleanupDisabledPlatformModules deletes the PlatformModule CR for any
// module whose ManagementState is not Managed. Deletion triggers the
// PlatformModule controller's finalizer, which performs two-phase operator
// cleanup (wait for the module CR to finish deleting, then remove the
// tracked operator resources).
func cleanupDisabledPlatformModules(ctx context.Context, rr *odhtype.ReconciliationRequest) error {
	reg := DefaultRegistry()
	if !reg.HasEntries() {
		return nil
	}

	platform, ok := rr.Instance.(*configApi.Platform)
	if !ok {
		return fmt.Errorf("cleanupDisabledPlatformModules requires Platform instance, got %T", rr.Instance)
	}

	return reg.ForAll(func(handler ModuleHandler, registryEnabled bool) error {
		if registryEnabled && handler.IsEnabled(&platform.Spec.Modules) {
			return nil
		}

		pm, err := getPlatformModule(ctx, rr.Client, handler.GetName())
		if err != nil || pm == nil {
			return err
		}
		if !PlatformOwnsResource(platform, pm) || !pm.DeletionTimestamp.IsZero() {
			return nil
		}
		// UID protects recreated trackers; resourceVersion rejects ownership
		// changes since the read. A status-only conflict is retried normally.
		uid, rv := pm.UID, pm.ResourceVersion
		if err := rr.Client.Delete(ctx, pm, client.Preconditions{UID: &uid, ResourceVersion: &rv}); err != nil && !k8serr.IsNotFound(err) {
			return fmt.Errorf("deleting PlatformModule %s: %w", handler.GetName(), err)
		}

		return nil
	})
}

// buildPlatformContext constructs a PlatformContext for the current reconcile
// cycle. Always reads from Platform CR.
func buildPlatformContext(ctx context.Context, rr *odhtype.ReconciliationRequest) (*PlatformContext, error) {
	platform, ok := rr.Instance.(*configApi.Platform)
	if !ok {
		return nil, fmt.Errorf("buildPlatformContext requires Platform instance, got %T", rr.Instance)
	}
	inputs, err := ResolvePlatformInputs(ctx, rr.Client)
	if err != nil {
		return nil, fmt.Errorf("resolving platform inputs: %w", err)
	}

	return &PlatformContext{
		Reader:                rr.Client,
		ApplicationsNamespace: inputs.ApplicationsNamespace,
		MonitoringNamespace:   inputs.MonitoringNamespace,
		Release:               rr.Release,
		Modules:               &platform.Spec.Modules,
		ChartsBasePath:        rr.ChartsBasePath,
		ManifestsBasePath:     rr.ManifestsBasePath,
	}, nil
}

// CheckModulePrerequisites evaluates the cross-operator APIs a module declares
// via the optional ModulePrerequisite interface. It returns met=true when the
// handler declares no prerequisites or all declared APIs are usable. When a
// prerequisite is missing or still installing, met=false, condStatus is the
// check result (False when a CRD is unusable, Unknown when it is not yet
// Established), and reason carries the diagnostic. A read error (API server
// failure) is returned as err so the caller can requeue rather than misreport
// a missing dependency.
func CheckModulePrerequisites(ctx context.Context, cli client.Client, handler ModuleHandler) (bool, metav1.ConditionStatus, string, error) {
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

// ModuleOperatorAlreadyDeployed reports whether the module operator Deployment
// is already in the applications namespace. A missing prerequisite skips the
// initial provision, but an existing Deployment must keep being rendered so GC
// refreshes its owner annotations instead of deleting it on the next Platform
// generation or operator upgrade.
func ModuleOperatorAlreadyDeployed(ctx context.Context, cli client.Client, handler ModuleHandler, namespace string) (bool, error) {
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

// PrerequisiteAPIsOmittedHelmKey is set on chart values only while required
// APIs are dropped from the render. The Helm action cache key hashes chart
// name, release name, and values, and ignores PostRenderers. Without this
// key a cached full render is reused after the post-renderer is attached,
// and the omitted render is reused after the prerequisite becomes usable.
const PrerequisiteAPIsOmittedHelmKey = "prerequisiteAPIsOmitted"

// WithPrerequisiteAPIsOmitted returns chart values that include
// prerequisiteAPIsOmittedHelmKey. The key is not consumed by the chart; it
// only changes the render cache key.
func WithPrerequisiteAPIsOmitted(base func(context.Context) (engineTypes.Values, error)) func(context.Context) (engineTypes.Values, error) {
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
		vals[PrerequisiteAPIsOmittedHelmKey] = true
		return vals, nil
	}
}

// OmitRequiredAPIResources drops rendered objects for APIs the module declared
// as prerequisites. Used when an existing Deployment is refreshed while those
// CRDs are absent: applying Issuer/Certificate would make deploy return an
// error (even with ContinueOnError), so updateModuleStatus and GC would not run.
func OmitRequiredAPIResources(apis []monitor.RequiredAPI) engineTypes.PostRenderer {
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
var moduleStuckTracker = dag.NewStuckTracker()

func readyConditionTypeFor(h ModuleHandler) string {
	if rct, ok := h.(ReadyConditionTyper); ok {
		return rct.GetReadyConditionType()
	}
	return h.GetGVK().Kind + status.ReadySuffix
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

// evaluateDSCModulesStatus evaluates module CRs for DSC compatibility status.
// DSCI reports its own modules' status; Platform aggregates trackers from both sources.
func evaluateDSCModulesStatus(ctx context.Context, rr *odhtype.ReconciliationRequest, isEnabled func(ModuleHandler) bool) (*modulesEvaluation, error) {
	log := logf.FromContext(ctx)

	reg := DefaultRegistry()
	if !reg.HasEntries() {
		return &modulesEvaluation{}, nil
	}

	eval := &modulesEvaluation{}

	err := reg.ForConfigSource(ConfigFromDSC, func(handler ModuleHandler, _ bool) error {
		name := handler.GetName()
		condType := readyConditionTypeFor(handler)
		submodules := submoduleConditionsFor(handler)
		enabled := isEnabled(handler)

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
		prereqMet, prereqStatus, prereqReason, prereqErr := CheckModulePrerequisites(ctx, rr.Client, handler)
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
// Called by the DSC controller for full module status on the DSC CR.
func ComputeModulesStatusDetailed(ctx context.Context, rr *odhtype.ReconciliationRequest) error {
	log := logf.FromContext(ctx)

	dsc, ok := rr.Instance.(*dscApi.DataScienceCluster)
	if !ok {
		return fmt.Errorf("ComputeModulesStatusDetailed requires DataScienceCluster instance, got %T", rr.Instance)
	}
	dscCtx := &DSCContext{DSC: dsc}
	pm := BuildPlatformModulesForSource(dscCtx, ConfigFromDSC)

	eval, err := evaluateDSCModulesStatus(ctx, rr, func(h ModuleHandler) bool {
		return h.IsEnabled(&pm)
	})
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

// PlatformOwnsResource accepts controller references to either served Platform version.
func PlatformOwnsResource(platform *configApi.Platform, resource metav1.Object) bool {
	owner := metav1.GetControllerOf(resource)
	return platform.UID != "" && owner != nil && owner.UID == platform.UID && owner.Name == platform.Name && owner.Kind == configApi.PlatformKind &&
		(owner.APIVersion == configApi.GroupVersion.String() || owner.APIVersion == configv1alpha1.GroupVersion.String())
}

// finalizePlatform delegates operator cleanup to tracker finalizers and waits
// for module CRs that still depend on Platform-owned 3.6 resources.
//
// Module CR removal stays with whoever manages the CRs (the DSC controller,
// or GC through the DSC ownerRef). If the Platform is deleted directly while
// the DSC still requests modules, finalization waits on the tracker
// finalizers, which wait on the module CRs; removing the CRs (manually, or
// by flipping the module to Removed in the DSC spec) unblocks the cascade
// and lets the DSC controller recreate a fresh Platform.
func finalizePlatform(ctx context.Context, rr *odhtype.ReconciliationRequest) error {
	platform, ok := rr.Instance.(*configApi.Platform)
	if !ok {
		return fmt.Errorf("finalizePlatform requires Platform instance, got %T", rr.Instance)
	}
	var trackers configApi.PlatformModuleList
	if err := rr.Client.List(ctx, &trackers); err != nil {
		return fmt.Errorf("listing PlatformModule trackers: %w", err)
	}
	var errs *multierror.Error
	for i := range trackers.Items {
		tracker := &trackers.Items[i]
		if !PlatformOwnsResource(platform, tracker) {
			continue
		}
		if tracker.DeletionTimestamp.IsZero() {
			uid, rv := tracker.UID, tracker.ResourceVersion
			if err := rr.Client.Delete(ctx, tracker, client.Preconditions{UID: &uid, ResourceVersion: &rv}); err != nil && !k8serr.IsNotFound(err) {
				errs = multierror.Append(errs, fmt.Errorf("deleting PlatformModule %s: %w", tracker.Name, err))
			}
		}
		errs = multierror.Append(errs, fmt.Errorf("waiting for PlatformModule %s removal", tracker.Name))
	}
	if err := errs.ErrorOrNil(); err != nil {
		return err
	}
	if slices.Contains(platform.Finalizers, metav1.FinalizerOrphanDependents) ||
		slices.Contains(platform.Finalizers, metav1.FinalizerDeleteDependents) {
		return nil
	}

	// Background garbage collection would remove legacy operators as soon as
	// Platform disappears, even if deletion started before trackers existed.
	legacy, err := listLegacyModuleResources(ctx, rr)
	if err != nil {
		return fmt.Errorf("checking legacy module resources before Platform removal: %w", err)
	}
	if len(legacy) == 0 {
		return nil
	}
	// 3.6 resources share Platform ownership. Narrowing this wait
	// to a specific module requires a reliable module identifier on resources.
	return DefaultRegistry().ForAll(func(handler ModuleHandler, _ bool) error {
		state, err := handler.GetModuleCRState(ctx, rr.Client)
		if err != nil {
			return fmt.Errorf("checking legacy module %s CR state: %w", handler.GetName(), err)
		}
		if state != CRStateAbsent {
			return fmt.Errorf("waiting for legacy module %s CR removal", handler.GetName())
		}
		return nil
	})
}
