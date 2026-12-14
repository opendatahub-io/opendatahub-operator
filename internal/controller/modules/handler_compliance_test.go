package modules_test

import (
	"context"
	"testing"

	operatorv1 "github.com/openshift/api/operator/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/opendatahub-io/opendatahub-operator/v2/api/common"
	componentApi "github.com/opendatahub-io/opendatahub-operator/v2/api/components/v1alpha1"
	configApi "github.com/opendatahub-io/opendatahub-operator/v2/api/config/v1alpha2"
	dscApi "github.com/opendatahub-io/opendatahub-operator/v2/api/datasciencecluster/v3"
	dsciv2 "github.com/opendatahub-io/opendatahub-operator/v2/api/dscinitialization/v2"
	serviceApi "github.com/opendatahub-io/opendatahub-operator/v2/api/services/v1alpha1"
	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/modules"
	modulebuiltin "github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/modules/builtin"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/utils/test/fakeclient"

	. "github.com/onsi/gomega"
)

// allHandlers returns every module handler the platform operator registers.
func allHandlers() []modules.ModuleHandler {
	registrations := modulebuiltin.Registrations()
	handlers := make([]modules.ModuleHandler, 0, len(registrations))
	for _, registration := range registrations {
		handlers = append(handlers, registration.Handler)
	}
	return handlers
}

func managedDSCContext() (*modules.DSCContext, *modules.ModuleCRConfig) {
	return &modules.DSCContext{
		DSC: &dscApi.DataScienceCluster{
			Spec: dscApi.DataScienceClusterSpec{
				Components: dscApi.Components{
					AIPipelines: componentApi.DSCDataSciencePipelines{
						ManagementSpec: common.ManagementSpec{ManagementState: operatorv1.Managed},
					},
					Dashboard: componentApi.DSCDashboard{
						DashboardCommonSpec: componentApi.DashboardCommonSpec{
							Standard: componentApi.DashboardStandardSpec{
								ManagementSpec: common.ManagementSpec{ManagementState: operatorv1.Managed},
							},
						},
					},
					AIGateway: componentApi.DSCAIGateway{
						ManagementSpec: common.ManagementSpec{ManagementState: operatorv1.Managed},
					},
					Kserve: componentApi.DSCKserve{
						ManagementSpec: common.ManagementSpec{ManagementState: operatorv1.Managed},
					},
					Workbenches: componentApi.DSCWorkbenches{
						ManagementSpec: common.ManagementSpec{ManagementState: operatorv1.Managed},
					},
					Data: componentApi.DSCData{
						FeatureStore: componentApi.DSCFeatureStore{
							ManagementSpec: common.ManagementSpec{ManagementState: operatorv1.Managed},
						},
					},
					MLflowOperator: componentApi.DSCMLflowOperator{
						ManagementSpec: common.ManagementSpec{ManagementState: operatorv1.Managed},
					},
					MCPLifecycleOperator: componentApi.DSCMCPLifecycleOperator{
						ManagementSpec: common.ManagementSpec{ManagementState: operatorv1.Managed},
					},
					DatabaseService: componentApi.DSCDatabaseService{
						ManagementSpec: common.ManagementSpec{ManagementState: operatorv1.Managed},
					},
					OGX: componentApi.DSCOGX{
						ManagementSpec: common.ManagementSpec{ManagementState: operatorv1.Managed},
					},
					Ray: componentApi.DSCRay{
						ManagementSpec: common.ManagementSpec{ManagementState: operatorv1.Managed},
					},
					TrustyAI: componentApi.DSCTrustyAI{
						ManagementSpec: common.ManagementSpec{ManagementState: operatorv1.Managed},
					},
				},
			},
		},
		DSCI: &dsciv2.DSCInitialization{
			Spec: dsciv2.DSCInitializationSpec{
				Monitoring: serviceApi.DSCIMonitoring{
					ManagementSpec: common.ManagementSpec{ManagementState: operatorv1.Managed},
				},
			},
		},
	}, &modules.ModuleCRConfig{
		ApplicationsNamespace: "opendatahub",
		Release:               common.Release{Name: "Open Data Hub"},
	}
}

func managedDSCPlatformContext() *modules.PlatformContext {
	return &modules.PlatformContext{
		ApplicationsNamespace: "opendatahub",
		Release:               common.Release{Name: "Open Data Hub"},
		ManifestsBasePath:     "/opt/manifests",
		ChartsBasePath:        "/opt/charts",
	}
}

func TestHandlerCompliance_GetNameIsNonEmpty(t *testing.T) {
	seen := make(map[string]bool)
	for _, h := range allHandlers() {
		t.Run(h.GetName(), func(t *testing.T) {
			g := NewWithT(t)
			name := h.GetName()
			g.Expect(name).ShouldNot(BeEmpty(), "GetName must return a non-empty string")
			g.Expect(seen).ShouldNot(HaveKey(name), "duplicate handler name %q", name)
			seen[name] = true
		})
	}
}

func TestHandlerCompliance_GetGVK(t *testing.T) {
	for _, h := range allHandlers() {
		t.Run(h.GetName(), func(t *testing.T) {
			g := NewWithT(t)
			gvk := h.GetGVK()
			g.Expect(gvk.Group).ShouldNot(BeEmpty(), "GVK.Group must be set")
			g.Expect(gvk.Version).ShouldNot(BeEmpty(), "GVK.Version must be set")
			g.Expect(gvk.Kind).ShouldNot(BeEmpty(), "GVK.Kind must be set")
		})
	}
}

func TestHandlerCompliance_GetOperatorManifestsReturnsAtLeastOneSource(t *testing.T) {
	platform := managedDSCPlatformContext()
	for _, h := range allHandlers() {
		t.Run(h.GetName(), func(t *testing.T) {
			g := NewWithT(t)
			manifests := h.GetOperatorManifests(platform)
			g.Expect(len(manifests.HelmCharts)+len(manifests.Manifests)).Should(
				BeNumerically(">", 0),
				"handler must return at least one Helm chart or Kustomize manifest")
		})
	}
}

func TestHandlerCompliance_BuildModuleCR_ValidGVK(t *testing.T) {
	dscCtx, cfg := managedDSCContext()

	// Handlers can hold back fields for target namespaces that do not exist
	// yet, so the compliant baseline has the Workbenches namespace in place.
	cli, err := fakeclient.New(fakeclient.WithObjects(
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: cluster.DefaultNotebooksNamespaceODH}},
	))
	if err != nil {
		t.Fatalf("create fake client: %v", err)
	}

	for _, h := range allHandlers() {
		t.Run(h.GetName(), func(t *testing.T) {
			g := NewWithT(t)
			cr, err := h.BuildModuleCR(context.Background(), cli, dscCtx, cfg)
			g.Expect(err).ShouldNot(HaveOccurred())
			if cr == nil {
				return
			}
			g.Expect(cr.GetKind()).Should(Equal(h.GetGVK().Kind),
				"CR Kind must match handler GVK")
			g.Expect(cr.GroupVersionKind()).Should(Equal(h.GetGVK()),
				"CR GroupVersionKind must match handler GVK")
			g.Expect(cr.GetName()).ShouldNot(BeEmpty(),
				"CR must have a non-empty name")
			g.Expect(func() { cr.DeepCopy() }).ShouldNot(Panic(),
				"module CR must support Kubernetes deep-copying before deployment")
		})
	}
}

func TestHandlerCompliance_BuildModuleCR_NilContextReturnsError(t *testing.T) {
	for _, h := range allHandlers() {
		t.Run(h.GetName(), func(t *testing.T) {
			g := NewWithT(t)
			cr, err := h.BuildModuleCR(context.Background(), nil, nil, nil)
			if err == nil && cr == nil {
				t.Skipf("handler %s returns (nil, nil) for nil context — acceptable if externally managed", h.GetName())
			}
			g.Expect(err).Should(HaveOccurred(),
				"BuildModuleCR should return an error when DSCContext is nil")
		})
	}
}

func TestHandlerCompliance_IsEnabledFalseForNilPlatform(t *testing.T) {
	for _, h := range allHandlers() {
		t.Run(h.GetName(), func(t *testing.T) {
			g := NewWithT(t)
			g.Expect(h.IsEnabled(nil)).Should(BeFalse(),
				"IsEnabled(nil) must return false")
		})
	}
}

func TestHandlerCompliance_IsEnabledFalseForEmptyPlatformModules(t *testing.T) {
	for _, h := range allHandlers() {
		t.Run(h.GetName(), func(t *testing.T) {
			g := NewWithT(t)
			empty := &configApi.PlatformModules{}
			g.Expect(h.IsEnabled(empty)).Should(BeFalse(),
				"IsEnabled should return false when PlatformModules has no modules enabled")
		})
	}
}

func TestHandlerCompliance_WriteDSCComponentStatusDoesNotPanicOnNilDSC(t *testing.T) {
	for _, h := range allHandlers() {
		t.Run(h.GetName(), func(t *testing.T) {
			NewWithT(t)
			h.WriteDSCComponentStatus(nil, true, nil)
			h.WriteDSCComponentStatus(nil, false, nil)
		})
	}
}

func TestHandlerCompliance_OptionalInterfaces(t *testing.T) {
	for _, h := range allHandlers() {
		t.Run(h.GetName(), func(t *testing.T) {
			g := NewWithT(t)

			if rct, ok := h.(modules.ReadyConditionTyper); ok {
				g.Expect(rct.GetReadyConditionType()).ShouldNot(BeEmpty(),
					"ReadyConditionTyper.GetReadyConditionType must return non-empty")
			}

			if cn, ok := h.(modules.ContainerNamer); ok {
				g.Expect(cn.GetContainerName()).ShouldNot(BeEmpty(),
					"ContainerNamer.GetContainerName must return non-empty")
			}

			if dn, ok := h.(modules.DeploymentNamer); ok {
				name := dn.GetDeploymentName()
				_ = name // may be empty — handler falls back to release name
			}

			if scp, ok := h.(modules.SubmoduleConditionProvider); ok {
				for _, sm := range scp.GetSubmoduleConditions() {
					g.Expect(sm.SourceConditionType).ShouldNot(BeEmpty(),
						"SubmoduleCondition.SourceConditionType must be set")
					g.Expect(sm.DSCConditionType).ShouldNot(BeEmpty(),
						"SubmoduleCondition.DSCConditionType must be set")
				}
			}
		})
	}
}
