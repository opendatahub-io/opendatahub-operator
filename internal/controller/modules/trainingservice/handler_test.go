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
	h := NewHandler()
	pm := &configApi.PlatformModules{
		TrainingService: common.ManagementSpec{ManagementState: operatorv1.Managed},
	}
	if !h.IsEnabled(pm) {
		t.Error("expected trainingservice to be enabled when ManagementState is Managed")
	}
}

func TestIsEnabled_Removed(t *testing.T) {
	h := NewHandler()
	pm := &configApi.PlatformModules{
		TrainingService: common.ManagementSpec{ManagementState: operatorv1.Removed},
	}
	if h.IsEnabled(pm) {
		t.Error("expected trainingservice to be disabled when ManagementState is Removed")
	}
}

func TestIsEnabled_Empty(t *testing.T) {
	h := NewHandler()
	pm := &configApi.PlatformModules{
		TrainingService: common.ManagementSpec{ManagementState: ""},
	}
	if h.IsEnabled(pm) {
		t.Error("expected trainingservice to be disabled when ManagementState is empty")
	}
}

func TestIsEnabled_Nil(t *testing.T) {
	h := NewHandler()
	if h.IsEnabled(nil) {
		t.Error("expected trainingservice to be disabled when modules is nil")
	}
}

func TestPopulatePlatformModule(t *testing.T) {
	h := NewHandler()

	pm := &configApi.PlatformModules{}
	h.PopulatePlatformModule(pm, newDSCContext(operatorv1.Managed))

	if pm.TrainingService.ManagementState != operatorv1.Managed {
		t.Fatalf("expected Managed, got %s", pm.TrainingService.ManagementState)
	}
}

func TestPopulatePlatformModule_NilSafe(t *testing.T) {
	h := NewHandler()

	h.PopulatePlatformModule(nil, nil)
	h.PopulatePlatformModule(&configApi.PlatformModules{}, nil)
	h.PopulatePlatformModule(&configApi.PlatformModules{}, &modules.DSCContext{})
}

func TestBuildModuleCR_BasicProjection(t *testing.T) {
	h := NewHandler()

	u, err := h.BuildModuleCR(t.Context(), nil, newDSCContext(operatorv1.Managed), newModuleCRConfig())
	if err != nil {
		t.Fatalf("BuildModuleCR returned error: %v", err)
	}

	if u.GetName() != componentApi.TrainingServiceInstanceName {
		t.Errorf("name: want %q, got %q", componentApi.TrainingServiceInstanceName, u.GetName())
	}
	if u.GetKind() != componentApi.TrainingServiceKind {
		t.Errorf("kind: want %q, got %q", componentApi.TrainingServiceKind, u.GetKind())
	}

	spec, ok := u.Object["spec"].(map[string]any)
	if !ok {
		t.Fatal("spec is not a map")
	}

	if _, exists := spec["managementState"]; exists {
		t.Error("managementState is a DSC-level field and must not be projected into the module CR")
	}

	if ns, ok := spec["appNamespace"].(string); !ok || ns != testAppsNS {
		t.Errorf("appNamespace: want %q, got %v", testAppsNS, spec["appNamespace"])
	}
}

func TestBuildModuleCR_NilDSCContextReturnsError(t *testing.T) {
	h := NewHandler()

	_, err := h.BuildModuleCR(t.Context(), nil, nil, newModuleCRConfig())
	if err == nil {
		t.Error("expected error when DSCContext is nil")
	}
}

func TestBuildModuleCR_NilDSCReturnsError(t *testing.T) {
	h := NewHandler()

	_, err := h.BuildModuleCR(t.Context(), nil, &modules.DSCContext{}, newModuleCRConfig())
	if err == nil {
		t.Error("expected error when DSC is nil")
	}
}

func TestOperatorDeploymentConfig(t *testing.T) {
	h := NewHandler()

	if got, want := h.GetControllerImage(), "RELATED_IMAGE_ODH_TRAINING_SERVICE_OPERATOR_IMAGE"; got != want {
		t.Errorf("GetControllerImage: want %q, got %q", want, got)
	}
	if got, want := h.GetDeploymentName(), "training-service-operator-controller-manager"; got != want {
		t.Errorf("GetDeploymentName: want %q, got %q", want, got)
	}
	if images := h.GetRelatedImages(); len(images) != 0 {
		t.Errorf("GetRelatedImages: want none until operand images are published, got %v", images)
	}
}

func TestGetName(t *testing.T) {
	h := NewHandler()
	if got := h.GetName(); got != componentApi.TrainingServiceComponentName {
		t.Errorf("GetName: want %q, got %q", componentApi.TrainingServiceComponentName, got)
	}
}

func TestDSCToModuleCRFlow(t *testing.T) {
	t.Run("DSC with trainingservice=Managed creates correct Module CR", func(t *testing.T) {
		h := NewHandler()
		dscCtx := newDSCContext(operatorv1.Managed)

		pm := &configApi.PlatformModules{}
		h.PopulatePlatformModule(pm, dscCtx)

		if !h.IsEnabled(pm) {
			t.Fatal("IsEnabled should return true when managementState=Managed")
		}

		moduleCR, err := h.BuildModuleCR(t.Context(), nil, dscCtx, newModuleCRConfig())
		if err != nil {
			t.Fatalf("BuildModuleCR failed: %v", err)
		}

		if moduleCR.GetName() != componentApi.TrainingServiceInstanceName {
			t.Errorf("Expected CR name %q, got %q", componentApi.TrainingServiceInstanceName, moduleCR.GetName())
		}

		gvk := moduleCR.GroupVersionKind()
		if gvk.Group != "components.platform.opendatahub.io" || gvk.Version != "v1alpha1" || gvk.Kind != "TrainingService" {
			t.Errorf("Unexpected GVK: %s", gvk.String())
		}

		spec, ok := moduleCR.Object["spec"].(map[string]any)
		if !ok {
			t.Fatal("Module CR missing spec")
		}

		if _, exists := spec["managementState"]; exists {
			t.Error("managementState is a DSC-level field and must not be projected into the module CR")
		}
	})
}
