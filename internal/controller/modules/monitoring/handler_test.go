package monitoring_test

import (
	"context"
	"path/filepath"
	"testing"

	configv1 "github.com/openshift/api/config/v1"
	operatorv1 "github.com/openshift/api/operator/v1"
	corev1 "k8s.io/api/core/v1"
	resource "k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/opendatahub-io/opendatahub-operator/v2/api/common"
	configApi "github.com/opendatahub-io/opendatahub-operator/v2/api/config/v1alpha2"
	dsciv2 "github.com/opendatahub-io/opendatahub-operator/v2/api/dscinitialization/v2"
	serviceApi "github.com/opendatahub-io/opendatahub-operator/v2/api/services/v1alpha1"
	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/modules"
	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/modules/monitoring"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster/gvk"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/monitor"

	. "github.com/onsi/gomega"
)

func newPlatformModules(mgmtState operatorv1.ManagementState) *configApi.PlatformModules {
	return &configApi.PlatformModules{
		Monitoring: common.ManagementSpec{
			ManagementState: mgmtState,
		},
	}
}

func newDSCI(mgmtState operatorv1.ManagementState) *dsciv2.DSCInitialization {
	return &dsciv2.DSCInitialization{
		Spec: dsciv2.DSCInitializationSpec{
			ApplicationsNamespace: "opendatahub",
			Monitoring: serviceApi.DSCIMonitoring{
				ManagementSpec: common.ManagementSpec{
					ManagementState: mgmtState,
				},
				MonitoringCommonSpec: serviceApi.MonitoringCommonSpec{
					Namespace: "opendatahub",
				},
			},
		},
	}
}

func newFakeClient(objs ...client.Object) client.Client {
	scheme := runtime.NewScheme()
	_ = configv1.Install(scheme)
	_ = corev1.AddToScheme(scheme)
	return fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).Build()
}

func newInfrastructure(topology configv1.TopologyMode) *configv1.Infrastructure {
	return &configv1.Infrastructure{
		ObjectMeta: metav1.ObjectMeta{Name: "cluster"},
		Status: configv1.InfrastructureStatus{
			ControlPlaneTopology: topology,
		},
	}
}

func TestGetPreviousDefaultResources_DeclaresLegacyManagerDefault(t *testing.T) {
	g := NewWithT(t)
	h := monitoring.NewHandler()
	g.Expect(h.GetPreviousDefaultResources()).Should(ConsistOf(corev1.ResourceRequirements{
		Limits: corev1.ResourceList{
			corev1.ResourceCPU:    resource.MustParse("500m"),
			corev1.ResourceMemory: resource.MustParse("512Mi"),
		},
		Requests: corev1.ResourceList{
			corev1.ResourceCPU:    resource.MustParse("100m"),
			corev1.ResourceMemory: resource.MustParse("128Mi"),
		},
	}))
}

func TestIsEnabled_Managed(t *testing.T) {
	g := NewWithT(t)
	h := monitoring.NewHandler()
	g.Expect(h.IsEnabled(newPlatformModules(operatorv1.Managed))).Should(BeTrue())
}

func TestIsEnabled_Removed(t *testing.T) {
	g := NewWithT(t)
	h := monitoring.NewHandler()
	g.Expect(h.IsEnabled(newPlatformModules(operatorv1.Removed))).Should(BeFalse())
}

func TestIsEnabled_Empty(t *testing.T) {
	g := NewWithT(t)
	h := monitoring.NewHandler()
	g.Expect(h.IsEnabled(newPlatformModules(""))).Should(BeFalse())
}

func TestIsEnabled_EmptyModules(t *testing.T) {
	g := NewWithT(t)
	h := monitoring.NewHandler()
	g.Expect(h.IsEnabled(&configApi.PlatformModules{})).Should(BeFalse())
}

func TestIsEnabled_NilModules(t *testing.T) {
	g := NewWithT(t)
	h := monitoring.NewHandler()
	g.Expect(h.IsEnabled(nil)).Should(BeFalse())
}

func TestPopulatePlatformModule_Managed(t *testing.T) {
	g := NewWithT(t)
	h := monitoring.NewHandler()
	pm := &configApi.PlatformModules{}
	h.PopulatePlatformModule(pm, &modules.DSCContext{DSCI: newDSCI(operatorv1.Managed)})
	g.Expect(pm.Monitoring.ManagementState).Should(Equal(operatorv1.Managed))
}

func TestPopulatePlatformModule_EmptyDefaultsToRemoved(t *testing.T) {
	g := NewWithT(t)
	h := monitoring.NewHandler()
	pm := &configApi.PlatformModules{}
	h.PopulatePlatformModule(pm, &modules.DSCContext{DSCI: newDSCI("")})
	g.Expect(pm.Monitoring.ManagementState).Should(Equal(operatorv1.Removed))
}

func TestPopulatePlatformModule_NilGuards(t *testing.T) {
	h := monitoring.NewHandler()
	h.PopulatePlatformModule(nil, nil)
	h.PopulatePlatformModule(&configApi.PlatformModules{}, nil)
	h.PopulatePlatformModule(&configApi.PlatformModules{}, &modules.DSCContext{})
}

func TestBuildModuleCR_NilDSCIReturnsError(t *testing.T) {
	g := NewWithT(t)
	h := monitoring.NewHandler()
	_, err := h.BuildModuleCR(context.Background(), nil, nil, nil)
	g.Expect(err).Should(HaveOccurred())
}

func TestBuildModuleCR_BasicProjection(t *testing.T) {
	g := NewWithT(t)
	h := monitoring.NewHandler()
	dsci := newDSCI(operatorv1.Managed)

	u, err := h.BuildModuleCR(context.Background(), nil, &modules.DSCContext{DSCI: dsci}, nil)
	g.Expect(err).ShouldNot(HaveOccurred())
	g.Expect(u.GetName()).Should(Equal(serviceApi.MonitoringInstanceName))
	g.Expect(u.GetKind()).Should(Equal(serviceApi.MonitoringKind))

	spec, ok := u.Object["spec"].(map[string]any)
	g.Expect(ok).Should(BeTrue(), "spec is not a map")
	g.Expect(spec).ShouldNot(HaveKey("managementState"),
		"managementState is a DSCI-level field and must not be projected into the module CR")
	g.Expect(spec["namespace"]).Should(Equal("opendatahub"))
	g.Expect(spec).ShouldNot(HaveKey("collectorReplicas"))
	g.Expect(spec).ShouldNot(HaveKey("metrics"))
	g.Expect(spec).ShouldNot(HaveKey("traces"))
}

func TestBuildModuleCR_ProjectsMetrics(t *testing.T) {
	g := NewWithT(t)
	h := monitoring.NewHandler()
	dsci := newDSCI(operatorv1.Managed)
	builtinDCGMScrapeEnabled := false
	dsci.Spec.Monitoring.Metrics = &serviceApi.Metrics{
		Storage: &serviceApi.MetricsStorage{
			Size:      resource.MustParse("10Gi"),
			Retention: "7d",
		},
		BuiltinDCGMScrapeEnabled: &builtinDCGMScrapeEnabled,
		Replicas:                 2,
	}

	u, err := h.BuildModuleCR(context.Background(), newFakeClient(), &modules.DSCContext{DSCI: dsci}, nil)
	g.Expect(err).ShouldNot(HaveOccurred())

	spec, ok := u.Object["spec"].(map[string]any)
	g.Expect(ok).Should(BeTrue())

	metrics, ok := spec["metrics"].(map[string]any)
	g.Expect(ok).Should(BeTrue(), "spec.metrics missing")

	storage, ok := metrics["storage"].(map[string]any)
	g.Expect(ok).Should(BeTrue(), "spec.metrics.storage missing")
	g.Expect(storage["size"]).Should(Equal("10Gi"))
	g.Expect(storage["retention"]).Should(Equal("7d"))
	g.Expect(metrics["builtinDCGMScrapeEnabled"]).Should(BeFalse())
	g.Expect(metrics["replicas"]).Should(Equal(int64(2)))
}

func TestBuildModuleCR_ProjectsTraces(t *testing.T) {
	g := NewWithT(t)
	h := monitoring.NewHandler()
	dsci := newDSCI(operatorv1.Managed)
	dsci.Spec.Monitoring.Traces = &serviceApi.Traces{
		Storage: &serviceApi.TracesStorage{
			Backend: serviceApi.StorageBackendS3,
			Secret:  "my-s3-creds",
			Retention: metav1.Duration{
				Duration: 3600000000000, // 1h
			},
		},
		SampleRatio: "0.5",
		TLS: &serviceApi.TracesTLS{
			Enabled:           true,
			CertificateSecret: "tls-secret",
			CAConfigMap:       "ca-cm",
		},
	}

	u, err := h.BuildModuleCR(context.Background(), newFakeClient(), &modules.DSCContext{DSCI: dsci}, nil)
	g.Expect(err).ShouldNot(HaveOccurred())

	spec, ok := u.Object["spec"].(map[string]any)
	g.Expect(ok).Should(BeTrue())

	traces, ok := spec["traces"].(map[string]any)
	g.Expect(ok).Should(BeTrue(), "spec.traces missing")

	storage, ok := traces["storage"].(map[string]any)
	g.Expect(ok).Should(BeTrue(), "spec.traces.storage missing")
	g.Expect(storage["backend"]).Should(Equal("s3"))
	g.Expect(storage["secret"]).Should(Equal("my-s3-creds"))
	g.Expect(storage["retention"]).Should(Equal("1h0m0s"))

	g.Expect(traces["sampleRatio"]).Should(Equal("0.5"))

	tls, ok := traces["tls"].(map[string]any)
	g.Expect(ok).Should(BeTrue(), "spec.traces.tls missing")
	g.Expect(tls["enabled"]).Should(BeTrue())
	g.Expect(tls["certificateSecret"]).Should(Equal("tls-secret"))
	g.Expect(tls["caConfigMap"]).Should(Equal("ca-cm"))
}

func TestBuildModuleCR_TracesWithTLSDisabled(t *testing.T) {
	g := NewWithT(t)
	h := monitoring.NewHandler()
	dsci := newDSCI(operatorv1.Managed)
	dsci.Spec.Monitoring.Traces = &serviceApi.Traces{
		Storage: &serviceApi.TracesStorage{
			Backend: serviceApi.StorageBackendPV,
		},
		TLS: &serviceApi.TracesTLS{
			Enabled: false,
		},
	}

	u, err := h.BuildModuleCR(context.Background(), newFakeClient(), &modules.DSCContext{DSCI: dsci}, nil)
	g.Expect(err).ShouldNot(HaveOccurred())

	spec, ok := u.Object["spec"].(map[string]any)
	g.Expect(ok).Should(BeTrue())

	traces, ok := spec["traces"].(map[string]any)
	g.Expect(ok).Should(BeTrue(), "spec.traces missing")
	g.Expect(traces).ShouldNot(HaveKey("tls"))
}

func TestBuildModuleCR_MetricsWithoutStorageNulled(t *testing.T) {
	g := NewWithT(t)
	h := monitoring.NewHandler()
	dsci := newDSCI(operatorv1.Managed)
	dsci.Spec.Monitoring.Metrics = &serviceApi.Metrics{
		Replicas: 2,
	}

	u, err := h.BuildModuleCR(context.Background(), newFakeClient(), &modules.DSCContext{DSCI: dsci}, nil)
	g.Expect(err).ShouldNot(HaveOccurred())

	spec, ok := u.Object["spec"].(map[string]any)
	g.Expect(ok).Should(BeTrue())
	g.Expect(spec).ShouldNot(HaveKey("metrics"))
	g.Expect(spec).ShouldNot(HaveKey("collectorReplicas"))
}

func TestBuildModuleCR_MetricsWithExportersWithoutStorage(t *testing.T) {
	g := NewWithT(t)
	h := monitoring.NewHandler()
	dsci := newDSCI(operatorv1.Managed)
	dsci.Spec.Monitoring.Metrics = &serviceApi.Metrics{
		Exporters: map[string]runtime.RawExtension{
			"custom": {Raw: []byte(`{"endpoint":"http://example.com"}`)},
		},
	}

	u, err := h.BuildModuleCR(context.Background(), newFakeClient(), &modules.DSCContext{DSCI: dsci}, nil)
	g.Expect(err).ShouldNot(HaveOccurred())

	spec, ok := u.Object["spec"].(map[string]any)
	g.Expect(ok).Should(BeTrue())
	g.Expect(spec).Should(HaveKey("metrics"))
	metrics, ok := spec["metrics"].(map[string]any)
	g.Expect(ok).Should(BeTrue())
	g.Expect(metrics).Should(HaveKey("exporters"))
	g.Expect(metrics).ShouldNot(HaveKey("storage"))
	g.Expect(metrics).ShouldNot(HaveKey("builtinDCGMScrapeEnabled"))
}

func TestBuildModuleCR_TracesWithExportersWithoutStorage(t *testing.T) {
	g := NewWithT(t)
	h := monitoring.NewHandler()
	dsci := newDSCI(operatorv1.Managed)
	dsci.Spec.Monitoring.Traces = &serviceApi.Traces{
		Exporters: map[string]runtime.RawExtension{
			"otlp/external": {Raw: []byte(`{"endpoint":"https://traces.example.com:4317"}`)},
		},
	}

	u, err := h.BuildModuleCR(context.Background(), newFakeClient(), &modules.DSCContext{DSCI: dsci}, nil)
	g.Expect(err).ShouldNot(HaveOccurred())

	spec, ok := u.Object["spec"].(map[string]any)
	g.Expect(ok).Should(BeTrue())
	g.Expect(spec).Should(HaveKey("traces"))
	traces, ok := spec["traces"].(map[string]any)
	g.Expect(ok).Should(BeTrue())
	g.Expect(traces).Should(HaveKey("exporters"))
	g.Expect(traces).ShouldNot(HaveKey("storage"))
	g.Expect(spec["collectorReplicas"]).Should(Equal(int64(2)))
}

func TestBuildModuleCR_TracesWithoutStorageOrExportersNulled(t *testing.T) {
	g := NewWithT(t)
	h := monitoring.NewHandler()
	dsci := newDSCI(operatorv1.Managed)
	dsci.Spec.Monitoring.Traces = &serviceApi.Traces{
		SampleRatio: "0.1",
	}

	u, err := h.BuildModuleCR(context.Background(), newFakeClient(), &modules.DSCContext{DSCI: dsci}, nil)
	g.Expect(err).ShouldNot(HaveOccurred())

	spec, ok := u.Object["spec"].(map[string]any)
	g.Expect(ok).Should(BeTrue())
	g.Expect(spec).ShouldNot(HaveKey("traces"))
	g.Expect(spec).ShouldNot(HaveKey("collectorReplicas"))
}

func TestBuildModuleCR_Mode2ExportersOnly(t *testing.T) {
	g := NewWithT(t)
	h := monitoring.NewHandler()
	dsci := newDSCI(operatorv1.Managed)
	dsci.Spec.Monitoring.Metrics = &serviceApi.Metrics{
		Exporters: map[string]runtime.RawExtension{
			"debug": {Raw: []byte(`{"verbosity":"detailed"}`)},
		},
	}
	dsci.Spec.Monitoring.Traces = &serviceApi.Traces{
		Exporters: map[string]runtime.RawExtension{
			"debug": {Raw: []byte(`{"verbosity":"detailed"}`)},
		},
	}

	u, err := h.BuildModuleCR(context.Background(), newFakeClient(), &modules.DSCContext{DSCI: dsci}, nil)
	g.Expect(err).ShouldNot(HaveOccurred())

	spec, ok := u.Object["spec"].(map[string]any)
	g.Expect(ok).Should(BeTrue())
	metrics, ok := spec["metrics"].(map[string]any)
	g.Expect(ok).Should(BeTrue())
	g.Expect(metrics).Should(HaveKey("exporters"))
	g.Expect(metrics).ShouldNot(HaveKey("storage"))
	traces, ok := spec["traces"].(map[string]any)
	g.Expect(ok).Should(BeTrue())
	g.Expect(traces).Should(HaveKey("exporters"))
	g.Expect(traces).ShouldNot(HaveKey("storage"))
	g.Expect(spec["collectorReplicas"]).Should(Equal(int64(2)))
}

func TestBuildModuleCR_ProjectsLogs(t *testing.T) {
	g := NewWithT(t)
	h := monitoring.NewHandler()
	dsci := newDSCI(operatorv1.Managed)
	dsci.Spec.Monitoring.Logs = &serviceApi.Logs{
		Storage: &serviceApi.LokiStorageConfig{
			Type:             "s3",
			SecretName:       "rhoai-logs-s3",
			CredentialMode:   "static",
			StorageClassName: "gp3-csi",
		},
		InferenceNamespaces: []string{"my-project"},
	}

	u, err := h.BuildModuleCR(context.Background(), newFakeClient(), &modules.DSCContext{DSCI: dsci}, nil)
	g.Expect(err).ShouldNot(HaveOccurred())

	spec, ok := u.Object["spec"].(map[string]any)
	g.Expect(ok).Should(BeTrue())

	logs, ok := spec["logs"].(map[string]any)
	g.Expect(ok).Should(BeTrue(), "spec.logs missing")
	storage, ok := logs["storage"].(map[string]any)
	g.Expect(ok).Should(BeTrue(), "spec.logs.storage missing")
	g.Expect(storage["type"]).Should(Equal("s3"))
	g.Expect(storage["secretName"]).Should(Equal("rhoai-logs-s3"))
	g.Expect(storage["credentialMode"]).Should(Equal("static"))
	g.Expect(storage["storageClassName"]).Should(Equal("gp3-csi"))
	g.Expect(logs["inferenceNamespaces"]).Should(Equal([]any{"my-project"}))
}

func TestBuildModuleCR_ProjectsUsageLogs(t *testing.T) {
	g := NewWithT(t)
	h := monitoring.NewHandler()
	dsci := newDSCI(operatorv1.Managed)
	dsci.Spec.Monitoring.UsageLogs = &serviceApi.UsageLogs{
		Storage: &serviceApi.LokiStorageConfig{
			Type:             "s3",
			SecretName:       "rhoai-logs-s3",
			CredentialMode:   "static",
			StorageClassName: "gp3-csi",
		},
	}

	u, err := h.BuildModuleCR(context.Background(), newFakeClient(), &modules.DSCContext{DSCI: dsci}, nil)
	g.Expect(err).ShouldNot(HaveOccurred())

	spec, ok := u.Object["spec"].(map[string]any)
	g.Expect(ok).Should(BeTrue())
	g.Expect(spec).ShouldNot(HaveKey("logs"))

	usageLogs, ok := spec["usageLogs"].(map[string]any)
	g.Expect(ok).Should(BeTrue(), "spec.usageLogs missing")
	storage, ok := usageLogs["storage"].(map[string]any)
	g.Expect(ok).Should(BeTrue(), "spec.usageLogs.storage missing")
	g.Expect(storage["type"]).Should(Equal("s3"))
	g.Expect(storage["secretName"]).Should(Equal("rhoai-logs-s3"))
	g.Expect(storage["credentialMode"]).Should(Equal("static"))
	g.Expect(storage["storageClassName"]).Should(Equal("gp3-csi"))
	g.Expect(spec).ShouldNot(HaveKey("collectorReplicas"))
}

// A forwarding-only spoke sets exporters and no storage. Requiring storage here stripped
// the whole stanza, so the collector never saw its exporters and reported
// UsageLogsNotConfigured on a cluster that was configured. Mirrors the traces case above.
func TestBuildModuleCR_UsageLogsWithExportersWithoutStorage(t *testing.T) {
	g := NewWithT(t)
	h := monitoring.NewHandler()
	dsci := newDSCI(operatorv1.Managed)
	dsci.Spec.Monitoring.UsageLogs = &serviceApi.UsageLogs{
		CredentialSecret: "hub-usage-logs-auth",
		Attributes:       map[string]string{"cluster_name": "spoke1"},
		Exporters: map[string]runtime.RawExtension{
			"otlphttp/hub": {Raw: []byte(`{"endpoint":"https://hub.example.com/api/logs/v1/infrastructure/otlp"}`)},
		},
	}

	u, err := h.BuildModuleCR(context.Background(), newFakeClient(), &modules.DSCContext{DSCI: dsci}, nil)
	g.Expect(err).ShouldNot(HaveOccurred())

	spec, ok := u.Object["spec"].(map[string]any)
	g.Expect(ok).Should(BeTrue())
	g.Expect(spec).Should(HaveKey("usageLogs"))
	usageLogs, ok := spec["usageLogs"].(map[string]any)
	g.Expect(ok).Should(BeTrue())
	g.Expect(usageLogs).Should(HaveKey("exporters"))
	g.Expect(usageLogs).Should(HaveKey("credentialSecret"))
	g.Expect(usageLogs).Should(HaveKey("attributes"))
	g.Expect(usageLogs).ShouldNot(HaveKey("storage"))
}

func TestBuildModuleCR_UsageLogsWithoutStorageNulled(t *testing.T) {
	g := NewWithT(t)
	h := monitoring.NewHandler()
	dsci := newDSCI(operatorv1.Managed)
	dsci.Spec.Monitoring.UsageLogs = &serviceApi.UsageLogs{}

	u, err := h.BuildModuleCR(context.Background(), newFakeClient(), &modules.DSCContext{DSCI: dsci}, nil)
	g.Expect(err).ShouldNot(HaveOccurred())

	spec, ok := u.Object["spec"].(map[string]any)
	g.Expect(ok).Should(BeTrue())
	g.Expect(spec).ShouldNot(HaveKey("usageLogs"))
}

func TestBuildModuleCR_ProjectsLogsAndUsageLogsIndependently(t *testing.T) {
	g := NewWithT(t)
	h := monitoring.NewHandler()
	dsci := newDSCI(operatorv1.Managed)
	dsci.Spec.Monitoring.Logs = &serviceApi.Logs{
		Storage: &serviceApi.LokiStorageConfig{
			Type:       "s3",
			SecretName: "rhoai-logs-s3",
		},
	}
	dsci.Spec.Monitoring.UsageLogs = &serviceApi.UsageLogs{
		Storage: &serviceApi.LokiStorageConfig{
			Type:       "s3",
			SecretName: "rhoai-logs-s3",
		},
	}

	u, err := h.BuildModuleCR(context.Background(), newFakeClient(), &modules.DSCContext{DSCI: dsci}, nil)
	g.Expect(err).ShouldNot(HaveOccurred())

	spec, ok := u.Object["spec"].(map[string]any)
	g.Expect(ok).Should(BeTrue())
	g.Expect(spec).Should(HaveKey("logs"))
	g.Expect(spec).Should(HaveKey("usageLogs"))
	g.Expect(spec).ShouldNot(HaveKey("collectorReplicas"))
}

func TestBuildModuleCR_LogsWithoutStorageNulled(t *testing.T) {
	g := NewWithT(t)
	h := monitoring.NewHandler()
	dsci := newDSCI(operatorv1.Managed)
	dsci.Spec.Monitoring.Logs = &serviceApi.Logs{}

	u, err := h.BuildModuleCR(context.Background(), newFakeClient(), &modules.DSCContext{DSCI: dsci}, nil)
	g.Expect(err).ShouldNot(HaveOccurred())

	spec, ok := u.Object["spec"].(map[string]any)
	g.Expect(ok).Should(BeTrue())
	g.Expect(spec).ShouldNot(HaveKey("logs"))
}

func TestBuildModuleCR_CollectorReplicasDefaulting(t *testing.T) {
	t.Parallel()

	metricsWithStorage := &serviceApi.Metrics{
		Storage: &serviceApi.MetricsStorage{
			Size: resource.MustParse("5Gi"),
		},
	}
	traces := &serviceApi.Traces{
		Storage: &serviceApi.TracesStorage{Backend: serviceApi.StorageBackendPV},
	}

	tests := []struct {
		name           string
		metrics        *serviceApi.Metrics
		traces         *serviceApi.Traces
		replicas       int32
		infra          *configv1.Infrastructure
		wantReplicas   any
		wantReplicasOn bool
	}{
		{
			name:           "multi-node defaults to 2 when metrics enabled",
			metrics:        metricsWithStorage,
			infra:          newInfrastructure(configv1.HighlyAvailableTopologyMode),
			wantReplicas:   int64(2),
			wantReplicasOn: true,
		},
		{
			name:           "SNO defaults to 1 when metrics enabled",
			metrics:        metricsWithStorage,
			infra:          newInfrastructure(configv1.SingleReplicaTopologyMode),
			wantReplicas:   int64(1),
			wantReplicasOn: true,
		},
		{
			name:           "multi-node defaults to 2 when traces enabled",
			traces:         traces,
			infra:          newInfrastructure(configv1.HighlyAvailableTopologyMode),
			wantReplicas:   int64(2),
			wantReplicasOn: true,
		},
		{
			name:           "explicit collectorReplicas is preserved",
			metrics:        metricsWithStorage,
			replicas:       5,
			infra:          newInfrastructure(configv1.SingleReplicaTopologyMode),
			wantReplicas:   int64(5),
			wantReplicasOn: true,
		},
		{
			name:           "omitted when neither metrics nor traces are enabled",
			wantReplicasOn: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			g := NewWithT(t)
			h := monitoring.NewHandler()
			dsci := newDSCI(operatorv1.Managed)
			dsci.Spec.Monitoring.Metrics = tt.metrics
			dsci.Spec.Monitoring.Traces = tt.traces
			dsci.Spec.Monitoring.CollectorReplicas = tt.replicas

			var objs []client.Object
			if tt.infra != nil {
				objs = append(objs, tt.infra)
			}

			u, err := h.BuildModuleCR(context.Background(), newFakeClient(objs...), &modules.DSCContext{DSCI: dsci}, nil)
			g.Expect(err).ShouldNot(HaveOccurred())

			spec, ok := u.Object["spec"].(map[string]any)
			g.Expect(ok).Should(BeTrue())
			if tt.wantReplicasOn {
				g.Expect(spec["collectorReplicas"]).Should(Equal(tt.wantReplicas))
			} else {
				g.Expect(spec).ShouldNot(HaveKey("collectorReplicas"))
			}
		})
	}
}

func TestGetRelatedImages(t *testing.T) {
	g := NewWithT(t)
	h := monitoring.NewHandler()
	images := h.GetRelatedImages()

	g.Expect(images).Should(ConsistOf(
		"RELATED_IMAGE_ODH_KUBE_RBAC_PROXY_IMAGE",
		"RELATED_IMAGE_OSE_PROM_LABEL_PROXY_IMAGE",
		"RELATED_IMAGE_PERSES_IMAGE",
		"RELATED_IMAGE_KORREL8R_IMAGE",
	))
}

func TestGetExtraEnv_PinsOperatorImageToControllerImage(t *testing.T) {
	g := NewWithT(t)
	t.Setenv("RELATED_IMAGE_ODH_OBSERVABILITY_IMAGE", "registry.example.com/odh-observability@sha256:abc123")

	g.Expect(monitoring.NewHandler().GetExtraEnv()).Should(Equal(map[string]string{
		"OPERATOR_IMAGE": "registry.example.com/odh-observability@sha256:abc123",
	}))
}

func TestGetExtraEnv_KeepsChartDefaultWhenControllerImageUnset(t *testing.T) {
	g := NewWithT(t)
	t.Setenv("RELATED_IMAGE_ODH_OBSERVABILITY_IMAGE", "")

	g.Expect(monitoring.NewHandler().GetExtraEnv()).Should(BeNil())
}

func TestGetName(t *testing.T) {
	g := NewWithT(t)
	h := monitoring.NewHandler()
	g.Expect(h.GetName()).Should(Equal(serviceApi.MonitoringServiceName))
}

// TestGetRequiredAPIs asserts the monitoring module declares cert-manager as a
// prerequisite (the odh-observability chart creates cert-manager Issuer and
// Certificate resources). It must satisfy modules.ModulePrerequisite.
func TestGetRequiredAPIs(t *testing.T) {
	g := NewWithT(t)
	h := monitoring.NewHandler()

	var _ modules.ModulePrerequisite = h

	g.Expect(h.GetRequiredAPIs()).Should(ConsistOf(
		monitor.RequiredAPI{CRDName: gvk.CertManagerIssuerCRDName, GVK: gvk.CertManagerIssuer},
		monitor.RequiredAPI{CRDName: gvk.CertManagerCertificateCRDName, GVK: gvk.CertManagerCertificate},
	))
}

func TestGetOperatorManifests_InjectsMonitoringNamespace(t *testing.T) {
	g := NewWithT(t)
	h := monitoring.NewHandler()
	platform := &modules.PlatformContext{
		ApplicationsNamespace: "redhat-ods-applications",
		MonitoringNamespace:   "redhat-ods-monitoring",
		OTelOperatorNamespace: "openshift-operators",
		ChartsBasePath:        "/opt/charts",
	}

	manifests := h.GetOperatorManifests(platform)
	g.Expect(manifests.HelmCharts).Should(HaveLen(1))
	g.Expect(manifests.HelmCharts[0].ReleaseName).Should(Equal("odh-observability"))
	g.Expect(manifests.HelmCharts[0].Chart).Should(Equal(
		filepath.Join("/opt/charts", "odh-observability"),
	))

	vals, err := manifests.HelmCharts[0].Values(context.Background())
	g.Expect(err).ShouldNot(HaveOccurred())
	g.Expect(vals["operatorNamespace"]).Should(Equal("redhat-ods-applications"))
	g.Expect(vals["monitoringNamespace"]).Should(Equal("redhat-ods-monitoring"))
	g.Expect(vals["otelOperatorNamespace"]).Should(Equal("openshift-operators"))
	g.Expect(vals).ShouldNot(HaveKey("metrics"),
		"ServiceMonitor must stay at chart default until the RHOBS CRD is available")
}

func TestGetOperatorManifests_OmitsEmptyMonitoringNamespace(t *testing.T) {
	g := NewWithT(t)
	h := monitoring.NewHandler()
	platform := &modules.PlatformContext{
		ApplicationsNamespace: "opendatahub",
		ChartsBasePath:        "/opt/charts",
	}

	manifests := h.GetOperatorManifests(platform)
	g.Expect(manifests.HelmCharts).Should(HaveLen(1))

	vals, err := manifests.HelmCharts[0].Values(context.Background())
	g.Expect(err).ShouldNot(HaveOccurred())
	g.Expect(vals["operatorNamespace"]).Should(Equal("opendatahub"))
	g.Expect(vals).ShouldNot(HaveKey("monitoringNamespace"))
	g.Expect(vals["otelOperatorNamespace"]).Should(Equal(""))
}

func TestGetOperatorManifests_EnablesMetricsServiceMonitorWhenCRDAvailable(t *testing.T) {
	g := NewWithT(t)
	h := monitoring.NewHandler()
	platform := &modules.PlatformContext{
		ApplicationsNamespace:        "opendatahub",
		ChartsBasePath:               "/opt/charts",
		MetricsServiceMonitorEnabled: true,
	}

	manifests := h.GetOperatorManifests(platform)
	g.Expect(manifests.HelmCharts).Should(HaveLen(1))

	vals, err := manifests.HelmCharts[0].Values(context.Background())
	g.Expect(err).ShouldNot(HaveOccurred())

	metrics, ok := vals["metrics"].(map[string]any)
	g.Expect(ok).Should(BeTrue(), "metrics values missing")
	serviceMonitor, ok := metrics["serviceMonitor"].(map[string]any)
	g.Expect(ok).Should(BeTrue(), "metrics.serviceMonitor values missing")
	g.Expect(serviceMonitor["enabled"]).Should(BeTrue())
}
