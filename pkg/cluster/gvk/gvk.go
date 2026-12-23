package gvk

import (
	configv1 "github.com/openshift/api/config/v1"
	oauthv1 "github.com/openshift/api/oauth/v1"
	routev1 "github.com/openshift/api/route/v1"
	securityv1 "github.com/openshift/api/security/v1"
	operatorsv1 "github.com/operator-framework/api/pkg/operators/v1"
	operatorsv1alpha1 "github.com/operator-framework/api/pkg/operators/v1alpha1"
	admissionregistrationv1 "k8s.io/api/admissionregistration/v1"
	appsv1 "k8s.io/api/apps/v1"
	autoscalingv2 "k8s.io/api/autoscaling/v2"
	batchv1 "k8s.io/api/batch/v1"
	coordinationv1 "k8s.io/api/coordination/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	nodev1 "k8s.io/api/node/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"

	componentApi "github.com/opendatahub-io/opendatahub-operator/v2/api/components/v1alpha1"
	configv1alpha1 "github.com/opendatahub-io/opendatahub-operator/v2/api/config/v1alpha1"
	configApi "github.com/opendatahub-io/opendatahub-operator/v2/api/config/v1alpha2"
	dscv2 "github.com/opendatahub-io/opendatahub-operator/v2/api/datasciencecluster/v2"
	dscApi "github.com/opendatahub-io/opendatahub-operator/v2/api/datasciencecluster/v3"
	dsciv1 "github.com/opendatahub-io/opendatahub-operator/v2/api/dscinitialization/v1"
	dsciv2 "github.com/opendatahub-io/opendatahub-operator/v2/api/dscinitialization/v2"
	infrav1 "github.com/opendatahub-io/opendatahub-operator/v2/api/infrastructure/v1"
	infrav1alpha1 "github.com/opendatahub-io/opendatahub-operator/v2/api/infrastructure/v1alpha1"
	serviceApi "github.com/opendatahub-io/opendatahub-operator/v2/api/services/v1alpha1"
)

const (
	LeaderWorkerSetOperatorCRDname = "leaderworkersetoperators.operator.openshift.io"
	SubscriptionCRDname            = "subscriptions.operators.coreos.com"
	VariantAutoscalingCRDname      = "variantautoscalings.llmd.ai"

	// Gateway API CRDs — gateway.networking.k8s.io. The name is explicit
	// because it is used for direct CRD lookups in tests; production code
	// resolves CRDs through the shared cluster.HasCRD helper, which derives
	// resource names from the client's RESTMapper.
	BackendTLSPolicyCRDName = "backendtlspolicies.gateway.networking.k8s.io"

	// Platform configuration CRDs.
	DataScienceClusterCRDName = "datascienceclusters.datasciencecluster.opendatahub.io"
	DSCInitializationCRDName  = "dscinitializations.dscinitialization.opendatahub.io"
	PlatformCRDName           = "platforms.config.opendatahub.io"

	// Istio CRDs — networking.istio.io.
	DestinationRuleCRDName = "destinationrules.networking.istio.io"
	EnvoyFilterCRDName     = "envoyfilters.networking.istio.io"
	IstioGatewayCRDName    = "gateways.networking.istio.io"
	ProxyConfigCRDName     = "proxyconfigs.networking.istio.io"
	ServiceEntryCRDName    = "serviceentries.networking.istio.io"
	SidecarCRDName         = "sidecars.networking.istio.io"
	WorkloadEntryCRDName   = "workloadentries.networking.istio.io"
	WorkloadGroupCRDName   = "workloadgroups.networking.istio.io"

	// Istio CRDs — security.istio.io.
	AuthorizationPolicyCRDName   = "authorizationpolicies.security.istio.io"
	PeerAuthenticationCRDName    = "peerauthentications.security.istio.io"
	RequestAuthenticationCRDName = "requestauthentications.security.istio.io"

	// Istio CRDs — telemetry.istio.io.
	TelemetryCRDName = "telemetries.telemetry.istio.io"

	// Istio CRDs — extensions.istio.io.
	WasmPluginCRDName = "wasmplugins.extensions.istio.io"

	// cert-manager CRDs.
	CertManagerCertificateCRDName        = "certificates.cert-manager.io"
	CertManagerCertificateRequestCRDName = "certificaterequests.cert-manager.io"
	CertManagerIssuerCRDName             = "issuers.cert-manager.io"
	CertManagerClusterIssuerCRDName      = "clusterissuers.cert-manager.io"

	// CertManagerOperatorCRDName is optional because community cert-manager does not provide this OpenShift health API.
	CertManagerOperatorCRDName = "certmanagers.operator.openshift.io"

	// LeaderWorkerSet CRD.
	LeaderWorkerSetCRDName = "leaderworkersets.leaderworkerset.x-k8s.io"

	// KServe CRDs.
	InferenceServicesCRDName = "inferenceservices.serving.kserve.io"

	// Components CRDs.
	DashboardComponentCRDName = "dashboards.components.platform.opendatahub.io"

	// ServiceMonitorCRDName is the RHOBS ServiceMonitor CRD (monitoring.rhobs),
	// not servicemonitors.monitoring.coreos.com used by cloudmanager charts.
	ServiceMonitorCRDName = "servicemonitors.monitoring.rhobs"

	// GPUOperatorClusterPolicyCRDName is the NVIDIA GPU Operator ClusterPolicy CRD.
	GPUOperatorClusterPolicyCRDName = "clusterpolicies.nvidia.com"
)

var (
	Namespace = schema.GroupVersionKind{
		Group:   "",
		Version: "v1",
		Kind:    "Namespace",
	}

	OperatorGroup = schema.GroupVersionKind{
		Group:   operatorsv1.SchemeGroupVersion.Group,
		Version: operatorsv1.SchemeGroupVersion.Version,
		Kind:    "OperatorGroup",
	}

	Subscription = schema.GroupVersionKind{
		Group:   operatorsv1alpha1.SchemeGroupVersion.Group,
		Version: operatorsv1alpha1.SchemeGroupVersion.Version,
		Kind:    operatorsv1alpha1.SubscriptionKind,
	}

	PackageManifest = schema.GroupVersionKind{
		Group:   "packages.operators.coreos.com",
		Version: "v1",
		Kind:    "PackageManifest",
	}

	InstallPlan = schema.GroupVersionKind{
		Group:   operatorsv1alpha1.SchemeGroupVersion.Group,
		Version: operatorsv1alpha1.SchemeGroupVersion.Version,
		Kind:    operatorsv1alpha1.InstallPlanKind,
	}

	ClusterServiceVersion = schema.GroupVersionKind{
		Group:   operatorsv1alpha1.SchemeGroupVersion.Group,
		Version: operatorsv1alpha1.SchemeGroupVersion.Version,
		Kind:    operatorsv1alpha1.ClusterServiceVersionKind,
	}

	ClusterVersion = schema.GroupVersionKind{
		Group:   configv1.SchemeGroupVersion.Group,
		Version: configv1.SchemeGroupVersion.Version,
		Kind:    "ClusterVersion",
	}

	DataScienceCluster = schema.GroupVersionKind{
		Group:   dscApi.GroupVersion.Group,
		Version: dscApi.GroupVersion.Version,
		Kind:    "DataScienceCluster",
	}

	DataScienceClusterV2 = schema.GroupVersionKind{
		Group:   dscv2.GroupVersion.Group,
		Version: dscv2.GroupVersion.Version,
		Kind:    "DataScienceCluster",
	}

	DataScienceClusterV3 = schema.GroupVersionKind{
		Group:   dscApi.GroupVersion.Group,
		Version: dscApi.GroupVersion.Version,
		Kind:    "DataScienceCluster",
	}

	DSCInitialization = schema.GroupVersionKind{
		Group:   dsciv2.GroupVersion.Group,
		Version: dsciv2.GroupVersion.Version,
		Kind:    "DSCInitialization",
	}

	DSCInitializationV1 = schema.GroupVersionKind{
		Group:   dsciv1.GroupVersion.Group,
		Version: dsciv1.GroupVersion.Version,
		Kind:    "DSCInitialization",
	}

	HardwareProfile = schema.GroupVersionKind{
		Group:   infrav1.GroupVersion.Group,
		Version: infrav1.GroupVersion.Version,
		Kind:    "HardwareProfile",
	}

	HardwareProfileV1Alpha1 = schema.GroupVersionKind{
		Group:   infrav1alpha1.GroupVersion.Group,
		Version: infrav1alpha1.GroupVersion.Version,
		Kind:    "HardwareProfile",
	}

	Pod = schema.GroupVersionKind{
		Group:   corev1.SchemeGroupVersion.Group,
		Version: corev1.SchemeGroupVersion.Version,
		Kind:    "Pod",
	}

	Deployment = schema.GroupVersionKind{
		Group:   appsv1.SchemeGroupVersion.Group,
		Version: appsv1.SchemeGroupVersion.Version,
		Kind:    "Deployment",
	}

	HorizontalPodAutoscaler = schema.GroupVersionKind{
		Group:   autoscalingv2.SchemeGroupVersion.Group,
		Version: autoscalingv2.SchemeGroupVersion.Version,
		Kind:    "HorizontalPodAutoscaler",
	}

	StatefulSet = schema.GroupVersionKind{
		Group:   appsv1.SchemeGroupVersion.Group,
		Version: appsv1.SchemeGroupVersion.Version,
		Kind:    "StatefulSet",
	}

	DaemonSet = schema.GroupVersionKind{
		Group:   appsv1.SchemeGroupVersion.Group,
		Version: appsv1.SchemeGroupVersion.Version,
		Kind:    "DaemonSet",
	}

	Job = schema.GroupVersionKind{
		Group:   batchv1.SchemeGroupVersion.Group,
		Version: batchv1.SchemeGroupVersion.Version,
		Kind:    "Job",
	}

	CronJob = schema.GroupVersionKind{
		Group:   batchv1.SchemeGroupVersion.Group,
		Version: batchv1.SchemeGroupVersion.Version,
		Kind:    "CronJob",
	}

	ResourceQuota = schema.GroupVersionKind{
		Group:   corev1.SchemeGroupVersion.Group,
		Version: corev1.SchemeGroupVersion.Version,
		Kind:    "ResourceQuota",
	}

	Group = schema.GroupVersionKind{
		Group:   rbacv1.SchemeGroupVersion.Group,
		Version: rbacv1.SchemeGroupVersion.Version,
		Kind:    "Group",
	}

	ClusterRole = schema.GroupVersionKind{
		Group:   rbacv1.SchemeGroupVersion.Group,
		Version: rbacv1.SchemeGroupVersion.Version,
		Kind:    "ClusterRole",
	}

	ClusterRoleBinding = schema.GroupVersionKind{
		Group:   rbacv1.SchemeGroupVersion.Group,
		Version: rbacv1.SchemeGroupVersion.Version,
		Kind:    "ClusterRoleBinding",
	}

	Role = schema.GroupVersionKind{
		Group:   rbacv1.SchemeGroupVersion.Group,
		Version: rbacv1.SchemeGroupVersion.Version,
		Kind:    "Role",
	}

	RoleBinding = schema.GroupVersionKind{
		Group:   rbacv1.SchemeGroupVersion.Group,
		Version: rbacv1.SchemeGroupVersion.Version,
		Kind:    "RoleBinding",
	}

	ServiceAccount = schema.GroupVersionKind{
		Group:   corev1.SchemeGroupVersion.Group,
		Version: corev1.SchemeGroupVersion.Version,
		Kind:    "ServiceAccount",
	}

	Secret = schema.GroupVersionKind{
		Group:   corev1.SchemeGroupVersion.Group,
		Version: corev1.SchemeGroupVersion.Version,
		Kind:    "Secret",
	}

	ConfigMap = schema.GroupVersionKind{
		Group:   corev1.SchemeGroupVersion.Group,
		Version: corev1.SchemeGroupVersion.Version,
		Kind:    "ConfigMap",
	}

	Service = schema.GroupVersionKind{
		Group:   corev1.SchemeGroupVersion.Group,
		Version: corev1.SchemeGroupVersion.Version,
		Kind:    "Service",
	}

	RuntimeClass = schema.GroupVersionKind{
		Group:   nodev1.SchemeGroupVersion.Group,
		Version: nodev1.SchemeGroupVersion.Version,
		Kind:    "RuntimeClass",
	}

	Route = schema.GroupVersionKind{
		Group:   routev1.SchemeGroupVersion.Group,
		Version: routev1.SchemeGroupVersion.Version,
		Kind:    "Route",
	}

	OpenshiftIngress = schema.GroupVersionKind{
		Group:   "config.openshift.io",
		Version: "v1",
		Kind:    "Ingress",
	}

	OpenshiftAPIServer = schema.GroupVersionKind{
		Group:   configv1.GroupVersion.Group,
		Version: configv1.GroupVersion.Version,
		Kind:    "APIServer",
	}

	SecurityContextConstraints = schema.GroupVersionKind{
		Group:   securityv1.SchemeGroupVersion.Group,
		Version: securityv1.SchemeGroupVersion.Version,
		Kind:    "SecurityContextConstraints",
	}

	OdhApplication = schema.GroupVersionKind{
		Group:   "dashboard.opendatahub.io",
		Version: "v1",
		Kind:    "OdhApplication",
	}

	OdhDocument = schema.GroupVersionKind{
		Group:   "dashboard.opendatahub.io",
		Version: "v1",
		Kind:    "OdhDocument",
	}

	DashboardAcceleratorProfile = schema.GroupVersionKind{
		Group:   "dashboard.opendatahub.io",
		Version: "v1",
		Kind:    "AcceleratorProfile",
	}

	DashboardHardwareProfile = schema.GroupVersionKind{
		Group:   "dashboard.opendatahub.io",
		Version: "v1alpha1",
		Kind:    "HardwareProfile",
	}

	OdhQuickStart = schema.GroupVersionKind{
		Group:   "console.openshift.io",
		Version: "v1",
		Kind:    "OdhQuickStart",
	}

	OdhDashboardConfig = schema.GroupVersionKind{
		Group:   "opendatahub.io",
		Version: "v1alpha",
		Kind:    "OdhDashboardConfig",
	}

	Dashboard = schema.GroupVersionKind{
		Group:   componentApi.GroupVersion.Group,
		Version: componentApi.GroupVersion.Version,
		Kind:    componentApi.DashboardKind,
	}

	Workbenches = schema.GroupVersionKind{
		Group:   componentApi.GroupVersion.Group,
		Version: componentApi.GroupVersion.Version,
		Kind:    componentApi.WorkbenchesKind,
	}

	ModelMeshServing = schema.GroupVersionKind{
		Group:   componentApi.GroupVersion.Group,
		Version: componentApi.GroupVersion.Version,
		Kind:    componentApi.ModelMeshServingKind,
	}

	AIPipelines = schema.GroupVersionKind{
		Group:   componentApi.GroupVersion.Group,
		Version: componentApi.GroupVersion.Version,
		Kind:    componentApi.AIPipelinesKind,
	}

	Kserve = schema.GroupVersionKind{
		Group:   componentApi.GroupVersion.Group,
		Version: componentApi.GroupVersion.Version,
		Kind:    componentApi.KserveKind,
	}

	OGX = schema.GroupVersionKind{
		Group:   componentApi.GroupVersion.Group,
		Version: componentApi.GroupVersion.Version,
		Kind:    componentApi.OGXKind,
	}

	Kueue = schema.GroupVersionKind{
		Group:   componentApi.GroupVersion.Group,
		Version: componentApi.GroupVersion.Version,
		Kind:    componentApi.KueueKind,
	}

	CodeFlare = schema.GroupVersionKind{
		Group:   componentApi.GroupVersion.Group,
		Version: componentApi.GroupVersion.Version,
		Kind:    componentApi.CodeFlareKind,
	}

	Ray = schema.GroupVersionKind{
		Group:   componentApi.GroupVersion.Group,
		Version: componentApi.GroupVersion.Version,
		Kind:    componentApi.RayKind,
	}

	TrustyAI = schema.GroupVersionKind{
		Group:   componentApi.GroupVersion.Group,
		Version: componentApi.GroupVersion.Version,
		Kind:    componentApi.TrustyAIKind,
	}

	Trainer = schema.GroupVersionKind{
		Group:   componentApi.GroupVersion.Group,
		Version: componentApi.GroupVersion.Version,
		Kind:    componentApi.TrainerKind,
	}

	TrainingService = schema.GroupVersionKind{
		Group:   componentApi.GroupVersion.Group,
		Version: componentApi.GroupVersion.Version,
		Kind:    componentApi.TrainingServiceKind,
	}

	Monitoring = schema.GroupVersionKind{
		Group:   serviceApi.GroupVersion.Group,
		Version: serviceApi.GroupVersion.Version,
		Kind:    serviceApi.MonitoringKind,
	}

	DatabaseService = schema.GroupVersionKind{
		Group:   serviceApi.GroupVersion.Group,
		Version: serviceApi.GroupVersion.Version,
		Kind:    componentApi.DatabaseServiceKind,
	}

	PlatformV1alpha1 = schema.GroupVersionKind{
		Group:   configv1alpha1.GroupVersion.Group,
		Version: configv1alpha1.GroupVersion.Version,
		Kind:    configv1alpha1.PlatformKind,
	}

	PlatformV1alpha2 = schema.GroupVersionKind{
		Group:   configApi.GroupVersion.Group,
		Version: configApi.GroupVersion.Version,
		Kind:    configApi.PlatformKind,
	}

	Platform = PlatformV1alpha2

	PlatformModule = schema.GroupVersionKind{
		Group:   configApi.GroupVersion.Group,
		Version: configApi.GroupVersion.Version,
		Kind:    configApi.PlatformModuleKind,
	}

	FeastOperator = schema.GroupVersionKind{
		Group:   componentApi.GroupVersion.Group,
		Version: componentApi.GroupVersion.Version,
		Kind:    componentApi.FeastOperatorKind,
	}

	AIHub = schema.GroupVersionKind{
		Group:   componentApi.GroupVersion.Group,
		Version: componentApi.GroupVersion.Version,
		Kind:    "AIHub",
	}

	MLflowOperator = schema.GroupVersionKind{
		Group:   componentApi.GroupVersion.Group,
		Version: componentApi.GroupVersion.Version,
		Kind:    componentApi.MLflowOperatorKind,
	}

	SparkOperator = schema.GroupVersionKind{
		Group:   componentApi.GroupVersion.Group,
		Version: componentApi.GroupVersion.Version,
		Kind:    componentApi.SparkOperatorKind,
	}

	MCPLifecycleOperator = schema.GroupVersionKind{
		Group:   componentApi.GroupVersion.Group,
		Version: componentApi.GroupVersion.Version,
		Kind:    componentApi.MCPLifecycleOperatorKind,
	}

	ModelsAsService = schema.GroupVersionKind{
		Group:   componentApi.GroupVersion.Group,
		Version: componentApi.GroupVersion.Version,
		Kind:    componentApi.ModelsAsServiceKind,
	}

	AIGateway = schema.GroupVersionKind{
		Group:   componentApi.GroupVersion.Group,
		Version: componentApi.GroupVersion.Version,
		Kind:    componentApi.AIGatewayKind,
	}

	MaasTenantConfig = schema.GroupVersionKind{
		Group:   "maas.opendatahub.io",
		Version: "v1alpha1",
		Kind:    "MaasTenantConfig",
	}

	// MaasConfig is the cluster-scoped MaaS anchor CR (maas.opendatahub.io/v1alpha1, Kind=Config).
	// Singleton name is "default" (created by maas-controller Lifecycle, not from the operator bundle).
	MaasConfig = schema.GroupVersionKind{
		Group:   "maas.opendatahub.io",
		Version: "v1alpha1",
		Kind:    "Config",
	}

	CustomResourceDefinition = schema.GroupVersionKind{
		Group:   "apiextensions.k8s.io",
		Version: "v1",
		Kind:    "CustomResourceDefinition",
	}

	Lease = schema.GroupVersionKind{
		Group:   coordinationv1.SchemeGroupVersion.Group,
		Version: coordinationv1.SchemeGroupVersion.Version,
		Kind:    "Lease",
	}

	// networking.istio.io.

	DestinationRule = schema.GroupVersionKind{
		Group:   "networking.istio.io",
		Version: "v1",
		Kind:    "DestinationRule",
	}

	EnvoyFilter = schema.GroupVersionKind{
		Group:   "networking.istio.io",
		Version: "v1alpha3",
		Kind:    "EnvoyFilter",
	}

	IstioGateway = schema.GroupVersionKind{
		Group:   "networking.istio.io",
		Version: "v1",
		Kind:    "Gateway",
	}

	ProxyConfig = schema.GroupVersionKind{
		Group:   "networking.istio.io",
		Version: "v1beta1",
		Kind:    "ProxyConfig",
	}

	ServiceEntry = schema.GroupVersionKind{
		Group:   "networking.istio.io",
		Version: "v1",
		Kind:    "ServiceEntry",
	}

	Sidecar = schema.GroupVersionKind{
		Group:   "networking.istio.io",
		Version: "v1",
		Kind:    "Sidecar",
	}

	WorkloadEntry = schema.GroupVersionKind{
		Group:   "networking.istio.io",
		Version: "v1",
		Kind:    "WorkloadEntry",
	}

	WorkloadGroup = schema.GroupVersionKind{
		Group:   "networking.istio.io",
		Version: "v1",
		Kind:    "WorkloadGroup",
	}

	// security.istio.io.

	AuthorizationPolicy = schema.GroupVersionKind{
		Group:   "security.istio.io",
		Version: "v1",
		Kind:    "AuthorizationPolicy",
	}

	AuthorizationPolicyv1beta1 = schema.GroupVersionKind{
		Group:   "security.istio.io",
		Version: "v1beta1",
		Kind:    "AuthorizationPolicy",
	}

	PeerAuthentication = schema.GroupVersionKind{
		Group:   "security.istio.io",
		Version: "v1",
		Kind:    "PeerAuthentication",
	}

	RequestAuthentication = schema.GroupVersionKind{
		Group:   "security.istio.io",
		Version: "v1",
		Kind:    "RequestAuthentication",
	}

	// telemetry.istio.io.

	Telemetry = schema.GroupVersionKind{
		Group:   "telemetry.istio.io",
		Version: "v1",
		Kind:    "Telemetry",
	}

	// extensions.istio.io.

	WasmPlugin = schema.GroupVersionKind{
		Group:   "extensions.istio.io",
		Version: "v1alpha1",
		Kind:    "WasmPlugin",
	}

	// sailoperator.io.

	Istio = schema.GroupVersionKind{
		Group:   "sailoperator.io",
		Version: "v1",
		Kind:    "Istio",
	}

	IstioRevision = schema.GroupVersionKind{
		Group:   "sailoperator.io",
		Version: "v1",
		Kind:    "IstioRevision",
	}

	GatewayConfig = schema.GroupVersionKind{
		Group:   serviceApi.GroupVersion.Group,
		Version: serviceApi.GroupVersion.Version,
		Kind:    serviceApi.GatewayConfigKind,
	}

	GatewayClass = schema.GroupVersionKind{
		Group:   gwapiv1.GroupVersion.Group,
		Version: gwapiv1.GroupVersion.Version,
		Kind:    "GatewayClass",
	}

	KubernetesGateway = schema.GroupVersionKind{
		Group:   gwapiv1.GroupVersion.Group,
		Version: gwapiv1.GroupVersion.Version,
		Kind:    "Gateway",
	}

	HTTPRoute = schema.GroupVersionKind{
		Group:   gwapiv1.GroupVersion.Group,
		Version: gwapiv1.GroupVersion.Version,
		Kind:    "HTTPRoute",
	}

	BackendTLSPolicy = schema.GroupVersionKind{
		Group:   gwapiv1.GroupVersion.Group,
		Version: gwapiv1.GroupVersion.Version,
		Kind:    "BackendTLSPolicy",
	}

	OAuthClient = schema.GroupVersionKind{
		Group:   oauthv1.GroupVersion.Group,
		Version: oauthv1.GroupVersion.Version,
		Kind:    "OAuthClient",
	}

	Auth = schema.GroupVersionKind{
		Group:   serviceApi.GroupVersion.Group,
		Version: serviceApi.GroupVersion.Version,
		Kind:    serviceApi.AuthKind,
	}

	// leaderworkerset.x-k8s.io.

	LeaderWorkerSetV1 = schema.GroupVersionKind{
		Group:   "leaderworkerset.x-k8s.io",
		Version: "v1",
		Kind:    "LeaderWorkerSet",
	}

	// kueue.x-k8s.io.

	LocalQueueV1Beta1 = schema.GroupVersionKind{
		Group:   "kueue.x-k8s.io",
		Version: "v1beta1",
		Kind:    "LocalQueue",
	}

	LocalQueue = schema.GroupVersionKind{
		Group:   "kueue.x-k8s.io",
		Version: "v1beta2",
		Kind:    "LocalQueue",
	}

	ClusterQueueV1Beta1 = schema.GroupVersionKind{
		Group:   "kueue.x-k8s.io",
		Version: "v1beta1",
		Kind:    "ClusterQueue",
	}

	ClusterQueue = schema.GroupVersionKind{
		Group:   "kueue.x-k8s.io",
		Version: "v1beta2",
		Kind:    "ClusterQueue",
	}

	ResourceFlavorV1Beta1 = schema.GroupVersionKind{
		Group:   "kueue.x-k8s.io",
		Version: "v1beta1",
		Kind:    "ResourceFlavor",
	}

	ResourceFlavor = schema.GroupVersionKind{
		Group:   "kueue.x-k8s.io",
		Version: "v1beta2",
		Kind:    "ResourceFlavor",
	}

	KueueConfigV1 = schema.GroupVersionKind{
		Group:   "kueue.openshift.io",
		Version: "v1",
		Kind:    "Kueue",
	}

	// operator.openshift.io.

	CertManagerV1Alpha1 = schema.GroupVersionKind{
		Group:   "operator.openshift.io",
		Version: "v1alpha1",
		Kind:    "CertManager",
	}

	LeaderWorkerSetOperatorV1 = schema.GroupVersionKind{
		Group:   "operator.openshift.io",
		Version: "v1",
		Kind:    "LeaderWorkerSetOperator",
	}

	JobSetOperatorV1 = schema.GroupVersionKind{
		Group:   "operator.openshift.io",
		Version: "v1",
		Kind:    "JobSetOperator",
	}

	InferenceServices = schema.GroupVersionKind{
		Group:   "serving.kserve.io",
		Version: "v1beta1",
		Kind:    "InferenceService",
	}

	ServingRuntime = schema.GroupVersionKind{
		Group:   "serving.kserve.io",
		Version: "v1alpha1",
		Kind:    "ServingRuntime",
	}

	Notebook = schema.GroupVersionKind{
		Group:   "kubeflow.org",
		Version: "v1",
		Kind:    "Notebook",
	}

	LLMInferenceServiceConfigV1Alpha1 = schema.GroupVersionKind{
		Group:   "serving.kserve.io",
		Version: "v1alpha1",
		Kind:    "LLMInferenceServiceConfig",
	}

	LLMInferenceServiceConfigV1Alpha2 = schema.GroupVersionKind{
		Group:   "serving.kserve.io",
		Version: "v1alpha2",
		Kind:    "LLMInferenceServiceConfig",
	}

	LLMInferenceServiceV1Alpha1 = schema.GroupVersionKind{
		Group:   "serving.kserve.io",
		Version: "v1alpha1",
		Kind:    "LLMInferenceService",
	}

	LLMInferenceServiceV1Alpha2 = schema.GroupVersionKind{
		Group:   "serving.kserve.io",
		Version: "v1alpha2",
		Kind:    "LLMInferenceService",
	}

	LocalModelNodeGroup = schema.GroupVersionKind{
		Group:   "serving.kserve.io",
		Version: "v1alpha1",
		Kind:    "LocalModelNodeGroup",
	}

	InferencePoolV1alpha2 = schema.GroupVersionKind{
		Group:   "inference.networking.x-k8s.io",
		Version: "v1alpha2",
		Kind:    "InferencePool",
	}

	InferencePoolV1 = schema.GroupVersionKind{
		Group:   "inference.networking.k8s.io",
		Version: "v1",
		Kind:    "InferencePool",
	}

	InferenceModelV1alpha2 = schema.GroupVersionKind{
		Group:   "inference.networking.x-k8s.io",
		Version: "v1alpha2",
		Kind:    "InferenceModel",
	}

	VariantAutoscaling = schema.GroupVersionKind{
		Group:   "llmd.ai",
		Version: "v1alpha1",
		Kind:    "VariantAutoscaling",
	}

	OperatorCondition = schema.GroupVersionKind{
		Group:   "operators.coreos.com",
		Version: "v2",
		Kind:    "OperatorCondition",
	}

	ClusterExtension = schema.GroupVersionKind{
		Group:   "olm.operatorframework.io",
		Version: "v1",
		Kind:    "ClusterExtension",
	}

	ClusterCatalog = schema.GroupVersionKind{
		Group:   "olm.operatorframework.io",
		Version: "v1",
		Kind:    "ClusterCatalog",
	}

	NetworkPolicy = schema.GroupVersionKind{
		Group:   networkingv1.SchemeGroupVersion.Group,
		Version: networkingv1.SchemeGroupVersion.Version,
		Kind:    "NetworkPolicy",
	}

	MonitoringStack = schema.GroupVersionKind{
		Group:   "monitoring.rhobs",
		Version: "v1alpha1",
		Kind:    "MonitoringStack",
	}

	PyTorchJob = schema.GroupVersionKind{
		Group:   "kubeflow.org",
		Version: "v1",
		Kind:    "PyTorchJob",
	}

	TrainJob = schema.GroupVersionKind{
		Group:   "trainer.kubeflow.org",
		Version: "v1alpha1",
		Kind:    "TrainJob",
	}

	ClusterTrainingRuntime = schema.GroupVersionKind{
		Group:   "trainer.kubeflow.org",
		Version: "v1alpha1",
		Kind:    "ClusterTrainingRuntime",
	}

	RayJobV1Alpha1 = schema.GroupVersionKind{
		Group:   "ray.io",
		Version: "v1alpha1",
		Kind:    "RayJob",
	}

	RayJobV1 = schema.GroupVersionKind{
		Group:   "ray.io",
		Version: "v1",
		Kind:    "RayJob",
	}

	RayClusterV1Alpha1 = schema.GroupVersionKind{
		Group:   "ray.io",
		Version: "v1alpha1",
		Kind:    "RayCluster",
	}

	RayClusterV1 = schema.GroupVersionKind{
		Group:   "ray.io",
		Version: "v1",
		Kind:    "RayCluster",
	}

	TempoMonolithic = schema.GroupVersionKind{
		Group:   "tempo.grafana.com",
		Version: "v1alpha1",
		Kind:    "TempoMonolithic",
	}

	TempoStack = schema.GroupVersionKind{
		Group:   "tempo.grafana.com",
		Version: "v1alpha1",
		Kind:    "TempoStack",
	}

	OpenTelemetryCollector = schema.GroupVersionKind{
		Group:   "opentelemetry.io",
		Version: "v1beta1",
		Kind:    "OpenTelemetryCollector",
	}

	Instrumentation = schema.GroupVersionKind{
		Group:   "opentelemetry.io",
		Version: "v1alpha1",
		Kind:    "Instrumentation",
	}

	ImageStream = schema.GroupVersionKind{
		Group:   "image.openshift.io",
		Version: "v1",
		Kind:    "ImageStream",
	}

	OpenshiftTemplate = schema.GroupVersionKind{
		Group:   "template.openshift.io",
		Version: "v1",
		Kind:    "Template",
	}

	ServiceMonitor = schema.GroupVersionKind{
		Group:   "monitoring.rhobs",
		Version: "v1",
		Kind:    "ServiceMonitor",
	}

	CoreosServiceMonitor = schema.GroupVersionKind{
		Group:   "monitoring.coreos.com",
		Version: "v1",
		Kind:    "ServiceMonitor",
	}

	CoreosPodMonitor = schema.GroupVersionKind{
		Group:   "monitoring.coreos.com",
		Version: "v1",
		Kind:    "PodMonitor",
	}

	CoreosPrometheusRule = schema.GroupVersionKind{
		Group:   "monitoring.coreos.com",
		Version: "v1",
		Kind:    "PrometheusRule",
	}

	PrometheusRule = schema.GroupVersionKind{
		Group:   "monitoring.rhobs",
		Version: "v1",
		Kind:    "PrometheusRule",
	}

	PersesV1Alpha1 = schema.GroupVersionKind{
		Group:   "perses.dev",
		Version: "v1alpha1",
		Kind:    "Perses",
	}
	PersesV1Alpha2 = schema.GroupVersionKind{
		Group:   "perses.dev",
		Version: "v1alpha2",
		Kind:    "Perses",
	}
	Perses = PersesV1Alpha2

	ServiceMesh = schema.GroupVersionKind{
		Group:   serviceApi.GroupVersion.Group,
		Version: serviceApi.GroupVersion.Version,
		Kind:    serviceApi.ServiceMeshKind,
	}

	ThanosQuerier = schema.GroupVersionKind{
		Group:   "monitoring.rhobs",
		Version: "v1alpha1",
		Kind:    "ThanosQuerier",
	}

	PersesDatasourceV1Alpha1 = schema.GroupVersionKind{
		Group:   "perses.dev",
		Version: "v1alpha1",
		Kind:    "PersesDatasource",
	}
	PersesDatasourceV1Alpha2 = schema.GroupVersionKind{
		Group:   "perses.dev",
		Version: "v1alpha2",
		Kind:    "PersesDatasource",
	}
	PersesDatasource = PersesDatasourceV1Alpha2

	PersesDashboardV1Alpha1 = schema.GroupVersionKind{
		Group:   "perses.dev",
		Version: "v1alpha1",
		Kind:    "PersesDashboard",
	}
	PersesDashboardV1Alpha2 = schema.GroupVersionKind{
		Group:   "perses.dev",
		Version: "v1alpha2",
		Kind:    "PersesDashboard",
	}
	PersesDashboard = PersesDashboardV1Alpha2

	ValidatingAdmissionPolicy = schema.GroupVersionKind{
		Group:   "admissionregistration.k8s.io",
		Version: "v1",
		Kind:    "ValidatingAdmissionPolicy",
	}

	ValidatingAdmissionPolicyBinding = schema.GroupVersionKind{
		Group:   "admissionregistration.k8s.io",
		Version: "v1",
		Kind:    "ValidatingAdmissionPolicyBinding",
	}

	MutatingWebhookConfiguration = schema.GroupVersionKind{
		Group:   admissionregistrationv1.SchemeGroupVersion.Group,
		Version: admissionregistrationv1.SchemeGroupVersion.Version,
		Kind:    "MutatingWebhookConfiguration",
	}

	ValidatingWebhookConfiguration = schema.GroupVersionKind{
		Group:   admissionregistrationv1.SchemeGroupVersion.Group,
		Version: admissionregistrationv1.SchemeGroupVersion.Version,
		Kind:    "ValidatingWebhookConfiguration",
	}

	AuthPolicyv1 = schema.GroupVersionKind{
		Group:   "kuadrant.io",
		Version: "v1",
		Kind:    "AuthPolicy",
	}

	RateLimitPolicyv1 = schema.GroupVersionKind{
		Group:   "kuadrant.io",
		Version: "v1",
		Kind:    "RateLimitPolicy",
	}

	TelemetryPolicyv1alpha1 = schema.GroupVersionKind{
		Group:   "extensions.kuadrant.io",
		Version: "v1alpha1",
		Kind:    "TelemetryPolicy",
	}

	AuthConfigv1beta3 = schema.GroupVersionKind{
		Group:   "authorino.kuadrant.io",
		Version: "v1beta3",
		Kind:    "AuthConfig",
	}

	Authorinov1beta1 = schema.GroupVersionKind{
		Group:   "operator.authorino.kuadrant.io",
		Version: "v1beta1",
		Kind:    "Authorino",
	}

	Kuadrantv1beta1 = schema.GroupVersionKind{
		Group:   "kuadrant.io",
		Version: "v1beta1",
		Kind:    "Kuadrant",
	}

	JobSetv1alpha2 = schema.GroupVersionKind{
		Group:   "jobset.x-k8s.io",
		Version: "v1alpha2",
		Kind:    "JobSet",
	}

	MLflow = schema.GroupVersionKind{
		Group:   "mlflow.opendatahub.io",
		Version: "v1",
		Kind:    "MLflow",
	}

	PersistentVolume = schema.GroupVersionKind{
		Group:   corev1.SchemeGroupVersion.Group,
		Version: corev1.SchemeGroupVersion.Version,
		Kind:    "PersistentVolume",
	}

	PersistentVolumeClaim = schema.GroupVersionKind{
		Group:   corev1.SchemeGroupVersion.Group,
		Version: corev1.SchemeGroupVersion.Version,
		Kind:    "PersistentVolumeClaim",
	}

	// cert-manager.io.

	CertManagerCertificate = schema.GroupVersionKind{
		Group:   "cert-manager.io",
		Version: "v1",
		Kind:    "Certificate",
	}

	CertManagerCertificateRequest = schema.GroupVersionKind{
		Group:   "cert-manager.io",
		Version: "v1",
		Kind:    "CertificateRequest",
	}

	CertManagerIssuer = schema.GroupVersionKind{
		Group:   "cert-manager.io",
		Version: "v1",
		Kind:    "Issuer",
	}

	CertManagerClusterIssuer = schema.GroupVersionKind{
		Group:   "cert-manager.io",
		Version: "v1",
		Kind:    "ClusterIssuer",
	}

	AzureKubernetesEngine = schema.GroupVersionKind{
		Group:   "infrastructure.opendatahub.io",
		Version: "v1alpha1",
		Kind:    "AzureKubernetesEngine",
	}

	CoreWeaveKubernetesEngine = schema.GroupVersionKind{
		Group:   "infrastructure.opendatahub.io",
		Version: "v1alpha1",
		Kind:    "CoreWeaveKubernetesEngine",
	}

	AWSKubernetesEngine = schema.GroupVersionKind{
		Group:   "infrastructure.opendatahub.io",
		Version: "v1alpha1",
		Kind:    "AWSKubernetesEngine",
	}

	GoogleKubernetesEngine = schema.GroupVersionKind{
		Group:   "infrastructure.opendatahub.io",
		Version: "v1alpha1",
		Kind:    "GoogleKubernetesEngine",
	}

	SparkApplication = schema.GroupVersionKind{
		Group:   "sparkoperator.k8s.io",
		Version: "v1beta2",
		Kind:    "SparkApplication",
	}

	ScheduledSparkApplication = schema.GroupVersionKind{
		Group:   "sparkoperator.k8s.io",
		Version: "v1beta2",
		Kind:    "ScheduledSparkApplication",
	}

	GPUOperatorClusterPolicy = schema.GroupVersionKind{
		Group:   "nvidia.com",
		Version: "v1",
		Kind:    "ClusterPolicy",
	}
)
