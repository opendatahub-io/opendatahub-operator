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
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	k8serr "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	componentApi "github.com/opendatahub-io/opendatahub-operator/v2/api/components/v1alpha1"
	configApi "github.com/opendatahub-io/opendatahub-operator/v2/api/config/v1alpha2"
	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/components"
	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/modules"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster/gvk"
)

const (
	moduleName                   = componentApi.DashboardComponentName
	dashboardRedirectsAnnotation = "platform.opendatahub.io/dashboard-redirects"
	dashboardRedirectsDisabled   = "disabled"
	defaultGatewaySubdomain      = "rh-ai"
	legacyGatewayRouteName       = "data-science-gateway"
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

// GetOperatorManifests sets Values.xks.enabled on xKS. The dashboard-operator
// detects xKS at runtime and watches its rhaii-dashboard-tls Certificate, but
// the chart only renders the Role that grants that access (and the other
// xKS-only RBAC) when xks.enabled is true. Without it the controller cannot
// sync its Certificate cache and exits.
func (h *handler) GetOperatorManifests(platform *modules.PlatformContext) modules.OperatorManifests {
	result := h.BaseHandler.GetOperatorManifests(platform)
	if platform == nil || platform.Release.Name != cluster.XKS || len(result.HelmCharts) == 0 {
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
		xks, _ := vals["xks"].(map[string]any)
		if xks == nil {
			xks = map[string]any{}
		}
		xks["enabled"] = true
		vals["xks"] = xks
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
	if ns := resolveNotebooksNamespace(dscCtx, cfg); ns != "" {
		spec["notebooksNamespace"] = ns
	}
	if ns := resolveAIHubNamespace(dscCtx); ns != "" {
		spec["modelRegistryNamespace"] = ns
	}

	if cfg != nil && cfg.GatewayConfig != nil {
		redirectsSupported, err := h.dashboardCRDSupportsLegacyRedirects(ctx, cli)
		if err != nil {
			return nil, fmt.Errorf("check Dashboard CRD redirect support: %w", err)
		}
		if redirectsSupported {
			redirectState := operatorv1.Managed
			if cfg.GatewayConfig.Status.Domain == "" ||
				cfg.GatewayConfig.GetAnnotations()[dashboardRedirectsAnnotation] == dashboardRedirectsDisabled ||
				os.Getenv("DISABLE_DASHBOARD_REDIRECTS") == "true" {
				redirectState = operatorv1.Removed
			}
			legacyRedirects := map[string]any{
				"managementState": string(redirectState),
			}
			legacyHostname, err := h.resolveLegacyRedirectHostname(ctx, cli, cfg, redirectState)
			if err != nil {
				return nil, fmt.Errorf("resolve legacy dashboard redirect hostname: %w", err)
			}
			if legacyHostname != "" {
				legacyRedirects["legacyHostname"] = legacyHostname
			}
			spec["legacyRedirects"] = legacyRedirects
		} else {
			logf.FromContext(ctx).V(1).Info(
				"legacy Dashboard redirects are unavailable because the Dashboard CRD schema does not support them",
				"crd", gvk.DashboardComponentCRDName,
				"version", h.Config.GVK.Version,
			)
		}

		if cfg.GatewayConfig.Status.Domain != "" {
			spec["gateway"] = map[string]any{
				"domain": cfg.GatewayConfig.Status.Domain,
			}
		}
	}

	u := &unstructured.Unstructured{
		Object: map[string]any{
			"spec": spec,
		},
	}
	u.SetGroupVersionKind(h.Config.GVK)
	u.SetName(h.Config.CRName)

	return u, nil
}

func (h *handler) dashboardCRDSupportsLegacyRedirects(ctx context.Context, cli client.Client) (bool, error) {
	if cli == nil {
		return false, nil
	}

	crd := &apiextensionsv1.CustomResourceDefinition{}
	if err := cli.Get(ctx, client.ObjectKey{Name: gvk.DashboardComponentCRDName}, crd); err != nil {
		if k8serr.IsNotFound(err) {
			return false, nil
		}
		return false, err
	}

	for _, version := range crd.Spec.Versions {
		if version.Name != h.Config.GVK.Version || !version.Served || version.Schema == nil || version.Schema.OpenAPIV3Schema == nil {
			continue
		}
		specSchema, found := version.Schema.OpenAPIV3Schema.Properties["spec"]
		if !found {
			return false, nil
		}
		_, found = specSchema.Properties["legacyRedirects"]
		return found, nil
	}

	return false, nil
}

func (h *handler) resolveLegacyRedirectHostname(
	ctx context.Context,
	cli client.Client,
	cfg *modules.ModuleCRConfig,
	redirectState operatorv1.ManagementState,
) (string, error) {
	gatewayConfig := cfg.GatewayConfig
	currentSubdomain := strings.TrimSpace(gatewayConfig.Spec.Subdomain)
	if currentSubdomain == "" {
		currentSubdomain = defaultGatewaySubdomain
	}
	if currentSubdomain == legacyGatewayRouteName {
		return "", nil
	}

	if cli != nil {
		route := &routev1.Route{}
		err := cli.Get(ctx, client.ObjectKey{Name: legacyGatewayRouteName, Namespace: cfg.ApplicationsNamespace}, route)
		switch {
		case err == nil && strings.TrimSpace(route.Spec.Host) != "":
			// Preserve the deployed endpoint across Gateway domain changes. The
			// dashboard-operator owns any later hostname migration and conflict checks.
			return strings.TrimSpace(route.Spec.Host), nil
		case err != nil && !k8serr.IsNotFound(err) && !meta.IsNoMatchError(err):
			if redirectState != operatorv1.Removed {
				return "", fmt.Errorf("read legacy gateway Route: %w", err)
			}
			// Redirect cleanup does not depend on reading the optional Route. Keep
			// the endpoint contract from the current Dashboard CR instead.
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
				return "", fmt.Errorf("read legacy hostname from Dashboard CR: %w", nestedErr)
			}
			if found && strings.TrimSpace(hostname) != "" {
				return strings.TrimSpace(hostname), nil
			}
		} else if !k8serr.IsNotFound(err) && !meta.IsNoMatchError(err) {
			return "", fmt.Errorf("read Dashboard CR legacy hostname: %w", err)
		}
	}

	hostname := strings.TrimSpace(gatewayConfig.Status.Domain)
	_, suffix, ok := strings.Cut(hostname, ".")
	if !ok || suffix == "" {
		if hostname == "" {
			return "", nil
		}
		if redirectState == operatorv1.Removed {
			logf.FromContext(ctx).V(1).Info(
				"skipping legacy Dashboard redirect hostname projection because the Gateway domain has no subdomain",
				"domain", hostname,
			)
			return "", nil
		}
		return "", fmt.Errorf("gateway hostname %q must contain a subdomain", hostname)
	}
	return legacyGatewayRouteName + "." + suffix, nil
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
