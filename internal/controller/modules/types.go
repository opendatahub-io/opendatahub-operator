package modules

import (
	"context"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/opendatahub-io/opendatahub-operator/v2/api/common"
	configApi "github.com/opendatahub-io/opendatahub-operator/v2/api/config/v1alpha2"
	dscApi "github.com/opendatahub-io/opendatahub-operator/v2/api/datasciencecluster/v3"
	dsciv2 "github.com/opendatahub-io/opendatahub-operator/v2/api/dscinitialization/v2"
	serviceApi "github.com/opendatahub-io/opendatahub-operator/v2/api/services/v1alpha1"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/dag"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/monitor"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/types"
)

// CRState represents the lifecycle state of a module CR on the cluster.
type CRState int

const (
	// CRStateAbsent means the CR does not exist (or the CRD is not installed).
	CRStateAbsent CRState = iota
	// CRStateAlive means the CR exists and has no deletionTimestamp.
	CRStateAlive
	// CRStateDeleting means the CR exists but has a deletionTimestamp set
	// (the module operator is still processing finalizers).
	CRStateDeleting
)

// ModuleHandler defines the interface for managing a modular component.
// Each module handler manages an out-of-tree module operator and its CR.
//
// Module teams typically embed BaseHandler and only implement IsEnabled
// and BuildModuleCR; the remaining methods have default implementations
// driven by ModuleConfig.
//
//nolint:interfacebloat
type ModuleHandler interface {
	// GetName returns the unique identifier for this module.
	GetName() string

	// IsEnabled returns whether the module should be deployed based on the
	// platform modules configuration (derived from Platform CR or DSC spec).
	IsEnabled(modules *configApi.PlatformModules) bool

	// GetGVK returns the GroupVersionKind of the module CR that this handler
	// manages. Used for dynamic watch registration so module CR status changes
	// requeue the DSC controller.
	GetGVK() schema.GroupVersionKind

	// GetOperatorManifests returns the manifest descriptors for deploying this
	// module's operator resources (Deployment, RBAC, CRD). Handlers return
	// either HelmCharts or Manifests (or both). The returned entries are
	// appended to rr.HelmCharts and rr.Manifests respectively, then rendered
	// by the standard action pipeline (helm/kustomize render + deploy).
	//
	// PlatformContext is provided so the base implementation can inject
	// runtime values (e.g. operatorNamespace) into Helm chart values.
	GetOperatorManifests(platform *PlatformContext) OperatorManifests

	// PopulatePlatformModule sets this module's management state on the
	// PlatformModules struct, derived from DSC/DSCI spec.
	// ConfigFromDSC handlers read dscCtx.DSC; ConfigFromDSCI handlers read
	// dscCtx.DSCI. Called by the DSC/DSCI controller to project module
	// enablement into the Platform CR.
	PopulatePlatformModule(pm *configApi.PlatformModules, dscCtx *DSCContext)

	// BuildModuleCR constructs the module CR as an unstructured object.
	// Called by DSC/DSCI controllers (not the platform controller) to create
	// module CRs with full spec from DSC/DSCI. On xKS users create CRs
	// manually and this method is not called.
	// ConfigFromDSC handlers read dscCtx.DSC; ConfigFromDSCI handlers read
	// dscCtx.DSCI.
	// ModuleCRConfig carries platform-level fields (gateway status, Release)
	// that are not part of DSC/DSCI but needed for CR construction.
	// A handler may return the CR together with an errors.RequeueAfterError
	// when it omitted a field until cluster state catches up. The DSC
	// controller applies that CR and retries after the requested interval.
	BuildModuleCR(ctx context.Context, cli client.Client, dscCtx *DSCContext, cfg *ModuleCRConfig) (*unstructured.Unstructured, error)

	// GetRelatedImages returns the RELATED_IMAGE_* environment variable names
	// that the module operator needs injected into its Deployment.
	GetRelatedImages() []string

	// GetModuleStatus reads the current status from the deployed module CR
	// for aggregation into the DSC ModulesReady condition. The returned
	// ModuleStatus includes conditions and generation metadata for staleness
	// detection.
	GetModuleStatus(ctx context.Context, cli client.Client) (*ModuleStatus, error)

	// GetModuleCRState returns the lifecycle state of the module CR:
	// CRStateAbsent (not found / CRD missing), CRStateAlive (exists, no
	// deletionTimestamp), or CRStateDeleting (deletionTimestamp set, operator
	// is still processing finalizers).
	GetModuleCRState(ctx context.Context, cli client.Client) (CRState, error)

	// DeleteModuleCR deletes the module CR from the cluster. Returns nil if
	// the CR (or its CRD) does not exist, making the call idempotent.
	DeleteModuleCR(ctx context.Context, cli client.Client) error

	// WriteDSCComponentStatus sets the module's managementState and
	// releases on the typed DSC status field
	// (e.g. dsc.Status.Components.AIGateway). Called during status
	// computation so the DSC status reflects each module's current
	// management state and release metadata.
	WriteDSCComponentStatus(dsc *dscApi.DataScienceCluster, enabled bool, releases []common.ComponentRelease)
}

// DSCLegacyStatusFieldsWriter is an optional interface for modules that mirror
// legacy component status fields (beyond managementState and releases) into
// dsc.status.components for dashboard and other consumers.
//
// TODO: Remove this extension point when downstream consumers (e.g. odh-dashboard)
// read those fields directly from module CRs instead of DSC status.
type DSCLegacyStatusFieldsWriter interface {
	WriteLegacyStatusFields(ctx context.Context, cli client.Client, dsc *dscApi.DataScienceCluster, enabled bool) error
}

// ReadyConditionTyper allows a module handler to declare the condition type
// string used for per-module status on the DSC (e.g. "AIGatewayReady").
// All handlers embedding BaseHandler satisfy this interface automatically;
// the default derives the type from GVK.Kind + "Ready".
type ReadyConditionTyper interface {
	GetReadyConditionType() string
}

// ContainerNamer allows a module handler to override the default container
// name ("manager") used for RELATED_IMAGE_* and controller image injection.
// All handlers embedding BaseHandler satisfy this interface automatically;
// the override is only active when ModuleConfig.ContainerName is set.
type ContainerNamer interface {
	GetContainerName() string
}

// ControllerImager allows a module handler to declare a RELATED_IMAGE_* env
// var whose value replaces the operator container's image in the rendered
// Deployment. All handlers embedding BaseHandler satisfy this interface
// automatically; the override is only active when ModuleConfig.ControllerImage
// is set.
type ControllerImager interface {
	GetControllerImage() string
}

// InitContainerNamer allows a module handler to declare an init container
// whose image should be overridden with the same ControllerImage value.
// All handlers embedding BaseHandler satisfy this interface automatically;
// the override is only active when ModuleConfig.InitContainerName is set.
type InitContainerNamer interface {
	GetInitContainerName() string
}

// DeploymentNamer is an optional interface a ModuleHandler can implement to
// declare the rendered Deployment name targeted for RELATED_IMAGE_* env
// injection, when it differs from the module name. See
// BaseHandler.GetDeploymentName.
type DeploymentNamer interface {
	GetDeploymentName() string
}

// SubmoduleCondition declares a condition type on the module CR's status
// that the orchestrator should mirror into the DSC status as an independent
// condition. Each mirrored condition contributes to the ModulesReady aggregate.
type SubmoduleCondition struct {
	// SourceConditionType is the condition type to read from the module CR's
	// .status.conditions (e.g. "ModelsAsServiceReady").
	SourceConditionType string

	// DSCConditionType is the condition type to write on the DSC
	// .status.conditions (e.g. "ModelsAsServiceReady"). May differ from
	// SourceConditionType if the module uses internal naming.
	DSCConditionType string

	// StatusFieldName is the Go struct field name on ComponentsStatus where
	// this submodule's ManagementState is written (e.g. "ModelsAsAService").
	StatusFieldName string

	// IsEnabled returns whether the submodule is enabled based on the DSC spec.
	// When false, the DSC condition is set to Removed and
	// status.components shows Removed. When nil, the submodule is assumed
	// enabled whenever its parent module is enabled.
	IsEnabled func(dscCtx *DSCContext) bool
}

// SubmoduleConditionProvider allows a module handler to declare submodule
// condition types that should be mirrored from the module CR status into
// the DSC status. All handlers embedding BaseHandler satisfy this interface
// automatically; the mirroring is only active when
// ModuleConfig.SubmoduleConditions is non-empty.
type SubmoduleConditionProvider interface {
	GetSubmoduleConditions() []SubmoduleCondition
}

// ExtraEnvProvider allows a module handler to inject explicit env vars into its
// operator Deployment alongside RELATED_IMAGE_* and APPLICATIONS_NAMESPACE.
type ExtraEnvProvider interface {
	GetExtraEnv() map[string]string
}

// ModulePrerequisite is an optional interface a ModuleHandler can implement to
// declare cluster APIs (CRDs) that must be usable before the module's operator
// manifests are deployed. It is used for cross-operator dependencies that the
// operator does not install itself (e.g. cert-manager for the monitoring
// module, whose odh-observability chart creates Issuer/Certificate resources).
//
// When the declared APIs are not available, provisionModules skips appending the
// module's operator manifests — so no resources referencing the missing API are
// created — and the module is reported NotReady with the DependenciesNotReady
// reason instead of failing the whole reconcile. A prerequisite that is
// installed but not yet usable (for example a CRD that is not Established) is
// reported Unknown. An already-running module is still rendered, but the
// prerequisite APIs are omitted only from HelmCharts via a post-renderer.
// Manifests from a ManifestDir handler are applied unchanged. Handlers with no
// cross-operator prerequisites simply do not implement this interface.
type ModulePrerequisite interface {
	GetRequiredAPIs() []monitor.RequiredAPI
}

// PreviousDefaultResourcesProvider allows a module handler to declare the
// resource requirements that earlier releases shipped as defaults for its
// primary operator container. All handlers embedding BaseHandler satisfy this
// interface automatically; the migration is only active when
// ModuleConfig.PreviousDefaultResources is non-empty.
type PreviousDefaultResourcesProvider interface {
	GetPreviousDefaultResources() []corev1.ResourceRequirements
}

// ModuleStatus holds the parsed status from a module CR. It includes the
// standard conditions, generation metadata for staleness detection, and
// the release version for the platform version handshake.
type ModuleStatus struct {
	// Conditions from .status.conditions on the module CR.
	Conditions []common.Condition
	// ObservedGeneration from .status.observedGeneration on the module CR.
	ObservedGeneration int64
	// Generation from .metadata.generation on the module CR.
	Generation int64
	// ReleaseVersion from .status.releases[name="platform"].version on
	// the module CR. Used for the platform version handshake — the module
	// is not considered ready for DAG progression unless this matches the
	// current platform version.
	ReleaseVersion string
	// Releases is the full list of component releases parsed from
	// .status.releases on the module CR. Mirrored into the DSC
	// status so consumers can inspect per-module release metadata.
	Releases []common.ComponentRelease
	// Deleting comes from the same read as Conditions, so readiness cannot
	// mirror Ready from a CR that is already terminating.
	Deleting bool
}

// OperatorManifests holds the manifest descriptors returned by a module handler.
// A handler typically populates either HelmCharts or Manifests depending on
// whether its operator resources are packaged as Helm charts or Kustomize
// overlays.
type OperatorManifests struct {
	HelmCharts []types.HelmChartInfo
	Manifests  []types.ManifestInfo
}

// ModuleCRConfig carries platform-level fields needed by BuildModuleCR
// that are not part of DSC/DSCI. These values are resolved by the DSC
// controller and passed alongside the DSCContext.
type ModuleCRConfig struct {
	// ApplicationsNamespace is the namespace where module operands deploy.
	ApplicationsNamespace string

	// GatewayConfig is a shared, read-only snapshot.
	GatewayConfig *serviceApi.GatewayConfig

	// Release identifies the platform (ODH/RHOAI) and version.
	Release common.Release
}

// DSCContext holds DSC and DSCI references for handler methods that project
// module enablement into the Platform CR and construct module CRs.
// Parallels PlatformContext (platform controller).
//
// The DSC controller populates DSC only. The DSCI controller populates DSCI
// only. ConfigFromDSC handlers read DSC; ConfigFromDSCI handlers (e.g.
// monitoring) read DSCI. Handlers that depend on a nil field should no-op
// (for PopulatePlatformModule) or return an error (for BuildModuleCR).
type DSCContext struct {
	// DSC is the DataScienceCluster instance. Nil when called from the DSCI controller.
	DSC *dscApi.DataScienceCluster
	// DSCI is the DSCInitialization instance. Nil when called from the DSC
	// controller. Required by DSCI-configured modules such as monitoring.
	DSCI *dsciv2.DSCInitialization
}

// PlatformContext holds platform-level fields gathered once per reconcile
// and passed to each module handler. It centralizes the platform contract
// so handlers don't need to fetch shared resources individually.
type PlatformContext struct {
	// OperatorValues holds DSC-derived chart inputs for the current module.
	// It is empty on platforms without a DSC, including XKS.
	OperatorValues map[string]string

	// PendingOperatorValues describes DSC-derived chart inputs that were left
	// out of OperatorValues until the cluster catches up, for example a target
	// namespace that does not exist yet. The chart renders without them and the
	// module is reconciled again until they are resolved.
	PendingOperatorValues []string

	// ApplicationsNamespace is the namespace where module operands deploy.
	ApplicationsNamespace string

	// MonitoringNamespace is the namespace from DSCI.Spec.Monitoring.Namespace.
	// Empty when monitoring is not set on main process or no DSCI(xKS).
	MonitoringNamespace string

	// OTelOperatorNamespace is the namespace of the active OpenTelemetry
	// Collector admission webhook service. Empty until the operator is installed.
	OTelOperatorNamespace string

	// MetricsServiceMonitorEnabled is true when the RHOBS ServiceMonitor CRD
	// is available. The monitoring handler passes this to the odh-observability
	// chart as metrics.serviceMonitor.enabled so operator webhook admission
	// metrics are scraped in the default deployment.
	MetricsServiceMonitorEnabled bool

	// Release identifies the platform (ODH/RHOAI) and version.
	Release common.Release

	// Modules holds per-module ManagementSpec derived from either the
	// Platform CR (when called from Platform controller) or the DSC spec
	// (when called from DSC controller).
	Modules *configApi.PlatformModules

	// ChartsBasePath is the base directory for locally-bundled Helm charts.
	ChartsBasePath string

	// ManifestsBasePath is the base directory for locally-bundled Kustomize
	// manifests. Handlers using ManifestDir resolve their overlay paths
	// relative to this directory.
	ManifestsBasePath string
}

// DSCOperatorValuesProvider projects DSC configuration into module chart inputs.
// It returns the values to render and a description of each input it left out
// until the cluster catches up. An error means the inputs cannot be resolved.
type DSCOperatorValuesProvider interface {
	OperatorValuesFromDSC(
		ctx context.Context, reader client.Reader, dsc *DSCContext, release common.Release,
	) (values map[string]string, pending []string, err error)
}

// OperatorResourceStager applies and verifies prerequisite resources before
// the PlatformModule controller applies the rest of the rendered chart.
type OperatorResourceStager interface {
	StageOperatorResources(
		ctx context.Context,
		cli client.Client,
		operatorValues map[string]string,
		rendered []unstructured.Unstructured,
		apply func([]unstructured.Unstructured) error,
	) error
}

// ConfigSource identifies where a module's user-facing configuration lives.
// This determines which controller creates the module CR.
type ConfigSource int

const (
	// ConfigFromDSC means the module is configured via the DSC spec.
	// The DSC controller creates/manages its module CR.
	ConfigFromDSC ConfigSource = iota
	// ConfigFromDSCI means the module is configured via the DSCI spec.
	// The DSCI controller creates/manages its module CR.
	ConfigFromDSCI
)

// RegistrationOption configures metadata when adding a module to the registry.
type RegistrationOption func(*registryEntry)

// WithRunlevel sets the runlevel for DAG-based ordering. Lower runlevels
// are provisioned first; all nodes in a runlevel must be Ready before the
// next runlevel begins. Use the pre-defined constants in the dag package
// (e.g. dag.RL(20)). Modules without an explicit runlevel default
// to dag.RL(99) (provisioned last).
func WithRunlevel(level dag.Runlevel) RegistrationOption {
	return func(e *registryEntry) {
		e.runlevel = level
	}
}

// WithConfigSource sets where this module's user-facing configuration
// lives. Modules configured from DSC have their CRs created by the DSC
// controller; modules configured from DSCI have their CRs created by
// the DSCI controller. Default is ConfigFromDSC.
func WithConfigSource(source ConfigSource) RegistrationOption {
	return func(e *registryEntry) {
		e.configSource = source
	}
}
