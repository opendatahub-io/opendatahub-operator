package v2

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	. "github.com/onsi/gomega"
	operatorv1 "github.com/openshift/api/operator/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/opendatahub-io/opendatahub-operator/v2/api/common"
	componentApi "github.com/opendatahub-io/opendatahub-operator/v2/api/components/v1alpha1"
	dscApi "github.com/opendatahub-io/opendatahub-operator/v2/api/datasciencecluster/v3"
)

func populatedV2DSC() *DataScienceCluster {
	src := &DataScienceCluster{
		TypeMeta: metav1.TypeMeta{APIVersion: GroupVersion.String(), Kind: "DataScienceCluster"},
		ObjectMeta: metav1.ObjectMeta{
			Name:            "default-dsc",
			Labels:          map[string]string{"owner": "conversion-test"},
			Annotations:     map[string]string{"example": "kept"},
			Finalizers:      []string{"example/finalizer"},
			OwnerReferences: []metav1.OwnerReference{{APIVersion: "v1", Kind: "ConfigMap", Name: "owner", UID: "uid"}},
		},
		Status: DataScienceClusterStatus{
			Status: common.Status{
				Phase:              "Ready",
				ObservedGeneration: 7,
				Conditions: []common.Condition{
					{Type: "Ready", Status: metav1.ConditionTrue, Reason: "Ready"},
					{
						Type:               "ModelRegistryReady",
						Status:             metav1.ConditionUnknown,
						ObservedGeneration: 6,
						LastTransitionTime: metav1.NewTime(time.Unix(123, 0)),
						Reason:             "Reconciling",
						Message:            "Model Registry is starting",
						Severity:           common.ConditionSeverityInfo,
						LastHeartbeatTime:  new(metav1.Time),
					},
				},
			},
			RelatedObjects: []corev1.ObjectReference{{APIVersion: "v1", Kind: "Secret", Name: "related"}},
			ErrorMessage:   "retained",
			Release:        common.Release{Name: "OpenDataHub"},
		},
	}
	src.Spec.Components.Dashboard.ManagementState = operatorv1.Managed
	src.Spec.Components.Workbenches.ManagementState = operatorv1.Managed
	src.Spec.Components.AIPipelines.ManagementState = operatorv1.Managed
	src.Spec.Components.Kserve.ManagementState = operatorv1.Managed
	src.Spec.Components.Kueue.ManagementState = operatorv1.Managed
	src.Spec.Components.Ray.ManagementState = operatorv1.Managed
	src.Spec.Components.TrustyAI.ManagementState = operatorv1.Managed
	src.Spec.Components.ModelRegistry.ManagementState = operatorv1.Managed
	src.Spec.Components.TrainingOperator.ManagementState = operatorv1.Managed
	src.Spec.Components.FeastOperator.ManagementState = operatorv1.Managed
	src.Spec.Components.LlamaStackOperator.ManagementState = operatorv1.Managed
	src.Spec.Components.OGX.ManagementState = operatorv1.Managed
	src.Spec.Components.MLflowOperator.ManagementState = operatorv1.Managed
	src.Spec.Components.Trainer.ManagementState = operatorv1.Managed
	src.Spec.Components.SparkOperator.ManagementState = operatorv1.Managed
	src.Spec.Components.AIGateway.ManagementState = operatorv1.Managed
	src.Spec.Components.MCPLifecycleOperator.ManagementState = operatorv1.Managed
	src.Spec.Components.DatabaseService.ManagementState = operatorv1.Managed
	src.Status.Components.Dashboard.ManagementState = operatorv1.Managed
	src.Status.Components.MaaSConsumerPortal.ManagementState = operatorv1.Managed
	src.Status.Conditions = append(src.Status.Conditions, common.Condition{
		Type: "MaaSConsumerPortalAvailable", Status: metav1.ConditionTrue, Reason: "Available",
	})
	src.Status.Components.Workbenches.ManagementState = operatorv1.Managed
	src.Status.Components.WorkbenchesV2.ManagementState = operatorv1.Managed
	src.Status.Components.AIPipelines.ManagementState = operatorv1.Managed
	src.Status.Components.Kserve.ManagementState = operatorv1.Managed
	src.Status.Components.Kueue.ManagementState = operatorv1.Managed
	src.Status.Components.Ray.ManagementState = operatorv1.Managed
	src.Status.Components.TrustyAI.ManagementState = operatorv1.Managed
	src.Status.Components.ModelRegistry.ManagementState = operatorv1.Managed
	src.Status.Components.ModelRegistry.ModelRegistryCommonStatus = &componentApi.ModelRegistryCommonStatus{
		RegistriesNamespace: "status-registries",
		ComponentReleaseStatus: common.ComponentReleaseStatus{
			Releases: []common.ComponentRelease{
				{Name: "model-registry", Version: "1.0.0"},
			},
		},
	}
	src.Status.Components.TrainingOperator.ManagementState = operatorv1.Managed
	src.Status.Components.FeastOperator.ManagementState = operatorv1.Managed
	src.Status.Components.FeastOperator.FeastOperatorCommonStatus = &componentApi.FeastOperatorCommonStatus{
		ComponentReleaseStatus: common.ComponentReleaseStatus{
			Releases: []common.ComponentRelease{
				{Name: "feast", Version: "2.0.0"},
			},
		},
	}
	src.Status.Components.LlamaStackOperator.ManagementState = operatorv1.Managed
	src.Status.Components.OGX.ManagementState = operatorv1.Managed
	src.Status.Components.MLflowOperator.ManagementState = operatorv1.Managed
	src.Status.Components.Trainer.ManagementState = operatorv1.Managed
	src.Status.Components.SparkOperator.ManagementState = operatorv1.Managed
	src.Status.Components.AIGateway.ManagementState = operatorv1.Managed
	src.Status.Components.ModelsAsAService.ManagementState = operatorv1.Managed
	src.Status.Components.BatchGateway.ManagementState = operatorv1.Managed
	src.Status.Components.AIGrid.ManagementState = operatorv1.Managed
	src.Status.Components.MCPLifecycleOperator.ManagementState = operatorv1.Managed
	src.Status.Components.DatabaseService.ManagementState = operatorv1.Managed
	src.Spec.Components.Dashboard.MaaSConsumerPortal.ManagementState = operatorv1.Managed
	src.Spec.Components.Kserve.ModelsAsService.ManagementState = operatorv1.Removed //nolint:staticcheck
	src.Spec.Components.AIGateway.ModelsAsAService.ManagementState = operatorv1.Managed
	src.Spec.Components.FeastOperator.DataRegistry.ManagementState = operatorv1.Managed
	src.Spec.Components.Data.DataConnectHub = componentApi.DSCDataConnectHub{
		ManagementSpec:           common.ManagementSpec{ManagementState: operatorv1.Managed},
		DataConnectHubCommonSpec: componentApi.DataConnectHubCommonSpec{Namespace: "dch-infra"},
		Gateway:                  &componentApi.DataConnectHubGateway{Name: "gateway", Namespace: "ingress"},
		TokenReviewAudiences:     []string{"https://issuer.example"},
	}
	src.Spec.Components.AIPipelines.ArgoWorkflowsControllers = &componentApi.ArgoWorkflowsControllersSpec{ManagementState: operatorv1.Removed}
	src.Spec.Components.ModelRegistry.RegistriesNamespace = "custom-registries"
	src.Spec.Components.AIGateway.BatchGateway.ManagementState = operatorv1.Managed
	src.Spec.Components.AIGateway.AIGrid.ManagementState = operatorv1.Managed
	src.Spec.Components.Kserve.RawDeploymentServiceConfig = componentApi.KserveRawHeaded
	src.Spec.Components.Kserve.OAuthProxy = &componentApi.OAuthProxyConfig{
		Resources: &componentApi.OAuthProxyResourceRequirements{
			Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("100m")},
			Limits:   corev1.ResourceList{corev1.ResourceMemory: resource.MustParse("256Mi")},
		},
	}
	src.Spec.Components.Kserve.NIM = componentApi.NimSpec{ManagementState: operatorv1.Removed, AirGapped: true}
	src.Spec.Components.Kserve.WVA.ManagementState = operatorv1.Managed
	src.Spec.Components.Kserve.EnableLLMInferenceServiceTLS = new(false)
	src.Spec.Components.Kserve.EnableLLMInferenceServiceConsoleDashboards = new(true)
	src.Spec.Components.Kserve.ModelCache = &componentApi.ModelCacheSpec{
		ManagementState: operatorv1.Managed,
		CacheSize:       new(resource.MustParse("10Gi")),
		NodeNames:       []string{"worker-a", "worker-b"},
		NodeSelector:    &metav1.LabelSelector{MatchLabels: map[string]string{"cache": "enabled"}},
	}
	src.Status.Components.Workbenches.WorkbenchesCommonStatus = &componentApi.WorkbenchesCommonStatus{WorkbenchNamespace: "notebooks"}
	src.Status.Components.LlamaStackOperator.ManagementState = operatorv1.Removed
	return src
}

func wireWithoutVersion(t *testing.T, obj any) map[string]any {
	t.Helper()
	data, err := json.Marshal(obj)
	if err != nil {
		t.Fatal(err)
	}
	var wire map[string]any
	if err := json.Unmarshal(data, &wire); err != nil {
		t.Fatal(err)
	}
	delete(wire, "apiVersion")
	return wire
}

func TestConversionPreservesUnchangedFields(t *testing.T) {
	g := NewWithT(t)
	original := populatedV2DSC()

	hub := &dscApi.DataScienceCluster{
		TypeMeta: metav1.TypeMeta{APIVersion: dscApi.GroupVersion.String(), Kind: "DataScienceCluster"},
	}
	g.Expect(original.ConvertTo(hub)).To(Succeed())
	expectedWire := wireWithoutVersion(t, original)
	delete(expectedWire["spec"].(map[string]any)["components"].(map[string]any)["kserve"].(map[string]any), "modelsAsService")
	delete(expectedWire["spec"].(map[string]any)["components"].(map[string]any)["kserve"].(map[string]any), "wva")
	components := expectedWire["spec"].(map[string]any)["components"].(map[string]any)
	components["kserve"].(map[string]any)["modelExpress"] = map[string]any{}
	delete(components, "trainingoperator")
	delete(components, "llamastackoperator")
	components["dashboard"] = map[string]any{
		"standard":   map[string]any{"managementState": "Managed"},
		"maasPortal": map[string]any{"managementState": "Managed"},
	}
	aiHubSpec := components["modelregistry"].(map[string]any)
	aiHubSpec["instancesNamespace"] = aiHubSpec["registriesNamespace"]
	delete(aiHubSpec, "registriesNamespace")
	components["aiHub"] = aiHubSpec
	delete(components, "modelregistry")
	delete(components, "feastoperator")
	dchWire := components["data"].(map[string]any)["dataConnectHub"]
	components["data"] = map[string]any{
		"featureStore":   map[string]any{"managementState": "Managed"},
		"dataRegistry":   map[string]any{"managementState": "Managed"},
		"dataConnectHub": dchWire,
	}
	statusComponents := expectedWire["status"].(map[string]any)["components"].(map[string]any)
	delete(statusComponents, "trainingoperator")
	delete(statusComponents, "llamastackoperator")
	aiHubStatus := statusComponents["modelregistry"].(map[string]any)
	aiHubStatus["instancesNamespace"] = aiHubStatus["registriesNamespace"]
	delete(aiHubStatus, "registriesNamespace")
	statusComponents["aiHub"] = aiHubStatus
	delete(statusComponents, "modelregistry")
	statusComponents["maasPortal"] = statusComponents["maasConsumerPortal"]
	delete(statusComponents, "maasConsumerPortal")
	dataStatus := statusComponents["feastoperator"].(map[string]any)
	statusComponents["data"] = dataStatus
	delete(statusComponents, "feastoperator")
	statusConditions := expectedWire["status"].(map[string]any)["conditions"].([]any)
	statusConditions[1].(map[string]any)["type"] = "AIHubReady"
	statusConditions[2].(map[string]any)["type"] = "MaaSPortalAvailable"
	g.Expect(wireWithoutVersion(t, hub)).To(Equal(expectedWire))
	g.Expect(hub.Status.Conditions[1].Type).To(Equal("AIHubReady"))

	back := &DataScienceCluster{
		TypeMeta: metav1.TypeMeta{APIVersion: GroupVersion.String(), Kind: "DataScienceCluster"},
	}
	g.Expect(back.ConvertFrom(hub)).To(Succeed())
	expectedRoundTrip := original.DeepCopy()
	expectedRoundTrip.Spec.Components.TrainingOperator.ManagementState = operatorv1.Removed
	expectedRoundTrip.Spec.Components.LlamaStackOperator.ManagementState = operatorv1.Removed
	expectedRoundTrip.Spec.Components.Kserve.WVA.ManagementState = operatorv1.Removed
	expectedRoundTrip.Status.Components.TrainingOperator.ManagementState = operatorv1.Removed
	expectedRoundTrip.Status.Components.LlamaStackOperator.ManagementState = operatorv1.Removed
	g.Expect(back).To(Equal(expectedRoundTrip))

	fromHub := &DataScienceCluster{
		TypeMeta: metav1.TypeMeta{APIVersion: GroupVersion.String(), Kind: "DataScienceCluster"},
	}
	g.Expect(fromHub.ConvertFrom(hub)).To(Succeed())
	g.Expect(fromHub).To(Equal(expectedRoundTrip))

	hubAgain := &dscApi.DataScienceCluster{
		TypeMeta: metav1.TypeMeta{APIVersion: dscApi.GroupVersion.String(), Kind: "DataScienceCluster"},
	}
	g.Expect(fromHub.ConvertTo(hubAgain)).To(Succeed())
	g.Expect(hubAgain).To(Equal(hub))

	// Conversions must not alias mutable metadata or nested status slices.
	hub.Labels["owner"] = "changed"
	hub.Status.Conditions[0].Reason = "Changed"
	hub.Spec.Components.Kserve.ModelCache.NodeNames[0] = "changed"
	hub.Spec.Components.Kserve.ModelCache.NodeSelector.MatchLabels["cache"] = "changed"
	hub.Spec.Components.Kserve.OAuthProxy.Resources.Requests[corev1.ResourceCPU] = resource.MustParse("1")
	hub.Spec.Components.Data.DataConnectHub.Gateway.Name = "changed"
	hub.Spec.Components.Data.DataConnectHub.TokenReviewAudiences[0] = "changed"
	*hub.Spec.Components.Kserve.EnableLLMInferenceServiceTLS = true
	back.Spec.Components.Kserve.ModelCache.NodeNames[1] = "changed"
	g.Expect(original.Labels["owner"]).To(Equal("conversion-test"))
	g.Expect(original.Status.Conditions[0].Reason).To(Equal("Ready"))
	g.Expect(original.Spec.Components.Kserve.ModelCache.NodeNames).To(Equal([]string{"worker-a", "worker-b"}))
	g.Expect(original.Spec.Components.Kserve.ModelCache.NodeSelector.MatchLabels).To(HaveKeyWithValue("cache", "enabled"))
	g.Expect(original.Spec.Components.Kserve.OAuthProxy.Resources.Requests[corev1.ResourceCPU]).To(Equal(resource.MustParse("100m")))
	g.Expect(*original.Spec.Components.Kserve.EnableLLMInferenceServiceTLS).To(BeFalse())
	g.Expect(original.Spec.Components.Data.DataConnectHub.Gateway.Name).To(Equal("gateway"))
	g.Expect(original.Spec.Components.Data.DataConnectHub.TokenReviewAudiences).To(Equal([]string{"https://issuer.example"}))
}

func TestDataConnectHubConversionRoundTrips(t *testing.T) {
	for _, state := range []operatorv1.ManagementState{"", operatorv1.Managed, operatorv1.Removed, operatorv1.Unmanaged} {
		t.Run(string(state), func(t *testing.T) {
			g := NewWithT(t)
			original := &dscApi.DataScienceCluster{}
			if state != "" {
				original.Spec.Components.Data.DataConnectHub = componentApi.DSCDataConnectHub{
					ManagementSpec:           common.ManagementSpec{ManagementState: state},
					DataConnectHubCommonSpec: componentApi.DataConnectHubCommonSpec{Namespace: "custom-dch"},
					Gateway:                  &componentApi.DataConnectHubGateway{Name: "gateway", Namespace: "ingress"},
					TokenReviewAudiences:     []string{"https://issuer.example"},
				}
			}
			legacy := &DataScienceCluster{}
			g.Expect(legacy.ConvertFrom(original)).To(Succeed())
			g.Expect(legacy.Spec.Components.Data.DataConnectHub).To(Equal(original.Spec.Components.Data.DataConnectHub))
			g.Expect(legacy.Annotations).NotTo(HaveKey("conversion.opendatahub.io/dataconnecthub-v3-state"))
			roundTrip := &dscApi.DataScienceCluster{}
			g.Expect(legacy.ConvertTo(roundTrip)).To(Succeed())
			g.Expect(roundTrip.Spec.Components.Data.DataConnectHub).To(Equal(original.Spec.Components.Data.DataConnectHub))
			if state != "" {
				legacy.Spec.Components.Data.DataConnectHub.Gateway.Name = "v2-edit"
				legacy.Spec.Components.Data.DataConnectHub.TokenReviewAudiences[0] = "v2-edit"
				g.Expect(original.Spec.Components.Data.DataConnectHub.Gateway.Name).To(Equal("gateway"))
				g.Expect(original.Spec.Components.Data.DataConnectHub.TokenReviewAudiences).To(Equal([]string{"https://issuer.example"}))
				roundTrip.Spec.Components.Data.DataConnectHub.Gateway.Name = "v3-edit"
				roundTrip.Spec.Components.Data.DataConnectHub.TokenReviewAudiences[0] = "v3-edit"
				g.Expect(legacy.Spec.Components.Data.DataConnectHub.Gateway.Name).To(Equal("v2-edit"))
				g.Expect(legacy.Spec.Components.Data.DataConnectHub.TokenReviewAudiences).To(Equal([]string{"v2-edit"}))
			}
		})
	}
}

// TestConvertFromMapsMaaSPortalToV2 directly asserts the v3-to-v2 direction of
// the Dashboard portal rename: the MaaSPortalAvailable condition, the
// maasPortal spec stanza, and the MaaSPortal status component must all come
// back in their v2 spelling. Uses the portal-only shape (standard Removed,
// portal Managed) from RHOAIENG-99044.
func TestConvertFromMapsMaaSPortalToV2(t *testing.T) {
	g := NewWithT(t)

	hub := &dscApi.DataScienceCluster{
		TypeMeta: metav1.TypeMeta{APIVersion: dscApi.GroupVersion.String(), Kind: "DataScienceCluster"},
	}
	hub.Spec.Components.Dashboard.Standard.ManagementState = operatorv1.Removed
	hub.Spec.Components.Dashboard.MaaSPortal.ManagementState = operatorv1.Managed
	hub.Status.Components.Dashboard.ManagementState = operatorv1.Managed
	hub.Status.Components.MaaSPortal.ManagementState = operatorv1.Managed
	hub.Status.Conditions = []common.Condition{
		{Type: "Ready", Status: metav1.ConditionTrue, Reason: "Ready"},
		{Type: "MaaSPortalAvailable", Status: metav1.ConditionTrue, Reason: "Available"},
	}

	dst := &DataScienceCluster{
		TypeMeta: metav1.TypeMeta{APIVersion: GroupVersion.String(), Kind: "DataScienceCluster"},
	}
	g.Expect(dst.ConvertFrom(hub)).To(Succeed())

	g.Expect(dst.Spec.Components.Dashboard.ManagementState).To(Equal(operatorv1.Removed))
	g.Expect(dst.Spec.Components.Dashboard.MaaSConsumerPortal.ManagementState).To(Equal(operatorv1.Managed))
	g.Expect(dst.Status.Components.Dashboard.ManagementState).To(Equal(operatorv1.Managed))
	g.Expect(dst.Status.Components.MaaSConsumerPortal.ManagementState).To(Equal(operatorv1.Managed))

	g.Expect(dst.Status.Conditions).To(ContainElement(common.Condition{
		Type: "MaaSConsumerPortalAvailable", Status: metav1.ConditionTrue, Reason: "Available",
	}))
	g.Expect(dst.Status.Conditions).To(ContainElement(common.Condition{
		Type: "Ready", Status: metav1.ConditionTrue, Reason: "Ready",
	}))
	for _, condition := range dst.Status.Conditions {
		g.Expect(condition.Type).ToNot(Equal("MaaSPortalAvailable"),
			"v3 condition spelling must not leak into the v2 view")
	}
}

// TestModelExpressSurvivesV3ToV2ToV3 covers the v3-only modelExpress field,
// which v2 cannot represent and must carry in a conversion annotation.
func TestModelExpressSurvivesV3ToV2ToV3(t *testing.T) {
	for _, state := range []operatorv1.ManagementState{operatorv1.Managed, operatorv1.Removed} {
		t.Run(string(state), func(t *testing.T) {
			g := NewWithT(t)

			hub := &dscApi.DataScienceCluster{}
			hub.Annotations = map[string]string{"example": "kept"}
			hub.Spec.Components.Kserve.ManagementState = operatorv1.Managed
			hub.Spec.Components.Kserve.ModelExpress.ManagementState = state

			v2 := &DataScienceCluster{}
			g.Expect(v2.ConvertFrom(hub)).To(Succeed())
			_, marked := v2.Annotations[ModelExpressV3StateAnnotation]
			g.Expect(marked).To(Equal(state == operatorv1.Managed))

			back := &dscApi.DataScienceCluster{}
			g.Expect(v2.ConvertTo(back)).To(Succeed())
			if state == operatorv1.Managed {
				g.Expect(back.Spec.Components.Kserve.ModelExpress.ManagementState).To(Equal(operatorv1.Managed))
			} else {
				g.Expect(back.Spec.Components.Kserve.ModelExpress.ManagementState).To(BeEmpty())
			}
			g.Expect(back.Annotations).To(Equal(map[string]string{"example": "kept"}))
		})
	}
}

func TestConvertToRejectsUnknownModelExpressMarker(t *testing.T) {
	g := NewWithT(t)

	v2 := &DataScienceCluster{}
	v2.Annotations = map[string]string{ModelExpressV3StateAnnotation: "bogus"}
	g.Expect(v2.ConvertTo(&dscApi.DataScienceCluster{})).ToNot(Succeed())
}

// TestKserveV3OnlySettingsSurviveV3ToV2ToV3 covers the v3-only
// confidentialContainers and auditLoggingProfile fields, which v2 cannot
// represent and must carry in a conversion annotation.
func TestKserveV3OnlySettingsSurviveV3ToV2ToV3(t *testing.T) {
	tests := []struct {
		name          string
		confidential  *componentApi.ConfidentialContainersConfig
		profile       componentApi.AuditProfile
		expectMarker  bool
		expectProfile componentApi.AuditProfile
	}{
		{
			name: "confidential containers with metadata audit profile",
			confidential: &componentApi.ConfidentialContainersConfig{
				LUKSResourceID: "kbs:///default/kserve-luks-password/key",
				InitData:       "aW5pdGRhdGE=",
			},
			profile:       componentApi.AuditProfileMetadata,
			expectMarker:  true,
			expectProfile: componentApi.AuditProfileMetadata,
		},
		{
			name:          "metadata audit profile only",
			profile:       componentApi.AuditProfileMetadata,
			expectMarker:  true,
			expectProfile: componentApi.AuditProfileMetadata,
		},
		{
			name: "confidential containers only",
			confidential: &componentApi.ConfidentialContainersConfig{
				LUKSResourceID: "kbs:///default/kserve-luks-password/key",
			},
			expectMarker: true,
		},
		{
			// Removed is the CRD default; it must not produce a marker, and its
			// absence round-trips to the same defaulted value.
			name:          "default removed audit profile",
			profile:       componentApi.AuditProfileRemoved,
			expectMarker:  false,
			expectProfile: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := NewWithT(t)

			hub := &dscApi.DataScienceCluster{}
			hub.Annotations = map[string]string{"example": "kept"}
			hub.Spec.Components.Kserve.ManagementState = operatorv1.Managed
			hub.Spec.Components.Kserve.ConfidentialContainers = tt.confidential
			hub.Spec.Components.Kserve.AuditLoggingProfile = tt.profile

			v2 := &DataScienceCluster{}
			g.Expect(v2.ConvertFrom(hub)).To(Succeed())
			_, marked := v2.Annotations[KserveV3StateAnnotation]
			g.Expect(marked).To(Equal(tt.expectMarker))

			back := &dscApi.DataScienceCluster{}
			g.Expect(v2.ConvertTo(back)).To(Succeed())
			g.Expect(back.Spec.Components.Kserve.ConfidentialContainers).To(Equal(tt.confidential))
			g.Expect(back.Spec.Components.Kserve.AuditLoggingProfile).To(Equal(tt.expectProfile))
			g.Expect(back.Annotations).To(Equal(map[string]string{"example": "kept"}))
		})
	}
}

// TestKserveStrictNetworkPolicyToggleSurvivesV3ToV2ToV3 covers the v3-only
// enableLLMInferenceServiceStrictNetworkPolicy toggle, alone and next to the
// audit profile in the same marker. An explicit false is carried too: it
// projects onto the operand, unlike an unset value.
func TestKserveStrictNetworkPolicyToggleSurvivesV3ToV2ToV3(t *testing.T) {
	tests := []struct {
		name         string
		toggle       *bool
		profile      componentApi.AuditProfile
		expectMarker bool
	}{
		{name: "enabled", toggle: new(true), expectMarker: true},
		{name: "explicitly disabled", toggle: new(false), expectMarker: true},
		{name: "unset", toggle: nil, expectMarker: false},
		{name: "enabled with metadata audit profile", toggle: new(true), profile: componentApi.AuditProfileMetadata, expectMarker: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := NewWithT(t)

			hub := &dscApi.DataScienceCluster{}
			hub.Annotations = map[string]string{"example": "kept"}
			hub.Spec.Components.Kserve.ManagementState = operatorv1.Managed
			hub.Spec.Components.Kserve.EnableLLMInferenceServiceStrictNetworkPolicy = tt.toggle
			hub.Spec.Components.Kserve.AuditLoggingProfile = tt.profile

			v2 := &DataScienceCluster{}
			g.Expect(v2.ConvertFrom(hub)).To(Succeed())
			marker, marked := v2.Annotations[KserveV3StateAnnotation]
			g.Expect(marked).To(Equal(tt.expectMarker))
			if tt.toggle != nil {
				var state kserveV3State
				g.Expect(json.Unmarshal([]byte(marker), &state)).To(Succeed())
				g.Expect(state.EnableLLMInferenceServiceStrictNetworkPolicy).To(HaveValue(Equal(*tt.toggle)))
			}

			back := &dscApi.DataScienceCluster{}
			g.Expect(v2.ConvertTo(back)).To(Succeed())
			if tt.toggle == nil {
				g.Expect(back.Spec.Components.Kserve.EnableLLMInferenceServiceStrictNetworkPolicy).To(BeNil())
			} else {
				g.Expect(back.Spec.Components.Kserve.EnableLLMInferenceServiceStrictNetworkPolicy).To(HaveValue(Equal(*tt.toggle)))
			}
			g.Expect(back.Spec.Components.Kserve.AuditLoggingProfile).To(Equal(tt.profile))
			g.Expect(back.Annotations).To(Equal(map[string]string{"example": "kept"}))
		})
	}
}

func TestConvertToRejectsNonBooleanKserveStrictNetworkPolicyMarker(t *testing.T) {
	g := NewWithT(t)

	v2 := &DataScienceCluster{}
	v2.Annotations = map[string]string{KserveV3StateAnnotation: `{"enableLLMInferenceServiceStrictNetworkPolicy":"yes"}`}

	dst := &dscApi.DataScienceCluster{}
	g.Expect(v2.ConvertTo(dst)).ToNot(Succeed())
	g.Expect(dst.Spec.Components.Kserve.EnableLLMInferenceServiceStrictNetworkPolicy).To(BeNil())
}

// TestKserveDisaggregatedSetToggleSurvivesV3ToV2ToV3 covers the v3-only
// enableLLMInferenceServiceDisaggregatedSet toggle, alone and next to the other
// v3-only settings in the same marker. An explicit false is carried too: it
// projects onto the operand, unlike an unset value.
func TestKserveDisaggregatedSetToggleSurvivesV3ToV2ToV3(t *testing.T) {
	tests := []struct {
		name          string
		toggle        *bool
		networkPolicy *bool
		profile       componentApi.AuditProfile
		expectMarker  bool
	}{
		{name: "enabled", toggle: new(true), expectMarker: true},
		{name: "explicitly disabled", toggle: new(false), expectMarker: true},
		{name: "unset", toggle: nil, expectMarker: false},
		{name: "enabled with strict network policy and metadata audit profile", toggle: new(true), networkPolicy: new(true), profile: componentApi.AuditProfileMetadata, expectMarker: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := NewWithT(t)

			hub := &dscApi.DataScienceCluster{}
			hub.Annotations = map[string]string{"example": "kept"}
			hub.Spec.Components.Kserve.ManagementState = operatorv1.Managed
			hub.Spec.Components.Kserve.EnableLLMInferenceServiceDisaggregatedSet = tt.toggle
			hub.Spec.Components.Kserve.EnableLLMInferenceServiceStrictNetworkPolicy = tt.networkPolicy
			hub.Spec.Components.Kserve.AuditLoggingProfile = tt.profile

			v2 := &DataScienceCluster{}
			g.Expect(v2.ConvertFrom(hub)).To(Succeed())
			marker, marked := v2.Annotations[KserveV3StateAnnotation]
			g.Expect(marked).To(Equal(tt.expectMarker))
			if tt.toggle != nil {
				var state kserveV3State
				g.Expect(json.Unmarshal([]byte(marker), &state)).To(Succeed())
				g.Expect(state.EnableLLMInferenceServiceDisaggregatedSet).To(HaveValue(Equal(*tt.toggle)))
			}

			back := &dscApi.DataScienceCluster{}
			g.Expect(v2.ConvertTo(back)).To(Succeed())
			g.Expect(back.Spec.Components.Kserve.EnableLLMInferenceServiceDisaggregatedSet).To(Equal(tt.toggle))
			g.Expect(back.Spec.Components.Kserve.EnableLLMInferenceServiceStrictNetworkPolicy).To(Equal(tt.networkPolicy))
			g.Expect(back.Spec.Components.Kserve.AuditLoggingProfile).To(Equal(tt.profile))
			g.Expect(back.Annotations).To(Equal(map[string]string{"example": "kept"}))
		})
	}
}

func TestConvertToRejectsNonBooleanKserveDisaggregatedSetMarker(t *testing.T) {
	g := NewWithT(t)

	v2 := &DataScienceCluster{}
	v2.Annotations = map[string]string{KserveV3StateAnnotation: `{"enableLLMInferenceServiceDisaggregatedSet":"yes"}`}

	dst := &dscApi.DataScienceCluster{}
	g.Expect(v2.ConvertTo(dst)).ToNot(Succeed())
	g.Expect(dst.Spec.Components.Kserve.EnableLLMInferenceServiceDisaggregatedSet).To(BeNil())
}

func TestConvertToRejectsInvalidKserveStateMarker(t *testing.T) {
	g := NewWithT(t)

	v2 := &DataScienceCluster{}
	v2.Annotations = map[string]string{KserveV3StateAnnotation: "not-json"}
	g.Expect(v2.ConvertTo(&dscApi.DataScienceCluster{})).ToNot(Succeed())
}

// TestConvertToRejectsEmptyKserveStateMarker verifies that a marker carrying
// no settings cannot be used to clear the confidential settings through a v2
// write: ConvertFrom never produces an empty marker.
func TestConvertToRejectsEmptyKserveStateMarker(t *testing.T) {
	tests := []struct {
		name   string
		marker string
	}{
		{name: "json null", marker: "null"},
		{name: "empty object", marker: "{}"},
		{name: "empty profile only", marker: `{"auditLoggingProfile":""}`},
		{name: "null confidential containers only", marker: `{"confidentialContainers":null}`},
		{name: "null network policy toggle only", marker: `{"enableLLMInferenceServiceStrictNetworkPolicy":null}`},
		{name: "null disaggregated set toggle only", marker: `{"enableLLMInferenceServiceDisaggregatedSet":null}`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := NewWithT(t)

			v2 := &DataScienceCluster{}
			v2.Annotations = map[string]string{KserveV3StateAnnotation: tt.marker}

			dst := &dscApi.DataScienceCluster{}
			g.Expect(v2.ConvertTo(dst)).ToNot(Succeed())
			g.Expect(dst.Spec.Components.Kserve.ConfidentialContainers).To(BeNil())
			g.Expect(dst.Spec.Components.Kserve.AuditLoggingProfile).To(BeEmpty())
			g.Expect(dst.Spec.Components.Kserve.EnableLLMInferenceServiceStrictNetworkPolicy).To(BeNil())
			g.Expect(dst.Spec.Components.Kserve.EnableLLMInferenceServiceDisaggregatedSet).To(BeNil())
		})
	}
}

// TestConvertToRejectsInvalidKserveStateMarkerValues verifies that values
// carried by the kserve-v3-state marker satisfy the v3 CRD constraints even
// though the v2 schema has no such fields to validate them.
func TestConvertToRejectsInvalidKserveStateMarkerValues(t *testing.T) {
	tests := []struct {
		name  string
		state kserveV3State
	}{
		{
			name:  "audit profile outside enum",
			state: kserveV3State{AuditLoggingProfile: "Verbose"},
		},
		{
			name: "luks resource id not a kbs uri",
			state: kserveV3State{ConfidentialContainers: &componentApi.ConfidentialContainersConfig{
				LUKSResourceID: "not-a-kbs-uri",
			}},
		},
		{
			name: "luks resource id with dot-dot segment",
			state: kserveV3State{ConfidentialContainers: &componentApi.ConfidentialContainersConfig{
				LUKSResourceID: "kbs:///repo/../tag",
			}},
		},
		{
			name: "luks resource id too long",
			state: kserveV3State{ConfidentialContainers: &componentApi.ConfidentialContainersConfig{
				LUKSResourceID: "kbs:///" + strings.Repeat("a", luksResourceIDMaxLength),
			}},
		},
		{
			name: "init data too long",
			state: kserveV3State{ConfidentialContainers: &componentApi.ConfidentialContainersConfig{
				LUKSResourceID: "kbs:///default/kserve-luks-password/key",
				InitData:       strings.Repeat("a", initDataMaxLength+1),
			}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := NewWithT(t)

			encoded, err := json.Marshal(tt.state)
			g.Expect(err).ToNot(HaveOccurred())

			v2 := &DataScienceCluster{}
			v2.Annotations = map[string]string{KserveV3StateAnnotation: string(encoded)}

			dst := &dscApi.DataScienceCluster{}
			g.Expect(v2.ConvertTo(dst)).ToNot(Succeed())
			// The invalid values must not reach the destination spec.
			g.Expect(dst.Spec.Components.Kserve.ConfidentialContainers).To(BeNil())
			g.Expect(dst.Spec.Components.Kserve.AuditLoggingProfile).To(BeEmpty())
		})
	}
}

// TestConvertToAcceptsMultibyteKserveStateMarkerValues verifies that the
// marker's length limits count Unicode code points, matching the v3 CRD
// MaxLength constraints: a multibyte value within the code-point limit is
// v3-valid and must not be falsely rejected by its byte length.
func TestConvertToAcceptsMultibyteKserveStateMarkerValues(t *testing.T) {
	g := NewWithT(t)

	state := kserveV3State{ConfidentialContainers: &componentApi.ConfidentialContainersConfig{
		// 1025 two-byte runes: 2050 bytes (over the byte limit) but 1025
		// code points (within the 2048 limit).
		LUKSResourceID: "kbs:///" + strings.Repeat("é", 1025) + "/default/key",
		// 5000 two-byte runes: 10000 bytes (over the byte limit) but 5000
		// code points (within the 8192 limit).
		InitData: strings.Repeat("é", 5000),
	}}
	encoded, err := json.Marshal(state)
	g.Expect(err).ToNot(HaveOccurred())

	v2 := &DataScienceCluster{}
	v2.Annotations = map[string]string{KserveV3StateAnnotation: string(encoded)}

	dst := &dscApi.DataScienceCluster{}
	g.Expect(v2.ConvertTo(dst)).To(Succeed())
	g.Expect(dst.Spec.Components.Kserve.ConfidentialContainers).To(Equal(state.ConfidentialContainers))
	g.Expect(dst.Annotations).NotTo(HaveKey(KserveV3StateAnnotation))
}

// TestDashboardSpecConversionCombinations covers all four standard/portal
// management state combinations through the v3<->v2 spec mapping.
func TestDashboardSpecConversionCombinations(t *testing.T) {
	tests := []struct {
		name     string
		standard operatorv1.ManagementState
		portal   operatorv1.ManagementState
	}{
		{name: "both managed", standard: operatorv1.Managed, portal: operatorv1.Managed},
		{name: "standard only", standard: operatorv1.Managed, portal: operatorv1.Removed},
		{name: "portal only", standard: operatorv1.Removed, portal: operatorv1.Managed},
		{name: "both removed", standard: operatorv1.Removed, portal: operatorv1.Removed},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := NewWithT(t)

			v3 := componentApi.DSCDashboard{
				DashboardCommonSpec: componentApi.DashboardCommonSpec{
					Standard:   componentApi.DashboardStandardSpec{ManagementSpec: common.ManagementSpec{ManagementState: tt.standard}},
					MaaSPortal: componentApi.DashboardMaaSPortalSpec{ManagementSpec: common.ManagementSpec{ManagementState: tt.portal}},
				},
			}

			v2 := dashboardV3ToV2(v3)
			g.Expect(v2.ManagementState).To(Equal(tt.standard))
			g.Expect(v2.MaaSConsumerPortal.ManagementState).To(Equal(tt.portal))

			g.Expect(dashboardV2ToV3(v2)).To(Equal(v3))
		})
	}
}

func TestWithConditionTypeMapping(t *testing.T) {
	g := NewWithT(t)
	status := common.Status{
		Conditions: []common.Condition{
			{Type: "Ready", Reason: "preserved"},
			{Type: "ModelRegistryReady", Reason: "old-model-registry"},
			{Type: "AIHubReady", Reason: "stale-ai-hub"},
			{Type: "FeastOperatorReady", Reason: "old-feast"},
			{Type: "MaaSConsumerPortalAvailable", Reason: "old-portal"},
		},
	}

	actual := withConditionTypeMapping(status, map[string]string{
		"ModelRegistryReady":          "AIHubReady",
		"FeastOperatorReady":          "DataReady",
		"MaaSConsumerPortalAvailable": "MaaSPortalAvailable",
	})

	g.Expect(actual.Conditions).To(Equal([]common.Condition{
		{Type: "Ready", Reason: "preserved"},
		{Type: "AIHubReady", Reason: "old-model-registry"},
		{Type: "DataReady", Reason: "old-feast"},
		{Type: "MaaSPortalAvailable", Reason: "old-portal"},
	}))
}

func TestWithConditionTypeMappingPreservesNilConditions(t *testing.T) {
	g := NewWithT(t)

	actual := withConditionTypeMapping(common.Status{}, map[string]string{
		"ModelRegistryReady": "AIHubReady",
	})

	g.Expect(actual.Conditions).To(BeNil())
}
