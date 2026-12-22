//nolint:testpackage // Exercises package-private prerequisite gating directly.
package platformmodules

import (
	"path/filepath"
	"testing"

	semver "github.com/blang/semver/v4"
	ofversion "github.com/operator-framework/api/pkg/lib/version"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	"github.com/opendatahub-io/opendatahub-operator/v2/api/common"
	configApi "github.com/opendatahub-io/opendatahub-operator/v2/api/config/v1alpha2"
	dsciv2 "github.com/opendatahub-io/opendatahub-operator/v2/api/dscinitialization/v2"
	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/modules"
	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/status"
	conditionstest "github.com/opendatahub-io/opendatahub-operator/v2/internal/testutil/conditions"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster/gvk"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/actions/deploy"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/actions/gc"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/monitor"
	odhtype "github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/types"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/metadata/annotations"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/metadata/labels"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/utils/test/envt"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/utils/test/fakeclient"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/utils/test/mocks"
	testenvtest "github.com/opendatahub-io/opendatahub-operator/v2/tests/envtestutil"

	. "github.com/onsi/gomega"
)

const (
	prereqTestModule         = "testmod"
	prereqTestVersion        = "2.30.0"
	prereqTestDeploymentName = "testmod-controller-manager"
	prereqTestNamespace      = "opendatahub"
)

// prereqStubHandler is a stubModuleHandler that also declares cross-operator
// prerequisites via the modules.ModulePrerequisite interface.
type prereqStubHandler struct {
	stubModuleHandler

	requiredAPIs   []monitor.RequiredAPI
	deploymentName string
	helmCharts     []odhtype.HelmChartInfo
}

func (s prereqStubHandler) GetRequiredAPIs() []monitor.RequiredAPI { return s.requiredAPIs }

func (s prereqStubHandler) GetDeploymentName() string { return s.deploymentName }

func (s prereqStubHandler) GetOperatorManifests(_ *modules.PlatformContext) modules.OperatorManifests {
	if s.helmCharts != nil {
		return modules.OperatorManifests{HelmCharts: s.helmCharts}
	}
	return modules.OperatorManifests{Manifests: []odhtype.ManifestInfo{{Path: prereqTestModule, SourcePath: "overlays/odh"}}}
}

// establishedCRD returns a CRD object that CheckRequiredAPIs treats as usable:
// it serves v1 and reports Established=True.
func establishedCRD(name string) *apiextensionsv1.CustomResourceDefinition {
	return &apiextensionsv1.CustomResourceDefinition{
		ObjectMeta: metav1.ObjectMeta{Name: name},
		Spec: apiextensionsv1.CustomResourceDefinitionSpec{
			Group:    "cert-manager.io",
			Versions: []apiextensionsv1.CustomResourceDefinitionVersion{{Name: "v1", Served: true}},
		},
		Status: apiextensionsv1.CustomResourceDefinitionStatus{
			Conditions: []apiextensionsv1.CustomResourceDefinitionCondition{{
				Type:   apiextensionsv1.Established,
				Status: apiextensionsv1.ConditionTrue,
			}},
		},
	}
}

func certManagerRequiredAPIs() []monitor.RequiredAPI {
	return []monitor.RequiredAPI{
		{CRDName: gvk.CertManagerIssuerCRDName, GVK: gvk.CertManagerIssuer},
		{CRDName: gvk.CertManagerCertificateCRDName, GVK: gvk.CertManagerCertificate},
	}
}

func newPrereqTestDSCI() *dsciv2.DSCInitialization {
	dsci := &dsciv2.DSCInitialization{ObjectMeta: metav1.ObjectMeta{Name: "default-dsci"}}
	dsci.Spec.ApplicationsNamespace = prereqTestNamespace
	return dsci
}

func newPrereqTestRequest(cli client.Client, pm *configApi.PlatformModule) *odhtype.ReconciliationRequest {
	return &odhtype.ReconciliationRequest{
		Client:     cli,
		Instance:   pm,
		Release:    common.Release{Name: common.Platform("Open Data Hub"), Version: ofversion.OperatorVersion{Version: semver.MustParse(prereqTestVersion)}},
		Conditions: conditionstest.NewManager(pm, status.ConditionTypeReady),
	}
}

// TestProvisionModuleOperatorSkipsDeployWhenPrerequisiteMissing verifies that a
// module declaring a missing prerequisite defers its operator deploy: no
// manifests, no helm charts and no env injection are appended, so the deploy
// action never creates resources that reference the absent API (e.g. a webhook
// Deployment mounting a Secret that cert-manager can never issue).
func TestProvisionModuleOperatorSkipsDeployWhenPrerequisiteMissing(t *testing.T) {
	g := NewWithT(t)
	withCleanRegistries(t)

	modules.Add(&prereqStubHandler{
		stubModuleHandler: stubModuleHandler{
			BaseHandler: modules.BaseHandler{Config: modules.ModuleConfig{Name: prereqTestModule}},
			enabled:     true,
		},
		requiredAPIs: certManagerRequiredAPIs(),
	})

	// No cert-manager CRDs registered on the cluster.
	cli, err := fakeclient.New(fakeclient.WithObjects(newPrereqTestDSCI()))
	g.Expect(err).NotTo(HaveOccurred())

	pm := &configApi.PlatformModule{ObjectMeta: metav1.ObjectMeta{Name: prereqTestModule}}
	rr := newPrereqTestRequest(cli, pm)

	g.Expect(provisionModuleOperator(t.Context(), rr)).To(Succeed())
	g.Expect(rr.SkipDeploy).To(BeTrue(), "the tracker must defer its deploy while prerequisites are missing")
	g.Expect(rr.Manifests).To(BeEmpty())
	g.Expect(rr.HelmCharts).To(BeEmpty())
	g.Expect(odhtype.GetModuleEnvInjection(rr)).To(BeNil())
}

// TestProvisionModuleOperatorKeepsExistingDeploymentWhenPrerequisiteMissing
// verifies that a module whose operator Deployment is already running is still
// rendered when its prerequisite disappears. GC deletes owned objects whose
// annotations were not refreshed, so skipping here would uninstall a running
// stack.
func TestProvisionModuleOperatorKeepsExistingDeploymentWhenPrerequisiteMissing(t *testing.T) {
	g := NewWithT(t)
	withCleanRegistries(t)

	modules.Add(&prereqStubHandler{
		stubModuleHandler: stubModuleHandler{
			BaseHandler: modules.BaseHandler{Config: modules.ModuleConfig{Name: prereqTestModule}},
			enabled:     true,
		},
		requiredAPIs:   certManagerRequiredAPIs(),
		deploymentName: prereqTestDeploymentName,
		helmCharts:     []odhtype.HelmChartInfo{{}},
	})

	deploy := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{
		Name:      prereqTestDeploymentName,
		Namespace: prereqTestNamespace,
	}}
	cli, err := fakeclient.New(fakeclient.WithObjects(newPrereqTestDSCI(), deploy))
	g.Expect(err).NotTo(HaveOccurred())

	pm := &configApi.PlatformModule{ObjectMeta: metav1.ObjectMeta{Name: prereqTestModule}}
	rr := newPrereqTestRequest(cli, pm)

	g.Expect(provisionModuleOperator(t.Context(), rr)).To(Succeed())
	g.Expect(rr.SkipDeploy).To(BeFalse(), "an existing Deployment must keep being rendered")
	g.Expect(rr.HelmCharts).To(HaveLen(1))
	g.Expect(rr.HelmCharts[0].PostRenderers).To(HaveLen(1))
	g.Expect(rr.HelmCharts[0].Values).NotTo(BeNil())

	vals, err := rr.HelmCharts[0].Values(t.Context())
	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(vals[modules.PrerequisiteAPIsOmittedHelmKey]).To(BeTrue(),
		"the omitted-render key must change the helm cache key")

	issuer := unstructured.Unstructured{}
	issuer.SetGroupVersionKind(gvk.CertManagerIssuer)
	issuer.SetName("odh-observability-selfsigned")
	certificate := unstructured.Unstructured{}
	certificate.SetGroupVersionKind(gvk.CertManagerCertificate)
	certificate.SetName("odh-observability-webhook-cert")
	deployment := unstructured.Unstructured{}
	deployment.SetGroupVersionKind(gvk.Deployment)
	deployment.SetName(prereqTestDeploymentName)

	kept, err := rr.HelmCharts[0].PostRenderers[0](t.Context(), []unstructured.Unstructured{issuer, deployment, certificate})
	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(kept).To(HaveLen(1))
	g.Expect(kept[0].GetKind()).To(Equal(gvk.Deployment.Kind),
		"only the Deployment must remain in the render")
}

// TestExistingDeploymentSurvivesGCWhenPrerequisiteMissing verifies the reason
// the omit post-renderer exists. A running Deployment is owned by the tracker
// and carries its release version. A newer release makes GC delete the
// Deployment unless this reconcile renders it again and deploy refreshes the
// annotation. Cert-manager is absent, so the render keeps the Deployment and
// drops the Issuer and Certificate.
func TestExistingDeploymentSurvivesGCWhenPrerequisiteMissing(t *testing.T) {
	g := NewWithT(t)
	withCleanRegistries(t)

	root, err := testenvtest.FindProjectRoot()
	g.Expect(err).NotTo(HaveOccurred())
	envTest, err := envt.New(envt.WithCRDPaths(
		filepath.Join(root, "config/crd/bases/config.opendatahub.io_platforms.yaml"),
		filepath.Join(root, "config/crd/bases/config.opendatahub.io_platformmodules.yaml"),
		filepath.Join(root, "config/crd/bases/dscinitialization.opendatahub.io_dscinitializations.yaml"),
	))
	g.Expect(err).NotTo(HaveOccurred())
	t.Cleanup(func() { _ = envTest.Stop() })

	ctx := t.Context()
	cli := envTest.Client()

	modules.Add(&prereqStubHandler{
		stubModuleHandler: stubModuleHandler{
			BaseHandler: modules.BaseHandler{Config: modules.ModuleConfig{Name: prereqTestModule}},
			enabled:     true,
		},
		requiredAPIs:   certManagerRequiredAPIs(),
		deploymentName: prereqTestDeploymentName,
		helmCharts:     []odhtype.HelmChartInfo{{}},
	})

	g.Expect(cli.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: prereqTestNamespace}})).To(Succeed())
	g.Expect(cli.Create(ctx, newPrereqTestDSCI())).To(Succeed())

	pm := &configApi.PlatformModule{ObjectMeta: metav1.ObjectMeta{Name: prereqTestModule}}
	g.Expect(cli.Create(ctx, pm)).To(Succeed())
	trackerUID := pm.UID

	release := common.Release{
		Name:    common.Platform("Open Data Hub"),
		Version: ofversion.OperatorVersion{Version: semver.MustParse(prereqTestVersion)},
	}
	// Seed the Deployment at an older release: GC deletes owned objects whose
	// release annotation was not refreshed by a newer reconcile.
	oldRelease := release
	oldRelease.Version = ofversion.OperatorVersion{Version: semver.MustParse("2.29.0")}
	existing := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{
			Name:      prereqTestDeploymentName,
			Namespace: prereqTestNamespace,
			Labels:    map[string]string{labels.PlatformPartOf: labels.Platform},
			Annotations: map[string]string{
				annotations.PlatformType:    string(release.Name),
				annotations.PlatformVersion: oldRelease.Version.String(),
			},
		},
		Spec: prerequisiteDeploymentSpec(),
	}
	g.Expect(controllerutil.SetControllerReference(pm, existing, envTest.Scheme())).To(Succeed())
	g.Expect(cli.Create(ctx, existing)).To(Succeed())

	rr := newPrereqTestRequest(cli, pm)
	rr.Controller = mocks.NewMockController(func(m *mocks.MockController) {
		m.On("Owns", gvk.Deployment).Return(true)
		m.On("GetDiscoveryClient").Return(envTest.DiscoveryClient())
		m.On("GetDynamicClient").Return(envTest.DynamicClient())
	})

	g.Expect(provisionModuleOperator(ctx, rr)).To(Succeed())
	g.Expect(rr.SkipDeploy).To(BeFalse())
	g.Expect(rr.HelmCharts).To(HaveLen(1))
	g.Expect(rr.HelmCharts[0].PostRenderers).To(HaveLen(1))

	kept, err := rr.HelmCharts[0].PostRenderers[0](ctx, []unstructured.Unstructured{
		prerequisiteAPIObject(gvk.CertManagerIssuer, "odh-observability-selfsigned"),
		prerequisiteDeploymentObject(),
		prerequisiteAPIObject(gvk.CertManagerCertificate, "odh-observability-webhook-cert"),
	})
	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(kept).To(HaveLen(1))
	g.Expect(kept[0].GetKind()).To(Equal(gvk.Deployment.Kind))

	// Helm render sets Generated when it produces objects. GC returns
	// immediately when it is false, which would hide a stale annotation.
	rr.Resources = kept
	rr.Generated = true

	g.Expect(deploy.NewAction()(ctx, rr)).To(Succeed())
	g.Expect(gc.NewAction(
		gc.InNamespace(prereqTestNamespace),
		gc.WithTypePredicate(func(request *odhtype.ReconciliationRequest, objGVK schema.GroupVersionKind) (bool, error) {
			return request.Controller.Owns(objGVK), nil
		}),
	)(ctx, rr)).To(Succeed())

	got := &appsv1.Deployment{}
	g.Expect(cli.Get(ctx, client.ObjectKeyFromObject(existing), got)).To(Succeed())
	g.Expect(got.DeletionTimestamp).To(BeNil(), "GC collected the Deployment while cert-manager is missing")
	g.Expect(got.Annotations[annotations.PlatformVersion]).To(Equal(release.Version.String()),
		"the release annotation must be refreshed by the omitting render")
	g.Expect(metav1.GetControllerOf(got).UID).To(Equal(trackerUID))
}

// TestProvisionModuleOperatorProvisionsWhenPrerequisiteMet verifies that once
// the declared prerequisites are present (CRDs served and Established), the
// module operator is rendered normally.
func TestProvisionModuleOperatorProvisionsWhenPrerequisiteMet(t *testing.T) {
	g := NewWithT(t)
	withCleanRegistries(t)

	modules.Add(&prereqStubHandler{
		stubModuleHandler: stubModuleHandler{
			BaseHandler: modules.BaseHandler{Config: modules.ModuleConfig{Name: prereqTestModule}},
			enabled:     true,
		},
		requiredAPIs: certManagerRequiredAPIs(),
	})

	cli, err := fakeclient.New(fakeclient.WithObjects(
		newPrereqTestDSCI(),
		establishedCRD(gvk.CertManagerIssuerCRDName),
		establishedCRD(gvk.CertManagerCertificateCRDName),
	))
	g.Expect(err).NotTo(HaveOccurred())

	pm := &configApi.PlatformModule{ObjectMeta: metav1.ObjectMeta{Name: prereqTestModule}}
	rr := newPrereqTestRequest(cli, pm)

	g.Expect(provisionModuleOperator(t.Context(), rr)).To(Succeed())
	g.Expect(rr.SkipDeploy).To(BeFalse())
	g.Expect(rr.Manifests).To(HaveLen(1))
}

func prerequisiteDeploymentSpec() appsv1.DeploymentSpec {
	return appsv1.DeploymentSpec{
		Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "test"}},
		Template: corev1.PodTemplateSpec{
			ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"app": "test"}},
			Spec: corev1.PodSpec{Containers: []corev1.Container{{
				Name:  "manager",
				Image: "example.com/manager:latest",
			}}},
		},
	}
}

func prerequisiteDeploymentObject() unstructured.Unstructured {
	obj := unstructured.Unstructured{}
	obj.SetGroupVersionKind(gvk.Deployment)
	obj.SetNamespace(prereqTestNamespace)
	obj.SetName(prereqTestDeploymentName)
	obj.Object["spec"] = map[string]any{
		"selector": map[string]any{"matchLabels": map[string]any{"app": "test"}},
		"template": map[string]any{
			"metadata": map[string]any{"labels": map[string]any{"app": "test"}},
			"spec": map[string]any{
				"containers": []any{map[string]any{
					"name":  "manager",
					"image": "example.com/manager:latest",
				}},
			},
		},
	}
	return obj
}

func prerequisiteAPIObject(kind schema.GroupVersionKind, name string) unstructured.Unstructured {
	obj := unstructured.Unstructured{}
	obj.SetGroupVersionKind(kind)
	obj.SetName(name)
	return obj
}
