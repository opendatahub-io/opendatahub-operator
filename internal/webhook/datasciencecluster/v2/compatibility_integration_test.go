package v2_test

import (
	"strconv"
	"testing"

	operatorv1 "github.com/openshift/api/operator/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	apiextensionsclientset "k8s.io/apiextensions-apiserver/pkg/client/clientset/clientset"
	k8serr "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/opendatahub-io/opendatahub-operator/v2/api/common"
	componentApi "github.com/opendatahub-io/opendatahub-operator/v2/api/components/v1alpha1"
	dscv2 "github.com/opendatahub-io/opendatahub-operator/v2/api/datasciencecluster/v2"
	dscApi "github.com/opendatahub-io/opendatahub-operator/v2/api/datasciencecluster/v3"
	v2webhook "github.com/opendatahub-io/opendatahub-operator/v2/internal/webhook/datasciencecluster/v2"
	v3webhook "github.com/opendatahub-io/opendatahub-operator/v2/internal/webhook/datasciencecluster/v3"
	dsciv1webhook "github.com/opendatahub-io/opendatahub-operator/v2/internal/webhook/dscinitialization/v1"
	dsciv2webhook "github.com/opendatahub-io/opendatahub-operator/v2/internal/webhook/dscinitialization/v2"
	"github.com/opendatahub-io/opendatahub-operator/v2/internal/webhook/envtestutil"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/utils/test/envt"

	. "github.com/onsi/gomega"
)

func TestDCHNamespaceOverrideRoundTripsWithoutDefaulting(t *testing.T) {
	g := NewWithT(t)
	ctx, env, teardown := envtestutil.SetupEnvAndClient(t,
		[]envt.RegisterWebhooksFn{v3webhook.RegisterWebhooks, dsciv1webhook.RegisterWebhooks, v2webhook.RegisterWebhooks, dsciv2webhook.RegisterWebhooks},
		nil, envtestutil.DefaultWebhookTimeout)
	t.Cleanup(teardown)
	cli := env.Client()
	createDSCI(g, ctx, cli)
	g.Expect(env.ConfigureCRDConversion(ctx, "datascienceclusters.datasciencecluster.opendatahub.io")).To(Succeed())

	// These versions exercise the same singleton DSC sequentially.
	for _, version := range []string{"v2", "v3"} {
		t.Run(version, func(t *testing.T) {
			g := NewWithT(t)
			obj := &unstructured.Unstructured{Object: map[string]any{
				"apiVersion": "datasciencecluster.opendatahub.io/" + version,
				"kind":       "DataScienceCluster",
				"metadata":   map[string]any{"name": "dch-namespace-override"},
				"spec": map[string]any{"components": map[string]any{"data": map[string]any{
					"dataConnectHub": map[string]any{"managementState": "Removed"},
				}}},
			}}
			g.Expect(cli.Create(ctx, obj)).To(Succeed())
			t.Cleanup(func() { g.Expect(cli.Delete(ctx, obj)).To(Succeed()) })

			// Read the wire object through both versions: a typed empty string
			// alone would not prove that the namespace field stayed absent.
			assertNamespace := func(namespace string) {
				t.Helper()
				for _, readVersion := range []string{"v2", "v3"} {
					fetched := &unstructured.Unstructured{}
					fetched.SetAPIVersion("datasciencecluster.opendatahub.io/" + readVersion)
					fetched.SetKind("DataScienceCluster")
					g.Expect(cli.Get(ctx, client.ObjectKeyFromObject(obj), fetched)).To(Succeed())
					value, found, err := unstructured.NestedString(fetched.Object, "spec", "components", "data", "dataConnectHub", "namespace")
					g.Expect(err).NotTo(HaveOccurred())
					g.Expect(value).To(Equal(namespace))
					g.Expect(found).To(Equal(namespace != ""), "namespace field presence through %s", readVersion)
				}
			}
			assertNamespace("")
			for i, transition := range []struct {
				name      string
				state     string
				namespace string
				allowed   bool
			}{
				{"enable without override", "Managed", "", true},
				{"reject default to custom", "Managed", "custom-dch-infra", false},
				{"unrelated update with omitted namespace", "Managed", "", true},
				{"make runtime default explicit", "Managed", componentApi.DefaultDataConnectHubNamespace, true},
				{"remove previously persisted default", "Managed", "", true},
				{"disable without override", "Removed", "", true},
				{"set override while disabled", "Removed", "custom-dch-infra", true},
				{"enable override", "Managed", "custom-dch-infra", true},
				{"reject clearing custom override", "Managed", "", false},
				{"reject custom to explicit default", "Managed", componentApi.DefaultDataConnectHubNamespace, false},
				{"disable custom override", "Removed", "custom-dch-infra", true},
				{"enable default after disabling", "Managed", "", true},
			} {
				g.Expect(cli.Get(ctx, client.ObjectKeyFromObject(obj), obj)).To(Succeed())
				g.Expect(unstructured.SetNestedField(obj.Object, transition.state,
					"spec", "components", "data", "dataConnectHub", "managementState")).To(Succeed())
				path := []string{"spec", "components", "data", "dataConnectHub", "namespace"}
				if transition.namespace == "" {
					unstructured.RemoveNestedField(obj.Object, path...)
				} else {
					g.Expect(unstructured.SetNestedField(obj.Object, transition.namespace, path...)).To(Succeed())
				}
				obj.SetLabels(map[string]string{"transition": strconv.Itoa(i)})
				err := cli.Update(ctx, obj)
				if transition.allowed {
					g.Expect(err).NotTo(HaveOccurred(), transition.name)
					assertNamespace(transition.namespace)
				} else {
					g.Expect(k8serr.IsInvalid(err)).To(BeTrue(), "%s: %v", transition.name, err)
					g.Expect(err.Error()).To(ContainSubstring("DCH namespace is immutable while Managed"))
				}
			}
		})
	}
}

func TestV2DCHUpdatesPreserveV3Configuration(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)
	ctx, env, teardown := envtestutil.SetupEnvAndClient(t,
		[]envt.RegisterWebhooksFn{v3webhook.RegisterWebhooks, dsciv1webhook.RegisterWebhooks, v2webhook.RegisterWebhooks, dsciv2webhook.RegisterWebhooks},
		nil, envtestutil.DefaultWebhookTimeout)
	t.Cleanup(teardown)
	cli := env.Client()
	createDSCI(g, ctx, cli)
	g.Expect(env.ConfigureCRDConversion(ctx, "datascienceclusters.datasciencecluster.opendatahub.io")).To(Succeed())
	application := envtestutil.NewDSC("dch-v2-namespace")
	g.Expect(cli.Create(ctx, application)).To(Succeed())
	key := client.ObjectKeyFromObject(application)
	legacy := &dscv2.DataScienceCluster{}
	g.Expect(cli.Get(ctx, key, legacy)).To(Succeed())
	legacy.Labels = map[string]string{"dch-test": "before-enabled"}
	g.Expect(cli.Update(ctx, legacy)).To(Succeed())
	g.Expect(cli.Status().Update(ctx, legacy)).To(Succeed())

	g.Expect(cli.Get(ctx, key, application)).To(Succeed())
	expected := componentApi.DSCDataConnectHub{
		ManagementSpec:           common.ManagementSpec{ManagementState: operatorv1.Managed},
		DataConnectHubCommonSpec: componentApi.DataConnectHubCommonSpec{Namespace: "ns-a"},
		Gateway:                  &componentApi.DataConnectHubGateway{Name: "test-gateway", Namespace: "test-ingress"},
		TokenReviewAudiences:     []string{"https://issuer.example", "https://kubernetes.default.svc"},
	}
	application.Spec.Components.Data.DataConnectHub = expected
	application.Spec.Components.Data.FeatureStore.ManagementState = operatorv1.Managed
	application.Spec.Components.Data.DataRegistry.ManagementState = operatorv1.Managed
	g.Expect(cli.Update(ctx, application)).To(Succeed())
	g.Expect(cli.Get(ctx, key, legacy)).To(Succeed())
	g.Expect(legacy.Annotations).NotTo(HaveKey("conversion.opendatahub.io/dataconnecthub-v3-state"))
	g.Expect(legacy.Spec.Components.Data.DataConnectHub).To(Equal(expected))
	g.Expect(legacy.Spec.Components.FeastOperator.ManagementState).To(Equal(operatorv1.Managed))
	g.Expect(legacy.Spec.Components.FeastOperator.DataRegistry.ManagementState).To(Equal(operatorv1.Managed))
	legacy.Labels["dch-test"] = "updated"
	g.Expect(cli.Update(ctx, legacy)).To(Succeed())
	patch := client.RawPatch(types.MergePatchType, []byte(`{"metadata":{"labels":{"dch-test":"patched"}}}`))
	g.Expect(cli.Patch(ctx, legacy, patch)).To(Succeed())
	g.Expect(cli.Get(ctx, key, application)).To(Succeed())
	g.Expect(application.Spec.Components.Data.DataConnectHub).To(Equal(expected))
	g.Expect(application.Labels).To(HaveKeyWithValue("dch-test", "patched"))

	// The status subresource must also preserve all DCH spec fields during
	// conversion, without a DCH-specific status admission webhook.
	g.Expect(cli.Get(ctx, key, legacy)).To(Succeed())
	legacy.Status.Conditions = []common.Condition{{Type: "FeastOperatorReady", Status: metav1.ConditionTrue,
		Reason: "V2DCHStatusUpdate", LastTransitionTime: metav1.Now()}}
	g.Expect(cli.Status().Update(ctx, legacy)).To(Succeed())
	g.Expect(cli.Get(ctx, key, application)).To(Succeed())
	g.Expect(application.Spec.Components.Data.DataConnectHub).To(Equal(expected))
	g.Expect(application.Status.Conditions).To(ContainElement(And(HaveField("Type", "DataReady"), HaveField("Reason", "V2DCHStatusUpdate"))))

	// DCH settings are writable through v2, rather than merely carried in a
	// metadata annotation. Legacy Feast/DR settings remain independent.
	g.Expect(cli.Get(ctx, key, legacy)).To(Succeed())
	expected.TokenReviewAudiences = []string{"https://new-issuer.example"}
	legacy.Spec.Components.Data.DataConnectHub.TokenReviewAudiences = expected.TokenReviewAudiences
	legacy.Spec.Components.FeastOperator.DataRegistry.ManagementState = operatorv1.Removed
	g.Expect(cli.Update(ctx, legacy)).To(Succeed())
	g.Expect(cli.Get(ctx, key, application)).To(Succeed())
	g.Expect(application.Spec.Components.Data.DataConnectHub).To(Equal(expected))
	g.Expect(application.Spec.Components.Data.FeatureStore.ManagementState).To(Equal(operatorv1.Managed))
	g.Expect(application.Spec.Components.Data.DataRegistry.ManagementState).To(Equal(operatorv1.Removed))

	// Shared CRD validation protects namespace transitions in both versions.
	g.Expect(cli.Get(ctx, key, legacy)).To(Succeed())
	for _, namespace := range []string{"ns-b", ""} {
		invalid := legacy.DeepCopy()
		invalid.Spec.Components.Data.DataConnectHub.Namespace = namespace
		err := cli.Update(ctx, invalid)
		g.Expect(k8serr.IsInvalid(err)).To(BeTrue(), "v2 CEL must reject a Managed namespace change: %v", err)
		g.Expect(err.Error()).To(ContainSubstring("DCH namespace is immutable while Managed"))
	}
	for _, field := range []string{"gateway name", "gateway namespace", "audience"} {
		invalid := legacy.DeepCopy()
		dch := &invalid.Spec.Components.Data.DataConnectHub
		switch field {
		case "gateway name":
			dch.Gateway.Name = " "
		case "gateway namespace":
			dch.Gateway.Namespace = " "
		case "audience":
			dch.TokenReviewAudiences = []string{" "}
		}
		err := cli.Update(ctx, invalid)
		g.Expect(k8serr.IsInvalid(err)).To(BeTrue(), "v2 must reject blank %s: %v", field, err)
	}
	for _, transition := range []struct {
		state     operatorv1.ManagementState
		namespace string
	}{
		{operatorv1.Removed, "ns-a"},
		{operatorv1.Removed, "ns-b"},
		{operatorv1.Managed, "ns-b"},
		{operatorv1.Removed, "ns-b"},
		{operatorv1.Managed, ""},
	} {
		g.Expect(cli.Get(ctx, key, legacy)).To(Succeed())
		legacy.Spec.Components.Data.DataConnectHub.ManagementState = transition.state
		legacy.Spec.Components.Data.DataConnectHub.Namespace = transition.namespace
		g.Expect(cli.Update(ctx, legacy)).To(Succeed())
		g.Expect(cli.Get(ctx, key, application)).To(Succeed())
		g.Expect(application.Spec.Components.Data.DataConnectHub.ManagementState).To(Equal(transition.state))
		g.Expect(application.Spec.Components.Data.DataConnectHub.Namespace).To(Equal(transition.namespace))
		g.Expect(application.Spec.Components.Data.DataConnectHub.Gateway).To(Equal(expected.Gateway))
		g.Expect(application.Spec.Components.Data.DataConnectHub.TokenReviewAudiences).To(Equal(expected.TokenReviewAudiences))
	}
}

func TestV2ClientAgainstV3Storage(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)
	ctx, env, teardown := envtestutil.SetupEnvAndClient(t,
		[]envt.RegisterWebhooksFn{v3webhook.RegisterWebhooks, dsciv1webhook.RegisterWebhooks, v2webhook.RegisterWebhooks, dsciv2webhook.RegisterWebhooks},
		nil, envtestutil.DefaultWebhookTimeout)
	t.Cleanup(teardown)
	cli := env.Client()
	createDSCI(g, ctx, cli)
	g.Expect(env.ConfigureCRDConversion(ctx, "datascienceclusters.datasciencecluster.opendatahub.io")).To(Succeed())
	extensionsClient, err := apiextensionsclientset.NewForConfig(env.Config())
	g.Expect(err).NotTo(HaveOccurred())
	crdClient := extensionsClient.ApiextensionsV1().CustomResourceDefinitions()

	v2 := envtestutil.NewDSCV2("v2-client-v3-storage")
	v2.Labels = map[string]string{"conversion": "preserved"}
	v2.Spec.Components.Dashboard.ManagementState = operatorv1.Managed
	v2.Spec.Components.Dashboard.MaaSConsumerPortal.ManagementState = operatorv1.Removed
	v2.Spec.Components.ModelRegistry.ManagementState = operatorv1.Managed
	v2.Spec.Components.ModelRegistry.RegistriesNamespace = "model-registry-ns"
	v2.Spec.Components.FeastOperator.ManagementState = operatorv1.Managed
	v2.Spec.Components.FeastOperator.DataRegistry.ManagementState = operatorv1.Removed
	v2.Spec.Components.Data.DataConnectHub.ManagementState = operatorv1.Managed
	v2.Spec.Components.Data.DataConnectHub.Gateway = &componentApi.DataConnectHubGateway{Name: "v2-gateway", Namespace: "v2-ingress"}
	v2.Spec.Components.Data.DataConnectHub.TokenReviewAudiences = []string{"https://v2-issuer.example"}
	v2.Spec.Components.AIGateway.ManagementState = operatorv1.Managed
	v2.Spec.Components.AIGateway.ModelsAsAService.ManagementState = operatorv1.Managed
	v2.Spec.Components.Kserve.WVA.ManagementState = operatorv1.Removed
	g.Expect(cli.Create(ctx, v2)).To(Succeed())
	key := client.ObjectKeyFromObject(v2)
	v3 := &dscApi.DataScienceCluster{}
	g.Expect(cli.Get(ctx, key, v3)).To(Succeed())
	g.Expect(v3.Labels).To(HaveKeyWithValue("conversion", "preserved"))
	g.Expect(v3.Spec.Components.Dashboard.Standard.ManagementState).To(Equal(operatorv1.Managed))
	g.Expect(v3.Spec.Components.Dashboard.MaaSPortal.ManagementState).To(Equal(operatorv1.Removed))
	g.Expect(v3.Spec.Components.AIHub.ManagementState).To(Equal(operatorv1.Managed))
	g.Expect(v3.Spec.Components.AIHub.InstancesNamespace).To(Equal("model-registry-ns"))
	g.Expect(v3.Spec.Components.Data.FeatureStore.ManagementState).To(Equal(operatorv1.Managed))
	g.Expect(v3.Spec.Components.Data.DataRegistry.ManagementState).To(Equal(operatorv1.Removed))
	g.Expect(v3.Spec.Components.Data.DataConnectHub.ManagementState).To(Equal(operatorv1.Managed))
	g.Expect(v3.Spec.Components.Data.DataConnectHub.Namespace).To(BeEmpty())
	g.Expect(v3.Spec.Components.Data.DataConnectHub.Gateway).To(Equal(v2.Spec.Components.Data.DataConnectHub.Gateway))
	g.Expect(v3.Spec.Components.Data.DataConnectHub.TokenReviewAudiences).To(Equal(v2.Spec.Components.Data.DataConnectHub.TokenReviewAudiences))
	g.Expect(v3.Spec.Components.AIGateway.ModelsAsAService.ManagementState).To(Equal(operatorv1.Managed))
	v3Wire, err := runtime.DefaultUnstructuredConverter.ToUnstructured(v3)
	g.Expect(err).NotTo(HaveOccurred())
	v3Kserve, found, err := unstructured.NestedMap(v3Wire, "spec", "components", "kserve")
	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(found).To(BeTrue())
	g.Expect(v3Kserve).NotTo(HaveKey("wva"))

	v3.Status.Components.Dashboard.ManagementState = operatorv1.Managed
	v3.Status.Components.AIHub.ManagementState = operatorv1.Managed
	v3.Status.Components.AIHub.AIHubCommonStatus = &componentApi.AIHubCommonStatus{
		InstancesNamespace: "model-registry-ns",
	}
	v3.Status.Release = common.Release{Name: "OpenDataHub"}
	v3.Status.Conditions = []common.Condition{
		{Type: "Ready", Status: metav1.ConditionTrue, Reason: "Test", LastTransitionTime: metav1.Now()},
		{Type: "AIHubReady", Status: metav1.ConditionTrue, Reason: "Test", LastTransitionTime: metav1.Now()},
	}
	g.Expect(cli.Status().Update(ctx, v3)).To(Succeed())
	g.Expect(cli.Get(ctx, key, v2)).To(Succeed())
	g.Expect(v2.Spec.Components.Kserve.WVA.ManagementState).To(Equal(operatorv1.Removed))
	g.Expect(v2.Status.Components.Dashboard.ManagementState).To(Equal(operatorv1.Managed))
	g.Expect(v2.Status.Components.ModelRegistry.ManagementState).To(Equal(operatorv1.Managed))
	g.Expect(v2.Status.Components.ModelRegistry.RegistriesNamespace).To(Equal("model-registry-ns"))
	g.Expect(string(v2.Status.Release.Name)).To(Equal("OpenDataHub"))
	g.Expect(v2.Status.Conditions).To(HaveLen(2))
	g.Expect(v2.Status.Conditions[1].Type).To(Equal("ModelRegistryReady"))
	g.Expect(v2.Spec.Components.TrainingOperator.ManagementState).To(Equal(operatorv1.Removed))
	g.Expect(v2.Spec.Components.LlamaStackOperator.ManagementState).To(Equal(operatorv1.Removed))
	g.Expect(v2.Status.Components.TrainingOperator.ManagementState).To(Equal(operatorv1.Removed))
	g.Expect(v2.Status.Components.LlamaStackOperator.ManagementState).To(Equal(operatorv1.Removed))
	v2.Status.Conditions[1].Reason = "V2StatusUpdate"
	g.Expect(cli.Status().Update(ctx, v2)).To(Succeed())
	v2.Spec.Components.Dashboard.MaaSConsumerPortal.ManagementState = operatorv1.Managed
	v2.Spec.Components.FeastOperator.DataRegistry.ManagementState = operatorv1.Managed
	v2.Spec.Components.Workbenches.ManagementState = operatorv1.Removed
	g.Expect(cli.Update(ctx, v2)).To(Succeed())
	g.Expect(cli.Get(ctx, key, v3)).To(Succeed())
	g.Expect(v3.Spec.Components.Workbenches.ManagementState).To(Equal(operatorv1.Removed))
	g.Expect(v3.Spec.Components.Dashboard.Standard.ManagementState).To(Equal(operatorv1.Managed))
	g.Expect(v3.Spec.Components.Dashboard.MaaSPortal.ManagementState).To(Equal(operatorv1.Managed))
	g.Expect(v3.Spec.Components.AIHub.InstancesNamespace).To(Equal("model-registry-ns"))
	g.Expect(v3.Spec.Components.Data.DataRegistry.ManagementState).To(Equal(operatorv1.Managed))
	g.Expect(v3.Spec.Components.Data.DataConnectHub).To(Equal(v2.Spec.Components.Data.DataConnectHub))
	g.Expect(v3.Spec.Components.AIGateway.ModelsAsAService.ManagementState).To(Equal(operatorv1.Managed))
	g.Expect(v3.Status.Components.Dashboard.ManagementState).To(Equal(operatorv1.Managed))
	g.Expect(v3.Status.Components.AIHub.ManagementState).To(Equal(operatorv1.Managed))
	g.Expect(v3.Status.Conditions).To(HaveLen(2))
	g.Expect(v3.Status.Conditions[1].Type).To(Equal("AIHubReady"))
	g.Expect(v3.Status.Conditions[1].Reason).To(Equal("V2StatusUpdate"))
	g.Expect(string(v3.Status.Release.Name)).To(Equal("OpenDataHub"))
	g.Expect(v3.Annotations).NotTo(HaveKey(dscApi.MaaSV2StateAnnotation))
	g.Expect(v3.Spec.Components.AIGateway.ModelsAsAService.ManagementState).To(Equal(operatorv1.Managed))

	g.Expect(v3.ResourceVersion).NotTo(BeEmpty())
	crd, err := crdClient.Get(ctx, "datascienceclusters.datasciencecluster.opendatahub.io", metav1.GetOptions{})
	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(crd.Status.StoredVersions).To(Equal([]string{dscApi.GroupVersion.Version}))
	g.Expect(crd.Spec.Conversion.Strategy).To(Equal(apiextensionsv1.WebhookConverter))
}
