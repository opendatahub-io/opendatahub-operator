package dashboard_test

import (
	"context"
	"path/filepath"
	"testing"

	operatorv1 "github.com/openshift/api/operator/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	k8serr "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/opendatahub-io/opendatahub-operator/v2/api/common"
	componentApi "github.com/opendatahub-io/opendatahub-operator/v2/api/components/v1alpha1"
	configApi "github.com/opendatahub-io/opendatahub-operator/v2/api/config/v1alpha2"
	dscApi "github.com/opendatahub-io/opendatahub-operator/v2/api/datasciencecluster/v3"
	serviceApi "github.com/opendatahub-io/opendatahub-operator/v2/api/services/v1alpha1"
	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/modules"
	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/modules/dashboard"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster"

	. "github.com/onsi/gomega"
)

func newPlatformModules(mgmtState operatorv1.ManagementState) *configApi.PlatformModules {
	return &configApi.PlatformModules{
		Dashboard: common.ManagementSpec{
			ManagementState: mgmtState,
		},
	}
}

func newDSCCtx(mgmtState operatorv1.ManagementState) *modules.DSCContext {
	return &modules.DSCContext{
		DSC: &dscApi.DataScienceCluster{
			Spec: dscApi.DataScienceClusterSpec{
				Components: dscApi.Components{
					Dashboard: componentApi.DSCDashboard{
						DashboardCommonSpec: componentApi.DashboardCommonSpec{
							Standard: componentApi.DashboardStandardSpec{
								ManagementSpec: common.ManagementSpec{
									ManagementState: mgmtState,
								},
							},
						},
					},
					AIHub: componentApi.DSCAIHub{
						ManagementSpec: common.ManagementSpec{
							ManagementState: operatorv1.Managed,
						},
					},
					MLflowOperator: componentApi.DSCMLflowOperator{
						ManagementSpec: common.ManagementSpec{
							ManagementState: operatorv1.Removed,
						},
					},
					TrustyAI: componentApi.DSCTrustyAI{
						ManagementSpec: common.ManagementSpec{
							ManagementState: operatorv1.Managed,
						},
					},
					AIPipelines: componentApi.DSCDataSciencePipelines{
						ManagementSpec: common.ManagementSpec{
							ManagementState: operatorv1.Managed,
						},
					},
					Data: componentApi.DSCData{
						DataRegistry: componentApi.DSCDataRegistry{
							ManagementSpec: common.ManagementSpec{
								ManagementState: operatorv1.Managed,
							},
						},
					},
				},
			},
		},
	}
}

func newModuleCRConfig(gatewayDomain string) *modules.ModuleCRConfig {
	return &modules.ModuleCRConfig{
		GatewayConfig: &serviceApi.GatewayConfig{
			Status: serviceApi.GatewayConfigStatus{Domain: gatewayDomain},
		},
	}
}

func TestGetName(t *testing.T) {
	g := NewWithT(t)
	h := dashboard.NewHandler()
	g.Expect(h.GetName()).Should(Equal(componentApi.DashboardComponentName))
}

func TestGetGVK_UsesPlatformAPIGroup(t *testing.T) {
	g := NewWithT(t)
	h := dashboard.NewHandler()
	gvk := h.GetGVK()
	g.Expect(gvk.Group).Should(Equal("components.platform.opendatahub.io"))
	g.Expect(gvk.Version).Should(Equal("v1alpha1"))
	g.Expect(gvk.Kind).Should(Equal(componentApi.DashboardKind))
}

func TestDashboardInstanceName_MatchesOperatorCEL(t *testing.T) {
	g := NewWithT(t)
	// dashboard-operator CRD enforces metadata.name == default-dashboard (odh-dashboard#8093).
	g.Expect(componentApi.DashboardInstanceName).Should(Equal("default-dashboard"))
}

func TestIsEnabled_Managed(t *testing.T) {
	g := NewWithT(t)
	h := dashboard.NewHandler()
	g.Expect(h.IsEnabled(newPlatformModules(operatorv1.Managed))).Should(BeTrue())
}

func TestIsEnabled_Removed(t *testing.T) {
	g := NewWithT(t)
	h := dashboard.NewHandler()
	g.Expect(h.IsEnabled(newPlatformModules(operatorv1.Removed))).Should(BeFalse())
}

func TestIsEnabled_Empty(t *testing.T) {
	g := NewWithT(t)
	h := dashboard.NewHandler()
	g.Expect(h.IsEnabled(newPlatformModules(""))).Should(BeFalse())
}

func TestIsEnabled_EmptyModules(t *testing.T) {
	g := NewWithT(t)
	h := dashboard.NewHandler()
	g.Expect(h.IsEnabled(&configApi.PlatformModules{})).Should(BeFalse())
}

func TestIsEnabled_NilModules(t *testing.T) {
	g := NewWithT(t)
	h := dashboard.NewHandler()
	g.Expect(h.IsEnabled(nil)).Should(BeFalse())
}

func TestBuildModuleCR_BasicProjection(t *testing.T) {
	g := NewWithT(t)
	h := dashboard.NewHandler()
	dscCtx := newDSCCtx(operatorv1.Managed)

	u, err := h.BuildModuleCR(context.Background(), nil, dscCtx, newModuleCRConfig("dashboard.example.com"))
	g.Expect(err).ShouldNot(HaveOccurred())
	g.Expect(u.GetName()).Should(Equal(componentApi.DashboardInstanceName))
	g.Expect(u.GetKind()).Should(Equal(componentApi.DashboardKind))
	g.Expect(u.GroupVersionKind().Group).Should(Equal("components.platform.opendatahub.io"))
	g.Expect(u.GroupVersionKind().Version).Should(Equal("v1alpha1"))

	spec, ok := u.Object["spec"].(map[string]any)
	g.Expect(ok).Should(BeTrue(), "spec is not a map")
	g.Expect(spec["managementState"]).Should(Equal("Managed"))

	portal, ok := spec["maasPortal"].(map[string]any)
	g.Expect(ok).Should(BeTrue(), "spec.maasPortal missing")
	g.Expect(portal["managementState"]).Should(Equal("Removed"),
		"unset portal should project Removed")

	gateway, ok := spec["gateway"].(map[string]any)
	g.Expect(ok).Should(BeTrue(), "spec.gateway missing")
	g.Expect(gateway["domain"]).Should(Equal("dashboard.example.com"))

	components, ok := spec["components"].(map[string]any)
	g.Expect(ok).Should(BeTrue(), "spec.components missing")
	g.Expect(components).Should(HaveLen(5))

	mrComp, ok := components["modelregistry"].(map[string]any)
	g.Expect(ok).Should(BeTrue())
	g.Expect(mrComp["managementState"]).Should(Equal("Managed"))

	mlflowComp, ok := components["mlflowoperator"].(map[string]any)
	g.Expect(ok).Should(BeTrue())
	g.Expect(mlflowComp["managementState"]).Should(Equal("Removed"))

	trustyComp, ok := components["trustyai"].(map[string]any)
	g.Expect(ok).Should(BeTrue())
	g.Expect(trustyComp["managementState"]).Should(Equal("Managed"))

	pipComp, ok := components["aipipelines"].(map[string]any)
	g.Expect(ok).Should(BeTrue())
	g.Expect(pipComp["managementState"]).Should(Equal("Managed"))

	dataRegistryComp, ok := components[componentApi.DataRegistryComponentName].(map[string]any)
	g.Expect(ok).Should(BeTrue())
	g.Expect(dataRegistryComp["managementState"]).Should(Equal("Managed"))
}

func TestBuildModuleCR_ProjectsDataRegistryState(t *testing.T) {
	states := []operatorv1.ManagementState{operatorv1.Managed, operatorv1.Removed}
	for _, featureStoreState := range states {
		for _, dataRegistryState := range states {
			name := "featureStore=" + string(featureStoreState) + "/dataRegistry=" + string(dataRegistryState)
			t.Run(name, func(t *testing.T) {
				g := NewWithT(t)
				h := dashboard.NewHandler()
				dscCtx := newDSCCtx(operatorv1.Managed)
				dscCtx.DSC.Spec.Components.Data.FeatureStore.ManagementState = featureStoreState
				dscCtx.DSC.Spec.Components.Data.DataRegistry.ManagementState = dataRegistryState

				u, err := h.BuildModuleCR(context.Background(), nil, dscCtx, nil)
				g.Expect(err).ShouldNot(HaveOccurred())

				spec, ok := u.Object["spec"].(map[string]any)
				g.Expect(ok).Should(BeTrue())
				components, ok := spec["components"].(map[string]any)
				g.Expect(ok).Should(BeTrue())
				g.Expect(components).ShouldNot(HaveKey(componentApi.DataModuleName),
					"aggregate data state must not be projected as Data Registry availability")
				dataRegistryComp, ok := components[componentApi.DataRegistryComponentName].(map[string]any)
				g.Expect(ok).Should(BeTrue())
				g.Expect(dataRegistryComp["managementState"]).Should(Equal(string(dataRegistryState)),
					"Dashboard Data Registry availability must follow only data.dataRegistry")
			})
		}
	}
}

func TestBuildModuleCR_OmitsGatewayWhenDomainEmpty(t *testing.T) {
	g := NewWithT(t)
	h := dashboard.NewHandler()
	dscCtx := newDSCCtx(operatorv1.Managed)

	u, err := h.BuildModuleCR(context.Background(), nil, dscCtx, newModuleCRConfig(""))
	g.Expect(err).ShouldNot(HaveOccurred())

	spec, ok := u.Object["spec"].(map[string]any)
	g.Expect(ok).Should(BeTrue())
	g.Expect(spec).ShouldNot(HaveKey("gateway"))
}

func TestBuildModuleCR_EmptyStatesProjectRemoved(t *testing.T) {
	g := NewWithT(t)
	h := dashboard.NewHandler()
	dscCtx := newDSCCtx("")

	u, err := h.BuildModuleCR(context.Background(), nil, dscCtx, nil)
	g.Expect(err).ShouldNot(HaveOccurred())

	spec, ok := u.Object["spec"].(map[string]any)
	g.Expect(ok).Should(BeTrue(), "spec is not a map")
	g.Expect(spec["managementState"]).Should(Equal("Removed"),
		"absent standard state should project Removed")
	portal, ok := spec["maasPortal"].(map[string]any)
	g.Expect(ok).Should(BeTrue(), "spec.maasPortal missing")
	g.Expect(portal["managementState"]).Should(Equal("Removed"),
		"absent portal state should project Removed")
}

func TestBuildModuleCR_ComponentsDefaultToRemovedWhenEmpty(t *testing.T) {
	g := NewWithT(t)
	h := dashboard.NewHandler()
	dscCtx := newDSCCtx(operatorv1.Managed)
	dscCtx.DSC.Spec.Components.AIHub.ManagementState = ""
	dscCtx.DSC.Spec.Components.AIPipelines.ManagementState = ""

	u, err := h.BuildModuleCR(context.Background(), nil, dscCtx, nil)
	g.Expect(err).ShouldNot(HaveOccurred())

	spec, ok := u.Object["spec"].(map[string]any)
	g.Expect(ok).Should(BeTrue())

	components, ok := spec["components"].(map[string]any)
	g.Expect(ok).Should(BeTrue())

	mrComp, ok := components["modelregistry"].(map[string]any)
	g.Expect(ok).Should(BeTrue())
	g.Expect(mrComp["managementState"]).Should(Equal("Removed"))

	pipComp, ok := components["aipipelines"].(map[string]any)
	g.Expect(ok).Should(BeTrue())
	g.Expect(pipComp["managementState"]).Should(Equal("Removed"))
}

func TestBuildModuleCR_NilDSCContextReturnsError(t *testing.T) {
	g := NewWithT(t)
	h := dashboard.NewHandler()
	// nil dscCtx is valid for DSC-less deployments (e.g. XKS direct CR creation).
	_, err := h.BuildModuleCR(context.Background(), nil, nil, nil)
	g.Expect(err.Error()).Should(ContainSubstring("DSC is nil, cannot build Dashboard CR"))
}

func TestBuildModuleCR_NilDSCReturnsError(t *testing.T) {
	g := NewWithT(t)
	h := dashboard.NewHandler()
	// DSCContext with nil DSC is valid for DSC-less deployments.
	_, err := h.BuildModuleCR(context.Background(), nil, &modules.DSCContext{}, nil)
	g.Expect(err.Error()).Should(ContainSubstring("DSC is nil, cannot build Dashboard CR"))
}

func TestGetOperatorManifests(t *testing.T) {
	g := NewWithT(t)
	t.Setenv("OPERATOR_NAMESPACE", "custom-operator-namespace")
	t.Setenv("OPERATOR_SERVICE_ACCOUNT", "custom-controller-manager")
	h := dashboard.NewHandler()
	platform := &modules.PlatformContext{
		ApplicationsNamespace: "opendatahub",
		ChartsBasePath:        "/opt/charts",
	}

	manifests := h.GetOperatorManifests(platform)
	g.Expect(manifests.HelmCharts).Should(HaveLen(1))
	g.Expect(manifests.HelmCharts[0].ReleaseName).Should(Equal("dashboard-operator"))
	g.Expect(manifests.HelmCharts[0].Chart).Should(Equal(
		filepath.Join("/opt/charts", "dashboard-operator"),
	))
	g.Expect(manifests.Manifests).Should(BeEmpty())

	vals, err := manifests.HelmCharts[0].Values(context.Background())
	g.Expect(err).ShouldNot(HaveOccurred())
	g.Expect(vals["namespace"]).Should(Equal("opendatahub"))
	g.Expect(vals["namePrefix"]).Should(Equal(""))
	webhookValues, ok := vals["webhook"].(map[string]any)
	g.Expect(ok).Should(BeTrue(), "webhook values missing")
	g.Expect(webhookValues).Should(HaveKeyWithValue("enabled", false))
	g.Expect(webhookValues["namespacedRBACWriters"]).Should(ConsistOf(
		"system:serviceaccount:custom-operator-namespace:custom-controller-manager",
	))
	certManagerValues, ok := webhookValues["certManager"].(map[string]any)
	g.Expect(ok).Should(BeTrue(), "webhook cert-manager values missing")
	g.Expect(certManagerValues).Should(HaveKeyWithValue("enabled", true))

	relatedImages, ok := vals["relatedImages"].(map[string]any)
	g.Expect(ok).Should(BeTrue(), "relatedImages values missing")
	g.Expect(relatedImages).Should(HaveKey("RELATED_IMAGE_ODH_DASHBOARD_IMAGE"))
	g.Expect(relatedImages).Should(HaveKey("RELATED_IMAGE_ODH_KUBE_RBAC_PROXY_IMAGE"))
	for k, v := range relatedImages {
		g.Expect(v).Should(Equal(""), "relatedImages[%s] should be empty string, got %v", k, v)
	}
}

func newDSCCtxWithNamespaces(
	mgmtState operatorv1.ManagementState,
	workbenchMgmt operatorv1.ManagementState,
	workbenchNamespace string,
	mrMgmt operatorv1.ManagementState,
	applicationNamespace string,
) *modules.DSCContext {
	ctx := newDSCCtx(mgmtState)
	ctx.DSC.Spec.Components.Workbenches = componentApi.DSCWorkbenches{
		ManagementSpec: common.ManagementSpec{ManagementState: workbenchMgmt},
		WorkbenchesCommonSpec: componentApi.WorkbenchesCommonSpec{
			WorkbenchNamespace: workbenchNamespace,
		},
	}
	ctx.DSC.Spec.Components.AIHub = componentApi.DSCAIHub{
		ManagementSpec: common.ManagementSpec{ManagementState: mrMgmt},
		AIHubCommonSpec: componentApi.AIHubCommonSpec{
			InstancesNamespace: applicationNamespace,
		},
	}
	return ctx
}

func newModuleCRConfigWithRelease(releaseName common.Platform) *modules.ModuleCRConfig {
	return &modules.ModuleCRConfig{
		Release: common.Release{Name: releaseName},
	}
}

func newNamespaceClient(t *testing.T, names ...string) client.Client {
	t.Helper()
	scheme := runtime.NewScheme()
	NewWithT(t).Expect(clientgoscheme.AddToScheme(scheme)).Should(Succeed())
	NewWithT(t).Expect(dscApi.AddToScheme(scheme)).Should(Succeed())
	objects := make([]client.Object, 0, len(names))
	for _, name := range names {
		objects = append(objects, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: name}})
	}
	return fake.NewClientBuilder().WithScheme(scheme).WithObjects(objects...).Build()
}

func newConsentedNamespaceClient(t *testing.T, names ...string) client.Client {
	t.Helper()
	cli := newNamespaceClient(t, names...)
	for _, name := range names {
		ns := &corev1.Namespace{}
		g := NewWithT(t)
		g.Expect(cli.Get(t.Context(), client.ObjectKey{Name: name}, ns)).Should(Succeed())
		ns.Labels = map[string]string{"dashboard.opendatahub.io/allow-namespaced-rbac": "true"}
		g.Expect(cli.Update(t.Context(), ns)).Should(Succeed())
	}
	return cli
}

func TestBuildModuleCR_ProjectsNotebooksNamespace_RHOAI(t *testing.T) {
	g := NewWithT(t)
	h := dashboard.NewHandler()
	dscCtx := newDSCCtxWithNamespaces(operatorv1.Managed, operatorv1.Managed, "", operatorv1.Removed, "")

	cli := newConsentedNamespaceClient(t, cluster.DefaultNotebooksNamespaceRHOAI)
	u, err := h.BuildModuleCR(context.Background(), cli, dscCtx, newModuleCRConfigWithRelease(cluster.SelfManagedRhoai))
	g.Expect(err).ShouldNot(HaveOccurred())

	spec, _ := u.Object["spec"].(map[string]any)
	g.Expect(spec["notebooksNamespace"]).Should(Equal(cluster.DefaultNotebooksNamespaceRHOAI))
	g.Expect(spec).ShouldNot(HaveKey("modelRegistryNamespace"))
}

func TestBuildModuleCR_ProjectsNotebooksNamespace_ODH(t *testing.T) {
	g := NewWithT(t)
	h := dashboard.NewHandler()
	dscCtx := newDSCCtxWithNamespaces(operatorv1.Managed, operatorv1.Managed, "", operatorv1.Removed, "")

	u, err := h.BuildModuleCR(context.Background(), newConsentedNamespaceClient(t, cluster.DefaultNotebooksNamespaceODH), dscCtx, newModuleCRConfigWithRelease(cluster.OpenDataHub))
	g.Expect(err).ShouldNot(HaveOccurred())

	spec, _ := u.Object["spec"].(map[string]any)
	g.Expect(spec["notebooksNamespace"]).Should(Equal(cluster.DefaultNotebooksNamespaceODH))
}

func TestBuildModuleCR_ProjectsCustomNotebooksNamespace(t *testing.T) {
	g := NewWithT(t)
	h := dashboard.NewHandler()
	dscCtx := newDSCCtxWithNamespaces(operatorv1.Managed, operatorv1.Managed, "custom-notebooks", operatorv1.Removed, "")

	u, err := h.BuildModuleCR(context.Background(), newConsentedNamespaceClient(t, "custom-notebooks"), dscCtx, newModuleCRConfigWithRelease(cluster.SelfManagedRhoai))
	g.Expect(err).ShouldNot(HaveOccurred())

	spec, _ := u.Object["spec"].(map[string]any)
	g.Expect(spec["notebooksNamespace"]).Should(Equal("custom-notebooks"))
}

func TestSyncNamespacedRBACOptInsRequiresClient(t *testing.T) {
	g := NewWithT(t)
	dscCtx := newDSCCtxWithNamespaces(operatorv1.Managed, operatorv1.Managed, "custom-notebooks", operatorv1.Removed, "")

	err := dashboard.SyncNamespacedRBACOptIns(context.Background(), nil, dscCtx, newModuleCRConfigWithRelease(cluster.SelfManagedRhoai))
	g.Expect(err).Should(MatchError("client is required to opt in namespaced RBAC targets"))
}

func TestSyncNamespacedRBACOptIns_MissingTargetRemainsFailClosed(t *testing.T) {
	g := NewWithT(t)
	h := dashboard.NewHandler()
	dscCtx := newDSCCtxWithNamespaces(operatorv1.Managed, operatorv1.Managed, "not-created-yet", operatorv1.Removed, "")

	cli := newNamespaceClient(t)
	err := dashboard.SyncNamespacedRBACOptIns(context.Background(), cli, dscCtx, newModuleCRConfigWithRelease(cluster.SelfManagedRhoai))
	g.Expect(err).ShouldNot(HaveOccurred())
	u, err := h.BuildModuleCR(context.Background(), cli, dscCtx, newModuleCRConfigWithRelease(cluster.SelfManagedRhoai))
	g.Expect(err).ShouldNot(HaveOccurred())
	spec, _ := u.Object["spec"].(map[string]any)
	g.Expect(spec).ShouldNot(HaveKey("notebooksNamespace"))
}

func TestBuildModuleCR_OmitsNotebooksNamespaceWhenWorkbenchesNotManaged(t *testing.T) {
	g := NewWithT(t)
	h := dashboard.NewHandler()
	dscCtx := newDSCCtxWithNamespaces(operatorv1.Managed, operatorv1.Removed, "", operatorv1.Removed, "")

	u, err := h.BuildModuleCR(context.Background(), nil, dscCtx, newModuleCRConfigWithRelease(cluster.SelfManagedRhoai))
	g.Expect(err).ShouldNot(HaveOccurred())

	spec, _ := u.Object["spec"].(map[string]any)
	g.Expect(spec).ShouldNot(HaveKey("notebooksNamespace"))
}

func TestBuildModuleCR_ProjectsAIHubNamespace(t *testing.T) {
	g := NewWithT(t)
	h := dashboard.NewHandler()
	dscCtx := newDSCCtxWithNamespaces(operatorv1.Managed, operatorv1.Removed, "", operatorv1.Managed, "rhoai-model-registries")

	u, err := h.BuildModuleCR(context.Background(), newConsentedNamespaceClient(t, "rhoai-model-registries"), dscCtx, newModuleCRConfigWithRelease(cluster.SelfManagedRhoai))
	g.Expect(err).ShouldNot(HaveOccurred())

	spec, _ := u.Object["spec"].(map[string]any)
	g.Expect(spec["modelRegistryNamespace"]).Should(Equal("rhoai-model-registries"))
	g.Expect(spec).ShouldNot(HaveKey("notebooksNamespace"))
}

func TestBuildModuleCR_OmitsAIHubNamespaceWhenNotManaged(t *testing.T) {
	g := NewWithT(t)
	h := dashboard.NewHandler()
	dscCtx := newDSCCtxWithNamespaces(operatorv1.Managed, operatorv1.Removed, "", operatorv1.Removed, "rhoai-model-registries")

	u, err := h.BuildModuleCR(context.Background(), nil, dscCtx, newModuleCRConfigWithRelease(cluster.SelfManagedRhoai))
	g.Expect(err).ShouldNot(HaveOccurred())

	spec, _ := u.Object["spec"].(map[string]any)
	g.Expect(spec).ShouldNot(HaveKey("modelRegistryNamespace"))
}

func TestBuildModuleCR_ProjectsDefaultedAIHubNamespace(t *testing.T) {
	g := NewWithT(t)
	h := dashboard.NewHandler()
	dscCtx := newDSCCtxWithNamespaces(operatorv1.Managed, operatorv1.Removed, "", operatorv1.Managed, componentApi.DefaultModelRegistriesNamespace)

	u, err := h.BuildModuleCR(
		context.Background(),
		newConsentedNamespaceClient(t, componentApi.DefaultModelRegistriesNamespace),
		dscCtx,
		newModuleCRConfigWithRelease(cluster.SelfManagedRhoai),
	)
	g.Expect(err).ShouldNot(HaveOccurred())

	spec, _ := u.Object["spec"].(map[string]any)
	g.Expect(spec["modelRegistryNamespace"]).Should(Equal(componentApi.DefaultModelRegistriesNamespace))
}

func TestBuildModuleCR_ProjectsBothNamespaces(t *testing.T) {
	g := NewWithT(t)
	h := dashboard.NewHandler()
	dscCtx := newDSCCtxWithNamespaces(
		operatorv1.Managed,
		operatorv1.Managed, "rhods-notebooks",
		operatorv1.Managed, "rhoai-model-registries",
	)

	cli := newNamespaceClient(t, "rhods-notebooks", "rhoai-model-registries")
	g.Expect(dashboard.SyncNamespacedRBACOptIns(context.Background(), cli, dscCtx, newModuleCRConfigWithRelease(cluster.SelfManagedRhoai))).Should(Succeed())
	u, err := h.BuildModuleCR(context.Background(), cli, dscCtx, newModuleCRConfigWithRelease(cluster.SelfManagedRhoai))
	g.Expect(err).ShouldNot(HaveOccurred())

	spec, _ := u.Object["spec"].(map[string]any)
	g.Expect(spec["notebooksNamespace"]).Should(Equal("rhods-notebooks"))
	g.Expect(spec["modelRegistryNamespace"]).Should(Equal("rhoai-model-registries"))
	for _, name := range []string{"rhods-notebooks", "rhoai-model-registries"} {
		namespace := &corev1.Namespace{}
		g.Expect(cli.Get(context.Background(), types.NamespacedName{Name: name}, namespace)).Should(Succeed())
		g.Expect(namespace.Labels).Should(HaveKeyWithValue("dashboard.opendatahub.io/allow-namespaced-rbac", "true"))
	}
}

func TestSyncNamespacedRBACOptIns_RemovesStaleTargetAndSkipsSystemNamespace(t *testing.T) {
	g := NewWithT(t)
	dscCtx := newDSCCtxWithNamespaces(operatorv1.Managed, operatorv1.Managed, "openshift", operatorv1.Managed, "openshift-monitoring")
	cli := newNamespaceClient(t, "openshift", "openshift-monitoring", "old-target")
	oldTarget := &corev1.Namespace{}
	g.Expect(cli.Get(t.Context(), types.NamespacedName{Name: "old-target"}, oldTarget)).Should(Succeed())
	oldTarget.Labels = map[string]string{"dashboard.opendatahub.io/allow-namespaced-rbac": "true"}
	oldTarget.Annotations = map[string]string{"dashboard.opendatahub.io/namespaced-rbac-managed-by": "opendatahub-operator"}
	g.Expect(cli.Update(t.Context(), oldTarget)).Should(Succeed())
	adminTarget := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{
		Name:   "admin-target",
		Labels: map[string]string{"dashboard.opendatahub.io/allow-namespaced-rbac": "true"},
	}}
	g.Expect(cli.Create(t.Context(), adminTarget)).Should(Succeed())

	g.Expect(dashboard.SyncNamespacedRBACOptIns(t.Context(), cli, dscCtx, newModuleCRConfigWithRelease(cluster.SelfManagedRhoai))).Should(Succeed())

	for _, name := range []string{"openshift", "openshift-monitoring"} {
		namespace := &corev1.Namespace{}
		g.Expect(cli.Get(t.Context(), types.NamespacedName{Name: name}, namespace)).Should(Succeed())
		g.Expect(namespace.Labels).ShouldNot(HaveKey("dashboard.opendatahub.io/allow-namespaced-rbac"))
	}
	g.Expect(cli.Get(t.Context(), types.NamespacedName{Name: "old-target"}, oldTarget)).Should(Succeed())
	g.Expect(oldTarget.Labels).ShouldNot(HaveKey("dashboard.opendatahub.io/allow-namespaced-rbac"))
	g.Expect(oldTarget.Annotations).ShouldNot(HaveKey("dashboard.opendatahub.io/namespaced-rbac-managed-by"))
	g.Expect(cli.Get(t.Context(), types.NamespacedName{Name: "admin-target"}, adminTarget)).Should(Succeed())
	g.Expect(adminTarget.Labels).Should(HaveKeyWithValue("dashboard.opendatahub.io/allow-namespaced-rbac", "true"))
	g.Expect(adminTarget.Annotations).ShouldNot(HaveKey("dashboard.opendatahub.io/namespaced-rbac-managed-by"))
}

func TestSyncNamespacedRBACOptIns_ClaimsAndReleasesOnlyOperatorManagedLabels(t *testing.T) {
	g := NewWithT(t)
	dscCtx := newDSCCtxWithNamespaces(operatorv1.Managed, operatorv1.Managed, "managed-target", operatorv1.Removed, "")
	cli := newNamespaceClient(t, "managed-target")
	g.Expect(dashboard.SyncNamespacedRBACOptIns(t.Context(), cli, dscCtx, newModuleCRConfigWithRelease(cluster.SelfManagedRhoai))).Should(Succeed())
	namespace := &corev1.Namespace{}
	g.Expect(cli.Get(t.Context(), types.NamespacedName{Name: "managed-target"}, namespace)).Should(Succeed())
	g.Expect(namespace.Labels).Should(HaveKeyWithValue("dashboard.opendatahub.io/allow-namespaced-rbac", "true"))
	g.Expect(namespace.Annotations).Should(HaveKeyWithValue("dashboard.opendatahub.io/namespaced-rbac-managed-by", "opendatahub-operator"))

	dscCtx.DSC.Spec.Components.Dashboard.Standard.ManagementState = operatorv1.Removed
	delete(namespace.Labels, "dashboard.opendatahub.io/allow-namespaced-rbac")
	g.Expect(cli.Update(t.Context(), namespace)).Should(Succeed())
	g.Expect(dashboard.SyncNamespacedRBACOptIns(t.Context(), cli, dscCtx, newModuleCRConfigWithRelease(cluster.SelfManagedRhoai))).Should(Succeed())
	g.Expect(cli.Get(t.Context(), types.NamespacedName{Name: "managed-target"}, namespace)).Should(Succeed())
	g.Expect(namespace.Labels).ShouldNot(HaveKey("dashboard.opendatahub.io/allow-namespaced-rbac"))
	g.Expect(namespace.Annotations).ShouldNot(HaveKey("dashboard.opendatahub.io/namespaced-rbac-managed-by"))
}

func TestNamespacedRBACTargets_DashboardRemovedClearsTargets(t *testing.T) {
	g := NewWithT(t)
	dscCtx := newDSCCtxWithNamespaces(operatorv1.Removed, operatorv1.Managed, "managed-target", operatorv1.Managed, "registry-target")
	g.Expect(dashboard.NamespacedRBACTargets(dscCtx, newModuleCRConfigWithRelease(cluster.SelfManagedRhoai))).Should(BeEmpty())
}

func TestSyncOperatorSecretGrants(t *testing.T) {
	g := NewWithT(t)
	ctx := t.Context()
	dscCtx := newDSCCtxWithNamespaces(operatorv1.Managed, operatorv1.Managed, "notebooks", operatorv1.Managed, "registry")
	dscCtx.DSC.Name = "default-dsc"
	dscCtx.DSC.UID = "dsc-uid"
	cfg := newModuleCRConfigWithRelease(cluster.SelfManagedRhoai)
	cfg.ApplicationsNamespace = "dashboard-apps"
	cli := newNamespaceClient(t, "notebooks", "registry", "new-notebooks", "kube-system")

	sync := func() {
		t.Helper()
		g.Expect(dashboard.SyncNamespacedRBACOptIns(ctx, cli, dscCtx, cfg)).Should(Succeed())
		g.Expect(dashboard.SyncOperatorSecretGrants(ctx, cli, dscCtx, cfg)).Should(Succeed())
	}
	key := func(namespace string) client.ObjectKey {
		return client.ObjectKey{Namespace: namespace, Name: "dashboard-operator-target-secrets"}
	}
	role := &rbacv1.Role{}
	binding := &rbacv1.RoleBinding{}
	assertGrant := func(namespace string, verbs ...string) {
		t.Helper()
		g.Expect(cli.Get(ctx, key(namespace), role)).Should(Succeed())
		g.Expect(role.Rules).Should(Equal([]rbacv1.PolicyRule{{
			APIGroups: []string{""}, Resources: []string{"secrets"}, Verbs: verbs,
		}}))
		g.Expect(metav1.IsControlledBy(role, dscCtx.DSC)).Should(BeTrue())
		g.Expect(cli.Get(ctx, key(namespace), binding)).Should(Succeed())
		g.Expect(binding.RoleRef).Should(Equal(rbacv1.RoleRef{
			APIGroup: rbacv1.GroupName, Kind: "Role", Name: key(namespace).Name,
		}))
		g.Expect(binding.Subjects).Should(Equal([]rbacv1.Subject{{
			Kind: rbacv1.ServiceAccountKind, Name: "dashboard-operator", Namespace: "dashboard-apps",
		}}))
	}
	assertRevoked := func(namespace string) {
		t.Helper()
		g.Expect(k8serr.IsNotFound(cli.Get(ctx, key(namespace), &rbacv1.Role{}))).Should(BeTrue())
		g.Expect(k8serr.IsNotFound(cli.Get(ctx, key(namespace), &rbacv1.RoleBinding{}))).Should(BeTrue())
	}
	sync()
	assertGrant("registry", "create", "delete", "get", "list", "patch")
	assertGrant("notebooks", "create", "get", "update")
	role.Rules = nil
	g.Expect(cli.Update(ctx, role)).Should(Succeed())
	g.Expect(cli.Delete(ctx, binding)).Should(Succeed())
	cr, err := dashboard.NewHandler().BuildModuleCR(ctx, cli, dscCtx, cfg)
	g.Expect(err).ShouldNot(HaveOccurred())
	g.Expect(cr.Object["spec"]).ShouldNot(HaveKey("notebooksNamespace"))
	g.Expect(cr.Object["spec"]).Should(HaveKeyWithValue("modelRegistryNamespace", "registry"))
	sync()
	assertGrant("notebooks", "create", "get", "update")

	dscCtx.DSC.Spec.Components.Workbenches.WorkbenchNamespace = "new-notebooks"
	sync()
	assertRevoked("notebooks")
	assertGrant("new-notebooks", "create", "get", "update")

	namespace := &corev1.Namespace{}
	g.Expect(cli.Get(ctx, client.ObjectKey{Name: "new-notebooks"}, namespace)).Should(Succeed())
	delete(namespace.Labels, "dashboard.opendatahub.io/allow-namespaced-rbac")
	g.Expect(cli.Update(ctx, namespace)).Should(Succeed())
	sync()
	assertRevoked("new-notebooks")
	cr, err = dashboard.NewHandler().BuildModuleCR(ctx, cli, dscCtx, cfg)
	g.Expect(err).ShouldNot(HaveOccurred())
	g.Expect(cr.Object["spec"]).ShouldNot(HaveKey("notebooksNamespace"))

	dscCtx.DSC.Spec.Components.Workbenches.WorkbenchNamespace = "kube-system"
	sync()
	assertRevoked("kube-system")
	dscCtx.DSC.Spec.Components.Dashboard.Standard.ManagementState = operatorv1.Removed
	sync()
	assertRevoked("registry")
}

func TestBuildModuleCR_NilCfgWithWorkbenchesManaged_DefaultsToODH(t *testing.T) {
	g := NewWithT(t)
	h := dashboard.NewHandler()
	dscCtx := newDSCCtxWithNamespaces(operatorv1.Managed, operatorv1.Managed, "", operatorv1.Removed, "")

	u, err := h.BuildModuleCR(context.Background(), newConsentedNamespaceClient(t, cluster.DefaultNotebooksNamespaceODH), dscCtx, nil)
	g.Expect(err).ShouldNot(HaveOccurred())

	spec, _ := u.Object["spec"].(map[string]any)
	g.Expect(spec["notebooksNamespace"]).Should(Equal(cluster.DefaultNotebooksNamespaceODH),
		"nil cfg means no release info — should fall back to ODH default")
}

// populatedState runs PopulatePlatformModule for the given core Dashboard and
// portal management states and returns the resulting PlatformModules state.
func populatedState(coreState, portalState operatorv1.ManagementState) operatorv1.ManagementState {
	h := dashboard.NewHandler()
	dscCtx := newDSCCtx(coreState)
	dscCtx.DSC.Spec.Components.Dashboard.MaaSPortal.ManagementState = portalState
	pm := &configApi.PlatformModules{}
	h.PopulatePlatformModule(pm, dscCtx)
	return pm.Dashboard.ManagementState
}

func TestPopulatePlatformModule_Both(t *testing.T) {
	g := NewWithT(t)
	g.Expect(populatedState(operatorv1.Managed, operatorv1.Managed)).Should(Equal(operatorv1.Managed))
}

func TestPopulatePlatformModule_DashboardOnly(t *testing.T) {
	g := NewWithT(t)
	g.Expect(populatedState(operatorv1.Managed, operatorv1.Removed)).Should(Equal(operatorv1.Managed))
}

func TestPopulatePlatformModule_PortalOnly(t *testing.T) {
	g := NewWithT(t)
	// Core Dashboard Removed but portal Managed: the dashboard-operator Deployment
	// must stay up (compound OR).
	g.Expect(populatedState(operatorv1.Removed, operatorv1.Managed)).Should(Equal(operatorv1.Managed))
}

func TestPopulatePlatformModule_Neither(t *testing.T) {
	g := NewWithT(t)
	g.Expect(populatedState(operatorv1.Removed, operatorv1.Removed)).Should(Equal(operatorv1.Removed))
}

func TestPopulatePlatformModule_EmptyStatesRemoved(t *testing.T) {
	g := NewWithT(t)
	// Absent (empty) on both sides defaults to Removed.
	g.Expect(populatedState("", "")).Should(Equal(operatorv1.Removed))
}

func TestBuildModuleCR_ProjectsMaaSPortal(t *testing.T) {
	tests := []struct {
		name            string
		managementState operatorv1.ManagementState
	}{
		{name: "Managed", managementState: operatorv1.Managed},
		{name: "Removed", managementState: operatorv1.Removed},
		{name: "EmptyDefaultsToRemoved", managementState: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := NewWithT(t)
			h := dashboard.NewHandler()
			dscCtx := newDSCCtx(operatorv1.Managed)
			dscCtx.DSC.Spec.Components.Dashboard.MaaSPortal.ManagementState = tt.managementState

			u, err := h.BuildModuleCR(context.Background(), nil, dscCtx, newModuleCRConfig("dashboard.example.com"))
			g.Expect(err).ShouldNot(HaveOccurred())

			spec, ok := u.Object["spec"].(map[string]any)
			g.Expect(ok).Should(BeTrue(), "spec is not a map")

			portal, ok := spec["maasPortal"].(map[string]any)
			g.Expect(ok).Should(BeTrue(), "spec.maasPortal missing")
			want := tt.managementState
			if want != operatorv1.Managed {
				want = operatorv1.Removed
			}
			g.Expect(portal["managementState"]).Should(Equal(string(want)),
				"only Managed passes through; every other state projects Removed")

			// The core state tracks only the standard Dashboard.
			g.Expect(spec["managementState"]).Should(Equal("Managed"))

			// No legacy maasConsumerPortal projection and no bool-style
			// consumerPortal translation.
			g.Expect(spec).ShouldNot(HaveKey("maasConsumerPortal"))
			g.Expect(spec).ShouldNot(HaveKey("consumerPortal"))
		})
	}
}

// TestBuildModuleCR_UsesStandardManagementState covers all four standard/portal
// combinations and distinguishes the Dashboard CR's core projection (standard
// only) from operator enablement (the compound OR computed by
// PopulatePlatformModule).
func TestBuildModuleCR_UsesStandardManagementState(t *testing.T) {
	tests := []struct {
		name         string
		standard     operatorv1.ManagementState
		portal       operatorv1.ManagementState
		wantCore     operatorv1.ManagementState
		wantPortal   operatorv1.ManagementState
		wantOperator operatorv1.ManagementState
	}{
		{name: "both managed", standard: operatorv1.Managed, portal: operatorv1.Managed, wantCore: operatorv1.Managed, wantPortal: operatorv1.Managed, wantOperator: operatorv1.Managed},
		{name: "standard only", standard: operatorv1.Managed, portal: operatorv1.Removed, wantCore: operatorv1.Managed, wantPortal: operatorv1.Removed, wantOperator: operatorv1.Managed},
		{name: "standard with absent portal", standard: operatorv1.Managed, portal: "", wantCore: operatorv1.Managed, wantPortal: operatorv1.Removed, wantOperator: operatorv1.Managed},
		{name: "portal only", standard: operatorv1.Removed, portal: operatorv1.Managed, wantCore: operatorv1.Removed, wantPortal: operatorv1.Managed, wantOperator: operatorv1.Managed},
		{name: "both removed", standard: operatorv1.Removed, portal: operatorv1.Removed, wantCore: operatorv1.Removed, wantPortal: operatorv1.Removed, wantOperator: operatorv1.Removed},
		{name: "portal with absent standard", standard: "", portal: operatorv1.Managed, wantCore: operatorv1.Removed, wantPortal: operatorv1.Managed, wantOperator: operatorv1.Managed},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := NewWithT(t)
			h := dashboard.NewHandler()
			dscCtx := newDSCCtx(tt.standard)
			dscCtx.DSC.Spec.Components.Dashboard.MaaSPortal.ManagementState = tt.portal

			u, err := h.BuildModuleCR(t.Context(), nil, dscCtx, nil)
			g.Expect(err).NotTo(HaveOccurred())

			spec, ok := u.Object["spec"].(map[string]any)
			g.Expect(ok).To(BeTrue())
			g.Expect(spec["managementState"]).To(Equal(string(tt.wantCore)),
				"core managementState must track only the standard Dashboard")

			portal, ok := spec["maasPortal"].(map[string]any)
			g.Expect(ok).To(BeTrue(), "spec.maasPortal missing")
			g.Expect(portal["managementState"]).To(Equal(string(tt.wantPortal)))

			// Operator enablement stays the compound OR of standard and portal.
			pm := &configApi.PlatformModules{}
			h.PopulatePlatformModule(pm, dscCtx)
			g.Expect(pm.Dashboard.ManagementState).To(Equal(tt.wantOperator),
				"operator enablement must stay up while either workload is Managed")
		})
	}
}

func TestGetSubmoduleConditions_MaaSPortal(t *testing.T) {
	g := NewWithT(t)
	h := dashboard.NewHandler()

	subs := h.GetSubmoduleConditions()
	g.Expect(subs).Should(HaveLen(1))

	sm := subs[0]
	g.Expect(sm.SourceConditionType).Should(Equal("MaaSPortalAvailable"))
	g.Expect(sm.DSCConditionType).Should(Equal("MaaSPortalAvailable"))
	g.Expect(sm.StatusFieldName).Should(Equal("MaaSPortal"))
	g.Expect(sm.IsEnabled).ShouldNot(BeNil())

	enabledCtx := newDSCCtx(operatorv1.Removed)
	enabledCtx.DSC.Spec.Components.Dashboard.MaaSPortal.ManagementState = operatorv1.Managed
	g.Expect(sm.IsEnabled(enabledCtx)).Should(BeTrue())

	disabledCtx := newDSCCtx(operatorv1.Managed)
	disabledCtx.DSC.Spec.Components.Dashboard.MaaSPortal.ManagementState = operatorv1.Removed
	g.Expect(sm.IsEnabled(disabledCtx)).Should(BeFalse())
}

func TestGetControllerImage(t *testing.T) {
	g := NewWithT(t)
	h := dashboard.NewHandler()
	g.Expect(h.GetControllerImage()).Should(Equal("RELATED_IMAGE_ODH_DASHBOARD_OPERATOR_IMAGE"))
}

func TestGetRelatedImages(t *testing.T) {
	g := NewWithT(t)
	h := dashboard.NewHandler()
	images := h.GetRelatedImages()

	g.Expect(images).Should(ConsistOf(
		"RELATED_IMAGE_ODH_DASHBOARD_IMAGE",
		"RELATED_IMAGE_ODH_MOD_ARCH_MODEL_REGISTRY_IMAGE",
		"RELATED_IMAGE_ODH_MOD_ARCH_GEN_AI_IMAGE",
		"RELATED_IMAGE_ODH_MOD_ARCH_MLFLOW_IMAGE",
		"RELATED_IMAGE_ODH_MOD_ARCH_NOTEBOOKS_IMAGE",
		"RELATED_IMAGE_ODH_MOD_ARCH_MAAS_IMAGE",
		"RELATED_IMAGE_ODH_MOD_ARCH_EVAL_HUB_IMAGE",
		"RELATED_IMAGE_ODH_KUBE_RBAC_PROXY_IMAGE",
		"RELATED_IMAGE_ODH_MODEL_REGISTRY_JOB_ASYNC_UPLOAD_IMAGE",
		"RELATED_IMAGE_ODH_MOD_ARCH_AUTOML_IMAGE",
		"RELATED_IMAGE_ODH_AUTOML_IMAGE",
		"RELATED_IMAGE_ODH_MOD_ARCH_AUTORAG_IMAGE",
		"RELATED_IMAGE_ODH_MOD_ARCH_DATA_CONNECT_HUB_IMAGE",
		"RELATED_IMAGE_ODH_MOD_ARCH_AGENT_OPS_IMAGE",
		"RELATED_IMAGE_ODH_MOD_ARCH_DATA_REGISTRY_IMAGE",
		"RELATED_IMAGE_ODH_AUTORAG_IMAGE",
		"RELATED_IMAGE_ODH_CORE_BFF_IMAGE",
		"RELATED_IMAGE_POSTGRESQL_16_IMAGE",
		"RELATED_IMAGE_ODH_OGX_CORE_IMAGE",
	))
}
