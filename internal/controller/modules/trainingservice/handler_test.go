//nolint:testpackage // Verifies handler internals such as defaults and projected fields.
package trainingservice

import (
	"testing"

	operatorv1 "github.com/openshift/api/operator/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/opendatahub-io/opendatahub-operator/v2/api/common"
	componentApi "github.com/opendatahub-io/opendatahub-operator/v2/api/components/v1alpha1"
	configApi "github.com/opendatahub-io/opendatahub-operator/v2/api/config/v1alpha2"
	dscApi "github.com/opendatahub-io/opendatahub-operator/v2/api/datasciencecluster/v3"
	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/modules"

	. "github.com/onsi/gomega"
)

const testAppsNS = "opendatahub"

func newDSCContext(mgmtState operatorv1.ManagementState) *modules.DSCContext {
	dsc := &dscApi.DataScienceCluster{
		ObjectMeta: metav1.ObjectMeta{Name: "test-dsc"},
	}
	dsc.Spec.Components.TrainingService.ManagementState = mgmtState

	return &modules.DSCContext{DSC: dsc}
}

func newModuleCRConfig() *modules.ModuleCRConfig {
	return &modules.ModuleCRConfig{
		ApplicationsNamespace: testAppsNS,
	}
}

func TestIsEnabled_Managed(t *testing.T) {
	g := NewWithT(t)
	h := NewHandler()
	pm := &configApi.PlatformModules{
		TrainingService: common.ManagementSpec{ManagementState: operatorv1.Managed},
	}
	g.Expect(h.IsEnabled(pm)).Should(BeTrue())
}

func TestIsEnabled_Removed(t *testing.T) {
	g := NewWithT(t)
	h := NewHandler()
	pm := &configApi.PlatformModules{
		TrainingService: common.ManagementSpec{ManagementState: operatorv1.Removed},
	}
	g.Expect(h.IsEnabled(pm)).Should(BeFalse())
}

func TestIsEnabled_Empty(t *testing.T) {
	g := NewWithT(t)
	h := NewHandler()
	pm := &configApi.PlatformModules{
		TrainingService: common.ManagementSpec{ManagementState: ""},
	}
	g.Expect(h.IsEnabled(pm)).Should(BeFalse())
}

func TestIsEnabled_Nil(t *testing.T) {
	g := NewWithT(t)
	h := NewHandler()
	g.Expect(h.IsEnabled(nil)).Should(BeFalse())
}

func TestPopulatePlatformModule(t *testing.T) {
	g := NewWithT(t)
	h := NewHandler()

	pm := &configApi.PlatformModules{}
	h.PopulatePlatformModule(pm, newDSCContext(operatorv1.Managed))

	g.Expect(pm.TrainingService.ManagementState).Should(Equal(operatorv1.Managed))
}

func TestPopulatePlatformModule_NilSafe(t *testing.T) {
	g := NewWithT(t)
	h := NewHandler()

	g.Expect(func() {
		h.PopulatePlatformModule(nil, nil)
		h.PopulatePlatformModule(&configApi.PlatformModules{}, nil)
		h.PopulatePlatformModule(&configApi.PlatformModules{}, &modules.DSCContext{})
	}).ShouldNot(Panic())
}

func TestBuildModuleCR_BasicProjection(t *testing.T) {
	g := NewWithT(t)
	h := NewHandler()

	u, err := h.BuildModuleCR(t.Context(), nil, newDSCContext(operatorv1.Managed), newModuleCRConfig())
	g.Expect(err).ShouldNot(HaveOccurred())

	g.Expect(u.GetName()).Should(Equal(componentApi.TrainingServiceInstanceName))
	g.Expect(u.GetKind()).Should(Equal(componentApi.TrainingServiceKind))

	g.Expect(u.Object).Should(HaveKeyWithValue("spec", And(
		// managementState is a DSC-level field and must not be projected into the module CR.
		Not(HaveKey("managementState")),
		HaveKeyWithValue("appNamespace", testAppsNS),
	)))
}

func TestBuildModuleCR_NilDSCContextReturnsError(t *testing.T) {
	g := NewWithT(t)
	h := NewHandler()

	_, err := h.BuildModuleCR(t.Context(), nil, nil, newModuleCRConfig())
	g.Expect(err).Should(HaveOccurred())
}

func TestBuildModuleCR_NilDSCReturnsError(t *testing.T) {
	g := NewWithT(t)
	h := NewHandler()

	_, err := h.BuildModuleCR(t.Context(), nil, &modules.DSCContext{}, newModuleCRConfig())
	g.Expect(err).Should(HaveOccurred())
}

func TestOperatorDeploymentConfig(t *testing.T) {
	g := NewWithT(t)
	h := NewHandler()

	g.Expect(h.GetControllerImage()).Should(Equal("RELATED_IMAGE_ODH_TRAINING_SERVICE_OPERATOR_IMAGE"))
	g.Expect(h.GetDeploymentName()).Should(Equal("training-service-operator-controller-manager"))
	// No operand images until they are published.
	g.Expect(h.GetRelatedImages()).Should(BeEmpty())
}

func TestGetName(t *testing.T) {
	g := NewWithT(t)
	h := NewHandler()
	g.Expect(h.GetName()).Should(Equal(componentApi.TrainingServiceComponentName))
}

func TestDSCToModuleCRFlow(t *testing.T) {
	t.Run("DSC with trainingservice=Managed creates correct Module CR", func(t *testing.T) {
		g := NewWithT(t)
		h := NewHandler()
		dscCtx := newDSCContext(operatorv1.Managed)

		pm := &configApi.PlatformModules{}
		h.PopulatePlatformModule(pm, dscCtx)
		g.Expect(h.IsEnabled(pm)).Should(BeTrue())

		moduleCR, err := h.BuildModuleCR(t.Context(), nil, dscCtx, newModuleCRConfig())
		g.Expect(err).ShouldNot(HaveOccurred())

		g.Expect(moduleCR.GetName()).Should(Equal(componentApi.TrainingServiceInstanceName))

		gvk := moduleCR.GroupVersionKind()
		g.Expect(gvk.Group).Should(Equal("components.platform.opendatahub.io"))
		g.Expect(gvk.Version).Should(Equal("v1alpha1"))
		g.Expect(gvk.Kind).Should(Equal("TrainingService"))

		g.Expect(moduleCR.Object).Should(HaveKeyWithValue("spec", Not(HaveKey("managementState"))))
	})
}
