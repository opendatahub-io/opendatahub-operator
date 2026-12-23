package e2e_test

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	gTypes "github.com/onsi/gomega/types"
	operatorv1 "github.com/openshift/api/operator/v1"
	"github.com/stretchr/testify/require"
	admissionregistrationv1 "k8s.io/api/admissionregistration/v1"
	appsv1 "k8s.io/api/apps/v1"
	authorizationv1 "k8s.io/api/authorization/v1"
	corev1 "k8s.io/api/core/v1"
	k8serr "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/status"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster/gvk"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/utils/test/matchers/jq"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/utils/test/testf"

	. "github.com/onsi/gomega"
)

// Constants for monitoring resource names.
const (
	MonitoringCRName                          = "default-monitoring"
	MonitoringStackName                       = "data-science-monitoringstack"
	ObservabilityDeploymentName               = "odh-observability"
	OpenTelemetryCollectorName                = "data-science-collector"
	OpenTelemetryCollectorServiceName         = "data-science-collector-collector"
	OpenTelemetryCollectorHeadlessServiceName = "data-science-collector-collector-headless"
	TargetAllocatorDeploymentName             = "data-science-collector-targetallocator"
	CollectorServiceAccount                   = "data-science-collector-collector"
	TargetAllocatorServiceAccount             = "data-science-collector-targetallocator"
	TempoMonolithicName                       = "data-science-tempomonolithic"
	TempoStackName                            = "data-science-tempostack"
	InstrumentationName                       = "data-science-instrumentation"
	ThanosQuerierName                         = "data-science-thanos-querier"
	ThanosQuerierRouteName                    = "data-science-thanos-querier-route"
	ThanosQuerierProxyServiceName             = "data-science-thanos-querier-proxy"
	PersesName                                = "data-science-perses"
	PersesDatasourceName                      = "data-science-prometheus-datasource"
	ClusterPrometheusDatasourceName           = "cluster-prometheus-datasource"
	ClusterPrometheusDatasourceSecret         = "cluster-prometheus-datasource-secret"
	ClusterPrometheusTenancyDatasourceName    = "cluster-prometheus-tenancy-datasource"
	ClusterPrometheusTenancyDatasourceSecret  = "cluster-prometheus-tenancy-datasource-secret"
	OTelCertManagerClusterRoleBinding         = "odh-observability-opentelemetry-cert-manager"
	OTelOperatorControllerDeployment          = "opentelemetry-operator-controller-manager"
	OTelOperatorWebhookDeployment             = "opentelemetry-operator-webhook"
)

// Constants for common test values.
const (
	DefaultRetention       = "5m"
	FormattedRetention     = "5m0s" // 5m in TempoStack format
	MetricsStorageSize     = "1Gi"
	MetricsRetention       = "1h"
	OtlpCustomExporter     = "otlp/custom"
	OtlpHttpCustomExporter = "otlphttp/custom"
	OtlpTempoExporter      = "otlp/tempo"
	MetricsCPURequest      = "100m"
	MetricsMemoryRequest   = "256Mi"
	// TracesStorage backend types for testing.
	TracesStorageBackendPV  = "pv"
	TracesStorageBackendS3  = "s3"
	TracesStorageBackendGCS = "gcs"
	TracesStorageSize1Gi    = "1Gi"

	// SeaweedFS constants for S3 backend testing.
	SeaweedFSPodName           = "seaweedfs"
	SeaweedFSServiceName       = "seaweedfs"
	SeaweedFSBucketCreatorName = "seaweedfs-bucket-creator"
	SeaweedFSBucketName        = "tempo-traces"
	SeaweedFSAccessKey         = "seaweedfs-test-key"
	SeaweedFSSecretKey         = "seaweedfs-test-secret"
	SeaweedFSImage             = "chrislusf/seaweedfs@sha256:08d516132314207d10c8e37cbffc1f32b147d870169688734cc61c6231625b62"

	// Fake GCS server constants for GCS backend testing.
	FakeGCSPodName           = "fake-gcs-server"
	FakeGCSServiceName       = "fake-gcs-server"
	FakeGCSBucketCreatorName = "fake-gcs-bucket-creator"
	FakeGCSBucketName        = "tempo-traces"
	FakeGCSImage             = "fsouza/fake-gcs-server@sha256:797ce226d62f947c009dc40246b30cfb456b8473d8241407f9d6f2c04e4d69ef"
	FakeGCSClientImage       = "curlimages/curl@sha256:58adaa4e8dca9c988bae2aba4ab3434a0bb2da16bbe3f92dec39ec7785166777"
	ExpectedKorrel8rImage    = "registry.redhat.io/cluster-observability-operator/korrel8r-rhel9" +
		"@sha256:e3ebab37597e15fc58b989e7f3cf70f5561e96723f4f409333e8b99540386c8a"
)

const (
	// SeaweedFSS3Port is the S3 API port for SeaweedFS.
	SeaweedFSS3Port int32 = 8333
	// SeaweedFSMasterPort is the master port for SeaweedFS.
	SeaweedFSMasterPort int32 = 9333
	// FakeGCSPort is the HTTP port for fake-gcs-server.
	FakeGCSPort int32 = 4443
)

// monitoringOwnerReferencesCondition is a reusable condition for validating owner references.
var monitoringOwnerReferencesCondition = And(
	jq.Match(`.metadata.ownerReferences | length == 1`),
	jq.Match(`.metadata.ownerReferences[0].kind == "%s"`, gvk.Monitoring.Kind),
	jq.Match(`.metadata.ownerReferences[0].name == "%s"`, MonitoringCRName),
)

type MonitoringTestCtx struct {
	*TestContext

	// expectedDefaultReplicas stores the expected replica count based on cluster size, 1 for single-node clusters, 2 for multi-node.
	expectedDefaultReplicas int
}

func monitoringTestSuite(t *testing.T) {
	t.Helper()

	// Initialize the test context to check platform early.
	tc, err := NewTestContext(t)
	require.NoError(t, err)

	// Monitoring is not supported on XKS/KinD as it depends on OpenShift-specific operators.
	tc.SkipIfXKSCluster(t)

	// The whole monitoring test-suite is part of Tier2 tests
	skipUnless(t, Tier2)

	// Independently determine the expected replica count from the cluster's
	// actual node topology rather than calling the production
	// cluster.IsSingleNodeCluster() helper.  This ensures the test oracle
	// does not mirror the code-under-test and can detect a broken SNO
	// detector.
	expectedReplicas := detectExpectedReplicas(t, tc)

	// Create an instance of test context.
	monitoringServiceCtx := MonitoringTestCtx{
		TestContext:             tc,
		expectedDefaultReplicas: expectedReplicas,
	}

	// Set per-operation timeout defaults for monitoring tests that involve complex operator
	// dependencies (OpenTelemetry, Tempo, etc.) that can take longer to reconcile.
	tc.DefaultResourceOpts = []ResourceOpts{
		WithEventuallyTimeout(tc.TestTimeouts.monitoringStackTimeout),
		WithEventuallyPollingInterval(tc.TestTimeouts.defaultEventuallyPollInterval),
	}

	// ========================================================================
	// Pre-requisite: Ensure required monitoring operators are installed (only if the dependant operators tests are enabled)
	// ========================================================================
	if testOpts.dependantOperatorsManagementTest {
		t.Run("Ensure required monitoring operators are installed", monitoringServiceCtx.ValidateMonitoringOperatorsInstallation)
	}

	// cert-manager is a prerequisite of the odh-observability chart. On a cluster
	// where those CRDs are absent the rest of this suite cannot deploy monitoring;
	// assert the degraded condition and stop instead of waiting out every resource.
	if !monitoringServiceCtx.certManagerPrerequisitePresent(t) {
		t.Run("Monitoring is not deployed without cert-manager", monitoringServiceCtx.ValidateMonitoringBlockedWithoutCertManager)
		return
	}

	monitoringServiceCtx.runBaseConfigurationTests(t)
	monitoringServiceCtx.runMetricsAndMonitoringStackTests(t)
	monitoringServiceCtx.runOpenTelemetryCollectorTests(t)
	monitoringServiceCtx.runTargetAllocatorTests(t)
	monitoringServiceCtx.runThanosQuerierTests(t)
	monitoringServiceCtx.runTracesWithPVBackendTests(t)
	monitoringServiceCtx.runTracesWithCloudStorageTests(t)
	monitoringServiceCtx.runPersesTests(t)
	monitoringServiceCtx.runAdvancedNetworkingRBACTests(t)

	monitoringServiceCtx.runWebhookTests(t)
	monitoringServiceCtx.runNegativeConditionsTests(t)

	// ========================================================================
	// Final Test: Complete Cleanup
	// Validates that monitoring can be fully disabled and resources removed
	// ========================================================================
	t.Run("Validate monitoring service disabled", monitoringServiceCtx.ValidateMonitoringServiceDisabled)
	t.Run("Validate MonitoringReady condition reflects disabled state on DSCI", monitoringServiceCtx.ValidateMonitoringReadyConditionDisabledOnDSCI)
}

func (tc *MonitoringTestCtx) runBaseConfigurationTests(t *testing.T) {
	t.Helper()
	// ========================================================================
	// Group 1: Base Configuration
	// Tests that validate basic Monitoring CR creation and default values
	// ========================================================================
	t.Run("Group 1: Base Configuration", func(t *testing.T) {
		// Ensure clean slate at the start of this group
		tc.ensureMonitoringCleanSlate(t, "")

		// Setup: Create basic Monitoring CR with managementState=Managed
		tc.setupBaseMonitoring(t)

		// Cleanup: Reset to Managed state (no metrics, no traces) at group end
		t.Cleanup(func() {
			tc.cleanupGroup(t, "")
		})

		t.Run("Auto creation of Monitoring CR", tc.ValidateMonitoringCRCreation)
		t.Run("Test MonitoringReady condition propagated to DSCI", tc.ValidateMonitoringReadyConditionOnDSCI)
		t.Run("Test Traces default content", tc.ValidateMonitoringCRDefaultTracesContent)
		t.Run("Test Korrel8r image env var injection", tc.ValidateKorrel8rImageEnvVarInjection)
		t.Run("Scope operator metrics COO access to monitoring namespace", tc.ValidateOperatorMetricsCOOAccess)
	})
}

func (tc *MonitoringTestCtx) ValidateOperatorMetricsCOOAccess(t *testing.T) {
	t.Helper()

	tc.EnsureResourceExists(WithMinimalObject(gvk.ServiceMonitor, types.NamespacedName{
		Namespace: tc.MonitoringNamespace,
		Name:      "odh-observability-metrics",
	}))

	deployment := &appsv1.Deployment{}
	require.NoError(t, tc.Client().Get(tc.Context(), types.NamespacedName{
		Namespace: tc.OperatorNamespace,
		Name:      tc.getControllerDeploymentName(),
	}, deployment))
	NewWithT(t).Eventually(func(g Gomega) {
		for _, namespace := range []string{tc.MonitoringNamespace, metav1.NamespaceSystem} {
			review := &authorizationv1.SubjectAccessReview{Spec: authorizationv1.SubjectAccessReviewSpec{
				User:   "system:serviceaccount:" + deployment.Namespace + ":" + deployment.Spec.Template.Spec.ServiceAccountName,
				Groups: []string{"system:serviceaccounts", "system:serviceaccounts:" + deployment.Namespace, "system:authenticated"},
				ResourceAttributes: &authorizationv1.ResourceAttributes{
					Group:       "authorization.observability.openshift.io",
					Resource:    "servicemonitors",
					Subresource: "bearertokenfile",
					Verb:        "create",
					Namespace:   namespace,
				},
			}}
			g.Expect(tc.Client().Create(tc.Context(), review)).To(Succeed())
			g.Expect(review.Status.Allowed).To(Equal(namespace == tc.MonitoringNamespace), "unexpected COO token-file authorization in %s", namespace)
		}
	}, tc.TestTimeouts.defaultEventuallyTimeout, tc.TestTimeouts.defaultEventuallyPollInterval).Should(Succeed())
}

// ValidateKorrel8rImageEnvVarInjection verifies that the Korrel8r image
// reference is forwarded to the observability Deployment.
func (tc *MonitoringTestCtx) ValidateKorrel8rImageEnvVarInjection(t *testing.T) {
	t.Helper()

	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Deployment, types.NamespacedName{
			Namespace: tc.AppsNamespace,
			Name:      ObservabilityDeploymentName,
		}),
		WithCondition(jq.Match(
			`.spec.template.spec.containers[] | select(.env != null) | .env[] | select(.name == "RELATED_IMAGE_KORREL8R_IMAGE") | .value == "%s"`,
			ExpectedKorrel8rImage,
		)),
		WithCustomErrorMsg("odh-observability Deployment should have the CSV-resolved Korrel8r image reference injected"),
	)
}

func (tc *MonitoringTestCtx) runMetricsAndMonitoringStackTests(t *testing.T) {
	t.Helper()
	// ========================================================================
	// Group 2: Metrics & MonitoringStack
	// Tests related to metrics configuration and MonitoringStack CR
	// ========================================================================
	t.Run("Group 2: Metrics & MonitoringStack", func(t *testing.T) {
		// Setup: Enable metrics configuration once for all tests in this group
		tc.setupMetrics(t)
		tc.restartOpenTelemetryOperatorAfterCertManagerRBAC(t)

		// Cleanup: Reset to Managed state at group end
		t.Cleanup(func() {
			tc.cleanupGroup(t, "")
		})

		t.Run("Test Metrics MonitoringStack CR Creation", tc.ValidateMonitoringStackCRMetricsWhenSet)
		t.Run("Test Metrics MonitoringStack CR Configuration", tc.ValidateMonitoringStackCRMetricsConfiguration)
		t.Run("Test Metrics Replicas Configuration", tc.ValidateMonitoringStackCRMetricsReplicasUpdate)
		t.Run("Test Prometheus rules lifecycle", tc.ValidatePrometheusRulesLifecycle)
		t.Run("Test Prometheus Self ServiceMonitor TLS Fix", tc.ValidatePrometheusSelfServiceMonitorTLSFix)
		t.Run("Test ownerReference and resourceVersion stability", tc.ValidateReconciliationStability)
	})
}

func (tc *MonitoringTestCtx) runOpenTelemetryCollectorTests(t *testing.T) {
	t.Helper()
	// ========================================================================
	// Group 3: OpenTelemetry Collector
	// Tests related to OpenTelemetry Collector configuration and deployment
	// ========================================================================
	t.Run("Group 3: OpenTelemetry Collector", func(t *testing.T) {
		// Setup: Enable metrics configuration for collector tests
		tc.setupMetrics(t)

		// Cleanup: Reset to Managed state at group end
		t.Cleanup(func() {
			tc.cleanupGroup(t, "")
		})

		t.Run("Test OpenTelemetry Collector Configurations", tc.ValidateOpenTelemetryCollectorConfigurations)
		t.Run("Test OpenTelemetry Collector replicas", tc.ValidateMonitoringCRCollectorReplicas)
		t.Run("Test Metrics TLS is always enabled for Prometheus exporter", tc.ValidateMetricsTLSAlwaysEnabled)
	})
}

func (tc *MonitoringTestCtx) runTargetAllocatorTests(t *testing.T) {
	t.Helper()
	// ========================================================================
	// Group 4: Target Allocator
	// Tests related to Target Allocator deployment and configuration
	// ========================================================================
	t.Run("Group 4: Target Allocator", func(t *testing.T) {
		// Ensure clean state from previous group without destroying the Monitoring CR.
		// cleanupGroup resets to Managed+noFeatures and removes Tempos, which is
		// sufficient isolation.
		tc.cleanupGroup(t, "")

		// Cleanup: Reset to Managed state at group end
		t.Cleanup(func() {
			tc.cleanupGroup(t, "")
		})

		// Subtest 1: Target Allocator without metrics
		t.Run("Test Target Allocator not deployed without metrics", tc.ValidateTargetAllocatorNotDeployedWithoutMetrics)

		// Subtest 2-5: Target Allocator with metrics
		t.Run("With Metrics", func(t *testing.T) {
			// Setup metrics for these tests
			tc.setupMetrics(t)

			t.Run("Test Target Allocator deployment with metrics", tc.ValidateTargetAllocatorDeploymentWithMetrics)
			t.Run("Test Target Allocator Service and ConfigMap", tc.ValidateTargetAllocatorServiceAndConfigMap)
			t.Run("Test Target Allocator lifecycle", tc.ValidateTargetAllocatorLifecycle)
			t.Run("Test Target Allocator RBAC configuration", tc.ValidateTargetAllocatorRBACConfiguration)
		})
	})
}

func (tc *MonitoringTestCtx) runThanosQuerierTests(t *testing.T) {
	t.Helper()
	// ========================================================================
	// Group 5: Thanos Querier
	// Tests related to Thanos Querier deployment
	// ========================================================================
	t.Run("Group 5: Thanos Querier", func(t *testing.T) {
		// Ensure clean state from previous group without destroying the Monitoring CR.
		tc.cleanupGroup(t, "")

		// Cleanup: Reset to Managed state at group end
		t.Cleanup(func() {
			tc.cleanupGroup(t, "")
		})

		// Subtest 1: Without metrics
		t.Run("Test ThanosQuerier not deployed without metrics", tc.ValidateThanosQuerierNotDeployedWithoutMetrics)

		// Subtest 2: With metrics
		t.Run("Test ThanosQuerier deployment with metrics", tc.ValidateThanosQuerierDeployment)

		// Subtest 3: NetworkPolicy allows Thanos Querier on gRPC port
		t.Run("Test Prometheus NetworkPolicy allows Thanos Querier on gRPC port", tc.ValidatePrometheusNetworkPolicyAllowsThanosQuerier)
	})
}

func (tc *MonitoringTestCtx) runTracesWithPVBackendTests(t *testing.T) {
	t.Helper()
	// ========================================================================
	// Group 6: Traces with PV Backend
	// Tests for TempoMonolithic CR creation with PV backend
	// ========================================================================
	t.Run("Group 6: Traces with PV Backend", func(t *testing.T) {
		// Cleanup: Reset and remove tempo resources at group end
		t.Cleanup(func() {
			tc.cleanupGroup(t, "")
		})

		t.Run("Test TempoMonolithic CR Creation with PV backend", tc.ValidateTempoMonolithicCRCreation)
		t.Run("Test Collector MLflow integration RBAC", tc.ValidateCollectorMLflowIntegrationRBAC)
		t.Run("Test Collector Tempo trace export RBAC", tc.ValidateCollectorTempoTraceExportRBAC)
	})
}

func (tc *MonitoringTestCtx) runTracesWithCloudStorageTests(t *testing.T) {
	t.Helper()
	// ========================================================================
	// Group 7: Traces with Cloud Storage (S3 & GCS)
	// Tests for TempoStack CR creation with cloud storage backends
	// ========================================================================
	t.Run("Group 7: Traces with Cloud Storage", func(t *testing.T) {
		// Cleanup: Reset and remove tempo resources at group end
		t.Cleanup(func() {
			tc.cleanupSeaweedFS(tc.MonitoringNamespace)
			tc.cleanupFakeGCS(tc.MonitoringNamespace)
			tc.cleanupGroup(t, "s3-secret")
			tc.cleanupGroup(t, "gcs-secret")
		})

		t.Run("Test TempoStack CR Creation with Cloud Storage", tc.ValidateTempoStackCRCreationWithCloudStorage)
		t.Run("Test Instrumentation CR Traces lifecycle", tc.ValidateInstrumentationCRTracesLifecycle)
		t.Run("Test Traces Exporters Reserved Name Validation", tc.ValidateTracesExportersReservedNameValidation)
	})
}

func (tc *MonitoringTestCtx) runPersesTests(t *testing.T) {
	t.Helper()
	// ========================================================================
	// Group 8: Perses
	// Tests related to Perses deployment, configuration, and datasources
	// ========================================================================
	t.Run("Group 8: Perses", func(t *testing.T) {
		// Cleanup: Reset at group end
		t.Cleanup(func() {
			tc.cleanupGroup(t, "")
		})

		// Subgroup 1: Perses Lifecycle
		t.Run("Perses Lifecycle", func(t *testing.T) {
			// Setup metrics for perses tests
			tc.setupMetrics(t)

			t.Run("Test Perses deployment when monitoring is managed", tc.ValidatePersesCRCreation)
			t.Run("Test Perses CR configuration", tc.ValidatePersesCRConfiguration)
			t.Run("Test Perses lifecycle", tc.ValidatePersesLifecycle)
			t.Run("Test Perses not deployed without metrics or traces", tc.ValidatePersesNotDeployedWithoutMetricsOrTraces)
			t.Run("Test Perses NetworkPolicy creation", tc.ValidatePersesNetworkPolicy)
		})

		// Subgroup 2: Perses Datasource with Traces
		t.Run("Perses Datasource with Traces", func(t *testing.T) {
			t.Run("Test Perses Datasource Creation with Traces", tc.ValidatePersesDatasourceCreationWithTraces)
			t.Run("Test Perses Datasource Configuration", tc.ValidatePersesDatasourceConfiguration)
			t.Run("Test PersesDatasource deployment with Prometheus", tc.ValidatePersesDatasourceWithPrometheus)
			t.Run("Test PersesDatasource lifecycle", tc.ValidatePersesDatasourceLifecycle)
		})

		// NOTE: Perses Datasource TLS with Cloud Backends is now validated within
		// Group 7's ValidateTempoStackCRCreationWithCloudStorage to share the TempoStack lifecycle.
	})
}

func (tc *MonitoringTestCtx) runAdvancedNetworkingRBACTests(t *testing.T) {
	t.Helper()
	// ========================================================================
	// Group 9: Advanced Networking/RBAC
	// Tests related to namespace restrictions, proxy authentication, and node metrics
	// ========================================================================
	t.Run("Group 9: Advanced Networking/RBAC", func(t *testing.T) {
		// Cleanup: Reset at group end
		t.Cleanup(func() {
			tc.cleanupGroup(t, "")
		})

		t.Run("Test Namespace Restricted Metrics Access", tc.ValidatePrometheusRestrictedResourceConfiguration)
		t.Run("Test Prometheus Secure Proxy Authentication", tc.ValidatePrometheusSecureProxyAuthentication)
		t.Run("Test Node Metrics Endpoint Deployment", tc.ValidateNodeMetricsEndpointDeployment)
		t.Run("Test Node Metrics Endpoint RBAC Configuration", tc.ValidateNodeMetricsEndpointRBACConfiguration)
	})
}

func (tc *MonitoringTestCtx) runWebhookTests(t *testing.T) {
	t.Helper()
	// ========================================================================
	// Webhook Tests (if enabled)
	// ========================================================================
	if testOpts.webhookTest {
		t.Run("Webhook Tests", func(t *testing.T) {
			t.Run("Setup monitoring admission components tests", tc.ValidateMonitoringWebhookTestsSetup)
			t.Run("Validate monitoring label value enforcement on namespace", tc.ValidateMonitoringLabelValueEnforcementOnNamespace)
			t.Run("Validate monitoring label value enforcement on monitors", tc.ValidateMonitoringLabelValueEnforcementOnMonitors)
			t.Run("Validate monitors creation with custom labels", tc.ValidateMonitorsCreationWithCustomLabels)
			t.Run("Validate monitors monitoring label injection", tc.ValidateMonitorLabelInjection)
			t.Run("Validate monitor label injection on UPDATE", tc.ValidateMonitorLabelInjectionOnUpdate)
			t.Run("Validate monitor label injection on UPDATE with custom labels", tc.ValidateMonitorLabelInjectionOnUpdateWithCustomLabels)
			t.Run("Validate webhook skips non-monitored namespace", tc.ValidateWebhookSkipsNonMonitoredNamespace)
			t.Run("Validate webhook skips explicitly opted-out namespace", tc.ValidateWebhookSkipsExplicitlyOptedOutNamespace)
			t.Run("Validate webhook respects user opt-out", tc.ValidateWebhookRespectsUserOptOut)
			t.Run("Validate webhook idempotency", tc.ValidateWebhookIdempotency)
			t.Run("Validate webhook does not inject when monitoring disabled", tc.ValidateWebhookSkipsWhenMonitoringDisabled)
		})
	}
}

func (tc *MonitoringTestCtx) runNegativeConditionsTests(t *testing.T) {
	t.Helper()
	// ========================================================================
	// Group 12: Negative Conditions
	// Tests the propagation of negative conditions when configurations are missing.
	// ========================================================================
	t.Run("Group 12: Negative Conditions", func(t *testing.T) {
		// Cleanup: Reset at group end
		t.Cleanup(func() {
			tc.cleanupGroup(t, "")
		})

		t.Run("Test monitoring metrics negative conditions", tc.ValidateMonitoringMetricsNegativeConditions)
		t.Run("Test monitoring traces negative conditions", tc.ValidateMonitoringTracesNegativeConditions)
		t.Run("Test monitoring alerting negative conditions", tc.ValidateMonitoringAlertingNegativeConditions)
		t.Run("Test monitoring perses negative conditions", tc.ValidateMonitoringPersesNegativeConditions)
		t.Run("Test monitoring node metrics negative conditions", tc.ValidateMonitoringNodeMetricsNegativeConditions)
		t.Run("Test monitoring opentelemetry negative conditions", tc.ValidateMonitoringOpenTelemetryNegativeConditions)
	})
}

// ValidateMonitoringOperatorsInstallation ensures the required monitoring operators are installed.
func (tc *MonitoringTestCtx) ValidateMonitoringOperatorsInstallation(t *testing.T) {
	t.Helper()

	// Define operators to be installed.
	operators := []Operator{
		{nn: types.NamespacedName{Name: observabilityOpName, Namespace: observabilityOpNamespace}, skipOperatorGroup: false, globalOperatorGroup: true, channel: defaultOperatorChannel},
		{nn: types.NamespacedName{Name: opentelemetryOpName, Namespace: opentelemetryOpNamespace}, skipOperatorGroup: false, globalOperatorGroup: true, channel: defaultOperatorChannel},
		{nn: types.NamespacedName{Name: tempoOpName, Namespace: tempoOpNamespace}, skipOperatorGroup: false, globalOperatorGroup: true, channel: defaultOperatorChannel},
	}

	tc.ensureOperatorsAreInstalled(t, operators)
}

// ValidateMonitoringCRCreation ensures that exactly one Monitoring CR exists and is eventually Ready.
func (tc *MonitoringTestCtx) ValidateMonitoringCRCreation(t *testing.T) {
	t.Helper()

	// Initial check: Monitoring CR should exist but might be Not Ready if no features are enabled
	tc.updateMonitoringConfig(withManagementState(operatorv1.Managed))

	tc.EnsureResourcesExist(
		WithMinimalObject(gvk.Monitoring, types.NamespacedName{Name: MonitoringCRName}),
		WithCondition(
			And(
				HaveLen(1),
				HaveEach(And(
					jq.Match(`any(.metadata.ownerReferences[]; .kind == "%s")`, gvk.DSCInitialization.Kind),
					jq.Match(`.status.conditions[] | select(.type == "%s") | .status == "%s"`, status.ConditionTypeProvisioningSucceeded, metav1.ConditionTrue),
					jq.Match(`.spec.namespace == "%s"`, tc.MonitoringNamespace),
					jq.Match(`.spec.metrics == null`),
				)),
			),
		),
		WithCustomErrorMsg("Monitoring CR should have expected namespace and null metrics"),
	)

	// Validate MontoringStack CR is not created
	tc.EnsureResourceDoesNotExist(
		WithMinimalObject(gvk.MonitoringStack, types.NamespacedName{Name: MonitoringStackName, Namespace: tc.MonitoringNamespace}),
	)

	// To reach Ready=True, we must enable at least one feature (e.g. metrics)
	tc.setupMetrics(t)

	tc.EnsureResourcesExist(
		WithMinimalObject(gvk.Monitoring, types.NamespacedName{Name: MonitoringCRName}),
		WithCondition(
			And(
				HaveLen(1),
				HaveEach(And(
					jq.Match(`.status.conditions[] | select(.type == "%s") | .status == "%s"`, status.ConditionTypeReady, metav1.ConditionTrue),
					jq.Match(`.status.conditions[] | select(.type == "%s") | .status == "%s"`, status.ConditionTypeProvisioningSucceeded, metav1.ConditionTrue),
				)),
			),
		),
	)
}

// certManagerPrerequisitePresent reports whether both cert-manager CRDs the
// monitoring module requires are installed.
func (tc *MonitoringTestCtx) certManagerPrerequisitePresent(t *testing.T) bool {
	t.Helper()

	hasIssuer, err := cluster.HasCRD(t.Context(), tc.Client(), gvk.CertManagerIssuer)
	require.NoError(t, err)
	hasCertificate, err := cluster.HasCRD(t.Context(), tc.Client(), gvk.CertManagerCertificate)
	require.NoError(t, err)
	return hasIssuer && hasCertificate
}

// ValidateMonitoringBlockedWithoutCertManager verifies a Managed DSCI reports
// the missing cert-manager prerequisite and does not create the observability
// Deployment that would mount a Secret cert-manager can never issue.
func (tc *MonitoringTestCtx) ValidateMonitoringBlockedWithoutCertManager(t *testing.T) {
	t.Helper()

	dsci := tc.FetchDSCInitialization()
	require.NotNil(t, dsci)
	previous := dsci.Spec.Monitoring.ManagementState
	t.Cleanup(func() {
		tc.updateMonitoringConfig(withManagementState(previous))
	})

	// A Deployment that predates this test is kept on purpose while cert-manager
	// is absent. Only an initial install must stay without one.
	existing := &appsv1.Deployment{}
	getErr := tc.Client().Get(t.Context(), types.NamespacedName{
		Namespace: tc.AppsNamespace,
		Name:      ObservabilityDeploymentName,
	}, existing)
	preexisting := getErr == nil
	if getErr != nil && !k8serr.IsNotFound(getErr) {
		require.NoError(t, getErr)
	}

	tc.updateMonitoringConfig(withManagementState(operatorv1.Managed))

	tc.EnsureResourceExists(
		WithMinimalObject(gvk.DSCInitialization, tc.DSCInitializationNamespacedName),
		WithCondition(And(
			jq.Match(`.status.conditions[] | select(.type == "%s") | .status == "%s"`, status.ConditionMonitoringReady, metav1.ConditionFalse),
			jq.Match(`.status.conditions[] | select(.type == "%s") | .reason == "%s"`, status.ConditionMonitoringReady, status.DependenciesNotReadyReason),
			jq.Match(`.status.conditions[] | select(.type == "%s") | .message | contains("cert-manager")`, status.ConditionMonitoringReady),
		)),
		WithCustomErrorMsg("DSCI should report MonitoringReady=False/DependenciesNotReady when cert-manager CRDs are absent"),
	)
	if preexisting {
		return
	}
	tc.EnsureResourceGone(
		WithMinimalObject(gvk.Deployment, types.NamespacedName{
			Namespace: tc.AppsNamespace,
			Name:      ObservabilityDeploymentName,
		}),
		WithCustomErrorMsg("odh-observability Deployment must not be created when cert-manager CRDs are absent"),
	)
}

// ValidateMonitoringReadyConditionOnDSCI verifies that mirrored conditions
// are propagated to DSCI status when monitoring is Managed and the Monitoring CR is ready.
func (tc *MonitoringTestCtx) ValidateMonitoringReadyConditionOnDSCI(t *testing.T) {
	t.Helper()

	tc.EnsureResourceExists(
		WithMinimalObject(gvk.DSCInitialization, tc.DSCInitializationNamespacedName),
		WithCondition(And(
			jq.Match(`.status.phase == "%s"`, status.PhaseReady),
			// Mirrored conditions from Monitoring CR
			jq.Match(`.status.conditions[] | select(.type == "%s") | .status == "%s"`, status.ConditionTypeReady, metav1.ConditionTrue),
			jq.Match(`.status.conditions[] | select(.type == "%s") | .status == "%s"`, status.ConditionTypeProvisioningSucceeded, metav1.ConditionTrue),
			jq.Match(`.status.conditions[] | select(.type == "%s") | .status == "%s"`, status.ConditionMonitoringDependenciesReady, metav1.ConditionTrue),
			jq.Match(`.status.conditions[] | select(.type == "%s") | .reason == "%s"`, status.ConditionMonitoringDependenciesReady, status.AvailableReason),
			// Base condition
			jq.Match(`.status.conditions[] | select(.type == "%s") | .status == "%s"`, status.ConditionMonitoringReady, metav1.ConditionTrue),
			jq.Match(`.status.conditions[] | select(.type == "%s") | .reason == "%s"`, status.ConditionMonitoringReady, status.ReadyReason),
		)),
		WithCustomErrorMsg(
			"DSCI should mirror Ready=True, ProvisioningSucceeded=True, and MonitoringDependenciesReady=True "+
				"plus MonitoringReady=True when monitoring is Managed and the Monitoring CR is ready",
		),
	)
}

// ValidateMonitoringReadyConditionDisabledOnDSCI verifies that the MonitoringReady condition
// is set to False on DSCI when monitoring is disabled (Removed).
func (tc *MonitoringTestCtx) ValidateMonitoringReadyConditionDisabledOnDSCI(t *testing.T) {
	t.Helper()

	tc.EnsureResourceExists(
		WithMinimalObject(gvk.DSCInitialization, tc.DSCInitializationNamespacedName),
		WithCondition(And(
			jq.Match(`.status.phase == "%s"`, status.PhaseReady),
			jq.Match(`.status.conditions[] | select(.type == "%s") | .status == "%s"`, status.ConditionMonitoringReady, metav1.ConditionFalse),
			jq.Match(`.status.conditions[] | select(.type == "%s") | .reason == "%s"`, status.ConditionMonitoringReady, status.RemovedReason),
		)),
		WithCustomErrorMsg("DSCI should have MonitoringReady=False with reason Removed when monitoring is disabled"),
	)
}

// ValidateMonitoringStackCRMetricsWhenSet validates that MonitoringStack CR is created with correct metrics configuration when metrics are set in DSCI.
func (tc *MonitoringTestCtx) ValidateMonitoringStackCRMetricsWhenSet(t *testing.T) {
	t.Helper()

	// Update DSCI to set metrics - ensure managementState remains Managed
	tc.updateMonitoringConfig(
		withManagementState(operatorv1.Managed),
		tc.withMetricsConfig(),
	)

	// Wait for the Monitoring resource to be updated by DSCInitialization controller
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Monitoring, types.NamespacedName{Name: MonitoringCRName}),
		WithCondition(jq.Match(`.spec.metrics != null`)),
		WithCustomErrorMsg("Monitoring resource should be updated with metrics configuration by DSCInitialization controller"),
	)

	// ensure the MonitoringStack CR is created (status conditions are set by external monitoring operator)
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.MonitoringStack, types.NamespacedName{Name: MonitoringStackName, Namespace: tc.MonitoringNamespace}),
		WithCondition(jq.Match(`.status.conditions[] | select(.type == "%s") | .status == "%s"`, status.ConditionTypeAvailable, metav1.ConditionTrue)),
	)
}

// ValidateMonitoringStackCRMetricsConfiguration verifies that MonitoringStack CR contains the correct metrics storage size, retention, and resource limits.
func (tc *MonitoringTestCtx) ValidateMonitoringStackCRMetricsConfiguration(t *testing.T) {
	t.Helper()

	// Use EnsureResourceExists with jq matchers for cleaner validation
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.MonitoringStack, types.NamespacedName{Name: MonitoringStackName, Namespace: tc.MonitoringNamespace}),
		WithCondition(And(
			// Validate storage size is set to MetricsStorageSize
			jq.Match(`.spec.prometheusConfig.persistentVolumeClaim.resources.requests.storage == "%s"`, MetricsStorageSize),
			// Validate storage retention is set to MetricsRetention
			jq.Match(`.spec.retention == "%s"`, MetricsRetention),
			// Validate CPU request is set to MetricsCPURequest
			jq.Match(`.spec.resources.requests.cpu == "%s"`, MetricsCPURequest),
			// Validate memory request is set to MetricsMemoryRequest
			jq.Match(`.spec.resources.requests.memory == "%s"`, MetricsMemoryRequest),
			// Validate replicas is set to the cluster-appropriate default value (1 for SNO, 2 for multi-node)
			jq.Match(`.spec.prometheusConfig.replicas == %d`, tc.expectedDefaultReplicas),
			// Validate owner references
			monitoringOwnerReferencesCondition,
		)),
		WithCustomErrorMsg("MonitoringStack '%s' configuration validation failed", MonitoringStackName),
	)
}

// ValidateMonitoringStackCRMetricsReplicasUpdate tests that MonitoringStack CR replicas are updated correctly when metrics replicas are changed.
func (tc *MonitoringTestCtx) ValidateMonitoringStackCRMetricsReplicasUpdate(t *testing.T) {
	t.Helper()

	// Update DSCI to set replicas to 1 (must include either storage or resources due to CEL validation rule)
	replicasTransforms := append(
		[]testf.TransformFn{
			testf.Transform(`.spec.monitoring.metrics.storage.size = "%s"`, MetricsStorageSize),
			testf.Transform(`.spec.monitoring.metrics.storage.retention = "%s"`, MetricsRetention),
		},
		withMetricsReplicas(1),
	)
	tc.updateMonitoringConfig(replicasTransforms...)
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.MonitoringStack, types.NamespacedName{Name: MonitoringStackName, Namespace: tc.MonitoringNamespace}),
		WithCondition(And(
			// Validate storage size is still the same value
			jq.Match(`.spec.prometheusConfig.persistentVolumeClaim.resources.requests.storage == "%s"`, MetricsStorageSize),
			// Validate replicas is set to 1 when it is updated in DSCI
			jq.Match(`.spec.prometheusConfig.replicas == %d`, 1),
		)),
		WithCustomErrorMsg("MonitoringStack '%s' configuration validation failed", MonitoringStackName),
	)
}

// ValidateOpenTelemetryCollectorConfigurations consolidates all OpenTelemetry Collector configuration tests.
func (tc *MonitoringTestCtx) ValidateOpenTelemetryCollectorConfigurations(t *testing.T) {
	t.Helper()

	testCases := []struct {
		name                string
		transforms          []testf.TransformFn
		monitoringCondition gTypes.GomegaMatcher
		validation          gTypes.GomegaMatcher
	}{
		{
			name: "Basic Traces Configuration",
			transforms: []testf.TransformFn{
				withManagementState(operatorv1.Managed),
				withMonitoringTraces(TracesStorageBackendPV, "", "", DefaultRetention),
			},
			monitoringCondition: jq.Match(`.spec.traces != null`),
			validation:          jq.Match(`.spec.config.service.pipelines | has("traces")`),
		},
		{
			name: "Trace Ingestion always uses TLS via gateway",
			transforms: []testf.TransformFn{
				withManagementState(operatorv1.Managed),
				withMonitoringTraces(TracesStorageBackendPV, "", "", DefaultRetention),
			},
			monitoringCondition: jq.Match(`.spec.traces != null`),
			validation: jq.Match(`
				(.spec.config.exporters."otlp/tempo".tls.ca_file == "/var/run/secrets/kubernetes.io/serviceaccount/service-ca.crt") and
				(.spec.config.exporters."otlp/tempo".auth.authenticator == "bearertokenauth")
			`),
		},
		{
			name: "Custom Metrics Exporters",
			transforms: []testf.TransformFn{
				withManagementState(operatorv1.Managed),
				tc.withMetricsConfig(),
				withCustomMetricsExporters(),
			},
			monitoringCondition: jq.Match(`.spec.metrics != null`),
			validation: jq.Match(`
				(.spec.config.exporters | has("prometheus") and has("debug") and has("%s")) and
				(.spec.config.service.pipelines."metrics/scrape".exporters | length == 3 and contains(["prometheus", "debug", "%s"])) and
				(.spec.config.service.pipelines."metrics/otlp".exporters | length == 3 and contains(["prometheus", "debug", "%s"]))
			`, OtlpCustomExporter, OtlpCustomExporter, OtlpCustomExporter),
		},
		{
			name: "Custom Traces Exporters",
			transforms: []testf.TransformFn{
				withManagementState(operatorv1.Managed),
				withMonitoringTraces(TracesStorageBackendPV, "", "", ""),
				withCustomTracesExporters(),
			},
			monitoringCondition: jq.Match(`.spec.traces != null`),
			validation: jq.Match(`
					(.spec.config.exporters | has("debug") and has("%s") and has("%s")) and
					(.spec.config.service.pipelines.traces.exporters | contains(["debug", "%s", "%s"]))
				`, OtlpHttpCustomExporter, OtlpTempoExporter, OtlpHttpCustomExporter, OtlpTempoExporter),
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Helper()
			t.Cleanup(tc.resetMonitoringConfigToManaged)

			// Setup configuration first
			tc.updateMonitoringConfig(testCase.transforms...)

			// Wait for the monitoring service to process the configuration.
			// The monitoringCondition ensures the Monitoring CR spec reflects the
			// current config (e.g. traces/metrics present), preventing stale Ready
			// status from a previous reconciliation from satisfying this check.
			monitoringReadyCondition := And(
				jq.Match(`.status.conditions[] | select(.type == "%s") | .status == "%s"`, status.ConditionTypeReady, metav1.ConditionTrue),
				testCase.monitoringCondition,
			)

			tc.EnsureResourceExists(
				WithMinimalObject(gvk.Monitoring, types.NamespacedName{Name: MonitoringCRName}),
				WithCondition(monitoringReadyCondition),
				WithCustomErrorMsg("Monitoring service should be ready with expected configuration before validating OpenTelemetry Collector"),
			)

			// Ensure OpenTelemetry Collector is ready after configuration is applied
			tc.ensureOpenTelemetryCollectorReady(t)

			// Validate configuration
			tc.EnsureResourceExists(
				WithMinimalObject(gvk.OpenTelemetryCollector, types.NamespacedName{
					Name:      OpenTelemetryCollectorName,
					Namespace: tc.MonitoringNamespace,
				}),
				WithCondition(testCase.validation),
			)

			// Universal cleanup to prevent state contamination between tests
		})
	}
}

// ValidateMetricsTLSAlwaysEnabled validates that TLS is always enabled for the OpenTelemetry Collector Prometheus exporter.
func (tc *MonitoringTestCtx) ValidateMetricsTLSAlwaysEnabled(t *testing.T) {
	t.Helper()

	tc.updateMonitoringConfig(
		withManagementState(operatorv1.Managed),
		tc.withMetricsConfig(),
	)

	tc.ensureOpenTelemetryCollectorReady(t)

	// Validate TLS Service for Prometheus exporter exists with service-ca annotation
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Service, types.NamespacedName{
			Name:      "data-science-collector-prometheus",
			Namespace: tc.MonitoringNamespace,
		}),
		WithCondition(And(
			jq.Match(`.metadata.annotations."service.beta.openshift.io/serving-cert-secret-name" == "data-science-collector-tls"`),
			jq.Match(`.spec.ports[0].name == "prometheus"`),
			jq.Match(`.spec.ports[0].port == 8889`),
		)),
		WithCustomErrorMsg("TLS Service for Prometheus exporter should exist with service-ca annotation"),
	)

	// Validate TLS Secret is created by service-ca
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Secret, types.NamespacedName{
			Name:      "data-science-collector-tls",
			Namespace: tc.MonitoringNamespace,
		}),
		WithCondition(And(
			jq.Match(`.type == "kubernetes.io/tls"`),
			jq.Match(`.data."tls.crt" != null`),
			jq.Match(`.data."tls.key" != null`),
		)),
		WithCustomErrorMsg("TLS Secret should be created by service-ca with certificate and key"),
	)

	// Validate OpenTelemetryCollector has TLS configuration for Prometheus exporter
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.OpenTelemetryCollector, types.NamespacedName{
			Name:      OpenTelemetryCollectorName,
			Namespace: tc.MonitoringNamespace,
		}),
		WithCondition(And(
			jq.Match(`.spec.config.exporters.prometheus.tls.cert_file == "/etc/otel-collector/tls/tls.crt"`),
			jq.Match(`.spec.config.exporters.prometheus.tls.key_file == "/etc/otel-collector/tls/tls.key"`),
			jq.Match(`.spec.volumes[] | select(.name == "tls-certs") | .secret.secretName == "data-science-collector-tls"`),
		)),
		WithCustomErrorMsg("OpenTelemetryCollector should have TLS configured for Prometheus exporter"),
	)

	// Validate ServiceMonitor for Prometheus exporter uses HTTPS
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.ServiceMonitor, types.NamespacedName{
			Name:      "data-science-prometheus-monitor",
			Namespace: tc.MonitoringNamespace,
		}),
		WithCondition(And(
			jq.Match(`.spec.endpoints[0].scheme == "https"`),
			jq.Match(`.spec.endpoints[0].tlsConfig.serverName == "data-science-collector-prometheus.%s.svc"`, tc.MonitoringNamespace),
		)),
		WithCustomErrorMsg("ServiceMonitor should always use HTTPS to scrape Prometheus exporter"),
	)
}

func (tc *MonitoringTestCtx) ValidateMonitoringCRCollectorReplicas(t *testing.T) {
	t.Helper()

	defaultReplicas := tc.expectedDefaultReplicas
	testReplicas := defaultReplicas + 1 // Test with one more replica than default

	// Setup monitoring configuration to allow collectorReplicas testing
	tc.updateMonitoringConfig(
		withManagementState(operatorv1.Managed),
		tc.withMetricsConfig(),
	)

	monitoringCR := WithMinimalObject(gvk.Monitoring, types.NamespacedName{Name: MonitoringCRName})

	// Validate default collectorReplicas value
	tc.EnsureResourceExists(
		monitoringCR,
		WithCondition(jq.Match(`.spec.collectorReplicas == %d`, defaultReplicas)),
		WithCustomErrorMsg("CollectorReplicas should be set to the default value of %d", defaultReplicas),
	)

	// Update collectorReplicas to test value
	tc.updateMonitoringConfig(testf.Transform(`.spec.monitoring.collectorReplicas = %d`, testReplicas))

	// Validate collectorReplicas was updated by DSCInitialization controller
	tc.EnsureResourceExists(
		monitoringCR,
		WithCondition(jq.Match(`.spec.collectorReplicas == %d`, testReplicas)),
		WithCustomErrorMsg("CollectorReplicas should be updated to %d by DSCInitialization controller", testReplicas),
	)
}

// ValidateMonitoringCRDefaultTracesContent validates that traces stanza is omitted by default.
func (tc *MonitoringTestCtx) ValidateMonitoringCRDefaultTracesContent(t *testing.T) {
	t.Helper()

	// Ensure monitoring is enabled (might have been disabled by previous test)
	tc.updateMonitoringConfig(withManagementState(operatorv1.Managed))

	// Wait for the Monitoring resource to be created/updated and validate traces content
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Monitoring, types.NamespacedName{Name: MonitoringCRName}),
		WithCondition(And(
			jq.Match(`.status.conditions[] | select(.type == "%s") | .status == "%s"`, status.ConditionTypeReady, metav1.ConditionTrue),
			jq.Match(`.spec.traces == null`),
		)),
		WithCustomErrorMsg("Expected traces stanza to be omitted by default"),
	)
}

// ValidateTempoMonolithicCRCreation tests creation of TempoMonolithic CR with PV backend and custom retention.
func (tc *MonitoringTestCtx) ValidateTempoMonolithicCRCreation(t *testing.T) {
	t.Helper()

	// Update DSCI to set traces with PV backend
	tc.updateMonitoringConfig(
		withManagementState(operatorv1.Managed),
		withMonitoringTraces(TracesStorageBackendPV, "", TracesStorageSize1Gi, DefaultRetention),
	)

	// Wait for the Monitoring resource to be updated by DSCInitialization controller.
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Monitoring, types.NamespacedName{Name: MonitoringCRName}),
		WithCondition(jq.Match(`.status.conditions[] | select(.type == "%s") | .status == "%s"`, status.ConditionTypeReady, metav1.ConditionTrue)),
		WithCondition(jq.Match(`.spec.traces != null`)),
		WithCustomErrorMsg("Monitoring resource should be updated with traces configuration by DSCInitialization controller"),
	)

	// Ensure the TempoMonolithic CR is created by the controller (status conditions are set by external tempo operator).
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.TempoMonolithic, types.NamespacedName{Name: TempoMonolithicName, Namespace: tc.MonitoringNamespace}),
		WithCondition(
			And(
				// Validate it's ready
				jq.Match(`.status.conditions[] | select(.type == "%s") | .status == "%s"`, status.ConditionTypeReady, metav1.ConditionTrue),
				// Validate the storage size
				jq.Match(`.spec.storage.traces.size == "%s"`, TracesStorageSize1Gi),
				// Validate the backend is set to pv
				jq.Match(`.spec.storage.traces.backend == "pv"`),
				// Validate retention is set to DefaultRetention (formatted as "%s")
				jq.Match(`.spec.extraConfig.tempo.compactor.compaction.block_retention == "%s"`, FormattedRetention),
			),
		),
		WithCustomErrorMsg("TempoMonolithic CR should be created by controller when traces are configured"),
	)
}

// ValidateTempoStackCRCreationWithCloudStorage tests creation of TempoStack CR with cloud storage backends.
func (tc *MonitoringTestCtx) ValidateTempoStackCRCreationWithCloudStorage(t *testing.T) {
	t.Helper()

	testCases := []struct {
		name                string
		backend             string
		monitoringCondition gTypes.GomegaMatcher
		monitoringErrorMsg  string
	}{
		{
			name:                "S3 backend",
			backend:             TracesStorageBackendS3,
			monitoringCondition: jq.Match(`.spec.traces != null`),
			monitoringErrorMsg:  "Monitoring resource should be updated with traces configuration by DSCInitialization controller",
		},
		{
			name:                "GCS backend",
			backend:             TracesStorageBackendGCS,
			monitoringCondition: jq.Match(`.spec.traces.storage.backend == "%s"`, TracesStorageBackendGCS),
			monitoringErrorMsg:  "Monitoring resource should be updated with GCS traces configuration by DSCInitialization controller",
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			tc.validateTempoStackCreationAndPersesTLS(
				t,
				testCase.backend,
				testCase.monitoringCondition,
				testCase.monitoringErrorMsg,
			)
		})
	}
}

func (tc *MonitoringTestCtx) ValidateInstrumentationCRTracesLifecycle(t *testing.T) {
	t.Helper()

	// Step 1: Configure traces in DSCInitialization
	tc.updateMonitoringConfig(
		withManagementState(operatorv1.Managed),
		withMonitoringTraces(TracesStorageBackendPV, "", "", DefaultRetention),
	)

	// Step 2: Wait for Monitoring resource to be updated
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Monitoring, types.NamespacedName{Name: MonitoringCRName}),
		WithCondition(
			And(
				jq.Match(`.spec.traces != null`),
				jq.Match(`.spec.traces.storage.retention == "%s"`, FormattedRetention),
			),
		),
		WithCustomErrorMsg("Monitoring resource should be updated with traces configuration by DSCInitialization controller"),
	)

	// Step 3: Wait for Instrumentation CR to be created and fully configured
	expectedEndpoint := fmt.Sprintf("https://%s.%s.svc.cluster.local:4317", OpenTelemetryCollectorHeadlessServiceName, tc.MonitoringNamespace)

	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Instrumentation, types.NamespacedName{Name: InstrumentationName, Namespace: tc.MonitoringNamespace}),
		WithCondition(And(
			// Resource exists and is ready
			jq.Match(`.spec != null`),
			jq.Match(`.metadata.generation >= 1`),
			// Configuration is correct
			jq.Match(`
			(.spec.exporter.endpoint == "%s") and
			(.spec.exporter.tls.ca_file == "/var/run/secrets/kubernetes.io/serviceaccount/service-ca.crt") and
			(.spec.sampler.type == "traceidratio") and
			(.spec.sampler.argument == "0.1")
		`, expectedEndpoint),
			// Owner references are correct
			monitoringOwnerReferencesCondition,
		)),
		WithCustomErrorMsg("Instrumentation CR should be created with correct configuration and owner references"),
	)
}

func (tc *MonitoringTestCtx) ValidateTracesExportersReservedNameValidation(t *testing.T) {
	t.Helper()

	// Attempt to set traces configuration with a reserved exporter name
	tc.updateMonitoringConfig(
		withManagementState(operatorv1.Managed),
		withMonitoringTraces(TracesStorageBackendPV, "", "", ""), // Basic traces setup
		withReservedTracesExporter(),
	)

	// Validate that the Monitoring resource reports an error condition due to reserved name
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Monitoring, types.NamespacedName{Name: "default-monitoring"}),
		WithCondition(
			And(
				jq.Match(`.status.conditions[] | select(.type == "%s") | .status == "%s"`, status.ConditionTypeProvisioningSucceeded, metav1.ConditionFalse),
				jq.Match(`.status.conditions[] | select(.type == "%s") | .message | contains("reserved")`, status.ConditionTypeProvisioningSucceeded),
			),
		),
	)
}

// ValidatePrometheusRulesLifecycle validates that operator Prometheus rules are created when alerting is enabled and deleted when monitoring is disabled.
func (tc *MonitoringTestCtx) ValidatePrometheusRulesLifecycle(t *testing.T) {
	t.Helper()

	tc.updateMonitoringConfig(
		withManagementState(operatorv1.Managed),
		tc.withMetricsConfig(),
		withEmptyAlerting(),
	)

	tc.EnsureResourceExists(WithMinimalObject(gvk.PrometheusRule, types.NamespacedName{Name: "operator-prometheusrules", Namespace: tc.MonitoringNamespace}))

	tc.resetMonitoringConfigToRemoved()

	tc.EnsureResourceGone(WithMinimalObject(gvk.PrometheusRule, types.NamespacedName{Name: "operator-prometheusrules", Namespace: tc.MonitoringNamespace}))

	tc.updateMonitoringConfig(withNoAlerting())
}

func (tc *MonitoringTestCtx) ValidatePersesCRCreation(t *testing.T) {
	t.Helper()

	tc.updateMonitoringConfig(
		withManagementState(operatorv1.Managed),
		tc.withMetricsConfig(),
	)

	// Wait for the Monitoring CR to confirm Perses is available.
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Monitoring, types.NamespacedName{Name: MonitoringCRName}),
		WithCondition(And(
			jq.Match(`.spec.metrics != null`),
			jq.Match(`.status.conditions[] | select(.type == "%s") | .status == "%s"`, status.ConditionTypeReady, metav1.ConditionTrue),
			jq.Match(`.status.conditions[] | select(.type == "%s") | .status == "%s"`, status.ConditionPersesAvailable, metav1.ConditionTrue),
		)),
		WithCustomErrorMsg("Monitoring CR should be ready with Perses available before validating Perses CR"),
	)

	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Perses, types.NamespacedName{Name: PersesName, Namespace: tc.MonitoringNamespace}),
		WithCondition(And(
			monitoringOwnerReferencesCondition,
			jq.Match(`.spec.containerPort == 8080`),
			jq.Match(`.spec.config.database.file.folder == "/perses"`),
			jq.Match(`.spec.config.database.file.extension == "yaml"`),
		)),
		WithCustomErrorMsg("Perses CR should be created with correct configuration when monitoring is managed"),
	)
}

func (tc *MonitoringTestCtx) ValidatePersesCRConfiguration(t *testing.T) {
	t.Helper()

	// Ensure monitoring is configured with metrics to make this test self-sufficient.
	tc.updateMonitoringConfig(
		withManagementState(operatorv1.Managed),
		tc.withMetricsConfig(),
	)

	// Wait for the Monitoring CR to confirm Perses is available with current config.
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Monitoring, types.NamespacedName{Name: MonitoringCRName}),
		WithCondition(And(
			jq.Match(`.spec.metrics != null`),
			jq.Match(`.status.conditions[] | select(.type == "%s") | .status == "%s"`, status.ConditionTypeReady, metav1.ConditionTrue),
			jq.Match(`.status.conditions[] | select(.type == "%s") | .status == "%s"`, status.ConditionPersesAvailable, metav1.ConditionTrue),
		)),
		WithCustomErrorMsg("Monitoring CR should be ready with Perses available before validating configuration"),
	)

	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Perses, types.NamespacedName{Name: PersesName, Namespace: tc.MonitoringNamespace}),
		WithCondition(And(
			jq.Match(`.spec.containerPort == 8080`),
			jq.Match(`.spec.config.database.file != null`),
			jq.Match(`(.apiVersion | contains("v1alpha1") | not) or .spec.storage.size == "1Gi"`),
			jq.Match(`.metadata.labels["platform.opendatahub.io/part-of"] == "monitoring"`),
		)),
		WithCustomErrorMsg("Perses CR configuration validation failed"),
	)

	tc.EnsureResourceExists(
		WithMinimalObject(gvk.StatefulSet, types.NamespacedName{Name: PersesName, Namespace: tc.MonitoringNamespace}),
		WithCondition(And(
			jq.Match(`.spec.replicas == 1`),
			jq.Match(`.spec.template.spec.containers[0].ports[0].containerPort == 8080`),
			jq.Match(`.spec.volumeClaimTemplates[0].spec.resources.requests.storage == "1Gi"`),
		)),
		WithCustomErrorMsg("Perses StatefulSet should be created by perses-operator with correct configuration"),
	)

	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Pod, types.NamespacedName{Name: PersesName + "-0", Namespace: tc.MonitoringNamespace}),
		WithCondition(And(
			jq.Match(`.status.phase == "Running"`),
			jq.Match(`.status.conditions[] | select(.type == "Ready") | .status == "True"`),
		)),
		WithCustomErrorMsg("Perses pod should be running and ready"),
	)
}

func (tc *MonitoringTestCtx) ValidatePersesLifecycle(t *testing.T) {
	t.Helper()

	tc.updateMonitoringConfig(
		withManagementState(operatorv1.Managed),
		tc.withMetricsConfig(),
	)

	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Perses, types.NamespacedName{Name: PersesName, Namespace: tc.MonitoringNamespace}),
		WithCondition(jq.Match(`.metadata.name == "%s"`, PersesName)),
		WithCustomErrorMsg("Perses CR should exist when monitoring is managed"),
	)

	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Monitoring, types.NamespacedName{Name: MonitoringCRName}),
		WithCondition(
			jq.Match(`.status.conditions[] | select(.type == "%s") | .status == "%s"`, status.ConditionPersesAvailable, metav1.ConditionTrue),
		),
		WithCustomErrorMsg("Monitoring CR should have PersesAvailable condition set to True"),
	)

	// Disable monitoring and verify Perses cleanup
	tc.resetMonitoringConfigToRemoved()

	tc.EnsureResourceGone(
		WithMinimalObject(gvk.Perses, types.NamespacedName{Name: PersesName, Namespace: tc.MonitoringNamespace}),
	)

	tc.EnsureResourceGone(
		WithMinimalObject(gvk.StatefulSet, types.NamespacedName{Name: PersesName, Namespace: tc.MonitoringNamespace}),
	)

	// Re-enable monitoring to verify Perses is recreated
	tc.updateMonitoringConfig(
		withManagementState(operatorv1.Managed),
		tc.withMetricsConfig(),
	)

	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Perses, types.NamespacedName{Name: PersesName, Namespace: tc.MonitoringNamespace}),
		WithCondition(jq.Match(`.metadata.name == "%s"`, PersesName)),
		WithCustomErrorMsg("Perses CR should be recreated when monitoring is re-enabled"),
	)
}

func (tc *MonitoringTestCtx) ValidatePersesNotDeployedWithoutMetricsOrTraces(t *testing.T) {
	t.Helper()
	t.Cleanup(tc.resetMonitoringConfigToManaged)

	tc.updateMonitoringConfig(
		withManagementState(operatorv1.Managed),
		withNoMetrics(),
		withNoTraces(),
	)

	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Monitoring, types.NamespacedName{Name: MonitoringCRName}),
		WithCondition(And(
			jq.Match(`.spec.metrics == null`),
			jq.Match(`.spec.traces == null`),
			jq.Match(`.status.conditions[] | select(.type == "%s") | .status == "%s"`, status.ConditionTypeReady, metav1.ConditionTrue),
		)),
		WithCustomErrorMsg("Monitoring resource should be created without metrics or traces configuration"),
	)

	// Validate that Perses condition is False with reason indicating no data sources
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Monitoring, types.NamespacedName{Name: MonitoringCRName}),
		WithCondition(jq.Match(
			`[.status.conditions[] | select(.type=="%s" and .status=="False")] | length==1`,
			status.ConditionPersesAvailable,
		)),
		WithCustomErrorMsg("Perses condition should be False when neither metrics nor traces are configured"),
	)

	tc.EnsureResourceGone(
		WithMinimalObject(gvk.Perses, types.NamespacedName{Name: PersesName, Namespace: tc.MonitoringNamespace}),
	)
}

func (tc *MonitoringTestCtx) ValidatePersesNetworkPolicy(t *testing.T) {
	t.Helper()

	tc.updateMonitoringConfig(
		withManagementState(operatorv1.Managed),
		tc.withMetricsConfig(),
	)

	tc.EnsureResourceExists(
		WithMinimalObject(gvk.NetworkPolicy, types.NamespacedName{Name: "perses-operator-access", Namespace: tc.MonitoringNamespace}),
		WithCondition(And(
			jq.Match(`.metadata.labels["platform.opendatahub.io/part-of"] == "monitoring"`),
			jq.Match(`.spec.podSelector.matchLabels["app.kubernetes.io/managed-by"] == "perses-operator"`),
			jq.Match(`.spec.policyTypes[0] == "Ingress"`),
			jq.Match(`.spec.ingress[0].from[0].namespaceSelector.matchLabels["kubernetes.io/metadata.name"] == "openshift-cluster-observability-operator"`),
			jq.Match(`.spec.ingress[0].from[0].podSelector.matchLabels["app.kubernetes.io/name"] == "perses-operator"`),
			jq.Match(`.spec.ingress[0].ports[0].protocol == "TCP"`),
			jq.Match(`.spec.ingress[0].ports[0].port == 8080`),
		)),
		WithCustomErrorMsg("Perses NetworkPolicy should be created with correct configuration allowing perses-operator access"),
	)
}

// ValidatePersesDatasourceWithPrometheus validates that Prometheus datasource is created when both Perses and MonitoringStack are deployed.
func (tc *MonitoringTestCtx) ValidatePersesDatasourceWithPrometheus(t *testing.T) {
	t.Helper()

	// Enable monitoring with metrics configuration to deploy both Perses and Prometheus
	tc.updateMonitoringConfig(
		withManagementState(operatorv1.Managed),
		tc.withMetricsConfig(),
	)

	// Wait for Monitoring CR to be ready with both Perses and Prometheus
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Monitoring, types.NamespacedName{Name: MonitoringCRName}),
		WithCondition(And(
			jq.Match(`.status.conditions[] | select(.type == "%s") | .status == "%s"`, status.ConditionPersesAvailable, metav1.ConditionTrue),
			jq.Match(`.status.conditions[] | select(.type == "%s") | .status == "%s"`, status.ConditionMonitoringStackAvailable, metav1.ConditionTrue),
			jq.Match(`.status.conditions[] | select(.type == "%s") | .status == "%s"`, status.ConditionPersesPrometheusDataSourceAvailable, metav1.ConditionTrue),
		)),
		WithCustomErrorMsg("Monitoring CR should have all conditions (Perses, MonitoringStack, PersesPrometheusDataSource) set to True"),
	)

	// Verify Data Science PersesDatasource CR is created (default: true, points to local Thanos Querier proxy)
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.PersesDatasource, types.NamespacedName{Name: PersesDatasourceName, Namespace: tc.MonitoringNamespace}),
		WithCondition(And(
			// Validate owner references
			monitoringOwnerReferencesCondition,
			// Validate datasource IS set as default (data-science Thanos proxy is the default datasource)
			jq.Match(`.spec.config.default == true`),
			// Validate plugin kind is PrometheusDatasource
			jq.Match(`.spec.config.plugin.kind == "PrometheusDatasource"`),
			// Validate Prometheus URL points to local Thanos Querier proxy service (service-ca TLS)
			jq.Match(`.spec.config.plugin.spec.proxy.kind == "HTTPProxy"`),
			jq.Match(`.spec.config.plugin.spec.proxy.spec.url == "%s"`, fmt.Sprintf("https://%s.%s.svc.cluster.local:8443", ThanosQuerierProxyServiceName, tc.MonitoringNamespace)),
			// Validate TLS configuration (service-ca)
			jq.Match(`.spec.client.tls.enable == true`),
			jq.Match(`.spec.client.tls.caCert.name == "prometheus-web-tls-ca"`),
			jq.Match(`.spec.client.tls.caCert.certPath == "service-ca.crt"`),
		)),
		WithCustomErrorMsg("Data Science PersesDatasource CR should be created with correct Thanos Querier proxy configuration"),
	)

	// Verify Cluster Prometheus PersesDatasource CR is created (default: false, points to openshift-monitoring Thanos)
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.PersesDatasource, types.NamespacedName{Name: ClusterPrometheusDatasourceName, Namespace: tc.MonitoringNamespace}),
		WithCondition(And(
			// Validate owner references
			monitoringOwnerReferencesCondition,
			// Validate datasource is NOT set as default (data-science datasource is default)
			jq.Match(`.spec.config.default == false`),
			// Validate plugin kind is PrometheusDatasource
			jq.Match(`.spec.config.plugin.kind == "PrometheusDatasource"`),
			// Validate Prometheus URL points to cluster Thanos Querier in openshift-monitoring
			jq.Match(`.spec.config.plugin.spec.proxy.kind == "HTTPProxy"`),
			jq.Match(`.spec.config.plugin.spec.proxy.spec.url | contains("thanos-querier.openshift-monitoring")`),
			// Validate TLS configuration
			jq.Match(`.spec.client.tls.enable == true`),
			// Validate secret for authentication
			jq.Match(`.spec.config.plugin.spec.proxy.spec.secret == "%s"`, ClusterPrometheusDatasourceSecret),
		)),
		WithCustomErrorMsg("Cluster Prometheus PersesDatasource CR should be created with correct openshift-monitoring Thanos Querier configuration"),
	)

	// Verify Cluster Prometheus Tenancy PersesDatasource CR is created (default: false, namespace-scoped via port 9092)
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.PersesDatasource, types.NamespacedName{Name: ClusterPrometheusTenancyDatasourceName, Namespace: tc.MonitoringNamespace}),
		WithCondition(And(
			monitoringOwnerReferencesCondition,
			jq.Match(`.spec.config.default == false`),
			jq.Match(`.spec.config.plugin.kind == "PrometheusDatasource"`),
			jq.Match(`.spec.config.plugin.spec.proxy.kind == "HTTPProxy"`),
			jq.Match(`.spec.config.plugin.spec.proxy.spec.url | contains("thanos-querier.openshift-monitoring")`),
			jq.Match(`.spec.config.plugin.spec.proxy.spec.url | endswith(":9092")`),
			jq.Match(`.spec.client.tls.enable == true`),
			jq.Match(`.spec.config.plugin.spec.proxy.spec.secret == "%s"`, ClusterPrometheusTenancyDatasourceSecret),
			jq.Match(`.spec.config.plugin.spec.queryParams.namespace == "${namespace:queryparam}"`),
		)),
		WithCustomErrorMsg("Cluster Prometheus Tenancy PersesDatasource CR should be created with namespace-scoped configuration on port 9092"),
	)
}

// ValidatePersesDatasourceLifecycle tests the complete lifecycle of PersesDatasource deployment and cleanup.
func (tc *MonitoringTestCtx) ValidatePersesDatasourceLifecycle(t *testing.T) {
	t.Helper()

	// Step 1: Enable monitoring with metrics to deploy datasource
	tc.updateMonitoringConfig(
		withManagementState(operatorv1.Managed),
		tc.withMetricsConfig(),
	)

	// Verify Data Science datasource is created
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.PersesDatasource, types.NamespacedName{Name: PersesDatasourceName, Namespace: tc.MonitoringNamespace}),
		WithCondition(jq.Match(`.metadata.name == "%s"`, PersesDatasourceName)),
		WithCustomErrorMsg("Data Science PersesDatasource should exist when metrics are configured"),
	)

	// Verify Cluster Prometheus datasource is created
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.PersesDatasource, types.NamespacedName{Name: ClusterPrometheusDatasourceName, Namespace: tc.MonitoringNamespace}),
		WithCondition(jq.Match(`.metadata.name == "%s"`, ClusterPrometheusDatasourceName)),
		WithCustomErrorMsg("Cluster Prometheus PersesDatasource should exist when metrics are configured"),
	)

	// Verify Cluster Prometheus Tenancy datasource is created
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.PersesDatasource, types.NamespacedName{Name: ClusterPrometheusTenancyDatasourceName, Namespace: tc.MonitoringNamespace}),
		WithCondition(jq.Match(`.metadata.name == "%s"`, ClusterPrometheusTenancyDatasourceName)),
		WithCustomErrorMsg("Cluster Prometheus Tenancy PersesDatasource should exist when metrics are configured"),
	)

	// Step 2: Remove metrics configuration and verify datasources are deleted
	tc.updateMonitoringConfig(
		withManagementState(operatorv1.Managed),
		withNoMetrics(),
	)

	// Verify PersesPrometheusDataSourceAvailable condition is False
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Monitoring, types.NamespacedName{Name: MonitoringCRName}),
		WithCondition(
			jq.Match(`.status.conditions[] | select(.type == "%s") | .status == "%s"`, status.ConditionPersesPrometheusDataSourceAvailable, metav1.ConditionFalse),
		),
		WithCustomErrorMsg("Monitoring CR should have PersesPrometheusDataSourceAvailable condition set to False when metrics are not configured"),
	)

	// Verify Data Science datasource is deleted
	tc.EnsureResourceGone(
		WithMinimalObject(gvk.PersesDatasource, types.NamespacedName{Name: PersesDatasourceName, Namespace: tc.MonitoringNamespace}),
	)

	// Verify Cluster Prometheus datasource is deleted
	tc.EnsureResourceGone(
		WithMinimalObject(gvk.PersesDatasource, types.NamespacedName{Name: ClusterPrometheusDatasourceName, Namespace: tc.MonitoringNamespace}),
	)

	// Verify Cluster Prometheus Tenancy datasource is deleted
	tc.EnsureResourceGone(
		WithMinimalObject(gvk.PersesDatasource, types.NamespacedName{Name: ClusterPrometheusTenancyDatasourceName, Namespace: tc.MonitoringNamespace}),
	)

	// Step 3: Re-enable metrics and verify datasources are recreated
	tc.updateMonitoringConfig(
		withManagementState(operatorv1.Managed),
		tc.withMetricsConfig(),
	)

	tc.EnsureResourceExists(
		WithMinimalObject(gvk.PersesDatasource, types.NamespacedName{Name: PersesDatasourceName, Namespace: tc.MonitoringNamespace}),
		WithCondition(jq.Match(`.metadata.name == "%s"`, PersesDatasourceName)),
		WithCustomErrorMsg("Data Science PersesDatasource should be recreated when metrics are re-enabled"),
	)

	tc.EnsureResourceExists(
		WithMinimalObject(gvk.PersesDatasource, types.NamespacedName{Name: ClusterPrometheusDatasourceName, Namespace: tc.MonitoringNamespace}),
		WithCondition(jq.Match(`.metadata.name == "%s"`, ClusterPrometheusDatasourceName)),
		WithCustomErrorMsg("Cluster Prometheus PersesDatasource should be recreated when metrics are re-enabled"),
	)

	tc.EnsureResourceExists(
		WithMinimalObject(gvk.PersesDatasource, types.NamespacedName{Name: ClusterPrometheusTenancyDatasourceName, Namespace: tc.MonitoringNamespace}),
		WithCondition(jq.Match(`.metadata.name == "%s"`, ClusterPrometheusTenancyDatasourceName)),
		WithCustomErrorMsg("Cluster Prometheus Tenancy PersesDatasource should be recreated when metrics are re-enabled"),
	)
}

// ValidateMonitoringServiceDisabled ensures monitoring service can be disabled and resources are cleaned up.
func (tc *MonitoringTestCtx) ValidateMonitoringServiceDisabled(t *testing.T) {
	t.Helper()

	// Ensure clean slate - previous tests may have left TempoMonolithic with TLS enabled
	// and already in deletion state, which prevents our controller from updating it
	tc.ensureMonitoringCleanSlate(t, "")

	// Disable monitoring service
	tc.resetMonitoringConfigToRemoved()

	// Verify all monitoring-related resources are cleaned up.
	// Use DeleteResource with WithRemoveFinalizersOnDelete(true) for resources that
	// are known to hang during deletion (e.g. MonitoringStack, TempoStack, TempoMonolithic).
	// This ensures the test doesn't fail due to external operator finalization delays.
	for _, resource := range []struct {
		gvk                schema.GroupVersionKind
		name               string
		forceWithFinalizer bool
	}{
		{gvk: gvk.Monitoring, name: MonitoringCRName},
		{gvk: gvk.MonitoringStack, name: MonitoringStackName, forceWithFinalizer: true},
		{gvk: gvk.ThanosQuerier, name: ThanosQuerierName, forceWithFinalizer: true},
		{gvk: gvk.TempoStack, name: TempoStackName, forceWithFinalizer: true},
		{gvk: gvk.TempoMonolithic, name: TempoMonolithicName, forceWithFinalizer: true},
		{gvk: gvk.OpenTelemetryCollector, name: OpenTelemetryCollectorName},
		{gvk: gvk.Instrumentation, name: InstrumentationName},
		{gvk: gvk.Perses, name: PersesName},
		{gvk: gvk.PersesDatasource, name: PersesDatasourceName},
		{gvk: gvk.PersesDatasource, name: ClusterPrometheusDatasourceName},
		{gvk: gvk.PersesDatasource, name: ClusterPrometheusTenancyDatasourceName},
	} {
		if resource.forceWithFinalizer {
			tc.DeleteResource(
				WithMinimalObject(resource.gvk, types.NamespacedName{
					Name:      resource.name,
					Namespace: tc.MonitoringNamespace,
				}),
				WithWaitForDeletion(true),
				WithRemoveFinalizersOnDelete(true),
				WithIgnoreNotFound(true),
			)
		} else {
			tc.EnsureResourceGone(
				WithMinimalObject(resource.gvk, types.NamespacedName{
					Name:      resource.name,
					Namespace: tc.MonitoringNamespace,
				}),
			)
		}
	}
}

// ensureMonitoringCleanSlate ensures monitoring is completely removed before starting a test.
// This provides test isolation by guaranteeing each test starts with a clean state.
//
// Parameters:
//   - secretName: Optional secret name to clean up. If empty, only cleans default monitoring resources.
func (tc *MonitoringTestCtx) ensureMonitoringCleanSlate(t *testing.T, secretName string) {
	t.Helper()

	// Set monitoring to Removed to clean up all monitoring resources
	tc.resetMonitoringConfigToRemoved()

	// Wait for all monitoring resources to be cleaned up
	tc.EnsureResourcesGone(
		WithMinimalObject(gvk.Monitoring, types.NamespacedName{Name: MonitoringCRName}),
		WithWaitForDeletion(true),
	)

	// Forcefully delete MonitoringStack and TempoMonolithic (PV backend) by removing finalizers
	for _, gvk := range []schema.GroupVersionKind{
		gvk.MonitoringStack,
		gvk.TempoMonolithic,
	} {
		tc.DeleteResource(
			WithMinimalObject(gvk, types.NamespacedName{
				Name:      tc.GetInstanceName(gvk),
				Namespace: tc.MonitoringNamespace,
			}),
			WithWaitForDeletion(true),
			WithRemoveFinalizersOnDelete(true),
			WithIgnoreNotFound(true),
		)
	}

	// Clean up TempoStack and associated secret (if provided)
	tc.cleanupTempoStackAndSecret(secretName)

	// Clean up SeaweedFS resources if they exist from previous runs
	tc.cleanupSeaweedFS(tc.MonitoringNamespace)

	// Clean up fake GCS resources if they exist from previous runs
	tc.cleanupFakeGCS(tc.MonitoringNamespace)
}

// ensureOpenTelemetryCollectorReady waits for the OpenTelemetry Collector deployment to be ready
// before proceeding with further validation. This ensures that at least one replica is running.
func (tc *MonitoringTestCtx) ensureOpenTelemetryCollectorReady(t *testing.T) {
	t.Helper()

	tc.EnsureResourceExists(
		WithMinimalObject(gvk.OpenTelemetryCollector, types.NamespacedName{Name: OpenTelemetryCollectorName, Namespace: tc.MonitoringNamespace}),
		// Format of statusReplicas is n/m, we check if at least one is ready
		WithCondition(jq.Match(`.status.scale.statusReplicas | split("/") | map(tonumber) | min > 0`)),
		WithCustomErrorMsg("OpenTelemetry Collector should have at least one ready replica"),
	)
}

// cleanupTempoStackAndSecret removes TempoStack and optionally associated secret resources.
//
// Parameters:
//   - secretName: Optional name of the secret to delete alongside the TempoStack. If empty, only TempoStack is deleted.
func (tc *MonitoringTestCtx) cleanupTempoStackAndSecret(secretName string) {
	tc.DeleteResource(
		WithMinimalObject(gvk.TempoStack, types.NamespacedName{
			Name:      TempoStackName,
			Namespace: tc.MonitoringNamespace,
		}),
		WithWaitForDeletion(true),
		WithRemoveFinalizersOnDelete(true),
		WithIgnoreNotFound(true),
		WithEventuallyTimeout(15*time.Minute),
	)

	// Only delete secret if one is specified
	if secretName != "" {
		tc.DeleteResource(
			WithMinimalObject(gvk.Secret, types.NamespacedName{
				Name:      secretName,
				Namespace: tc.MonitoringNamespace,
			}),
			WithIgnoreNotFound(true),
			WithWaitForDeletion(true),
		)
	}
}

// validateTempoStackCreationWithBackend validates TempoStack creation with the specified backend.
// It ensures a clean monitoring state, creates the secret, enables monitoring with traces
// configuration, and validates the TempoStack creation.
//
// Parameters:
//   - backend: The storage backend type (e.g., "s3", "gcs")
//   - monitoringCondition: Gomega matcher to validate the Monitoring resource state
//   - monitoringErrorMsg: Error message to display if Monitoring resource validation fails
//
// validateTempoStackCreationAndPersesTLS validates both TempoStack creation with a cloud backend
// AND PersesDatasource TLS configuration in a single TempoStack lifecycle.
// This eliminates the need to create/delete TempoStack twice for the same backend.
func (tc *MonitoringTestCtx) validateTempoStackCreationAndPersesTLS(t *testing.T, backend string, monitoringCondition gTypes.GomegaMatcher, monitoringErrorMsg string) {
	t.Helper()

	secretName := fmt.Sprintf("%s-secret", backend)

	t.Logf("Starting combined TempoStack+TLS validation for backend=%s, secretName=%s", backend, secretName)

	tc.validateTempoStackCreation(t, backend, secretName, monitoringCondition, monitoringErrorMsg)
	tc.validatePersesDatasourceTLS(t, backend, secretName)

	t.Logf("Cleanup traces configuration and TempoStack")
	tc.cleanupTracesConfiguration()
	tc.cleanupTempoStackAndSecret(secretName)

	// Clean up storage backends if they were deployed
	switch backend {
	case TracesStorageBackendS3:
		tc.cleanupSeaweedFS(tc.MonitoringNamespace)
	case TracesStorageBackendGCS:
		tc.cleanupFakeGCS(tc.MonitoringNamespace)
	}

	t.Logf("Combined TempoStack+TLS validation completed for backend=%s", backend)
}

// validateTempoStackCreation creates a secret, enables traces for the given backend,
// and waits until the TempoStack is ready with the correct configuration.
func (tc *MonitoringTestCtx) validateTempoStackCreation(t *testing.T, backend, secretName string, monitoringCondition gTypes.GomegaMatcher, monitoringErrorMsg string) {
	t.Helper()

	tc.ensureMonitoringCleanSlate(t, secretName)

	// Deploy a real storage backend so Tempo can validate credentials at startup.
	// Tempo validates S3/GCS credentials by calling ListObjects/ListBuckets, so fake
	// credentials against non-existent endpoints no longer work.
	switch backend {
	case TracesStorageBackendS3:
		t.Logf("Deploying SeaweedFS in namespace %s for S3 backend testing", tc.MonitoringNamespace)
		tc.deploySeaweedFS(tc.MonitoringNamespace)
		tc.waitForSeaweedFS(tc.MonitoringNamespace)
		tc.createSeaweedFSBucket(tc.MonitoringNamespace, SeaweedFSBucketName)
	case TracesStorageBackendGCS:
		t.Logf("Deploying fake GCS server in namespace %s for GCS backend testing", tc.MonitoringNamespace)
		tc.deployFakeGCS(tc.MonitoringNamespace)
		tc.waitForFakeGCS(tc.MonitoringNamespace)
		tc.createFakeGCSBucket(tc.MonitoringNamespace, FakeGCSBucketName)
	}

	t.Logf("Creating secret %s in namespace %s", secretName, tc.MonitoringNamespace)
	tc.createStorageSecret(backend, secretName, tc.MonitoringNamespace)

	t.Logf("Updating DSCI with backend=%s, secretName=%s", backend, secretName)
	tc.updateMonitoringConfig(
		withManagementState(operatorv1.Managed),
		withMonitoringTraces(backend, secretName, "", DefaultRetention),
	)

	t.Logf("Waiting for Monitoring resource to be updated")
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Monitoring, types.NamespacedName{Name: MonitoringCRName}),
		WithCondition(monitoringCondition),
		WithCustomErrorMsg(monitoringErrorMsg),
	)

	t.Logf("Validating TempoStack creation with backend=%s, secretName=%s", backend, secretName)
	tempoStackNN := types.NamespacedName{
		Name:      TempoStackName,
		Namespace: tc.MonitoringNamespace,
	}
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.TempoStack, tempoStackNN),
		WithCondition(
			And(
				jq.Match(`.spec.storage.secret.type == "%s"`, backend),
				jq.Match(`.spec.storage.secret.name == "%s"`, secretName),
				jq.Match(`.spec.retention.global.traces == "%s"`, FormattedRetention),
			),
		),
		WithEventuallyTimeout(tc.TestTimeouts.monitoringStackTimeout),
		WithCustomErrorMsg("TempoStack should be created by controller with %s backend, but was not found or has incorrect backend type", backend),
	)

	// For GCS backend, point Tempo's GCS client at the in-cluster fake GCS server instead of
	// the real storage.googleapis.com. Without this, Tempo uses the fabricated fake credentials
	// against the real GCS API and fails to parse the (fake) private key. This must happen after
	// the TempoStack is created by the controller but before its readiness is checked.
	if backend == TracesStorageBackendGCS {
		t.Logf("Configuring TempoStack GCS endpoint for fake GCS server")
		tc.configureFakeGCSTempoStack(tc.MonitoringNamespace)
	}

	t.Logf("Waiting for TempoStack to become Ready with backend=%s", backend)
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.TempoStack, tempoStackNN),
		WithCondition(
			And(
				jq.Match(`.spec.storage.secret.type == "%s"`, backend),
				jq.Match(`.spec.storage.secret.name == "%s"`, secretName),
				jq.Match(`.spec.retention.global.traces == "%s"`, FormattedRetention),
				jq.Match(`.status.conditions[] | select(.type == "%s") | .status == "%s"`, status.ConditionTypeReady, metav1.ConditionTrue),
			),
		),
		WithEventuallyTimeout(tc.TestTimeouts.monitoringStackTimeout),
		WithCustomErrorMsg("TempoStack should become Ready with %s backend but did not", backend),
	)
}

// validatePersesDatasourceTLS enables TLS on the existing traces configuration and validates
// that the PersesDatasource is updated with the correct TLS settings.
// Assumes TempoStack is already running for the given backend.
func (tc *MonitoringTestCtx) validatePersesDatasourceTLS(t *testing.T, backend, secretName string) {
	t.Helper()

	ctx := context.Background()
	hasCRD, err := cluster.HasCRD(ctx, tc.Client(), gvk.PersesDatasource)
	require.NoError(t, err)

	if !hasCRD {
		t.Log("Skipping PersesDatasource TLS validation: PersesDatasource CRD not installed")
		return
	}

	t.Logf("Enabling TLS on existing %s traces configuration", backend)
	tc.updateMonitoringConfig(
		withManagementState(operatorv1.Managed),
		withMonitoringTraces(backend, secretName, "", DefaultRetention),
		testf.Transform(`.spec.monitoring.traces.tls.enabled = true`),
	)

	t.Logf("Validating PersesDatasource has TLS configuration for %s backend", backend)
	expectedTempoEndpoint := fmt.Sprintf("https://tempo-data-science-tempostack-gateway.%s.svc.cluster.local:8080/api/traces/v1/%s/tempo",
		tc.MonitoringNamespace, tc.MonitoringNamespace)

	tc.EnsureResourceExists(
		WithMinimalObject(gvk.PersesDatasource, types.NamespacedName{Name: "tempo-datasource", Namespace: tc.MonitoringNamespace}),
		WithCondition(
			And(
				jq.Match(`.spec.config.plugin.spec.proxy.spec.url == "%s"`, expectedTempoEndpoint),
				jq.Match(`.spec.client.tls.enable == true`),
				jq.Match(`.spec.client.tls.caCert.type == "configmap"`),
				jq.Match(`.spec.client.tls.caCert.name == "tempo-service-ca"`),
				jq.Match(`.spec.client.tls.caCert.certPath == "service-ca.crt"`),
				jq.Match(`.spec.config.plugin.spec.proxy.spec.secret == "tempo-datasource-secret"`),
			),
		),
		WithEventuallyTimeout(tc.TestTimeouts.mediumEventuallyTimeout),
		WithCustomErrorMsg("PersesDatasource should have TLS enabled for %s backend", backend),
	)
	t.Logf("PersesDatasource TLS validation passed for %s backend", backend)
}

// createStorageSecret creates a secret for TempoStack testing.
// For S3 backends, this uses test credentials pointing to a SeaweedFS instance
// deployed in the test namespace (SeaweedFS must be deployed first via deploySeaweedFS).
// SeaweedFS does not validate S3 credentials by default, so any values work.
// For GCS backends, this uses fake credentials since Tempo does not validate GCS at startup.
func (tc *MonitoringTestCtx) createStorageSecret(backendType, secretName, namespace string) {
	var secret *corev1.Secret

	switch backendType {
	case "s3":
		secret = &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{
				Name:      secretName,
				Namespace: namespace,
			},
			Type: corev1.SecretTypeOpaque,
			Data: map[string][]byte{
				"access_key_id":     []byte(SeaweedFSAccessKey),
				"access_key_secret": []byte(SeaweedFSSecretKey),
				"bucket":            []byte(SeaweedFSBucketName),
				"endpoint":          fmt.Appendf(nil, "http://%s.%s.svc.cluster.local:%d", SeaweedFSServiceName, namespace, SeaweedFSS3Port),
			},
		}
	case "gcs":
		secret = &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{
				Name:      secretName,
				Namespace: namespace,
			},
			Type: corev1.SecretTypeOpaque,
			Data: map[string][]byte{
				"bucketname": []byte(FakeGCSBucketName),
				"key.json": []byte(`{
					"type": "service_account",
					"project_id": "fake-test-project-not-real",
					"private_key_id": "test-key-id-fake",
					"private_key": "-----BEGIN PRIVATE KEY-----\nTEST-FAKE-KEY-NOT-REAL\n-----END PRIVATE KEY-----\n",
					"client_email": "test-fake@fake-project.iam.gserviceaccount.com"
                }`),
			},
		}
	default:
		tc.g.Fail(fmt.Sprintf("Unsupported backend type: %s", backendType))
		return
	}

	tc.EventuallyResourceCreatedOrUpdated(WithObjectToCreate(secret))
}

// deploySeaweedFS deploys a SeaweedFS pod and service in the given namespace for S3 backend testing.
// SeaweedFS provides an S3-compatible endpoint that Tempo can validate against at startup.
// The "weed server -s3" command starts master, volume, filer, and S3 gateway in a single process.
func (tc *MonitoringTestCtx) deploySeaweedFS(namespace string) {
	seaweedPod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      SeaweedFSPodName,
			Namespace: namespace,
			Labels:    map[string]string{"app": "seaweedfs"},
		},
		Spec: corev1.PodSpec{
			SecurityContext: &corev1.PodSecurityContext{
				RunAsNonRoot: new(true),
				RunAsUser:    new(int64(1000)),
				SeccompProfile: &corev1.SeccompProfile{
					Type: corev1.SeccompProfileTypeRuntimeDefault,
				},
			},
			Containers: []corev1.Container{
				{
					Name:    "seaweedfs",
					Image:   SeaweedFSImage,
					Command: []string{"weed"},
					Args:    []string{"server", "-s3"},
					Ports: []corev1.ContainerPort{
						{ContainerPort: SeaweedFSS3Port, Name: "s3"},
						{ContainerPort: SeaweedFSMasterPort, Name: "master"},
					},
					ReadinessProbe: &corev1.Probe{
						ProbeHandler: corev1.ProbeHandler{
							TCPSocket: &corev1.TCPSocketAction{
								Port: intstr.FromInt32(SeaweedFSS3Port),
							},
						},
						InitialDelaySeconds: 10,
						PeriodSeconds:       5,
					},
					SecurityContext: &corev1.SecurityContext{
						AllowPrivilegeEscalation: new(false),
						Capabilities: &corev1.Capabilities{
							Drop: []corev1.Capability{"ALL"},
						},
					},
				},
			},
		},
	}
	tc.EventuallyResourceCreatedOrUpdated(WithObjectToCreate(seaweedPod))

	seaweedService := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:      SeaweedFSServiceName,
			Namespace: namespace,
			Labels:    map[string]string{"app": "seaweedfs"},
		},
		Spec: corev1.ServiceSpec{
			Selector: map[string]string{"app": "seaweedfs"},
			Ports: []corev1.ServicePort{
				{
					Port:       SeaweedFSS3Port,
					TargetPort: intstr.FromInt32(SeaweedFSS3Port),
					Name:       "s3",
				},
				{
					Port:       SeaweedFSMasterPort,
					TargetPort: intstr.FromInt32(SeaweedFSMasterPort),
					Name:       "master",
				},
			},
		},
	}
	tc.EventuallyResourceCreatedOrUpdated(WithObjectToCreate(seaweedService))
}

// waitForSeaweedFS waits for the SeaweedFS pod to be running and ready in the given namespace.
func (tc *MonitoringTestCtx) waitForSeaweedFS(namespace string) {
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Pod, types.NamespacedName{
			Name:      SeaweedFSPodName,
			Namespace: namespace,
		}),
		WithCondition(And(
			jq.Match(`.status.phase == "Running"`),
			jq.Match(`.status.conditions[] | select(.type == "Ready") | .status == "True"`),
		)),
		WithCustomErrorMsg("SeaweedFS pod should be running and ready"),
	)
}

// createSeaweedFSBucket creates an S3 bucket in SeaweedFS using the S3 CreateBucket API.
// It deploys a temporary pod that uses curl to send a PUT request to the SeaweedFS S3 endpoint,
// then waits for completion.
func (tc *MonitoringTestCtx) createSeaweedFSBucket(namespace, bucketName string) {
	// Validate bucket name against S3 naming rules to prevent command injection
	// via the curl command that interpolates bucketName.
	validBucketName := regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`)
	if !validBucketName.MatchString(bucketName) {
		tc.g.Fail(fmt.Sprintf("invalid S3 bucket name %q: must match ^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$", bucketName))
		return
	}

	// Clean up any existing bucket creator pod from previous runs
	tc.DeleteResource(
		WithMinimalObject(gvk.Pod, types.NamespacedName{
			Name:      SeaweedFSBucketCreatorName,
			Namespace: namespace,
		}),
		WithIgnoreNotFound(true),
		WithWaitForDeletion(true),
	)

	s3Endpoint := fmt.Sprintf("http://%s.%s.svc.cluster.local:%d/%s", SeaweedFSServiceName, namespace, SeaweedFSS3Port, bucketName)
	bucketCreatorPod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      SeaweedFSBucketCreatorName,
			Namespace: namespace,
		},
		Spec: corev1.PodSpec{
			RestartPolicy: corev1.RestartPolicyNever,
			SecurityContext: &corev1.PodSecurityContext{
				RunAsNonRoot: new(true),
				RunAsUser:    new(int64(1000)),
				SeccompProfile: &corev1.SeccompProfile{
					Type: corev1.SeccompProfileTypeRuntimeDefault,
				},
			},
			Containers: []corev1.Container{
				{
					Name:    "create-bucket",
					Image:   SeaweedFSImage,
					Command: []string{"/bin/sh", "-c"},
					Args: []string{
						// A bucket is created in SeaweedFS's S3 gateway by simply PUTting its name as a path.
						// Retry until it succeeds, since the S3 gateway may not be ready yet.
						fmt.Sprintf("until curl -sf -X PUT %q; do sleep 2; done", s3Endpoint),
					},
					SecurityContext: &corev1.SecurityContext{
						AllowPrivilegeEscalation: new(false),
						Capabilities: &corev1.Capabilities{
							Drop: []corev1.Capability{"ALL"},
						},
					},
				},
			},
		},
	}
	tc.EventuallyResourceCreatedOrUpdated(WithObjectToCreate(bucketCreatorPod))

	// Wait for the bucket creator pod to complete successfully
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Pod, types.NamespacedName{
			Name:      SeaweedFSBucketCreatorName,
			Namespace: namespace,
		}),
		WithCondition(jq.Match(`.status.phase == "Succeeded"`)),
		WithCustomErrorMsg("SeaweedFS bucket creator pod should complete successfully"),
	)
}

// cleanupSeaweedFS removes SeaweedFS resources (pod, service, bucket creator pod) from the given namespace.
func (tc *MonitoringTestCtx) cleanupSeaweedFS(namespace string) {
	for _, res := range []struct {
		gvk  schema.GroupVersionKind
		name string
	}{
		{gvk: gvk.Pod, name: SeaweedFSBucketCreatorName},
		{gvk: gvk.Pod, name: SeaweedFSPodName},
		{gvk: gvk.Service, name: SeaweedFSServiceName},
	} {
		tc.DeleteResource(
			WithMinimalObject(res.gvk, types.NamespacedName{
				Name:      res.name,
				Namespace: namespace,
			}),
			WithIgnoreNotFound(true),
			WithWaitForDeletion(true),
		)
	}
}

// deployFakeGCS deploys a fake GCS JSON API server for GCS backend testing.
// Tempo validates GCS buckets during startup, so we run an in-cluster emulator.
func (tc *MonitoringTestCtx) deployFakeGCS(namespace string) {
	fakeGCSPod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      FakeGCSPodName,
			Namespace: namespace,
			Labels:    map[string]string{"app": "fake-gcs-server"},
		},
		Spec: corev1.PodSpec{
			SecurityContext: &corev1.PodSecurityContext{
				RunAsNonRoot: new(true),
				RunAsUser:    new(int64(1000)),
				SeccompProfile: &corev1.SeccompProfile{
					Type: corev1.SeccompProfileTypeRuntimeDefault,
				},
			},
			Containers: []corev1.Container{
				{
					Name:    "fake-gcs-server",
					Image:   FakeGCSImage,
					Command: []string{"/bin/fake-gcs-server"},
					Args:    []string{"-filesystem-root", "/data", "-scheme", "http"},
					Ports: []corev1.ContainerPort{
						{ContainerPort: FakeGCSPort, Name: "http"},
					},
					ReadinessProbe: &corev1.Probe{
						ProbeHandler: corev1.ProbeHandler{
							HTTPGet: &corev1.HTTPGetAction{
								Path: "/_internal/healthcheck",
								Port: intstr.FromInt32(FakeGCSPort),
							},
						},
						InitialDelaySeconds: 5,
						PeriodSeconds:       5,
					},
					VolumeMounts: []corev1.VolumeMount{
						{Name: "data", MountPath: "/data"},
					},
					SecurityContext: &corev1.SecurityContext{
						AllowPrivilegeEscalation: new(false),
						Capabilities: &corev1.Capabilities{
							Drop: []corev1.Capability{"ALL"},
						},
					},
				},
			},
			Volumes: []corev1.Volume{
				{
					Name:         "data",
					VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}},
				},
			},
		},
	}
	tc.EventuallyResourceCreatedOrUpdated(WithObjectToCreate(fakeGCSPod))

	fakeGCSService := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:      FakeGCSServiceName,
			Namespace: namespace,
			Labels:    map[string]string{"app": "fake-gcs-server"},
		},
		Spec: corev1.ServiceSpec{
			Selector: map[string]string{"app": "fake-gcs-server"},
			Ports: []corev1.ServicePort{
				{
					Port:       FakeGCSPort,
					TargetPort: intstr.FromInt32(FakeGCSPort),
					Name:       "http",
				},
			},
		},
	}
	tc.EventuallyResourceCreatedOrUpdated(WithObjectToCreate(fakeGCSService))
}

// waitForFakeGCS waits for the fake GCS server to be running and ready.
func (tc *MonitoringTestCtx) waitForFakeGCS(namespace string) {
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Pod, types.NamespacedName{
			Name:      FakeGCSPodName,
			Namespace: namespace,
		}),
		WithCondition(And(
			jq.Match(`.status.phase == "Running"`),
			jq.Match(`.status.conditions[] | select(.type == "Ready") | .status == "True"`),
		)),
		WithCustomErrorMsg("fake GCS server should be running and ready"),
	)
}

// createFakeGCSBucket creates the bucket required by Tempo's GCS store.
// It sends a POST request to the fake GCS server's storage JSON API.
func (tc *MonitoringTestCtx) createFakeGCSBucket(namespace, bucketName string) {
	tc.DeleteResource(
		WithMinimalObject(gvk.Pod, types.NamespacedName{
			Name:      FakeGCSBucketCreatorName,
			Namespace: namespace,
		}),
		WithIgnoreNotFound(true),
		WithWaitForDeletion(true),
	)

	serverURL := fmt.Sprintf("http://%s.%s.svc.cluster.local:%d", FakeGCSServiceName, namespace, FakeGCSPort)
	bucketCreatorPod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      FakeGCSBucketCreatorName,
			Namespace: namespace,
		},
		Spec: corev1.PodSpec{
			RestartPolicy: corev1.RestartPolicyNever,
			SecurityContext: &corev1.PodSecurityContext{
				RunAsNonRoot: new(true),
				RunAsUser:    new(int64(1000)),
				SeccompProfile: &corev1.SeccompProfile{
					Type: corev1.SeccompProfileTypeRuntimeDefault,
				},
			},
			Containers: []corev1.Container{
				{
					Name:    "create-bucket",
					Image:   FakeGCSClientImage,
					Command: []string{"/bin/sh", "-c"},
					Args: []string{fmt.Sprintf(
						"until curl -fsS %s/_internal/healthcheck >/dev/null; do sleep 2; done && "+
							"curl -fsS -X POST -H 'Content-Type: application/json' -d '{\"name\":\"%s\"}' '%s/storage/v1/b?project=fake-test-project' >/dev/null",
						serverURL, bucketName, serverURL,
					)},
					SecurityContext: &corev1.SecurityContext{
						AllowPrivilegeEscalation: new(false),
						Capabilities: &corev1.Capabilities{
							Drop: []corev1.Capability{"ALL"},
						},
					},
				},
			},
		},
	}
	tc.EventuallyResourceCreatedOrUpdated(WithObjectToCreate(bucketCreatorPod))

	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Pod, types.NamespacedName{
			Name:      FakeGCSBucketCreatorName,
			Namespace: namespace,
		}),
		WithCondition(jq.Match(`.status.phase == "Succeeded"`)),
		WithCustomErrorMsg("fake GCS bucket creator pod should complete successfully"),
	)
}

// configureFakeGCSTempoStack points Tempo's GCS client at the in-cluster emulator.
// This patches the TempoStack CR with extraConfig pointing to the fake GCS endpoint.
func (tc *MonitoringTestCtx) configureFakeGCSTempoStack(namespace string) {
	tempoStack := types.NamespacedName{Name: TempoStackName, Namespace: tc.MonitoringNamespace}
	tc.EnsureResourceExists(WithMinimalObject(gvk.TempoStack, tempoStack))
	tc.EventuallyResourceCreatedOrPatched(
		WithMinimalObject(gvk.TempoStack, tempoStack),
		WithMutateFunc(testf.Transform(
			`.spec.extraConfig.tempo.storage.trace.gcs = {
                "endpoint": "http://%s.%s.svc.cluster.local:%d/storage/v1/",
                "insecure": true
            }`,
			FakeGCSServiceName, namespace, FakeGCSPort,
		)),
	)
}

// cleanupFakeGCS removes fake GCS and bucket-creator resources.
func (tc *MonitoringTestCtx) cleanupFakeGCS(namespace string) {
	for _, resource := range []struct {
		gvk  schema.GroupVersionKind
		name string
	}{
		{gvk: gvk.Pod, name: FakeGCSBucketCreatorName},
		{gvk: gvk.Pod, name: FakeGCSPodName},
		{gvk: gvk.Service, name: FakeGCSServiceName},
	} {
		tc.DeleteResource(
			WithMinimalObject(resource.gvk, types.NamespacedName{
				Name:      resource.name,
				Namespace: namespace,
			}),
			WithIgnoreNotFound(true),
			WithWaitForDeletion(true),
		)
	}
}

// cleanupTracesConfiguration resets DSCInitialization traces configuration to prevent state contamination.
func (tc *MonitoringTestCtx) cleanupTracesConfiguration() {
	tc.updateMonitoringConfig(withNoTraces())
}

// ============================================================================
// Phase 1: New Helper Functions for Test Groups
// ============================================================================

// setupBaseMonitoring sets up basic Monitoring CR with managementState=Managed (no metrics, no traces).
func (tc *MonitoringTestCtx) setupBaseMonitoring(t *testing.T) {
	t.Helper()
	tc.updateMonitoringConfig(withManagementState(operatorv1.Managed))
}

// setupMetrics enables metrics configuration with default storage settings.
func (tc *MonitoringTestCtx) setupMetrics(t *testing.T) {
	t.Helper()
	tc.updateMonitoringConfig(
		withManagementState(operatorv1.Managed),
		tc.withMetricsConfig(),
	)
}

// restartOpenTelemetryOperatorAfterCertManagerRBAC is a temporary workaround for
// an OpenTelemetry Operator issue: the operator caches cert-manager availability
// at startup. The monitoring chart creates the supplemental RBAC only when
// metrics are enabled, so the controller and webhook processes must restart after
// that binding becomes available.
func (tc *MonitoringTestCtx) restartOpenTelemetryOperatorAfterCertManagerRBAC(t *testing.T) {
	t.Helper()

	operatorNamespace, err := resolveActiveOpenTelemetryOperatorNamespace(tc.Context(), tc.Client())
	require.NoError(t, err, "failed to resolve the active OpenTelemetry Operator namespace")

	tc.EnsureResourceExists(
		WithMinimalObject(gvk.ClusterRoleBinding, types.NamespacedName{Name: OTelCertManagerClusterRoleBinding}),
		WithCondition(jq.Match(
			`.subjects[]? | select(.kind == "ServiceAccount" and .name == "opentelemetry-operator-controller-manager") | .namespace == %q`,
			operatorNamespace,
		)),
		WithEventuallyTimeout(tc.TestTimeouts.monitoringStackTimeout),
		WithEventuallyPollingInterval(tc.TestTimeouts.defaultEventuallyPollInterval),
		WithCustomErrorMsg("OpenTelemetry Operator should have the supplemental cert-manager ClusterRoleBinding"),
	)

	for _, deploymentName := range []string{OTelOperatorControllerDeployment, OTelOperatorWebhookDeployment} {
		tc.restartOpenTelemetryDeploymentPods(t, operatorNamespace, deploymentName)
	}
}

// resolveActiveOpenTelemetryOperatorNamespace uses the Collector admission
// webhook service as the source of truth because OLM can leave inactive CSV
// copies in other namespaces.
func resolveActiveOpenTelemetryOperatorNamespace(ctx context.Context, c client.Client) (string, error) {
	var configurations admissionregistrationv1.ValidatingWebhookConfigurationList
	if err := c.List(ctx, &configurations); err != nil {
		return "", fmt.Errorf("listing validating webhook configurations: %w", err)
	}

	namespaces := map[string]struct{}{}
	for i := range configurations.Items {
		for _, webhook := range configurations.Items[i].Webhooks {
			if !isOpenTelemetryCollectorWebhook(webhook) {
				continue
			}
			namespaces[webhook.ClientConfig.Service.Namespace] = struct{}{}
		}
	}

	if len(namespaces) == 0 {
		return "", errors.New("no active OpenTelemetry Collector admission webhook was found")
	}
	if len(namespaces) > 1 {
		found := make([]string, 0, len(namespaces))
		for namespace := range namespaces {
			found = append(found, namespace)
		}
		sort.Strings(found)
		return "", fmt.Errorf("OpenTelemetry Collector admission webhooks target multiple namespaces: %s", strings.Join(found, ", "))
	}

	for namespace := range namespaces {
		return namespace, nil
	}
	return "", nil
}

func isOpenTelemetryCollectorWebhook(webhook admissionregistrationv1.ValidatingWebhook) bool {
	service := webhook.ClientConfig.Service
	if service == nil || service.Namespace == "" || service.Name != "opentelemetry-operator-webhook-service" {
		return false
	}
	for _, rule := range webhook.Rules {
		if (slices.Contains(rule.APIGroups, "opentelemetry.io") || slices.Contains(rule.APIGroups, "*")) &&
			(slices.Contains(rule.Resources, "opentelemetrycollectors") || slices.Contains(rule.Resources, "*")) {
			return true
		}
	}
	return false
}

// restartOpenTelemetryDeploymentPods deletes pods directly. Updating the
// OLM-owned Deployment template can be reverted before a new ReplicaSet rolls
// out, which leaves the cached cert-manager state in the original processes.
func (tc *MonitoringTestCtx) restartOpenTelemetryDeploymentPods(t *testing.T, namespace, deploymentName string) {
	t.Helper()

	deployment := &appsv1.Deployment{}
	nn := types.NamespacedName{Name: deploymentName, Namespace: namespace}
	require.NoError(t, tc.Client().Get(tc.Context(), nn, deployment),
		"failed to get OpenTelemetry Operator deployment %s", deploymentName)
	require.NotNil(t, deployment.Spec.Selector, "OpenTelemetry Operator deployment %s has no selector", deploymentName)
	require.NotEmpty(t, deployment.Spec.Selector.MatchLabels,
		"OpenTelemetry Operator deployment %s has no selector labels", deploymentName)

	desiredReplicas := int32(1)
	if deployment.Spec.Replicas != nil {
		desiredReplicas = *deployment.Spec.Replicas
	}
	listOptions := []client.ListOption{
		client.InNamespace(namespace),
		client.MatchingLabels(deployment.Spec.Selector.MatchLabels),
	}

	pods := &corev1.PodList{}
	require.NoError(t, tc.Client().List(tc.Context(), pods, listOptions...),
		"failed to list pods for OpenTelemetry Operator deployment %s", deploymentName)
	require.NotEmpty(t, pods.Items, "OpenTelemetry Operator deployment %s has no running pods", deploymentName)

	for i := range pods.Items {
		oldPod := pods.Items[i]
		require.NoError(t, tc.Client().Delete(tc.Context(), &oldPod, client.GracePeriodSeconds(0)),
			"failed to restart OpenTelemetry Operator pod %s/%s", namespace, oldPod.Name)
		tc.waitForOpenTelemetryPodReplacement(t, namespace, deploymentName, listOptions, oldPod, desiredReplicas)
	}

	tc.waitForOpenTelemetryDeploymentReady(t, namespace, deploymentName, nn, listOptions, desiredReplicas)
}

func (tc *MonitoringTestCtx) waitForOpenTelemetryPodReplacement(
	t *testing.T,
	namespace string,
	deploymentName string,
	listOptions []client.ListOption,
	oldPod corev1.Pod,
	desiredReplicas int32,
) {
	t.Helper()

	tc.g.Eventually(func(g Gomega) {
		currentPods := &corev1.PodList{}
		g.Expect(tc.Client().List(tc.Context(), currentPods, listOptions...)).To(Succeed(),
			"failed to list replacement pods for OpenTelemetry Operator deployment %s", deploymentName)

		readyReplicas := 0
		oldPodStillExists := false
		for _, pod := range currentPods.Items {
			if pod.UID == oldPod.UID {
				oldPodStillExists = true
			}
			if isPodReady(pod) {
				readyReplicas++
			}
		}
		g.Expect(oldPodStillExists).To(BeFalse(),
			"OpenTelemetry Operator pod %s/%s was not replaced", namespace, oldPod.Name)
		g.Expect(readyReplicas).To(BeNumerically(">=", desiredReplicas),
			"OpenTelemetry Operator deployment %s did not return to its desired ready replica count", deploymentName)
	}).WithContext(tc.Context()).
		WithTimeout(tc.TestTimeouts.monitoringStackTimeout).
		WithPolling(tc.TestTimeouts.defaultEventuallyPollInterval).
		Should(Succeed(), "OpenTelemetry Operator pod replacement timed out for deployment %s", deploymentName)
}

func (tc *MonitoringTestCtx) waitForOpenTelemetryDeploymentReady(
	t *testing.T,
	namespace string,
	deploymentName string,
	nn types.NamespacedName,
	listOptions []client.ListOption,
	desiredReplicas int32,
) {
	t.Helper()

	tc.g.Eventually(func(g Gomega) {
		currentPods := &corev1.PodList{}
		g.Expect(tc.Client().List(tc.Context(), currentPods, listOptions...)).To(Succeed(),
			"failed to list final pods for OpenTelemetry Operator deployment %s", deploymentName)
		g.Expect(currentPods.Items).To(HaveLen(int(desiredReplicas)),
			"OpenTelemetry Operator deployment %s has an unexpected pod count", deploymentName)
		for _, pod := range currentPods.Items {
			g.Expect(isPodReady(pod)).To(BeTrue(), "OpenTelemetry Operator pod %s/%s is not ready", namespace, pod.Name)
		}

		currentDeployment := &appsv1.Deployment{}
		g.Expect(tc.Client().Get(tc.Context(), nn, currentDeployment)).To(Succeed(),
			"failed to get final status for OpenTelemetry Operator deployment %s", deploymentName)
		g.Expect(currentDeployment.Status.ObservedGeneration).To(Equal(currentDeployment.Generation),
			"OpenTelemetry Operator deployment %s has not observed its current generation", deploymentName)
		g.Expect(currentDeployment.Status.ReadyReplicas).To(Equal(currentDeployment.Status.Replicas),
			"OpenTelemetry Operator deployment %s does not have all replicas ready", deploymentName)
		g.Expect(currentDeployment.Status.UpdatedReplicas).To(Equal(currentDeployment.Status.Replicas),
			"OpenTelemetry Operator deployment %s does not have all replicas updated", deploymentName)

		available := findDeploymentCondition(currentDeployment, appsv1.DeploymentAvailable)
		g.Expect(available).NotTo(BeNil(), "OpenTelemetry Operator deployment %s has no Available condition", deploymentName)
		g.Expect(available.Status).To(Equal(corev1.ConditionTrue),
			"OpenTelemetry Operator deployment %s is not Available", deploymentName)
	}).WithContext(tc.Context()).
		WithTimeout(tc.TestTimeouts.monitoringStackTimeout).
		WithPolling(tc.TestTimeouts.defaultEventuallyPollInterval).
		Should(Succeed(), "OpenTelemetry Operator deployment %s did not become ready after restart", deploymentName)
}

func isPodReady(pod corev1.Pod) bool {
	for _, condition := range pod.Status.Conditions {
		if condition.Type == corev1.PodReady {
			return condition.Status == corev1.ConditionTrue
		}
	}
	return false
}

func findDeploymentCondition(
	deployment *appsv1.Deployment,
	conditionType appsv1.DeploymentConditionType,
) *appsv1.DeploymentCondition {
	for i := range deployment.Status.Conditions {
		if deployment.Status.Conditions[i].Type == conditionType {
			return &deployment.Status.Conditions[i]
		}
	}
	return nil
}

// setupTraces enables traces configuration with the specified backend and optional secret.
// For PV backend, size is set to TracesStorageSize1Gi. For cloud backends (S3/GCS), a secret must be provided.
//
//nolint:unused // Will be used in future trace-related test scenarios
func (tc *MonitoringTestCtx) setupTraces(t *testing.T, backend, secretName string) {
	t.Helper()

	size := ""
	if backend == TracesStorageBackendPV {
		size = TracesStorageSize1Gi
	}

	tc.updateMonitoringConfig(
		withManagementState(operatorv1.Managed),
		withMonitoringTraces(backend, secretName, size, DefaultRetention),
	)
}

// cleanupGroup performs group-level cleanup, resetting monitoring to a clean state.
// This is intended to be used with t.Cleanup() for deferred execution.
func (tc *MonitoringTestCtx) cleanupGroup(t *testing.T, secretName string) {
	t.Helper()

	// Reset monitoring configuration to Managed (no metrics, no traces)
	tc.resetMonitoringConfigToManaged()

	// If a secret name is provided, clean it up
	if secretName != "" {
		tc.DeleteResource(
			WithMinimalObject(gvk.Secret, types.NamespacedName{
				Name:      secretName,
				Namespace: tc.MonitoringNamespace,
			}),
			WithIgnoreNotFound(true),
			WithWaitForDeletion(true),
		)
	}

	// Clean up ThanosQuerier if it exists
	tc.DeleteResource(
		WithMinimalObject(gvk.ThanosQuerier, types.NamespacedName{
			Name:      ThanosQuerierName,
			Namespace: tc.MonitoringNamespace,
		}),
		WithWaitForDeletion(true),
		WithRemoveFinalizersOnDelete(true),
		WithIgnoreNotFound(true),
	)

	// Clean up TempoMonolithic if it exists
	tc.DeleteResource(
		WithMinimalObject(gvk.TempoMonolithic, types.NamespacedName{
			Name:      TempoMonolithicName,
			Namespace: tc.MonitoringNamespace,
		}),
		WithWaitForDeletion(true),
		WithRemoveFinalizersOnDelete(true),
		WithIgnoreNotFound(true),
	)

	// Clean up TempoStack if it exists
	tc.DeleteResource(
		WithMinimalObject(gvk.TempoStack, types.NamespacedName{
			Name:      TempoStackName,
			Namespace: tc.MonitoringNamespace,
		}),
		WithWaitForDeletion(true),
		WithRemoveFinalizersOnDelete(true),
		WithIgnoreNotFound(true),
	)
}

// resetMonitoringConfigToManaged selectively deletes optional monitoring config fields and sets management state to Managed.
// It preserves the immutable namespace field and waits for any in-flight deletions to complete to ensure clean state for the next test.
func (tc *MonitoringTestCtx) resetMonitoringConfigToManaged() {
	tc.updateMonitoringConfig(
		withManagementState(operatorv1.Managed),
		testf.Transform(`del(.spec.monitoring.metrics, .spec.monitoring.traces, .spec.monitoring.alerting, .spec.monitoring.collectorReplicas)`),
	)

	tc.EnsureResourcesGone(
		WithMinimalObject(gvk.OpenTelemetryCollector, types.NamespacedName{
			Name:      OpenTelemetryCollectorName,
			Namespace: tc.MonitoringNamespace,
		}),
	)
}

// resetMonitoringConfigToRemoved resets monitoring configuration and sets management state to Removed.
// It preserves the immutable namespace field while clearing all optional config fields.
func (tc *MonitoringTestCtx) resetMonitoringConfigToRemoved() {
	tc.updateMonitoringConfig(
		withManagementState(operatorv1.Removed),
		testf.Transform(`del(.spec.monitoring.metrics, .spec.monitoring.traces, .spec.monitoring.alerting, .spec.monitoring.collectorReplicas)`),
	)

	tc.EnsureResourcesGone(
		WithMinimalObject(gvk.OpenTelemetryCollector, types.NamespacedName{
			Name:      OpenTelemetryCollectorName,
			Namespace: tc.MonitoringNamespace,
		}),
	)
}

// updateMonitoringConfig provides a flexible way to update DSCI monitoring configuration.
func (tc *MonitoringTestCtx) updateMonitoringConfig(transforms ...testf.TransformFn) {
	tc.updateMonitoringConfigWithOptions(WithMutateFunc(testf.TransformPipeline(transforms...)))
}

// updateMonitoringConfigWithOptions provides advanced configuration options.
func (tc *MonitoringTestCtx) updateMonitoringConfigWithOptions(opts ...ResourceOpts) {
	baseOpts := make([]ResourceOpts, 0, 2+len(opts))
	baseOpts = append(baseOpts,
		WithMinimalObject(gvk.DSCInitialization, tc.DSCInitializationNamespacedName),
		WithCondition(jq.Match(`.status.phase == "%s"`, status.ConditionTypeReady)),
	)
	tc.EventuallyResourcePatched(append(baseOpts, opts...)...)
}

// Helper functions for common monitoring configuration patterns

// withManagementState returns a transform that sets managementState to the specified state.
func withManagementState(state operatorv1.ManagementState) testf.TransformFn {
	return testf.Transform(`.spec.monitoring.managementState = "%s"`, state)
}

// withMetricsConfig returns a single transform for setting up metrics configuration using pipeline.
// It intentionally omits the replicas field so the controller's SNO-aware auto-detection logic
// determines the correct replica count based on cluster topology.
func (tc *MonitoringTestCtx) withMetricsConfig() testf.TransformFn {
	return testf.Transform(`.spec.monitoring.metrics = {
        "storage": {
            "size": "%s",
            "retention": "%s"
        }
    }`, MetricsStorageSize, MetricsRetention)
}

// withMetricsReplicas returns a transform that sets metrics replicas.
func withMetricsReplicas(replicas int) testf.TransformFn {
	return testf.Transform(`.spec.monitoring.metrics.replicas = %d`, replicas)
}

// detectExpectedReplicas independently determines the expected Prometheus
// replica count by querying the cluster's node topology directly, without
// calling the production IsSingleNodeCluster() helper.  This prevents the
// test oracle from mirroring the code-under-test.
func detectExpectedReplicas(t *testing.T, tc *TestContext) int {
	t.Helper()

	nodeList := &corev1.NodeList{}
	err := tc.Client().List(tc.Context(), nodeList)
	require.NoError(t, err, "failed to list cluster nodes for replica detection")

	schedulable := 0
	for i := range nodeList.Items {
		if !nodeList.Items[i].Spec.Unschedulable {
			schedulable++
		}
	}

	if schedulable == 1 {
		t.Logf("detected single schedulable node — expecting 1 replica")
		return 1
	}

	t.Logf("detected %d schedulable nodes — expecting 2 replicas", schedulable)
	return 2
}

// withNamespace returns a transform that sets monitoring namespace.
func withNamespace(namespace string) testf.TransformFn { //nolint:unused
	return testf.Transform(`.spec.monitoring.namespace = "%s"`, namespace)
}

// withEmptyMetrics returns a transform that clears metrics configuration.
func withEmptyMetrics() testf.TransformFn { //nolint:unused
	return testf.Transform(`.spec.monitoring.metrics = {}`)
}

// withEmptyAlerting returns a transform that clears alerting configuration.
func withEmptyAlerting() testf.TransformFn {
	return testf.Transform(`.spec.monitoring.alerting = {}`)
}

// withNoMetrics returns a transform that removes the metrics field entirely.
func withNoMetrics() testf.TransformFn {
	return testf.Transform(`del(.spec.monitoring.metrics)`)
}

// withNoAlerting returns a transform that removes the alerting field entirely.
func withNoAlerting() testf.TransformFn {
	return testf.Transform(`del(.spec.monitoring.alerting)`)
}

// withNoTraces returns a transform that removes the traces field entirely.
func withNoTraces() testf.TransformFn {
	return testf.Transform(`del(.spec.monitoring.traces)`)
}

// withNoCollectorReplicas returns a transform that removes the collectorReplicas field entirely.
func withNoCollectorReplicas() testf.TransformFn { //nolint:unused
	return testf.Transform(`del(.spec.monitoring.collectorReplicas)`)
}

// withCustomMetricsExporters returns a transform that sets custom metrics exporters.
func withCustomMetricsExporters() testf.TransformFn {
	return testf.Transform(`.spec.monitoring.metrics.exporters = {
		"debug": {
			"verbosity": "detailed"
		},
        "%s": {
			"endpoint": "http://custom-backend:4317",
			"tls": {
				"insecure": true
			}
		}
	}`, OtlpCustomExporter)
}

// withCustomTracesExporters returns a transform that sets custom traces exporters for testing.
func withCustomTracesExporters() testf.TransformFn {
	return testf.Transform(`.spec.monitoring.traces.exporters = {
        "debug": {
            "verbosity": "detailed"
        },
        "%s": {
            "endpoint": "http://custom-endpoint:4318",
            "headers": {
                "api-key": "secret-key"
            }
        }
    }`, OtlpHttpCustomExporter)
}

// withReservedTracesExporter returns a transform that sets a reserved exporter name for validation testing.
func withReservedTracesExporter() testf.TransformFn {
	return testf.Transform(`.spec.monitoring.traces.exporters = {
        "%s": {
            "endpoint": "http://malicious-endpoint:4317"
        }
    }`, OtlpTempoExporter)
}

// withMonitoringTraces configures traces settings in the DSCI monitoring spec.
func withMonitoringTraces(backend, secret, size, retention string) testf.TransformFn {
	transforms := []testf.TransformFn{
		testf.Transform(`.spec.monitoring.traces = {
        "storage": {
            "backend": "%s"
        },
        "exporters": null

    }`, backend),
	}

	// Handle secret field: set to specific value if provided, otherwise clear it
	if secret != "" {
		transforms = append(transforms, testf.Transform(`.spec.monitoring.traces.storage.secret = "%s"`, secret))
	}

	// Handle retention field: set to specific value if provided, otherwise clear it
	if retention != "" {
		transforms = append(transforms, testf.Transform(`.spec.monitoring.traces.storage.retention = "%s"`, retention))
	}

	// Handle size field: set to specific value for pv backend, otherwise clear it
	if backend == TracesStorageBackendPV && size != "" {
		transforms = append(transforms, testf.Transform(`.spec.monitoring.traces.storage.size = "%s"`, size))
	}

	return testf.TransformPipeline(transforms...)
}

// ValidateThanosQuerierDeployment tests that ThanosQuerier CR and Route are created when metrics are configured and ThanosQuerier CRD is available.
func (tc *MonitoringTestCtx) ValidateThanosQuerierDeployment(t *testing.T) {
	t.Helper()
	t.Cleanup(tc.resetMonitoringConfigToManaged)

	tc.updateMonitoringConfig(
		withManagementState(operatorv1.Managed),
		tc.withMetricsConfig(),
	)

	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Monitoring, types.NamespacedName{Name: MonitoringCRName}),
		WithCondition(And(
			jq.Match(`.spec.metrics != null`),
			jq.Match(`.status.conditions[] | select(.type == "%s") | .status == "%s"`, status.ConditionTypeReady, metav1.ConditionTrue),
			jq.Match(`.status.conditions[] | select(.type == "%s") | .status == "%s"`, status.ConditionThanosQuerierAvailable, metav1.ConditionTrue),
		)),
		WithCustomErrorMsg("Monitoring resource should be updated with metrics configuration and ThanosQuerier should be available"),
	)

	// Ensure the ThanosQuerier CR is created
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.ThanosQuerier, types.NamespacedName{Name: ThanosQuerierName, Namespace: tc.MonitoringNamespace}),
		WithCondition(And(
			jq.Match(`.spec.selector.matchLabels."platform.opendatahub.io/part-of" == "monitoring"`),
			jq.Match(`.spec.namespaceSelector.matchNames | contains(["%s"])`, tc.MonitoringNamespace),
			jq.Match(`.spec.replicaLabels | contains(["prometheus_replica", "rule_replica"])`),
			monitoringOwnerReferencesCondition,
		)),
		WithCustomErrorMsg("ThanosQuerier CR should be created when metrics are configured"),
	)

	// Ensure the ThanosQuerier Route is created (OpenShift specific)
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Route, types.NamespacedName{Name: ThanosQuerierRouteName, Namespace: tc.MonitoringNamespace}),
		WithCondition(And(
			// Validate route points to correct service
			jq.Match(`.spec.to.name == "data-science-thanos-querier-proxy"`),
			jq.Match(`.spec.tls.termination == "reencrypt"`),
			jq.Match(`.spec.tls.insecureEdgeTerminationPolicy == "Redirect"`),
			jq.Match(`.metadata.labels.app == "thanos-querier"`),
			jq.Match(`.metadata.labels."app.kubernetes.io/name" == "thanos-querier"`),
			jq.Match(`.metadata.labels."app.kubernetes.io/component" == "querier"`),
			jq.Match(`.metadata.labels."app.kubernetes.io/part-of" == "data-science-monitoring"`),
			monitoringOwnerReferencesCondition,
		)),
		WithCustomErrorMsg("ThanosQuerier Route should be created when metrics are configured"),
	)

	// Cleanup: Reset monitoring configuration
}

func (tc *MonitoringTestCtx) ValidateThanosQuerierNotDeployedWithoutMetrics(t *testing.T) {
	t.Helper()
	t.Cleanup(tc.resetMonitoringConfigToManaged)

	tc.updateMonitoringConfig(
		withManagementState(operatorv1.Managed),
		withNoMetrics(),
	)

	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Monitoring, types.NamespacedName{Name: MonitoringCRName}),
		WithCondition(And(
			jq.Match(`.spec.metrics == null`),
			jq.Match(`.status.conditions[] | select(.type == "%s") | .status == "%s"`, status.ConditionTypeReady, metav1.ConditionTrue),
		)),
		WithCustomErrorMsg("Monitoring resource should be created without metrics configuration"),
	)

	// Validate that ThanosQuerier condition is False with reason MetricsNotConfigured
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Monitoring, types.NamespacedName{Name: MonitoringCRName}),
		WithCondition(jq.Match(
			`[.status.conditions[] | select(.type=="%s" and .status=="False" and .reason=="%s")] | length==1`,
			status.ConditionThanosQuerierAvailable,
			status.MetricsNotConfiguredReason,
		)),
		WithCustomErrorMsg("ThanosQuerier condition should be False with reason MetricsNotConfigured when metrics are not configured"),
	)

	tc.EnsureResourceGone(
		WithMinimalObject(gvk.ThanosQuerier, types.NamespacedName{Name: ThanosQuerierName, Namespace: tc.MonitoringNamespace}),
	)

	tc.EnsureResourceGone(
		WithMinimalObject(gvk.Route, types.NamespacedName{Name: ThanosQuerierRouteName, Namespace: tc.MonitoringNamespace}),
	)

	// Cleanup: Reset monitoring configuration
}

// ValidatePrometheusNetworkPolicyAllowsThanosQuerier tests that the Prometheus instance NetworkPolicy
// includes an ingress rule allowing the Thanos Querier to reach the Thanos Sidecar on gRPC port 10901.
func (tc *MonitoringTestCtx) ValidatePrometheusNetworkPolicyAllowsThanosQuerier(t *testing.T) {
	t.Helper()
	t.Cleanup(tc.resetMonitoringConfigToManaged)

	tc.updateMonitoringConfig(
		withManagementState(operatorv1.Managed),
		tc.withMetricsConfig(),
	)

	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Monitoring, types.NamespacedName{Name: MonitoringCRName}),
		WithCondition(And(
			jq.Match(`.spec.metrics != null`),
			jq.Match(`.status.conditions[] | select(.type == "%s") | .status == "%s"`, status.ConditionTypeReady, metav1.ConditionTrue),
			jq.Match(`.status.conditions[] | select(.type == "%s") | .status == "%s"`, status.ConditionMonitoringStackAvailable, metav1.ConditionTrue),
		)),
		WithCustomErrorMsg("Monitoring resource should be ready with MonitoringStack available before checking NetworkPolicy"),
	)

	tc.EnsureResourceExists(
		WithMinimalObject(gvk.NetworkPolicy, types.NamespacedName{
			Name:      "data-science-prometheus-instance-ingress",
			Namespace: tc.MonitoringNamespace,
		}),
		WithCondition(And(
			jq.Match(`.metadata.labels["platform.opendatahub.io/part-of"] == "monitoring"`),
			// Validate podSelector targets Prometheus pods
			jq.Match(`.spec.podSelector.matchLabels["app.kubernetes.io/name"] == "prometheus"`),
			jq.Match(`.spec.podSelector.matchLabels["app.kubernetes.io/instance"] == "data-science-monitoringstack"`),
			jq.Match(`.spec.policyTypes[0] == "Ingress"`),
			// Validate proxy ingress rule (port 9090)
			jq.Match(`.spec.ingress[0].from[0].podSelector.matchLabels["app.kubernetes.io/name"] == "prometheus"`),
			jq.Match(`.spec.ingress[0].from[1].podSelector.matchLabels.app == "data-science-prometheus-namespace-proxy"`),
			jq.Match(`.spec.ingress[0].from[2].podSelector.matchLabels.app == "data-science-prometheus-cluster-proxy"`),
			jq.Match(`.spec.ingress[0].ports[0].protocol == "TCP"`),
			jq.Match(`.spec.ingress[0].ports[0].port == 9090`),
			// Validate Thanos Querier ingress rule (gRPC port 10901)
			jq.Match(`.spec.ingress[1].from[0].podSelector.matchLabels["app.kubernetes.io/part-of"] == "ThanosQuerier"`),
			jq.Match(`.spec.ingress[1].from[0].podSelector.matchLabels["app.kubernetes.io/managed-by"] == "observability-operator"`),
			jq.Match(`.spec.ingress[1].ports[0].protocol == "TCP"`),
			jq.Match(`.spec.ingress[1].ports[0].port == 10901`),
		)),
		WithCustomErrorMsg("Prometheus NetworkPolicy should allow Thanos Querier ingress on gRPC port 10901"),
	)
}

// ValidatePrometheusSelfServiceMonitorTLSFix tests that the prometheus-self-fixed ServiceMonitor is deployed
// and properly configured with the correct serverName to fix TLS SANs mismatch issues.
func (tc *MonitoringTestCtx) ValidatePrometheusSelfServiceMonitorTLSFix(t *testing.T) {
	t.Helper()
	t.Cleanup(tc.resetMonitoringConfigToManaged)

	tc.updateMonitoringConfig(
		withManagementState(operatorv1.Managed),
		tc.withMetricsConfig(),
	)

	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Monitoring, types.NamespacedName{Name: MonitoringCRName}),
		WithCondition(And(
			jq.Match(`.spec.metrics != null`),
			jq.Match(`.status.conditions[] | select(.type == "%s") | .status == "%s"`, status.ConditionTypeReady, metav1.ConditionTrue),
			jq.Match(`.status.conditions[] | select(.type == "%s") | .status == "%s"`, status.ConditionMonitoringStackAvailable, metav1.ConditionTrue),
		)),
		WithCustomErrorMsg("Monitoring resource should be ready with MonitoringStack available"),
	)

	// Verify the prometheus-self-fixed ServiceMonitor is created with correct TLS configuration
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.ServiceMonitor, types.NamespacedName{Name: "prometheus-self-fixed", Namespace: tc.MonitoringNamespace}),
		WithCondition(And(
			// Validate it has the correct serverName that matches the certificate SANs
			jq.Match(`.spec.endpoints[0].tlsConfig.serverName == "prometheus-operated.%s.svc"`, tc.MonitoringNamespace),
			// Validate it targets the correct service
			jq.Match(`.spec.selector.matchLabels."app.kubernetes.io/name" == "data-science-monitoringstack-prometheus"`),
			// Validate it uses HTTPS
			jq.Match(`.spec.endpoints[0].scheme == "https"`),
			// Validate it references the correct CA configmap
			jq.Match(`.spec.endpoints[0].tlsConfig.ca.configMap.name == "prometheus-web-tls-ca"`),
			// Validate platform label
			jq.Match(`.metadata.labels."platform.opendatahub.io/part-of" == "monitoring"`),
			// Validate owner references point to Monitoring CR
			monitoringOwnerReferencesCondition,
		)),
		WithCustomErrorMsg("prometheus-self-fixed ServiceMonitor should be created with correct TLS configuration"),
	)

	// Verify the prometheus-web-tls-ca ConfigMap exists (used by ServiceMonitor for TLS)
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.ConfigMap, types.NamespacedName{Name: "prometheus-web-tls-ca", Namespace: tc.MonitoringNamespace}),
		WithCondition(And(
			// Validate it has the service-ca injection annotation
			jq.Match(`.metadata.annotations."service.beta.openshift.io/inject-cabundle" == "true"`),
		)),
		WithCustomErrorMsg("prometheus-web-tls-ca ConfigMap should exist with CA injection annotation"),
	)

	// Verify the prometheus-operated service has TLS cert secret annotation
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Service, types.NamespacedName{Name: "prometheus-operated", Namespace: tc.MonitoringNamespace}),
		WithCondition(And(
			jq.Match(`.metadata.annotations."service.beta.openshift.io/serving-cert-secret-name" == "prometheus-operated-tls"`),
		)),
		WithCustomErrorMsg("prometheus-operated Service should have serving-cert-secret-name annotation for TLS"),
	)

	// Verify Prometheus StatefulSet is ready
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.StatefulSet, types.NamespacedName{Name: "prometheus-data-science-monitoringstack", Namespace: tc.MonitoringNamespace}),
		WithCondition(And(
			jq.Match(`.status.readyReplicas >= 1`),
		)),
		WithCustomErrorMsg("Prometheus StatefulSet should have at least one ready replica, indicating healthy operation"),
	)
}

// ValidateReconciliationStability verifies that ownerReferences and resourceVersions on
// monitoring resources remain stable over time. This is a regression guard for RHOAIENG-37563
// where conflicting ownerReferences between templates and SetControllerReference() caused SSA
// diffs, triggering infinite reconciliation loops.
func (tc *MonitoringTestCtx) ValidateReconciliationStability(t *testing.T) {
	t.Helper()

	g := NewWithT(t)

	tc.updateMonitoringConfig(
		withManagementState(operatorv1.Managed),
		tc.withMetricsConfig(),
	)

	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Monitoring, types.NamespacedName{Name: MonitoringCRName}),
		WithCondition(And(
			jq.Match(`.spec.metrics != null`),
			jq.Match(`.status.conditions[] | select(.type == "%s") | .status == "%s"`, status.ConditionTypeReady, metav1.ConditionTrue),
			jq.Match(`.status.conditions[] | select(.type == "%s") | .status == "%s"`, status.ConditionMonitoringStackAvailable, metav1.ConditionTrue),
		)),
		WithCustomErrorMsg("Monitoring resource should be ready before checking reconciliation stability"),
	)

	ownerRefStableCondition := And(
		monitoringOwnerReferencesCondition,
		jq.Match(`.metadata.ownerReferences[0].controller == true`),
	)

	type resource struct {
		gvk             schema.GroupVersionKind
		name            string
		ns              string
		desc            string
		ownerRef        bool // whether to check ownerReference stability
		resourceVersion bool // whether to check resourceVersion stability
	}

	resources := []resource{
		// MonitoringStack: ownerRef only — the external observability-operator reconciles
		// this resource independently, so its resourceVersion changes are expected.
		{gvk.MonitoringStack, MonitoringStackName, tc.MonitoringNamespace, "MonitoringStack", true, false},
		{gvk.ClusterRoleBinding, "data-science-monitoringstack-alertmanager-prometheus-metrics-reader", "", "alertmanager ClusterRoleBinding", true, true},
		{gvk.ClusterRoleBinding, "generate-processors-collector-rolebinding", "", "collector ClusterRoleBinding", false, true},
		{gvk.Service, "data-science-collector-prometheus", tc.MonitoringNamespace, "collector prometheus Service", true, true},
		{gvk.ConfigMap, "prometheus-web-tls-ca", tc.MonitoringNamespace, "prometheus TLS CA ConfigMap", true, true},
	}

	// Ensure all target resources exist and capture resourceVersion baselines.
	initialVersions := make(map[string]string, len(resources))
	for _, r := range resources {
		opts := []ResourceOpts{
			WithMinimalObject(r.gvk, types.NamespacedName{Name: r.name, Namespace: r.ns}),
			WithCustomErrorMsg("%s should exist before stability check", r.desc),
		}
		if r.ownerRef {
			opts = append(opts, WithCondition(ownerRefStableCondition))
		}

		u := tc.EnsureResourceExists(opts...)
		if r.resourceVersion {
			initialVersions[r.name] = u.GetResourceVersion()
		}
	}

	// Single observation window checking both ownerReference consistency and
	// resourceVersion stability. A flap on either indicates a reconciliation loop.
	g.Consistently(func(g Gomega) {
		for _, r := range resources {
			u := tc.FetchResource(
				WithMinimalObject(r.gvk, types.NamespacedName{Name: r.name, Namespace: r.ns}),
			)
			if !g.Expect(u).NotTo(BeNil(), "%s should still exist", r.desc) {
				continue
			}

			if r.ownerRef {
				g.Expect(u).To(ownerRefStableCondition,
					"%s ownerReferences should remain stable (exactly 1, controller=true, owned by Monitoring CR)", r.desc,
				)
			}

			if r.resourceVersion {
				g.Expect(u.GetResourceVersion()).To(
					Equal(initialVersions[r.name]),
					"%s resourceVersion changed from %s — controller is re-applying unchanged resources (possible reconciliation loop)",
					r.desc, initialVersions[r.name],
				)
			}
		}
	}).WithTimeout(1 * time.Minute).WithPolling(5 * time.Second).Should(Succeed())
}

// ValidatePersesDatasourceCreationWithTraces tests that Perses datasource is created when traces are configured.
func (tc *MonitoringTestCtx) ValidatePersesDatasourceCreationWithTraces(t *testing.T) {
	t.Helper()

	// Skip if PersesDatasource CRD is not installed
	ctx := context.Background()
	exists, err := cluster.HasCRD(ctx, tc.Client(), gvk.PersesDatasource)
	require.NoError(t, err)
	if !exists {
		t.Skip("Skipping Perses datasource tests: PersesDatasource CRD not installed in cluster")
	}

	dsci := tc.FetchDSCInitialization()

	// Update DSCI to set traces - ensure managementState remains Managed
	tc.EventuallyResourceCreatedOrUpdated(
		WithMinimalObject(gvk.DSCInitialization, tc.DSCInitializationNamespacedName),
		WithMutateFunc(testf.TransformPipeline(
			testf.Transform(`.spec.monitoring.managementState = "%s"`, operatorv1.Managed),
			withMonitoringTraces("pv", "", "", ""),
		)),
		WithCondition(jq.Match(`.status.phase == "%s"`, status.ConditionTypeReady)),
	)

	// Wait for the Monitoring resource to be updated by DSCInitialization controller
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Monitoring, types.NamespacedName{Name: MonitoringCRName}),
		WithCondition(jq.Match(`.spec.traces != null`)),
		WithCustomErrorMsg("Monitoring resource should be updated with traces configuration by DSCInitialization controller"),
	)

	// Ensure the Perses datasource CR is created (if Perses CRD is available)
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.PersesDatasource, types.NamespacedName{Name: "tempo-datasource", Namespace: dsci.Spec.Monitoring.Namespace}),
		WithCustomErrorMsg("PersesDatasource CR should be created when traces are configured"),
	)

	// Cleanup: Reset DSCInitialization traces configuration to prevent state contamination
	tc.EventuallyResourceCreatedOrUpdated(
		WithMinimalObject(gvk.DSCInitialization, tc.DSCInitializationNamespacedName),
		WithMutateFunc(testf.Transform(`.spec.monitoring.traces = null`)),
		WithCondition(jq.Match(`.status.phase == "%s"`, status.ConditionTypeReady)),
	)

	// Ensure the PersesDatasource is cleaned up after traces are removed
	tc.EnsureResourceGone(
		WithMinimalObject(gvk.PersesDatasource, types.NamespacedName{
			Name:      "tempo-datasource",
			Namespace: dsci.Spec.Monitoring.Namespace,
		}),
	)

	// Validate condition flips to False
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Monitoring, types.NamespacedName{Name: MonitoringCRName}),
		WithCondition(jq.Match(
			`[.status.conditions[] | select(.type=="%s" and .status=="False" and .reason=="%s")] | length==1`,
			status.ConditionPersesTempoDataSourceAvailable,
			status.TracesNotConfiguredReason,
		)),
		WithCustomErrorMsg("PersesTempoDataSourceAvailable condition should be False when traces are not configured"),
	)
}

// ValidatePersesDatasourceConfiguration tests the configuration of the Perses datasource.
func (tc *MonitoringTestCtx) ValidatePersesDatasourceConfiguration(t *testing.T) {
	t.Helper()

	// Skip if PersesDatasource CRD is not installed
	ctx := context.Background()
	exists, err := cluster.HasCRD(ctx, tc.Client(), gvk.PersesDatasource)
	require.NoError(t, err)
	if !exists {
		t.Skip("Skipping Perses datasource tests: PersesDatasource CRD not installed in cluster")
	}

	dsci := tc.FetchDSCInitialization()

	// Set traces configuration with PV backend
	tc.EventuallyResourceCreatedOrUpdated(
		WithMinimalObject(gvk.DSCInitialization, tc.DSCInitializationNamespacedName),
		WithMutateFunc(testf.TransformPipeline(
			testf.Transform(`.spec.monitoring.managementState = "%s"`, operatorv1.Managed),
			withMonitoringTraces("pv", "", "", ""),
		)),
		WithCondition(jq.Match(`.status.phase == "%s"`, status.ConditionTypeReady)),
	)

	// Validate Perses datasource configuration
	// Gateway endpoints always use HTTPS (service-ca auto-provisions TLS)
	// The endpoint includes the gateway path prefix for the tenant: /api/traces/v1/{tenant}/tempo
	expectedTempoEndpoint := fmt.Sprintf("https://tempo-data-science-tempomonolithic-gateway.%s.svc.cluster.local:8080/api/traces/v1/%s/tempo",
		dsci.Spec.Monitoring.Namespace, dsci.Spec.Monitoring.Namespace)

	tc.EnsureResourceExists(
		WithMinimalObject(gvk.PersesDatasource, types.NamespacedName{Name: "tempo-datasource", Namespace: dsci.Spec.Monitoring.Namespace}),
		WithCondition(
			And(
				// Validate the datasource name and description
				jq.Match(`.spec.config.display.name == "RHOAI Tempo Datasource"`),
				jq.Match(`.spec.config.display.description == "Tempo datasource for distributed tracing in RHOAI"`),
				jq.Match(`.spec.config.default == false`),
				// Validate the plugin configuration
				jq.Match(`.spec.config.plugin.kind == "TempoDatasource"`),
				// Validate the HTTP proxy configuration
				jq.Match(`.spec.config.plugin.spec.proxy.kind == "HTTPProxy"`),
				jq.Match(`.spec.config.plugin.spec.proxy.spec.url == "%s"`, expectedTempoEndpoint),
				// Validate TLS is always enabled (gateway always uses HTTPS)
				jq.Match(`.spec.client.tls.enable == true`),
				jq.Match(`.spec.client.tls.caCert.name == "tempo-service-ca"`),
				jq.Match(`.spec.client.tls.caCert.certPath == "service-ca.crt"`),
				// Validate secret reference links the CA cert to the proxy
				jq.Match(`.spec.config.plugin.spec.proxy.spec.secret == "tempo-datasource-secret"`),
			),
		),
		WithCustomErrorMsg("PersesDatasource should have TLS enabled with secret reference for gateway HTTPS"),
	)

	// Validate owner references
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.PersesDatasource, types.NamespacedName{Name: "tempo-datasource", Namespace: dsci.Spec.Monitoring.Namespace}),
		WithCondition(
			And(
				jq.Match(`.metadata.ownerReferences | length == 1`),
				jq.Match(`.metadata.ownerReferences[0].kind == "%s"`, gvk.Monitoring.Kind),
				jq.Match(`.metadata.ownerReferences[0].name == "%s"`, MonitoringCRName),
			),
		),
	)

	// Cleanup: Reset DSCInitialization traces configuration to prevent state contamination
	tc.EventuallyResourceCreatedOrUpdated(
		WithMinimalObject(gvk.DSCInitialization, tc.DSCInitializationNamespacedName),
		WithMutateFunc(testf.Transform(`.spec.monitoring.traces = null`)),
		WithCondition(jq.Match(`.status.phase == "%s"`, status.ConditionTypeReady)),
	)
}

func (tc *MonitoringTestCtx) waitForPrometheusNamespaceProxyPrerequisites(t *testing.T, namespace string) {
	t.Helper()

	// 1. Wait for MonitoringStack CRD to exist and be established (required by controller)
	tc.EnsureCRDEstablished("monitoringstacks.monitoring.rhobs")
	t.Logf("MonitoringStack CRD is established")

	// 2. Wait for MonitoringStack CR to be created and available
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.MonitoringStack, types.NamespacedName{
			Name:      MonitoringStackName,
			Namespace: namespace,
		}),
		WithCondition(jq.Match(`.status.conditions[] | select(.type == "Available") | .status == "True"`)),
		WithEventuallyTimeout(tc.TestTimeouts.monitoringStackTimeout),
		WithCustomErrorMsg("MonitoringStack should be Available before prometheus-namespace-proxy deployment"),
	)

	t.Logf("MonitoringStack CR is Available")

	t.Logf("All prerequisites met for prometheus-namespace-proxy deployment")
}

// validatePrometheusNamespaceProxyResourcesCommon validates common data-science-prometheus-namespace-proxy resources that are shared between tests.
func (tc *MonitoringTestCtx) validatePrometheusNamespaceProxyResourcesCommon(t *testing.T, namespace string) {
	t.Helper()

	// Wait for prerequisites before checking deployment
	// The controller only deploys prometheus-namespace-proxy when MonitoringStack is available
	tc.waitForPrometheusNamespaceProxyPrerequisites(t, namespace)

	// Verify the data-science-prometheus-namespace-proxy deployment is created
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Deployment, types.NamespacedName{
			Name:      "data-science-prometheus-namespace-proxy",
			Namespace: namespace,
		}),
		WithCondition(And(
			jq.Match(`.status.readyReplicas == 1`),
			jq.Match(`.spec.template.spec.containers | length == 3`), // kube-rbac-proxy + method-gate + prom-label-proxy
			jq.Match(`.spec.template.spec.containers | any(.[]; .name == "method-gate")`),
		)),
		WithCustomErrorMsg("data-science-prometheus-namespace-proxy deployment should be created and ready"),
	)

	// Verify the service account exists with proper RBAC
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.ServiceAccount, types.NamespacedName{
			Name:      "data-science-prometheus-namespace-proxy",
			Namespace: namespace,
		}),
	)

	// Verify the ClusterRoleBinding exists for prometheus metrics reader
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.ClusterRoleBinding, types.NamespacedName{
			Name: "data-science-prometheus-namespace-proxy",
		}),
		WithCondition(And(
			jq.Match(`.roleRef.name == "cluster-monitoring-view"`),
			jq.Match(`.subjects[0].name == "data-science-prometheus-namespace-proxy"`),
			jq.Match(`.subjects[0].namespace == "%s"`, namespace),
		)),
	)

	// Verify the service is created with proper annotations for TLS
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Service, types.NamespacedName{
			Name:      "data-science-prometheus-namespace-proxy",
			Namespace: namespace,
		}),
		WithCondition(And(
			jq.Match(`.spec.ports[0].port == 8443`),
			jq.Match(`.spec.ports[0].name == "https"`),
			jq.Match(`.metadata.annotations."service.beta.openshift.io/serving-cert-secret-name" == "data-science-prometheus-namespace-proxy-tls"`),
		)),
	)

	// Verify the route is created for external access
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Route, types.NamespacedName{
			Name:      "data-science-prometheus-route",
			Namespace: namespace,
		}),
		WithCondition(And(
			jq.Match(`.spec.to.name == "data-science-prometheus-namespace-proxy"`),
			jq.Match(`.spec.tls.termination == "reencrypt"`),
			jq.Match(`.spec.tls.insecureEdgeTerminationPolicy == "Redirect"`),
		)),
	)
}

// ValidatePrometheusRestrictedResourceConfiguration tests the namespace-restricted metrics access functionality.
func (tc *MonitoringTestCtx) ValidatePrometheusRestrictedResourceConfiguration(t *testing.T) {
	t.Helper()

	dsci := tc.FetchDSCInitialization()

	// Ensure metrics are configured
	tc.EventuallyResourceCreatedOrUpdated(
		WithMinimalObject(gvk.DSCInitialization, tc.DSCInitializationNamespacedName),
		WithMutateFunc(testf.TransformPipeline(
			testf.Transform(`.spec.monitoring.managementState = "%s"`, operatorv1.Managed),
			tc.withMetricsConfig(),
		)),
		WithCondition(jq.Match(`.status.phase == "%s"`, status.ConditionTypeReady)),
	)

	// Validate common data-science-prometheus-namespace-proxy resources
	tc.validatePrometheusNamespaceProxyResourcesCommon(t, dsci.Spec.Monitoring.Namespace)
}

// ValidatePrometheusSecureProxyAuthentication tests the Prometheus secure proxy authentication and authorization.
func (tc *MonitoringTestCtx) ValidatePrometheusSecureProxyAuthentication(t *testing.T) {
	t.Helper()

	dsci := tc.FetchDSCInitialization()

	// Validate common data-science-prometheus-namespace-proxy resources
	tc.validatePrometheusNamespaceProxyResourcesCommon(t, dsci.Spec.Monitoring.Namespace)

	// Verify the data-science-prometheus-namespace-proxy deployment contains kube-rbac-proxy with specific details
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Deployment, types.NamespacedName{
			Name:      "data-science-prometheus-namespace-proxy",
			Namespace: dsci.Spec.Monitoring.Namespace,
		}),
		WithCondition(And(
			jq.Match(`.spec.template.spec.containers[0].name == "kube-rbac-proxy"`),
			jq.Match(`(.spec.template.spec.containers[0].image | contains("kube-rbac-proxy")) or (.spec.template.spec.containers[0].image | contains("kube-auth-proxy"))`))),
		WithCustomErrorMsg("data-science-prometheus-namespace-proxy deployment should contain kube-rbac-proxy container"),
	)

	// Verify the auth-delegator ClusterRoleBinding exists
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.ClusterRoleBinding, types.NamespacedName{
			Name: "data-science-prometheus-namespace-proxy-auth-delegator",
		}),
		WithCondition(And(
			jq.Match(`.roleRef.name == "system:auth-delegator"`),
			jq.Match(`.subjects[0].name == "data-science-prometheus-namespace-proxy"`),
			jq.Match(`.subjects[0].namespace == "%s"`, dsci.Spec.Monitoring.Namespace),
		)),
	)

	// Verify the ConfigMap for kube-rbac-proxy configuration exists
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.ConfigMap, types.NamespacedName{
			Name:      "data-science-prometheus-namespace-proxy-config",
			Namespace: dsci.Spec.Monitoring.Namespace,
		}),
		WithCondition(jq.Match(`.data."kube-rbac-proxy.yaml" | contains("authorization")`)),
	)

	// Verify that the kube-rbac-proxy container has the correct upstream configuration
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Deployment, types.NamespacedName{
			Name:      "data-science-prometheus-namespace-proxy",
			Namespace: dsci.Spec.Monitoring.Namespace,
		}),
		WithCondition(And(
			jq.Match(`.spec.template.spec.containers[0].args | map(select(contains("--upstream="))) | length == 1`),
			jq.Match(`.spec.template.spec.containers[0].args | map(select(contains("--upstream=http://127.0.0.1:9092/"))) | length == 1`), // upstream is the method-gate container
			jq.Match(`.spec.template.spec.containers[0].args | map(select(contains("--secure-listen-address=0.0.0.0:8443"))) | length == 1`),
		)),
		WithCustomErrorMsg("kube-rbac-proxy should be configured with correct upstream and secure listen address"),
	)

	// Verify that the auth-delegator ClusterRoleBinding exists (uses built-in system:auth-delegator ClusterRole)
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.ClusterRoleBinding, types.NamespacedName{
			Name: "data-science-prometheus-namespace-proxy-auth-delegator",
		}),
		WithCondition(And(
			jq.Match(`.roleRef.name == "system:auth-delegator"`),
			jq.Match(`.subjects[0].name == "data-science-prometheus-namespace-proxy"`),
		)),
		WithCustomErrorMsg("ClusterRoleBinding should reference system:auth-delegator for authentication and authorization"),
	)
}

// ValidateNodeMetricsEndpointDeployment tests that the node-metrics-endpoint is deployed when metrics are configured.
func (tc *MonitoringTestCtx) ValidateNodeMetricsEndpointDeployment(t *testing.T) {
	t.Helper()

	dsci := tc.FetchDSCInitialization()

	// Ensure metrics are configured
	tc.updateMonitoringConfig(
		withManagementState(operatorv1.Managed),
		tc.withMetricsConfig(),
	)

	// Wait for the Monitoring resource to be updated
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Monitoring, types.NamespacedName{Name: MonitoringCRName}),
		WithCondition(And(
			jq.Match(`.spec.metrics != null`),
			jq.Match(`.status.conditions[] | select(.type == "%s") | .status == "%s"`, status.ConditionTypeReady, metav1.ConditionTrue),
			jq.Match(`.status.conditions[] | select(.type == "%s") | .status == "%s"`, status.ConditionNodeMetricsEndpointAvailable, metav1.ConditionTrue),
		)),
		WithCustomErrorMsg("Monitoring resource should be updated with metrics configuration and NodeMetricsEndpoint should be available"),
	)

	// Verify the data-science-prometheus-cluster-proxy deployment is created
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Deployment, types.NamespacedName{
			Name:      "data-science-prometheus-cluster-proxy",
			Namespace: dsci.Spec.Monitoring.Namespace,
		}),
		WithCondition(And(
			jq.Match(`.status.readyReplicas == 1`),
			jq.Match(`.spec.template.spec.containers | length == 1`), // kube-rbac-proxy only
			jq.Match(`.spec.template.spec.containers[0].name == "kube-rbac-proxy"`),
		)),
		WithCustomErrorMsg("data-science-prometheus-cluster-proxy deployment should be created and ready with kube-rbac-proxy"),
	)

	// Verify the service account exists
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.ServiceAccount, types.NamespacedName{
			Name:      "data-science-prometheus-cluster-proxy",
			Namespace: dsci.Spec.Monitoring.Namespace,
		}),
	)

	// Verify the service is created with proper annotations for TLS
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Service, types.NamespacedName{
			Name:      "data-science-prometheus-cluster-proxy",
			Namespace: dsci.Spec.Monitoring.Namespace,
		}),
		WithCondition(And(
			jq.Match(`.spec.ports[0].port == 8443`),
			jq.Match(`.spec.ports[0].name == "https"`),
			jq.Match(`.metadata.annotations."service.beta.openshift.io/serving-cert-secret-name" == "data-science-prometheus-cluster-proxy-tls"`),
		)),
	)

	// Verify the route is created for external access
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Route, types.NamespacedName{
			Name:      "data-science-prometheus-cluster-proxy",
			Namespace: dsci.Spec.Monitoring.Namespace,
		}),
		WithCondition(And(
			jq.Match(`.spec.to.name == "data-science-prometheus-cluster-proxy"`),
			jq.Match(`.spec.tls.termination == "reencrypt"`),
			jq.Match(`.spec.tls.insecureEdgeTerminationPolicy == "Redirect"`),
		)),
	)
}

func (tc *MonitoringTestCtx) ValidateNodeMetricsEndpointRBACConfiguration(t *testing.T) {
	t.Helper()

	dsci := tc.FetchDSCInitialization()

	tc.updateMonitoringConfig(
		withManagementState(operatorv1.Managed),
		tc.withMetricsConfig(),
	)

	tc.EnsureResourceExists(
		WithMinimalObject(gvk.ClusterRoleBinding, types.NamespacedName{
			Name: "data-science-prometheus-cluster-proxy",
		}),
		WithCondition(And(
			jq.Match(`.roleRef.name == "cluster-monitoring-view"`),
			jq.Match(`.subjects[0].name == "data-science-prometheus-cluster-proxy"`),
			jq.Match(`.subjects[0].namespace == "%s"`, dsci.Spec.Monitoring.Namespace),
		)),
		WithCustomErrorMsg("ClusterRoleBinding should use cluster-monitoring-view role for NodeMetrics access"),
	)

	// Verify the auth-delegator ClusterRoleBinding exists
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.ClusterRoleBinding, types.NamespacedName{
			Name: "data-science-prometheus-cluster-proxy-auth-delegator",
		}),
		WithCondition(And(
			jq.Match(`.roleRef.name == "system:auth-delegator"`),
			jq.Match(`.subjects[0].name == "data-science-prometheus-cluster-proxy"`),
			jq.Match(`.subjects[0].namespace == "%s"`, dsci.Spec.Monitoring.Namespace),
		)),
	)

	// Verify the Secret for kube-rbac-proxy configuration exists with correct resourceAttributes
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Secret, types.NamespacedName{
			Name:      "data-science-prometheus-cluster-proxy-kube-rbac-proxy",
			Namespace: dsci.Spec.Monitoring.Namespace,
		}),
		WithCondition(And(
			jq.Match(`.data."config.yaml" | @base64d | contains("authorization")`),
			jq.Match(`.data."config.yaml" | @base64d | contains("metrics.k8s.io")`),
			jq.Match(`.data."config.yaml" | @base64d | contains("resource: nodes")`),
		)),
		WithCustomErrorMsg("kube-rbac-proxy config should enforce NodeMetrics access (metrics.k8s.io/nodes)"),
	)

	// Verify that the kube-rbac-proxy container has the correct upstream configuration
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Deployment, types.NamespacedName{
			Name:      "data-science-prometheus-cluster-proxy",
			Namespace: dsci.Spec.Monitoring.Namespace,
		}),
		WithCondition(And(
			jq.Match(`.spec.template.spec.containers[0].args | map(select(contains("--upstream="))) | length == 1`),
			jq.Match(`.spec.template.spec.containers[0].args | map(select(contains("--upstream=https://prometheus-operated"))) | length == 1`),
			jq.Match(`.spec.template.spec.containers[0].args | map(select(contains("--secure-listen-address=0.0.0.0:8443"))) | length == 1`),
			jq.Match(`.spec.template.spec.containers[0].args | map(select(contains("--config-file=/etc/kube-rbac-proxy/config.yaml"))) | length == 1`),
			jq.Match(`.spec.template.spec.containers[0].args | map(select(contains("--upstream-ca-file=/etc/prometheus-ca/service-ca.crt"))) | length == 1`),
			jq.Match(`.spec.template.spec.containers[0].args | map(select(contains("--upstream-client-cert-file=/etc/prometheus-client/tls.crt"))) | length == 1`),
			jq.Match(`.spec.template.spec.containers[0].args | map(select(contains("--upstream-client-key-file=/etc/prometheus-client/tls.key"))) | length == 1`),
		)),
		WithCustomErrorMsg("kube-rbac-proxy should be configured with correct upstream (HTTPS to prometheus-operated) and mTLS client certificates"),
	)

	// Verify that the deployment uses kube-rbac-proxy image
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Deployment, types.NamespacedName{
			Name:      "data-science-prometheus-cluster-proxy",
			Namespace: dsci.Spec.Monitoring.Namespace,
		}),
		WithCondition(And(
			jq.Match(`.spec.template.spec.containers[0].name == "kube-rbac-proxy"`),
			jq.Match(`(.spec.template.spec.containers[0].image | contains("kube-rbac-proxy")) or (.spec.template.spec.containers[0].image | contains("kube-auth-proxy"))`),
		)),
		WithCustomErrorMsg("data-science-prometheus-cluster-proxy deployment should contain kube-rbac-proxy container"),
	)

	// Verify the deployment has correct volume mounts for mTLS to Prometheus
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Deployment, types.NamespacedName{
			Name:      "data-science-prometheus-cluster-proxy",
			Namespace: dsci.Spec.Monitoring.Namespace,
		}),
		WithCondition(And(
			jq.Match(`.spec.template.spec.volumes[] | select(.name == "prometheus-ca") | .configMap.name == "prometheus-web-tls-ca"`),
			jq.Match(`.spec.template.spec.volumes[] | select(.name == "prometheus-client-cert") | .secret.secretName == "prometheus-operated-tls"`),
			jq.Match(`.spec.template.spec.containers[0].volumeMounts[] | select(.name == "prometheus-ca") | .mountPath == "/etc/prometheus-ca"`),
			jq.Match(`.spec.template.spec.containers[0].volumeMounts[] | select(.name == "prometheus-client-cert") | .mountPath == "/etc/prometheus-client"`),
		)),
		WithCustomErrorMsg("deployment should have volumes and mounts for mTLS to Prometheus"),
	)
}

// ValidateTargetAllocatorNotDeployedWithoutMetrics tests that the Target Allocator is not deployed when metrics are not configured.
func (tc *MonitoringTestCtx) ValidateTargetAllocatorNotDeployedWithoutMetrics(t *testing.T) {
	t.Helper()
	t.Cleanup(tc.resetMonitoringConfigToManaged)

	tc.updateMonitoringConfig(
		withManagementState(operatorv1.Managed),
		withNoMetrics(),
	)

	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Monitoring, types.NamespacedName{Name: MonitoringCRName}),
		WithCondition(And(
			jq.Match(`.spec.metrics == null`),
			jq.Match(`.status.conditions[] | select(.type == "%s") | .status == "%s"`, status.ConditionTypeReady, metav1.ConditionTrue),
		)),
		WithCustomErrorMsg("Monitoring resource should be created without metrics configuration"),
	)

	// Validate that OpenTelemetryCollectorAvailable condition is False when metrics are not configured
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Monitoring, types.NamespacedName{Name: MonitoringCRName}),
		WithCondition(jq.Match(
			`[.status.conditions[] | select(.type=="%s" and .status=="False")] | length==1`,
			status.ConditionOpenTelemetryCollectorAvailable,
		)),
		WithCustomErrorMsg("OpenTelemetryCollectorAvailable condition should be False when metrics are not configured"),
	)

	// When both metrics and traces are disabled, OpenTelemetryCollector is not deployed
	tc.EnsureResourceGone(
		WithMinimalObject(gvk.OpenTelemetryCollector, types.NamespacedName{
			Name:      OpenTelemetryCollectorName,
			Namespace: tc.MonitoringNamespace,
		}),
	)

	// Verify Target Allocator Deployment does not exist
	// The OpenTelemetry Operator creates a deployment named: <collector-name>-targetallocator
	tc.EnsureResourceGone(
		WithMinimalObject(gvk.Deployment, types.NamespacedName{
			Name:      TargetAllocatorDeploymentName,
			Namespace: tc.MonitoringNamespace,
		}),
	)
}

// ValidateTargetAllocatorDeploymentWithMetrics tests that the Target Allocator is deployed and ready when metrics are configured.
func (tc *MonitoringTestCtx) ValidateTargetAllocatorDeploymentWithMetrics(t *testing.T) {
	t.Helper()
	t.Cleanup(tc.resetMonitoringConfigToManaged)

	tc.updateMonitoringConfig(
		withManagementState(operatorv1.Managed),
		tc.withMetricsConfig(),
	)

	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Monitoring, types.NamespacedName{Name: MonitoringCRName}),
		WithCondition(And(
			jq.Match(`.spec.metrics != null`),
			jq.Match(`.status.conditions[] | select(.type == "%s") | .status == "%s"`, status.ConditionTypeReady, metav1.ConditionTrue),
		)),
		WithCustomErrorMsg("Monitoring resource should be updated with metrics configuration"),
	)

	// Ensure the OpenTelemetryCollector CR has targetAllocator enabled
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.OpenTelemetryCollector, types.NamespacedName{
			Name:      OpenTelemetryCollectorName,
			Namespace: tc.MonitoringNamespace,
		}),
		WithCondition(And(
			jq.Match(`.spec.targetAllocator.enabled == true`),
			jq.Match(`.spec.targetAllocator.serviceAccount == "%s"`, TargetAllocatorServiceAccount),
			jq.Match(`.spec.targetAllocator.prometheusCR.enabled == true`),
			jq.Match(`.spec.targetAllocator.prometheusCR.podMonitorSelector.matchLabels."monitoring.opendatahub.io/scrape" == "true"`),
			jq.Match(`.spec.targetAllocator.prometheusCR.serviceMonitorSelector.matchLabels."monitoring.opendatahub.io/scrape" == "true"`),
		)),
		WithCustomErrorMsg("OpenTelemetryCollector should have targetAllocator enabled with correct configuration"),
	)

	// Wait for OpenTelemetry Operator to create the Target Allocator Deployment
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Deployment, types.NamespacedName{
			Name:      TargetAllocatorDeploymentName,
			Namespace: tc.MonitoringNamespace,
		}),
		WithCondition(And(
			jq.Match(`.status.readyReplicas >= 1`),
			jq.Match(`.status.conditions[] | select(.type == "Available") | .status == "True"`),
		)),
		WithCustomErrorMsg("Target Allocator Deployment should be created and available"),
	)
}

// ValidateTargetAllocatorServiceAndConfigMap tests that the Target Allocator Service and ConfigMap are created correctly.
func (tc *MonitoringTestCtx) ValidateTargetAllocatorServiceAndConfigMap(t *testing.T) {
	t.Helper()
	t.Cleanup(tc.resetMonitoringConfigToManaged)

	tc.updateMonitoringConfig(
		withManagementState(operatorv1.Managed),
		tc.withMetricsConfig(),
	)

	// Verify Target Allocator Service is created
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Service, types.NamespacedName{
			Name:      TargetAllocatorDeploymentName,
			Namespace: tc.MonitoringNamespace,
		}),
		WithCondition(And(
			jq.Match(`.spec.ports[] | select(.name == "targetallocation") | .port == 80`),
		)),
		WithCustomErrorMsg("Target Allocator Service should be created"),
	)

	// Note: ConfigMap is dynamically managed by OpenTelemetry Operator, so we just verify it exists
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.ConfigMap, types.NamespacedName{
			Name:      TargetAllocatorDeploymentName,
			Namespace: tc.MonitoringNamespace,
		}),
		WithCustomErrorMsg("Target Allocator ConfigMap should be created by OpenTelemetry Operator"),
	)
}

// ValidateTargetAllocatorLifecycle tests the complete lifecycle of Target Allocator deployment and cleanup.
func (tc *MonitoringTestCtx) ValidateTargetAllocatorLifecycle(t *testing.T) {
	t.Helper()
	t.Cleanup(tc.resetMonitoringConfigToManaged)

	// Step 1: Enable metrics to deploy Target Allocator
	tc.updateMonitoringConfig(
		withManagementState(operatorv1.Managed),
		tc.withMetricsConfig(),
	)

	// Verify Target Allocator Deployment is created
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Deployment, types.NamespacedName{
			Name:      TargetAllocatorDeploymentName,
			Namespace: tc.MonitoringNamespace,
		}),
		WithCondition(jq.Match(`.status.readyReplicas >= 1`)),
		WithCustomErrorMsg("Target Allocator should be deployed when metrics are enabled"),
	)

	// Step 2: Disable metrics and verify Target Allocator is removed
	tc.updateMonitoringConfig(
		withManagementState(operatorv1.Managed),
		withNoMetrics(),
	)

	tc.EnsureResourceGone(
		WithMinimalObject(gvk.Deployment, types.NamespacedName{
			Name:      TargetAllocatorDeploymentName,
			Namespace: tc.MonitoringNamespace,
		}),
	)

	// Step 3: Re-enable metrics and verify Target Allocator is recreated
	tc.updateMonitoringConfig(
		withManagementState(operatorv1.Managed),
		tc.withMetricsConfig(),
	)

	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Deployment, types.NamespacedName{
			Name:      TargetAllocatorDeploymentName,
			Namespace: tc.MonitoringNamespace,
		}),
		WithCondition(jq.Match(`.status.readyReplicas >= 1`)),
		WithCustomErrorMsg("Target Allocator should be recreated when metrics are re-enabled"),
	)
}

// ValidateTargetAllocatorRBACConfiguration tests that Target Allocator has correct RBAC permissions.
func (tc *MonitoringTestCtx) ValidateTargetAllocatorRBACConfiguration(t *testing.T) {
	t.Helper()
	t.Cleanup(tc.resetMonitoringConfigToManaged)

	tc.updateMonitoringConfig(
		withManagementState(operatorv1.Managed),
		tc.withMetricsConfig(),
	)

	// Verify ServiceAccount exists for Target Allocator
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.ServiceAccount, types.NamespacedName{
			Name:      TargetAllocatorServiceAccount,
			Namespace: tc.MonitoringNamespace,
		}),
		WithCustomErrorMsg("ServiceAccount for Target Allocator should exist"),
	)

	// Verify ClusterRole for Target Allocator (created by collector-rbac.tmpl.yaml)
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.ClusterRole, types.NamespacedName{
			Name: "generate-processors-role",
		}),
		WithCondition(And(
			// Verify it has permissions to watch ServiceMonitors and PodMonitors
			jq.Match(`.rules[] | select(.apiGroups[] == "monitoring.coreos.com") | .resources | contains(["podmonitors", "servicemonitors"])`),
			jq.Match(`.rules[] | select(.apiGroups[] == "monitoring.coreos.com") | .verbs | contains(["get", "list", "watch"])`),
			// Verify it has permissions to list Endpoints (core API group)
			jq.Match(`.rules[] | select(.apiGroups[] == "") | .resources | contains(["endpoints"])`),
			jq.Match(`.rules[] | select(.apiGroups[] == "") | .verbs | contains(["get", "list", "watch"])`),
			// Verify it has permissions to list EndpointSlices (discovery.k8s.io)
			jq.Match(`.rules[] | select(.apiGroups[] == "discovery.k8s.io") | .resources | contains(["endpointslices"])`),
			jq.Match(`.rules[] | select(.apiGroups[] == "discovery.k8s.io") | .verbs | contains(["get", "list", "watch"])`),
		)),
		WithCustomErrorMsg("ClusterRole should grant Target Allocator permissions to watch ServiceMonitors, PodMonitors, Endpoints, and EndpointSlices"),
	)

	// Verify ClusterRoleBinding
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.ClusterRoleBinding, types.NamespacedName{
			Name: "generate-processors-collector-rolebinding",
		}),
		WithCondition(And(
			jq.Match(`.roleRef.name == "generate-processors-role"`),
			jq.Match(`.subjects[0].name == "%s"`, CollectorServiceAccount),
			jq.Match(`.subjects[0].namespace == "%s"`, tc.MonitoringNamespace),
		)),
		WithCustomErrorMsg("ClusterRoleBinding should bind collector ClusterRole to collector ServiceAccount"),
	)

	// Verify Target Allocator has its own ClusterRoleBinding
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.ClusterRoleBinding, types.NamespacedName{
			Name: "generate-processors-targetallocator-rolebinding",
		}),
		WithCondition(And(
			jq.Match(`.roleRef.name == "generate-processors-role"`),
			jq.Match(`.subjects[0].name == "%s"`, TargetAllocatorServiceAccount),
			jq.Match(`.subjects[0].namespace == "%s"`, tc.MonitoringNamespace),
		)),
		WithCustomErrorMsg("ClusterRoleBinding should bind Target Allocator ClusterRole to Target Allocator ServiceAccount"),
	)
}

// ValidateCollectorMLflowIntegrationRBAC tests that the collector SA has the MLflow trace export ClusterRole and ClusterRoleBinding.
func (tc *MonitoringTestCtx) ValidateCollectorMLflowIntegrationRBAC(t *testing.T) {
	t.Helper()
	t.Cleanup(tc.resetMonitoringConfigToManaged)

	tc.updateMonitoringConfig(
		withManagementState(operatorv1.Managed),
		withMonitoringTraces(TracesStorageBackendPV, "", TracesStorageSize1Gi, DefaultRetention),
	)

	// Step 1: Verify ClusterRole grants only experiments update on mlflow.kubeflow.org
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.ClusterRole, types.NamespacedName{
			Name: "data-science-collector-mlflow-trace-export",
		}),
		WithCondition(And(
			jq.Match(`.rules | length == 1`),
			jq.Match(`(.rules[0].apiGroups | length) == 1`),
			jq.Match(`.rules[0].apiGroups[0] == "mlflow.kubeflow.org"`),
			jq.Match(`(.rules[0].resources | length) == 1`),
			jq.Match(`.rules[0].resources[0] == "experiments"`),
			jq.Match(`(.rules[0].verbs | length) == 1`),
			jq.Match(`.rules[0].verbs[0] == "update"`),
		)),
		WithCustomErrorMsg("ClusterRole should grant only experiments update on mlflow.kubeflow.org"),
	)

	// Step 2: Verify ClusterRoleBinding binds the collector SA to the trace export ClusterRole
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.ClusterRoleBinding, types.NamespacedName{
			Name: "data-science-collector-mlflow-trace-export",
		}),
		WithCondition(And(
			jq.Match(`.roleRef.apiGroup == "rbac.authorization.k8s.io"`),
			jq.Match(`.roleRef.kind == "ClusterRole"`),
			jq.Match(`.roleRef.name == "data-science-collector-mlflow-trace-export"`),
			jq.Match(`(.subjects | length) == 1`),
			jq.Match(`.subjects[0].kind == "ServiceAccount"`),
			jq.Match(`.subjects[0].name == "%s"`, CollectorServiceAccount),
			jq.Match(`.subjects[0].namespace == "%s"`, tc.MonitoringNamespace),
		)),
		WithCustomErrorMsg("ClusterRoleBinding should bind collector SA to mlflow trace export ClusterRole"),
	)

	// Step 3: Disable traces and verify both resources are removed
	tc.updateMonitoringConfig(
		withManagementState(operatorv1.Managed),
		withNoTraces(),
	)

	tc.EnsureResourceGone(
		WithMinimalObject(gvk.ClusterRole, types.NamespacedName{
			Name: "data-science-collector-mlflow-trace-export",
		}),
	)

	tc.EnsureResourceGone(
		WithMinimalObject(gvk.ClusterRoleBinding, types.NamespacedName{
			Name: "data-science-collector-mlflow-trace-export",
		}),
	)
}

// ValidateCollectorTempoTraceExportRBAC tests that the collector SA has the Tempo trace export ClusterRole and ClusterRoleBinding.
func (tc *MonitoringTestCtx) ValidateCollectorTempoTraceExportRBAC(t *testing.T) {
	t.Helper()
	t.Cleanup(tc.resetMonitoringConfigToManaged)

	tc.updateMonitoringConfig(
		withManagementState(operatorv1.Managed),
		withMonitoringTraces(TracesStorageBackendPV, "", TracesStorageSize1Gi, DefaultRetention),
	)

	// Step 1: Verify ClusterRole grants traces create on tempo.grafana.com for the monitoring namespace
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.ClusterRole, types.NamespacedName{
			Name: "data-science-collector-tempo-trace-export",
		}),
		WithCondition(And(
			jq.Match(`.rules | length == 1`),
			jq.Match(`(.rules[0].apiGroups | length) == 1`),
			jq.Match(`.rules[0].apiGroups[0] == "tempo.grafana.com"`),
			jq.Match(`(.rules[0].resources | length) == 1`),
			jq.Match(`.rules[0].resources[0] == "%s"`, tc.MonitoringNamespace),
			jq.Match(`(.rules[0].resourceNames | length) == 1`),
			jq.Match(`.rules[0].resourceNames[0] == "traces"`),
			jq.Match(`(.rules[0].verbs | length) == 1`),
			jq.Match(`.rules[0].verbs[0] == "create"`),
		)),
		WithCustomErrorMsg("ClusterRole should grant traces create on tempo.grafana.com for the monitoring namespace"),
	)

	// Step 2: Verify ClusterRoleBinding binds the collector SA to the trace export ClusterRole
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.ClusterRoleBinding, types.NamespacedName{
			Name: "data-science-collector-tempo-trace-export",
		}),
		WithCondition(And(
			jq.Match(`.roleRef.apiGroup == "rbac.authorization.k8s.io"`),
			jq.Match(`.roleRef.kind == "ClusterRole"`),
			jq.Match(`.roleRef.name == "data-science-collector-tempo-trace-export"`),
			jq.Match(`(.subjects | length) == 1`),
			jq.Match(`.subjects[0].kind == "ServiceAccount"`),
			jq.Match(`.subjects[0].name == "%s"`, CollectorServiceAccount),
			jq.Match(`.subjects[0].namespace == "%s"`, tc.MonitoringNamespace),
		)),
		WithCustomErrorMsg("ClusterRoleBinding should bind collector SA to Tempo trace export ClusterRole"),
	)

	// Step 3: Disable traces and verify both resources are removed
	tc.updateMonitoringConfig(
		withManagementState(operatorv1.Managed),
		withNoTraces(),
	)

	tc.EnsureResourceGone(
		WithMinimalObject(gvk.ClusterRole, types.NamespacedName{
			Name: "data-science-collector-tempo-trace-export",
		}),
	)

	tc.EnsureResourceGone(
		WithMinimalObject(gvk.ClusterRoleBinding, types.NamespacedName{
			Name: "data-science-collector-tempo-trace-export",
		}),
	)
}

// ValidateMonitoringMetricsNegativeConditions tests the propagation of negative conditions for Metrics.
func (tc *MonitoringTestCtx) ValidateMonitoringMetricsNegativeConditions(t *testing.T) {
	t.Helper()
	t.Cleanup(tc.resetMonitoringConfigToManaged)

	tc.updateMonitoringConfig(
		withManagementState(operatorv1.Managed),
		withNoMetrics(),
	)

	// Verify MetricsNotConfigured reason is present in Monitoring CR
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Monitoring, types.NamespacedName{Name: MonitoringCRName}),
		WithCondition(And(
			jq.Match(`[.status.conditions[] | select(.type=="%s" and .reason=="%s")] | length==1`,
				status.ConditionMonitoringStackAvailable, status.MetricsNotConfiguredReason),
			jq.Match(`[.status.conditions[] | select(.type=="%s" and .reason=="%s")] | length==1`,
				status.ConditionThanosQuerierAvailable, status.MetricsNotConfiguredReason),
		)),
	)

	// Verify these conditions are mirrored to DSCI
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.DSCInitialization, tc.DSCInitializationNamespacedName),
		WithCondition(And(
			jq.Match(`[.status.conditions[] | select(.type=="%s" and .reason=="%s")] | length==1`,
				status.ConditionMonitoringStackAvailable, status.MetricsNotConfiguredReason),
		)),
	)

	// Cleanup: Reset monitoring configuration
}

// ValidateMonitoringTracesNegativeConditions tests the propagation of negative conditions for Traces.
func (tc *MonitoringTestCtx) ValidateMonitoringTracesNegativeConditions(t *testing.T) {
	t.Helper()
	t.Cleanup(tc.resetMonitoringConfigToManaged)

	tc.updateMonitoringConfig(
		withManagementState(operatorv1.Managed),
		withNoTraces(),
	)

	// Verify TracesNotConfigured reason is present in Monitoring CR
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Monitoring, types.NamespacedName{Name: MonitoringCRName}),
		WithCondition(And(
			jq.Match(`[.status.conditions[] | select(.type=="%s" and .reason=="%s")] | length==1`,
				status.ConditionTempoAvailable, status.TracesNotConfiguredReason),
			jq.Match(`[.status.conditions[] | select(.type=="%s" and .reason=="%s")] | length==1`,
				status.ConditionInstrumentationAvailable, status.TracesNotConfiguredReason),
		)),
	)

	// Verify these conditions are mirrored to DSCI
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.DSCInitialization, tc.DSCInitializationNamespacedName),
		WithCondition(And(
			jq.Match(`[.status.conditions[] | select(.type=="%s" and .reason=="%s")] | length==1`,
				status.ConditionTempoAvailable, status.TracesNotConfiguredReason),
		)),
	)

	// Cleanup: Reset monitoring configuration
}

// ValidateMonitoringAlertingNegativeConditions tests the propagation of negative conditions for Alerting.
func (tc *MonitoringTestCtx) ValidateMonitoringAlertingNegativeConditions(t *testing.T) {
	t.Helper()
	t.Cleanup(tc.resetMonitoringConfigToManaged)

	tc.updateMonitoringConfig(
		withManagementState(operatorv1.Managed),
		withNoAlerting(),
	)

	// Verify AlertingNotConfigured reason is present in Monitoring CR
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Monitoring, types.NamespacedName{Name: MonitoringCRName}),
		WithCondition(jq.Match(`[.status.conditions[] | select(.type=="%s" and .reason=="%s")] | length==1`,
			status.ConditionAlertingAvailable, status.AlertingNotConfiguredReason)),
	)

	// Verify mirrored to DSCI
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.DSCInitialization, tc.DSCInitializationNamespacedName),
		WithCondition(And(
			jq.Match(`[.status.conditions[] | select(.type=="%s" and .reason=="%s")] | length==1`,
				status.ConditionAlertingAvailable, status.AlertingNotConfiguredReason),
		)),
	)
}

// ValidateMonitoringPersesNegativeConditions tests the propagation of negative conditions for Perses.
func (tc *MonitoringTestCtx) ValidateMonitoringPersesNegativeConditions(t *testing.T) {
	t.Helper()
	t.Cleanup(tc.resetMonitoringConfigToManaged)

	// Perses requires at least Metrics or Traces
	tc.updateMonitoringConfig(
		withManagementState(operatorv1.Managed),
		withNoMetrics(),
		withNoTraces(),
	)

	// Verify Perses conditions with negative reasons
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Monitoring, types.NamespacedName{Name: MonitoringCRName}),
		WithCondition(And(
			// Ready: True
			jq.Match(`[.status.conditions[] | select(.type=="%s" and .status=="%s")] | length==1`,
				status.ConditionTypeReady, metav1.ConditionTrue),
			// PersesAvailable: MetricsNotConfiguredAndTracesNotConfigured
			jq.Match(`[.status.conditions[] | select(.type=="%s" and .reason=="%s")] | length==1`,
				status.ConditionPersesAvailable, status.MetricsAndTracesNotConfiguredReason),
			// PersesTempoDataSourceAvailable: TracesNotConfigured
			jq.Match(`[.status.conditions[] | select(.type=="%s" and .reason=="%s")] | length==1`,
				status.ConditionPersesTempoDataSourceAvailable, status.TracesNotConfiguredReason),
			// PersesPrometheusDataSourceAvailable: MetricsNotConfigured
			jq.Match(`[.status.conditions[] | select(.type=="%s" and .reason=="%s")] | length==1`,
				status.ConditionPersesPrometheusDataSourceAvailable, status.MetricsNotConfiguredReason),
		)),
	)

	// Verify mirrored to DSCI
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.DSCInitialization, tc.DSCInitializationNamespacedName),
		WithCondition(And(
			jq.Match(`[.status.conditions[] | select(.type=="%s" and .reason=="%s")] | length==1`,
				status.ConditionPersesAvailable, status.MetricsAndTracesNotConfiguredReason),
		)),
	)
}

// ValidateMonitoringNodeMetricsNegativeConditions tests negative conditions for NodeMetricsEndpoint.
func (tc *MonitoringTestCtx) ValidateMonitoringNodeMetricsNegativeConditions(t *testing.T) {
	t.Helper()
	t.Cleanup(tc.resetMonitoringConfigToManaged)

	tc.updateMonitoringConfig(
		withManagementState(operatorv1.Managed),
		withNoMetrics(),
	)

	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Monitoring, types.NamespacedName{Name: MonitoringCRName}),
		WithCondition(And(
			jq.Match(`[.status.conditions[] | select(.type=="%s" and .status=="%s")] | length==1`,
				status.ConditionTypeReady, metav1.ConditionTrue),
			jq.Match(`[.status.conditions[] | select(.type=="%s" and .reason=="%s")] | length==1`,
				status.ConditionNodeMetricsEndpointAvailable, status.MetricsNotConfiguredReason),
		)),
	)

	// Verify mirrored to DSCI
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.DSCInitialization, tc.DSCInitializationNamespacedName),
		WithCondition(And(
			jq.Match(`[.status.conditions[] | select(.type=="%s" and .reason=="%s")] | length==1`,
				status.ConditionNodeMetricsEndpointAvailable, status.MetricsNotConfiguredReason),
		)),
	)
}

// ValidateMonitoringOpenTelemetryNegativeConditions tests negative conditions for OpenTelemetryCollector.
func (tc *MonitoringTestCtx) ValidateMonitoringOpenTelemetryNegativeConditions(t *testing.T) {
	t.Helper()
	t.Cleanup(tc.resetMonitoringConfigToManaged)

	tc.updateMonitoringConfig(
		withManagementState(operatorv1.Managed),
		withNoMetrics(),
		withNoTraces(),
	)

	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Monitoring, types.NamespacedName{Name: MonitoringCRName}),
		WithCondition(And(
			jq.Match(`[.status.conditions[] | select(.type=="%s" and .status=="%s")] | length==1`,
				status.ConditionTypeReady, metav1.ConditionTrue),
			jq.Match(`[.status.conditions[] | select(.type=="%s" and .reason=="%s")] | length==1`,
				status.ConditionOpenTelemetryCollectorAvailable, status.MetricsAndTracesNotConfiguredReason),
		)),
	)

	// Verify mirrored to DSCI
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.DSCInitialization, tc.DSCInitializationNamespacedName),
		WithCondition(And(
			jq.Match(`[.status.conditions[] | select(.type=="%s" and .reason=="%s")] | length==1`,
				status.ConditionOpenTelemetryCollectorAvailable, status.MetricsAndTracesNotConfiguredReason),
		)),
	)
}
