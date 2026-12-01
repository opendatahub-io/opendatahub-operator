package v2_test

import (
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

func TestV2UpdatesBlockedWhenDCHConfigured(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)
	const denial = `admission webhook "datasciencecluster-v2-validator.opendatahub.io" denied the request: ` +
		"DCH is configured in the v3 DSC; update the DSC using datasciencecluster.opendatahub.io/v3"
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
	application.Spec.Components.Data.DataConnectHub.ManagementState = operatorv1.Managed
	application.Spec.Components.Data.DataConnectHub.Namespace = "ns-a"
	g.Expect(cli.Update(ctx, application)).To(Succeed())
	g.Expect(cli.Get(ctx, key, legacy)).To(Succeed())
	g.Expect(legacy.Annotations).NotTo(HaveKey("conversion.opendatahub.io/dataconnecthub-v3-state"))
	legacy.Labels["dch-test"] = "blocked"
	err := cli.Update(ctx, legacy)
	g.Expect(k8serr.IsForbidden(err)).To(BeTrue(), "expected v2 webhook denial: %v", err)
	g.Expect(err.Error()).To(Equal(denial))
	patch := client.RawPatch(types.MergePatchType, []byte(`{"metadata":{"labels":{"dch-test":"patched"}}}`))
	err = cli.Patch(ctx, legacy, patch)
	g.Expect(k8serr.IsForbidden(err)).To(BeTrue(), "expected v2 patch denial: %v", err)
	g.Expect(err.Error()).To(Equal(denial))
	g.Expect(cli.Get(ctx, key, application)).To(Succeed())
	g.Expect(application.Spec.Components.Data.DataConnectHub.Namespace).To(Equal("ns-a"))
	g.Expect(application.Spec.Components.Data.DataConnectHub.ManagementState).To(Equal(operatorv1.Managed))

	// V2 status updates also undergo conversion and can erase v3-only spec.
	g.Expect(cli.Get(ctx, key, legacy)).To(Succeed())
	err = cli.Status().Update(ctx, legacy)
	g.Expect(k8serr.IsForbidden(err)).To(BeTrue(), "expected v2 status denial: %v", err)
	g.Expect(err.Error()).To(Equal(denial))
	g.Expect(cli.Get(ctx, key, application)).To(Succeed())
	g.Expect(application.Spec.Components.Data.DataConnectHub.Namespace).To(Equal("ns-a"))
	g.Expect(application.Spec.Components.Data.DataConnectHub.ManagementState).To(Equal(operatorv1.Managed))
	g.Expect(cli.Status().Update(ctx, application)).To(Succeed())
	g.Expect(cli.Get(ctx, key, application)).To(Succeed())
	g.Expect(application.Spec.Components.Data.DataConnectHub.Namespace).To(Equal("ns-a"))

	// Retained settings remain protected even after DCH is disabled.
	application.Spec.Components.Data.DataConnectHub.ManagementState = operatorv1.Removed
	g.Expect(cli.Update(ctx, application)).To(Succeed())
	g.Expect(cli.Get(ctx, key, legacy)).To(Succeed())
	legacy.Labels["dch-test"] = "still-blocked"
	err = cli.Update(ctx, legacy)
	g.Expect(k8serr.IsForbidden(err)).To(BeTrue(), "expected v2 webhook denial: %v", err)
	g.Expect(err.Error()).To(Equal(denial))
	g.Expect(cli.Get(ctx, key, application)).To(Succeed())
	application.Spec.Components.Data.DataConnectHub = componentApi.DSCDataConnectHub{}
	g.Expect(cli.Update(ctx, application)).To(Succeed())
	g.Expect(cli.Get(ctx, key, legacy)).To(Succeed())
	legacy.Labels["dch-test"] = "after-clearing"
	g.Expect(cli.Update(ctx, legacy)).To(Succeed())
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
