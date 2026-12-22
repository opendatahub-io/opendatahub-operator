package monitoring

import (
	"context"
	"errors"
	"fmt"
	"os"

	helm "github.com/k8s-manifest-kit/renderer-helm/pkg"
	operatorv1 "github.com/openshift/api/operator/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	configApi "github.com/opendatahub-io/opendatahub-operator/v2/api/config/v1alpha2"
	serviceApi "github.com/opendatahub-io/opendatahub-operator/v2/api/services/v1alpha1"
	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/modules"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster/gvk"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/monitor"
)

const (
	moduleName                   = serviceApi.MonitoringServiceName
	crName                       = serviceApi.MonitoringInstanceName
	monitoringNamespaceHelmKey   = "monitoringNamespace"
	otelOperatorNamespaceHelmKey = "otelOperatorNamespace"
	metricsHelmKey               = "metrics"
	serviceMonitorHelmKey        = "serviceMonitor"
	enabledHelmKey               = "enabled"
	operatorImageEnv             = "OPERATOR_IMAGE"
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
				ReleaseName:       "odh-observability",
				ChartDir:          "odh-observability",
				NamespaceValueKey: "operatorNamespace",
				GVK:               gvk.Monitoring,
				DeploymentName:    "odh-observability",
				ControllerImage:   "RELATED_IMAGE_ODH_OBSERVABILITY_IMAGE",
				RelatedImages: []string{
					"RELATED_IMAGE_ODH_KUBE_RBAC_PROXY_IMAGE",
					"RELATED_IMAGE_OSE_PROM_LABEL_PROXY_IMAGE",
					"RELATED_IMAGE_PERSES_IMAGE",
					"RELATED_IMAGE_KORREL8R_IMAGE",
				},
				// Manager resources shipped before the chart default was
				// raised to requests.memory=2Gi / limits.memory=3Gi.
				PreviousDefaultResources: []corev1.ResourceRequirements{{
					Limits: corev1.ResourceList{
						corev1.ResourceCPU:    resource.MustParse("500m"),
						corev1.ResourceMemory: resource.MustParse("512Mi"),
					},
					Requests: corev1.ResourceList{
						corev1.ResourceCPU:    resource.MustParse("100m"),
						corev1.ResourceMemory: resource.MustParse("128Mi"),
					},
				}},
			},
		},
	}
}

// GetExtraEnv sets OPERATOR_IMAGE to the same pinned image the platform writes
// into the controller container. odh-observability runs that image as the
// method-gate sidecar of its proxy workloads in the monitoring namespace, so
// keeping the chart default would deploy an unpinned upstream tag there.
func (h *handler) GetExtraEnv() map[string]string {
	img := os.Getenv(h.Config.ControllerImage)
	if img == "" {
		return nil
	}
	return map[string]string{operatorImageEnv: img}
}

// GetOperatorManifests renders the odh-observability chart. On RHOAI the
// monitoring operands namespace differs from the applications namespace, so
// the chart needs monitoringNamespace at render time (Tempo RBAC). That value
// is observability-only, so it is merged here rather than a generic
// ModuleConfig field.
//
// When the RHOBS ServiceMonitor CRD is available, metrics.serviceMonitor.enabled
// is set so the chart creates the operator-metrics ServiceMonitor that feeds
// webhook admission-path alerts.
func (h *handler) GetOperatorManifests(platform *modules.PlatformContext) modules.OperatorManifests {
	result := h.BaseHandler.GetOperatorManifests(platform)
	if platform == nil || len(result.HelmCharts) == 0 {
		return result
	}

	vals, err := result.HelmCharts[0].Values(context.Background())
	if err != nil {
		return result
	}
	if vals == nil {
		vals = map[string]any{}
	}
	if platform.MonitoringNamespace != "" {
		vals[monitoringNamespaceHelmKey] = platform.MonitoringNamespace
	}
	// Always pass this value, including empty, so a chart cannot bind cert-manager
	// permissions to a stale or guessed namespace before OTel is installed.
	vals[otelOperatorNamespaceHelmKey] = platform.OTelOperatorNamespace
	if platform.MetricsServiceMonitorEnabled {
		vals[metricsHelmKey] = map[string]any{
			serviceMonitorHelmKey: map[string]any{
				enabledHelmKey: true,
			},
		}
	}
	result.HelmCharts[0].Values = helm.Values(vals)
	return result
}

func (h *handler) PopulatePlatformModule(pm *configApi.PlatformModules, dscCtx *modules.DSCContext) {
	if pm == nil || dscCtx == nil || dscCtx.DSCI == nil {
		return
	}
	ms := dscCtx.DSCI.Spec.Monitoring.ManagementState
	if ms == "" {
		ms = operatorv1.Removed
	}
	pm.Monitoring.ManagementState = ms
}

func (h *handler) IsEnabled(modules *configApi.PlatformModules) bool {
	return modules != nil && modules.Monitoring.ManagementState == operatorv1.Managed
}

// GetRequiredAPIs declares cert-manager as a prerequisite for the monitoring
// module. The odh-observability chart creates cert-manager Issuer and
// Certificate resources (cert-manager.io/v1) for the operator webhook serving
// certificate, and the operator Deployment mounts the Secret that cert-manager
// issues. cert-manager is not installed by this operator, so these CRDs must be
// present before the chart is deployed; otherwise the Issuer/Certificate applies
// fail and the operator pod hangs in ContainerCreating waiting for a Secret that
// is never issued. Implements [modules.ModulePrerequisite].
func (h *handler) GetRequiredAPIs() []monitor.RequiredAPI {
	return []monitor.RequiredAPI{
		{CRDName: gvk.CertManagerIssuerCRDName, GVK: gvk.CertManagerIssuer},
		{CRDName: gvk.CertManagerCertificateCRDName, GVK: gvk.CertManagerCertificate},
	}
}

// BuildModuleCR constructs the Monitoring CR from DSCI spec with
// conditional field projection matching the monitoring domain rules:
// collector replica defaulting, TLS nulling when disabled, and
// metrics/traces/usageLogs omitted when neither storage nor exporters are set; logs omitted
// when storage is unset, because cluster log forwarding has nowhere else to write.
func (h *handler) BuildModuleCR(
	ctx context.Context,
	cli client.Client,
	dscCtx *modules.DSCContext,
	_ *modules.ModuleCRConfig,
) (*unstructured.Unstructured, error) {
	if dscCtx == nil || dscCtx.DSCI == nil {
		return nil, errors.New("DSCI is nil, cannot build monitoring CR")
	}

	spec := dscCtx.DSCI.Spec.Monitoring.MonitoringCommonSpec.DeepCopy()

	metricsEnabled := spec.Metrics != nil && (spec.Metrics.Storage != nil || len(spec.Metrics.Exporters) > 0)
	tracesEnabled := spec.Traces != nil && (spec.Traces.Storage != nil || len(spec.Traces.Exporters) > 0)
	logsEnabled := spec.Logs != nil && spec.Logs.Storage != nil
	// Storage drives the cluster-local write and exporters drive forwarding, so either
	// alone is a working configuration, the same shape as metrics and traces above.
	// Requiring storage here stripped the whole stanza from a forwarding-only spoke, so
	// the collector never saw its exporters.
	usageLogsEnabled := spec.UsageLogs != nil &&
		(spec.UsageLogs.Storage != nil || len(spec.UsageLogs.Exporters) > 0)

	if !metricsEnabled {
		spec.Metrics = nil
	}

	if tracesEnabled {
		if spec.Traces.TLS != nil && !spec.Traces.TLS.Enabled {
			spec.Traces.TLS = nil
		}
	} else {
		spec.Traces = nil
	}

	if !logsEnabled {
		spec.Logs = nil
	}

	if !usageLogsEnabled {
		spec.UsageLogs = nil
	}

	if metricsEnabled || tracesEnabled {
		if spec.CollectorReplicas == 0 {
			if cli != nil && cluster.IsSingleNodeCluster(ctx, cli) {
				spec.CollectorReplicas = 1
			} else {
				spec.CollectorReplicas = 2
			}
		}
	} else {
		spec.CollectorReplicas = 0
	}

	unstructuredSpec, err := runtime.DefaultUnstructuredConverter.ToUnstructured(spec)
	if err != nil {
		return nil, fmt.Errorf("failed to convert MonitoringSpec to unstructured: %w", err)
	}

	u := &unstructured.Unstructured{
		Object: map[string]any{
			"spec": unstructuredSpec,
		},
	}
	u.SetGroupVersionKind(h.Config.GVK)
	u.SetName(h.Config.CRName)

	return u, nil
}
