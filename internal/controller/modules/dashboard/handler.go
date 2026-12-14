package dashboard

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	fwtypes "github.com/k8s-manifest-kit/engine/pkg/types"
	operatorv1 "github.com/openshift/api/operator/v1"
	routev1 "github.com/openshift/api/route/v1"
	k8serr "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	componentApi "github.com/opendatahub-io/opendatahub-operator/v2/api/components/v1alpha1"
	configApi "github.com/opendatahub-io/opendatahub-operator/v2/api/config/v1alpha2"
	serviceApi "github.com/opendatahub-io/opendatahub-operator/v2/api/services/v1alpha1"
	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/components"
	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/modules"
	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/services/gateway"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster/gvk"
	odherrors "github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/actions/errors"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/metadata/annotations"
)

const (
	moduleName                 = componentApi.DashboardComponentName
	dashboardRedirectsDisabled = "disabled"
	// crName must match dashboard-operator CRD CEL (default-dashboard); see odh-dashboard#8093.
	crName = componentApi.DashboardInstanceName

	// dashboardAIPipelinesName is the key used in the Dashboard CR components map for
	// AI Pipelines. Keep in sync with dashboard-operator's component name for DSP.
	dashboardAIPipelinesName = "aipipelines"

	// initContainerName stages the operator image's manifests on a writable
	// volume before the read-only manager starts.
	initContainerName = "stage-manifests"
)

type handler struct {
	modules.BaseHandler
}

func NewHandler() *handler {
	return &handler{
		BaseHandler: modules.BaseHandler{
			Config: modules.ModuleConfig{
				Name:              moduleName,
				CRName:            crName,
				ReleaseName:       "dashboard-operator",
				ChartDir:          "dashboard-operator",
				NamespaceValueKey: "namespace",
				Values: map[string]any{
					// Chart defaults namePrefix to "odh-", producing Deployment
					// "odh-dashboard-operator". Clear it so the Deployment name matches
					// ReleaseName for module env injection (deploymentNameFromManifests).
					"namePrefix": "",
					// Disable webhook until chart defaults are updated upstream.
					// CEL on the CRD enforces the singleton constraint.
					"webhook": map[string]any{"enabled": false},
					// Override chart :main tag defaults with empty strings so the
					// dashboard-operator falls back to digest-pinned params.env defaults.
					"relatedImages": emptyRelatedImageValues(),
				},
				GVK:               gvk.Dashboard, // components.platform.opendatahub.io/v1alpha1/Dashboard
				ControllerImage:   "RELATED_IMAGE_ODH_DASHBOARD_OPERATOR_IMAGE",
				InitContainerName: initContainerName,
				RelatedImages:     relatedImages(),
				SubmoduleConditions: []modules.SubmoduleCondition{
					{
						// Aligned with dashboard-operator's MaaSPortalAvailable condition.
						SourceConditionType: "MaaSPortalAvailable",
						DSCConditionType:    "MaaSPortalAvailable",
						StatusFieldName:     "MaaSPortal",
						IsEnabled: func(dscCtx *modules.DSCContext) bool {
							if dscCtx == nil || dscCtx.DSC == nil {
								return false
							}
							return dscCtx.DSC.Spec.Components.Dashboard.MaaSPortal.ManagementState == operatorv1.Managed
						},
					},
				},
			},
		},
	}
}

func (h *handler) PopulatePlatformModule(pm *configApi.PlatformModules, dscCtx *modules.DSCContext) {
	if pm == nil || dscCtx == nil || dscCtx.DSC == nil {
		return
	}
	dashboard := dscCtx.DSC.Spec.Components.Dashboard
	// The dashboard-operator Deployment ships both the core Dashboard and the
	// MaaS Consumer Portal submodule, so it must stay up while either workload
	// is Managed. PlatformModules.Dashboard has no portal field, so the compound
	// OR is computed here; IsEnabled() reads the already-OR'd state.
	switch {
	case dashboard.Standard.ManagementState == operatorv1.Managed:
		pm.Dashboard.ManagementState = operatorv1.Managed
	case dashboard.MaaSPortal.ManagementState == operatorv1.Managed:
		pm.Dashboard.ManagementState = operatorv1.Managed
	default:
		pm.Dashboard.ManagementState = operatorv1.Removed
	}
}

// GetOperatorManifests supplies installer RBAC inputs to the Dashboard chart.
func (h *handler) GetOperatorManifests(platform *modules.PlatformContext) modules.OperatorManifests {
	result := h.BaseHandler.GetOperatorManifests(platform)
	if platform == nil || len(result.HelmCharts) == 0 {
		return result
	}

	// Wrap the chart's Values func so the flag is injected at render time with
	// the renderer's context instead of eagerly with a detached one.
	base := result.HelmCharts[0].Values
	result.HelmCharts[0].Values = func(ctx context.Context) (fwtypes.Values, error) {
		vals := map[string]any{}
		if base != nil {
			v, err := base(ctx)
			if err != nil {
				return nil, fmt.Errorf("evaluating dashboard chart values: %w", err)
			}
			if v != nil {
				vals = v
			}
		}
		if platform.Release.Name == cluster.XKS {
			// The controller needs the xKS chart Role to watch its serving Certificate.
			xks, _ := vals["xks"].(map[string]any)
			if xks == nil {
				xks = map[string]any{}
			}
			xks["enabled"] = true
			vals["xks"] = xks
		} else {
			vals[notebooksNamespaceValue] = platform.OperatorValues[notebooksNamespaceValue]
			vals[modelRegistryValue] = platform.OperatorValues[modelRegistryValue]
		}
		return vals, nil
	}
	return result
}

// IsEnabled checks whether the dashboard module should be deployed based on
// PlatformModules.Dashboard.ManagementState.
func (h *handler) IsEnabled(modules *configApi.PlatformModules) bool {
	return modules != nil && modules.Dashboard.ManagementState == operatorv1.Managed
}

// BuildModuleCR projects user-facing DSC dashboard configuration and platform
// fields from DSCContext and ModuleCRConfig onto the module CR.
// When dscCtx or dscCtx.DSC is nil, returns an error.
func (h *handler) BuildModuleCR(
	ctx context.Context,
	cli client.Client,
	dscCtx *modules.DSCContext,
	cfg *modules.ModuleCRConfig,
) (*unstructured.Unstructured, error) {
	if dscCtx == nil || dscCtx.DSC == nil {
		return nil, errors.New("DSC is nil, cannot build Dashboard CR")
	}

	spec := dashboardModuleSpec(dscCtx.DSC.Spec.Components.Dashboard)
	spec["components"] = buildComponentsMap(dscCtx)
	log := logf.FromContext(ctx)
	targets, ineligible := dashboardSecretTargetsFromDSC(dscCtx, cfg)
	if len(ineligible) > 0 {
		log.Info("Dashboard Secret access is not granted in protected namespaces; omitting them from the Dashboard CR",
			"namespaces", ineligible)
	}
	targets, pending, err := availableSecretTargets(ctx, cli, targets)
	if err != nil {
		return nil, fmt.Errorf("resolving Dashboard Secret targets: %w", err)
	}
	if targets.notebooks != "" {
		spec[notebooksNamespaceValue] = targets.notebooks
	}
	if targets.modelRegistry != "" {
		spec[modelRegistryValue] = targets.modelRegistry
	}

	if cfg != nil && cfg.GatewayConfig != nil {
		if cfg.GatewayConfig.Status.Domain != "" {
			spec["gateway"] = map[string]any{
				"domain": cfg.GatewayConfig.Status.Domain,
			}
		}
		if redirects := h.legacyRedirectSpec(ctx, cli, cfg); redirects != nil {
			spec["legacyRedirects"] = redirects
		}
	}

	u := &unstructured.Unstructured{
		Object: map[string]any{
			"spec": spec,
		},
	}
	u.SetGroupVersionKind(h.Config.GVK)
	u.SetName(h.Config.CRName)

	if len(pending) > 0 {
		log.Info("omitting Dashboard Secret targets from the Dashboard CR until their namespaces are ready", "pending", pending)
		return u, odherrors.NewRequeueAfterError(pendingSecretTargetRequeue)
	}
	return u, nil
}

func (h *handler) legacyRedirectSpec(ctx context.Context, cli client.Client, cfg *modules.ModuleCRConfig) map[string]any {
	if cfg.Release.Name == cluster.XKS || cluster.GetClusterInfo().Type == cluster.ClusterTypeKubernetes {
		return nil
	}

	gc := cfg.GatewayConfig
	state := operatorv1.Managed
	domain := strings.TrimSpace(gc.Status.Domain)
	if domain == "" || gc.Spec.IngressMode == serviceApi.IngressModeLoadBalancer ||
		gc.GetAnnotations()[annotations.DashboardRedirects] == dashboardRedirectsDisabled ||
		os.Getenv("DISABLE_DASHBOARD_REDIRECTS") == "true" {
		state = operatorv1.Removed
	}

	redirects := map[string]any{"managementState": string(state)}
	subdomain := strings.TrimSpace(gc.Spec.Subdomain)
	if subdomain == "" {
		subdomain = gateway.DefaultGatewaySubdomain
	}
	if subdomain == gateway.LegacyGatewaySubdomain {
		return redirects
	}

	hostname := h.resolveLegacyRedirectHostname(ctx, cli, cfg, domain)
	if hostname != "" {
		redirects["legacyHostname"] = hostname
	} else if state == operatorv1.Managed {
		logf.FromContext(ctx).V(1).Info("skipping legacy Dashboard redirect projection without a usable hostname", "domain", domain)
		return nil
	}
	return redirects
}

func (h *handler) resolveLegacyRedirectHostname(
	ctx context.Context,
	cli client.Client,
	cfg *modules.ModuleCRConfig,
	domain string,
) string {
	var derived string
	if _, suffix, ok := strings.Cut(domain, "."); ok && suffix != "" {
		derived = gateway.LegacyGatewaySubdomain + "." + suffix
	}

	if cli != nil {
		log := logf.FromContext(ctx).V(1)
		route := &routev1.Route{}
		err := cli.Get(ctx, client.ObjectKey{Name: gateway.LegacyGatewaySubdomain, Namespace: cfg.ApplicationsNamespace}, route)
		switch {
		case err == nil && strings.TrimSpace(route.Spec.Host) != "":
			// Preserve the deployed endpoint across Gateway domain changes. The
			// dashboard-operator owns any later hostname migration and conflict checks.
			return strings.TrimSpace(route.Spec.Host)
		case err != nil && !k8serr.IsNotFound(err) && !meta.IsNoMatchError(err):
			log.Info("could not read the optional legacy Gateway Route", "error", err.Error())
		}

		// Dashboard-owned cleanup removes the Route while redirects are disabled.
		// Keep projecting the last hostname already recorded on the Dashboard CR so
		// a later Removed-to-Managed transition recreates the same endpoint.
		currentDashboard := &unstructured.Unstructured{}
		currentDashboard.SetGroupVersionKind(h.Config.GVK)
		err = cli.Get(ctx, client.ObjectKey{Name: h.Config.CRName}, currentDashboard)
		if err == nil {
			hostname, found, nestedErr := unstructured.NestedString(currentDashboard.Object, "spec", "legacyRedirects", "legacyHostname")
			if nestedErr != nil {
				log.Info("could not read the retained legacy hostname from the Dashboard CR", "error", nestedErr.Error())
			}
			if hostname = strings.TrimSpace(hostname); nestedErr == nil && found && hostname != "" {
				if derived != "" && !strings.EqualFold(hostname, derived) {
					log.Info("retaining the Dashboard legacy hostname despite a different Gateway domain",
						"legacyHostname", hostname, "domain", domain)
				}
				return hostname
			}
		} else if !k8serr.IsNotFound(err) && !meta.IsNoMatchError(err) {
			log.Info("could not read the Dashboard CR for the retained legacy hostname", "error", err.Error())
		}
	}

	return derived
}

func dashboardModuleSpec(dashboard componentApi.DSCDashboard) map[string]any {
	spec := make(map[string]any, 2)

	switch dashboard.Standard.ManagementState {
	case operatorv1.Managed:
		spec["managementState"] = string(operatorv1.Managed)
	default:
		spec["managementState"] = string(operatorv1.Removed)
	}

	switch dashboard.MaaSPortal.ManagementState {
	case operatorv1.Managed:
		spec["maasPortal"] = map[string]any{
			"managementState": string(operatorv1.Managed),
		}
	default:
		spec["maasPortal"] = map[string]any{
			"managementState": string(operatorv1.Removed),
		}
	}

	return spec
}

// buildComponentsMap projects the management state of DSC components
// referenced by dashboard-operator modules onto the Dashboard CR.
func buildComponentsMap(dscCtx *modules.DSCContext) map[string]any {
	c := &dscCtx.DSC.Spec.Components

	refs := []struct {
		name  string
		state operatorv1.ManagementState
	}{
		{"modelregistry", c.AIHub.ManagementState},
		{componentApi.MLflowOperatorComponentName, c.MLflowOperator.ManagementState},
		{componentApi.TrustyAIComponentName, c.TrustyAI.ManagementState},
		{dashboardAIPipelinesName, c.AIPipelines.ManagementState},
		{componentApi.DataRegistryComponentName, c.Data.DataRegistry.ManagementState},
	}

	result := make(map[string]any, len(refs))
	for _, ref := range refs {
		result[ref.name] = map[string]any{
			"managementState": string(components.NormalizeManagementState(ref.state)),
		}
	}

	return result
}

// resolveNotebooksNamespace returns the notebooks namespace to project into the Dashboard CR.
// Returns empty string if workbenches is not Managed, so the dashboard-operator skips
// cross-namespace RBAC for notebooks when the component is absent.
func resolveNotebooksNamespace(dscCtx *modules.DSCContext, cfg *modules.ModuleCRConfig) string {
	if dscCtx == nil || dscCtx.DSC == nil {
		return ""
	}
	if dscCtx.DSC.Spec.Components.Workbenches.ManagementState != operatorv1.Managed {
		return ""
	}
	if ns := dscCtx.DSC.Spec.Components.Workbenches.WorkbenchNamespace; ns != "" {
		return ns
	}
	if cfg != nil && cfg.Release.Name == cluster.SelfManagedRhoai {
		return cluster.DefaultNotebooksNamespaceRHOAI
	}
	return cluster.DefaultNotebooksNamespaceODH
}

// resolveAIHubNamespace returns the AI Hub namespace to project into the Dashboard CR.
func resolveAIHubNamespace(dscCtx *modules.DSCContext) string {
	if dscCtx == nil || dscCtx.DSC == nil {
		return ""
	}
	if dscCtx.DSC.Spec.Components.AIHub.ManagementState != operatorv1.Managed {
		return ""
	}
	return dscCtx.DSC.Spec.Components.AIHub.InstancesNamespace
}
