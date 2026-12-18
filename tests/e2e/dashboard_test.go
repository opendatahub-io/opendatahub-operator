package e2e_test

import (
	"bytes"
	"flag"
	"os/exec"
	"strings"
	"testing"

	operatorv1 "github.com/openshift/api/operator/v1"
	"github.com/rs/xid"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	k8serr "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/fields"
	k8slabels "k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	componentApi "github.com/opendatahub-io/opendatahub-operator/v2/api/components/v1alpha1"
	configApi "github.com/opendatahub-io/opendatahub-operator/v2/api/config/v1alpha2"
	dashboardModule "github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/modules/dashboard"
	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/status"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster/gvk"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/metadata/annotations"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/metadata/labels"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/resources"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/utils/test/matchers/jq"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/utils/test/testf"

	. "github.com/onsi/gomega"
)

type DashboardTestCtx struct {
	*ComponentTestCtx
}

const (
	// dashboardControllerDeployment is the dashboard-operator Deployment name;
	// it ships both the core Dashboard and the MaaS Consumer Portal submodule.
	dashboardControllerDeployment = "dashboard-operator"

	// maasPortalConditionType is the v3 DSC condition mirrored from the
	// dashboard-operator for the MaaS Consumer Portal submodule.
	maasPortalConditionType = "MaaSPortalAvailable"
	// maasConsumerPortalConditionType is the v2 spelling of the same condition,
	// produced by the v2<->v3 conversion webhook.
	maasConsumerPortalConditionType = "MaaSConsumerPortalAvailable"
	dashboardReadyConditionType     = "DashboardReady"
	unsupportedPlatformReason       = "UnsupportedPlatform"
	monitoringViewClusterRole       = "cluster-monitoring-view"

	// reconcileNudgeAnnotation is a test-owned annotation written to the Dashboard CR
	// to enqueue a reconcile on demand. The operator ignores it, so it is harmless.
	reconcileNudgeAnnotation = "e2e.opendatahub.io/reconcile-nudge"
)

func dashboardTestSuite(t *testing.T) {
	t.Helper()

	ct, err := NewModuleTestCtx(t, dashboardModule.NewHandler())
	require.NoError(t, err)

	componentCtx := DashboardTestCtx{
		ComponentTestCtx: ct,
	}

	componentCtx.createMissingRoles(t)

	t.Cleanup(func() {
		if ct.IsXKS() {
			ct.UpdateComponentState(operatorv1.Removed)
			return
		}
		dsc := &unstructured.Unstructured{}
		dsc.SetGroupVersionKind(gvk.DataScienceCluster)
		if err := ct.Client().Get(ct.Context(), ct.DataScienceClusterNamespacedName, dsc); k8serr.IsNotFound(err) {
			ct.Logf("Skipping dashboard suite cleanup: DataScienceCluster %q does not exist", ct.DataScienceClusterNamespacedName.Name)
			return
		} else {
			require.NoError(t, err, "failed to fetch DataScienceCluster before dashboard suite cleanup")
		}

		ct.EventuallyResourcePatched(
			WithMinimalObject(gvk.DataScienceCluster, ct.DataScienceClusterNamespacedName),
			WithMutateFunc(testf.TransformPipeline(
				testf.Transform(`.spec.components.dashboard.standard.managementState = "Removed"`),
				testf.Transform(`.spec.components.dashboard.maasPortal.managementState = "Removed"`),
			)),
			WithCondition(And(
				jq.Match(`.spec.components.dashboard.standard.managementState == "Removed"`),
				jq.Match(`.spec.components.dashboard.maasPortal.managementState == "Removed"`),
			)),
		)

		ct.EnsureResourceGone(
			WithMinimalObject(gvk.Dashboard, types.NamespacedName{Name: componentApi.DashboardInstanceName}),
			WithEventuallyTimeout(ct.TestTimeouts.longEventuallyTimeout),
		)
		ct.EnsureResourcesGone(
			WithMinimalObject(gvk.Deployment, types.NamespacedName{Namespace: ct.AppsNamespace}),
			WithListOptions(
				&client.ListOptions{
					LabelSelector: k8slabels.Set{
						labels.PlatformPartOf: strings.ToLower(gvk.Dashboard.Kind),
					}.AsSelector(),
				},
			),
			WithEventuallyTimeout(ct.TestTimeouts.longEventuallyTimeout),
		)
	})

	// Define test cases.
	testCases := []TestCase{
		{"Validate component enabled", componentCtx.ValidateComponentEnabled},
		{"Validate module enabled", componentCtx.ValidateModuleEnabled},
		{"Validate independent Data component projection", componentCtx.ValidateIndependentDataComponentProjection},
		{"Validate operands have OwnerReferences", componentCtx.ValidateOperandsOwnerReferences},
		{"Validate update operand resources", componentCtx.ValidateUpdateDeploymentsResources},
		{"Validate data registry image env var injection", componentCtx.ValidateDataRegistryImageEnvVarInjection},
		{"Validate data connect hub image env var injection", componentCtx.ValidateDataConnectHubImageEnvVarInjection},
		{"Validate dynamically watches operands", componentCtx.ValidateOperandsDynamicallyWatchedResources},
		{"Validate CRDs reinstated", componentCtx.ValidateCRDReinstated},
		{"Validate VAP blocks dashboard HardwareProfile and AcceleratorProfile creation", componentCtx.ValidateVAPBlocksDashboardCRCreation},
		{"Validate resource deletion recovery", componentCtx.ValidateAllDeletionRecovery},
		{"Validate portal-only keeps dashboard-operator up", componentCtx.ValidatePortalOnlyKeepsOperatorUp},
		{"Validate portal disabled while dashboard enabled", componentCtx.ValidatePortalDisabledWhileDashboardEnabled},
		{"Validate v2 DSC dashboard selection", componentCtx.ValidateV2DSCDashboardSelection},
		{"Validate both removed tears down dashboard-operator", componentCtx.ValidateBothRemovedTearsDown},
		{"Validate module disabled", componentCtx.ValidateModuleDisabled},
	}

	// Run the test suite.
	RunTestCases(t, testCases)
}

// dashboardSecretGrantTestSuite exercises the platform-managed Workbenches
// Secret grant after the Dashboard and Workbenches suites finish.
func dashboardSecretGrantTestSuite(t *testing.T) {
	t.Helper()
	skipUnless(t, Smoke, Tier1)
	tc, err := NewModuleTestCtx(t, dashboardModule.NewHandler())
	require.NoError(t, err)
	tc.SkipIfXKSCluster(t)
	if !bundledDashboardChartHasScopedSecretGrants(t, tc.TestContext) {
		t.Skip("The bundled Dashboard chart has no scoped operator Secret grant template")
	}

	dscRef := WithMinimalObject(gvk.DataScienceCluster, tc.DataScienceClusterNamespacedName)
	dsc := tc.EnsureResourceExists(dscRef)
	target, _, err := unstructured.NestedString(dsc.Object, "spec", "components", "workbenches", "workbenchNamespace")
	require.NoError(t, err)
	require.NotEmpty(t, target)

	workbenches, _, err := unstructured.NestedString(dsc.Object, "spec", "components", "workbenches", "managementState")
	require.NoError(t, err)
	require.NotEmpty(t, workbenches)
	dashboard, _, err := unstructured.NestedString(dsc.Object, "spec", "components", "dashboard", "standard", "managementState")
	require.NoError(t, err)
	require.NotEmpty(t, dashboard)

	namespace := &corev1.Namespace{}
	err = tc.Client().Get(tc.Context(), client.ObjectKey{Name: target}, namespace)
	if k8serr.IsNotFound(err) {
		namespace.Name = target
		require.NoError(t, tc.Client().Create(tc.Context(), namespace))
		t.Cleanup(func() {
			require.NoError(t, client.IgnoreNotFound(tc.Client().Delete(tc.Context(), namespace)))
		})
	} else {
		require.NoError(t, err)
	}

	setStates := func(workbenchesState, dashboardState string) {
		tc.EventuallyResourcePatched(dscRef, WithMutateFunc(testf.TransformPipeline(
			testf.Transform(`.spec.components.workbenches.managementState = %q`, workbenchesState),
			testf.Transform(`.spec.components.dashboard.standard.managementState = %q`, dashboardState),
		)))
	}
	t.Cleanup(func() { setStates(workbenches, dashboard) })
	setStates(string(operatorv1.Managed), string(operatorv1.Managed))

	// A pre-upgrade ClusterRole can still exist while the scoped chart reconciles.
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.ClusterRole, types.NamespacedName{Name: "dashboard-operator-role"}),
		WithCondition(jq.Match(`all(.rules[]; ((.apiGroups // []) | any(. == "" or . == "*") | not) or ((.resources // []) | any(. == "secrets" or . == "*") | not))`)),
	)

	grant := types.NamespacedName{Namespace: target, Name: "dashboard-operator-notebooks-secret-role"}
	roleRef := WithMinimalObject(gvk.Role, grant)
	bindingRef := WithMinimalObject(gvk.RoleBinding, types.NamespacedName{Namespace: target, Name: grant.Name + "binding"})
	dashboardRef := WithMinimalObject(gvk.Dashboard, tc.NamespacedName)
	tc.EnsureResourceExists(dashboardRef, WithCondition(jq.Match(`.spec.notebooksNamespace == %q`, target)))
	// Every rule that reaches Secrets must be the single namespace-wide create/get/update rule,
	// so a broader verb, a wildcard or a resourceNames restriction fails the check.
	tc.EnsureResourceExists(roleRef, WithCondition(jq.Match(
		`[.rules[] | select((.resources // []) | any(. == "secrets" or . == "*"))] as $s
		| ($s | length) == 1
		and $s[0].apiGroups == [""]
		and $s[0].resources == ["secrets"]
		and ($s[0].verbs | sort) == ["create","get","update"]
		and ($s[0].resourceNames // []) == []`,
	)))
	tc.EnsureResourceExists(bindingRef, WithCondition(And(
		jq.Match(`.roleRef.kind == "Role" and .roleRef.name == %q`, grant.Name),
		jq.Match(`.subjects == [{kind:"ServiceAccount",name:"dashboard-operator",namespace:%q}]`, tc.AppsNamespace),
	)))

	setStates(string(operatorv1.Removed), string(operatorv1.Managed))
	tc.EnsureResourceExists(dashboardRef, WithCondition(jq.Match(`.spec.notebooksNamespace == null`)))
	tc.EnsureResourceGone(bindingRef)
	tc.EnsureResourceGone(roleRef)
}

// Inspect the chart in the platform operator image before modifying the DSC.
func bundledDashboardChartHasScopedSecretGrants(t *testing.T, tc *TestContext) bool {
	t.Helper()

	clusterCLI, err := exec.LookPath("oc")
	if err != nil {
		clusterCLI, err = exec.LookPath("kubectl")
	}
	require.NoError(t, err, "inspect the bundled Dashboard chart with oc or kubectl")
	args := []string{"-n", tc.OperatorNamespace}
	if kubeconfig := flag.Lookup("kubeconfig"); kubeconfig != nil && kubeconfig.Value.String() != "" {
		args = append(args, "--kubeconfig", kubeconfig.Value.String())
	}
	deployment := "deployment/" + getControllerDeploymentNameByPlatform(tc.FetchPlatformRelease())
	args = append(args, "exec", deployment, "--", "sh", "-ec", `
chart="${DEFAULT_CHARTS_PATH:-/opt/charts}/dashboard-operator"
test -r "$chart/Chart.yaml"
if test -f "$chart/templates/operator-secret-rbac.yaml"; then
    printf scoped
else
    printf legacy
fi`)
	var stderr bytes.Buffer
	command := exec.CommandContext(tc.Context(), clusterCLI, args...)
	command.Stderr = &stderr
	output, err := command.Output()
	require.NoError(t, err, "inspect bundled Dashboard chart in %s: %s", deployment, stderr.String())
	require.Contains(t, []string{"scoped", "legacy"}, string(output))
	return string(output) == "scoped"
}

// ValidateIndependentDataComponentProjection verifies that the Dashboard CR
// receives Data Registry availability from the Data Registry child only. The
// aggregate Data state and the Feature Store child must not affect this gate.
func (tc *DashboardTestCtx) ValidateIndependentDataComponentProjection(t *testing.T) {
	t.Helper()

	skipUnless(t, Smoke, Tier1)

	tc.SkipIfXKSCluster(t)
	t.Cleanup(func() {
		tc.EventuallyResourcePatched(
			WithMinimalObject(gvk.DataScienceCluster, tc.DataScienceClusterNamespacedName),
			WithMutateFunc(testf.TransformPipeline(
				testf.Transform(`.spec.components.data.featureStore.managementState = %q`, operatorv1.Removed),
				testf.Transform(`.spec.components.data.dataRegistry.managementState = %q`, operatorv1.Removed),
			)),
			WithCondition(And(
				jq.Match(`.spec.components.data.featureStore.managementState == %q`, operatorv1.Removed),
				jq.Match(`.spec.components.data.dataRegistry.managementState == %q`, operatorv1.Removed),
			)),
		)
	})

	tests := []struct {
		name              string
		featureStoreState operatorv1.ManagementState
		dataRegistryState operatorv1.ManagementState
	}{
		{name: "Data Registry managed, Feature Store removed", featureStoreState: operatorv1.Removed, dataRegistryState: operatorv1.Managed},
		{name: "Data Registry removed, Feature Store managed", featureStoreState: operatorv1.Managed, dataRegistryState: operatorv1.Removed},
		{name: "both removed", featureStoreState: operatorv1.Removed, dataRegistryState: operatorv1.Removed},
		{name: "both managed", featureStoreState: operatorv1.Managed, dataRegistryState: operatorv1.Managed},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tc.EventuallyResourcePatched(
				WithMinimalObject(gvk.DataScienceCluster, tc.DataScienceClusterNamespacedName),
				WithMutateFunc(testf.TransformPipeline(
					testf.Transform(`.spec.components.data.featureStore.managementState = %q`, tt.featureStoreState),
					testf.Transform(`.spec.components.data.dataRegistry.managementState = %q`, tt.dataRegistryState),
				)),
				WithCondition(And(
					jq.Match(`.spec.components.data.featureStore.managementState == %q`, tt.featureStoreState),
					jq.Match(`.spec.components.data.dataRegistry.managementState == %q`, tt.dataRegistryState),
				)),
			)

			tc.EnsureResourceExists(
				WithMinimalObject(gvk.Dashboard, tc.NamespacedName),
				WithEventuallyTimeout(tc.TestTimeouts.longEventuallyTimeout),
				WithCondition(And(
					jq.Match(`.spec.components.dataRegistry.managementState == %q`, tt.dataRegistryState),
					jq.Match(`.spec.components | has("data") | not`),
				)),
				WithCustomErrorMsg("Dashboard Data Registry availability must follow only the Data Registry child"),
			)
		})
	}
}

// TODO(RHOAIENG-96914): Remove this fake role once https://redhat.atlassian.net/browse/RHOAIENG-96914 is resolved and integrated.
func (tc *DashboardTestCtx) createMissingRoles(t *testing.T) {
	t.Helper()

	key := types.NamespacedName{
		Name: monitoringViewClusterRole,
	}

	err := tc.Client().Get(tc.Context(), key, &rbacv1.ClusterRole{})
	switch {
	case err == nil:
		return
	case k8serr.IsNotFound(err):
		// Create the test role below.
	default:
		require.NoError(t, err, "failed to check for ClusterRole %q", key.Name)
	}

	role := &rbacv1.ClusterRole{
		ObjectMeta: metav1.ObjectMeta{Name: key.Name},
		Rules: []rbacv1.PolicyRule{
			{
				APIGroups: []string{""},
				Resources: []string{"namespaces"},
				Verbs:     []string{"get"},
			},
			{
				APIGroups:     []string{"monitoring.coreos.com"},
				Resources:     []string{"prometheuses/api"},
				ResourceNames: []string{"k8s"},
				Verbs:         []string{"get", "create", "update"},
			},
		},
	}
	switch err := tc.Client().Create(tc.Context(), role); {
	case err == nil:
	case k8serr.IsAlreadyExists(err):
		return
	default:
		require.NoError(t, err, "failed to create fake ClusterRole %q", key.Name)
	}

	t.Cleanup(func() {
		err := tc.Client().Delete(
			tc.Context(),
			&rbacv1.ClusterRole{
				ObjectMeta: metav1.ObjectMeta{Name: key.Name},
			},
		)

		if k8serr.IsNotFound(err) {
			return
		}

		require.NoError(t, err, "failed to delete test-created ClusterRole %q", key.Name)
	})
}

// ValidateOperandsOwnerReferences checks the tracker's operator ownership on
// every platform and Dashboard's operand ownership on OpenShift.
func (tc *DashboardTestCtx) ValidateOperandsOwnerReferences(t *testing.T) {
	t.Helper()

	skipUnless(t, Smoke)

	tracker := &configApi.PlatformModule{}
	tc.FetchTypedResource(tracker, WithMinimalObject(gvk.PlatformModule, types.NamespacedName{Name: tc.ModuleHandler.GetName()}))
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Deployment, types.NamespacedName{Namespace: tc.AppsNamespace, Name: dashboardControllerDeployment}),
		WithCondition(jq.Match(
			`any(.metadata.ownerReferences[]?; .controller == true and .apiVersion == "%s"`+
				` and .kind == "%s" and .name == "%s" and .uid == "%s")`,
			gvk.PlatformModule.GroupVersion().String(), gvk.PlatformModule.Kind, tracker.Name, tracker.UID,
		)),
		WithCustomErrorMsg("Dashboard module operator Deployment should be controlled by its PlatformModule tracker"),
	)

	if tc.IsXKS() {
		t.Skip("Skipping test because operands ownership by component CR is not enforced/guaranteed on XKS platform")
	}

	tc.EnsureResourcesExist(
		WithMinimalObject(gvk.Deployment, types.NamespacedName{Namespace: tc.AppsNamespace}),
		WithListOptions(
			&client.ListOptions{
				Namespace:     tc.AppsNamespace,
				FieldSelector: fields.OneTermNotEqualSelector("metadata.name", dashboardControllerDeployment),
				LabelSelector: k8slabels.Set{
					labels.PlatformPartOf: strings.ToLower(tc.GVK.Kind),
				}.AsSelector(),
			},
		),
		WithCondition(
			HaveEach(
				jq.Match(`any(.metadata.ownerReferences[]?; .controller == true and .kind == "%s" and .name == "%s")`, tc.GVK.Kind, tc.NamespacedName.Name),
			),
		),
		WithCustomErrorMsg("Deployment resources with correct owner references should exist"),
	)
}

// ValidateUpdateDeploymentsResources overrides the ComponentTestCtx method to
// only test the controller deployment (owned by PlatformModule). Operand deployments
// (e.g. rhods-dashboard) are owned and reconciled by the dashboard-operator,
// so external replica changes are expected to be reverted — that is correct
// module behavior, not a test failure.
func (tc *DashboardTestCtx) ValidateUpdateDeploymentsResources(t *testing.T) {
	t.Helper()

	skipUnless(t, Smoke)

	controllerDep := tc.EnsureResourceExists(
		WithMinimalObject(gvk.Deployment, types.NamespacedName{
			Namespace: tc.AppsNamespace,
			Name:      "dashboard-operator",
		}),
	)

	replicas := ExtractAndExpectValue[int](tc.g, *controllerDep, `.spec.replicas`, Not(BeNil()))

	expectedReplica := replicas + 1
	if replicas > 1 {
		expectedReplica = 1
	}

	tc.ConsistentlyResourceCreatedOrUpdated(
		WithMinimalObject(gvk.Deployment, types.NamespacedName{
			Namespace: tc.AppsNamespace,
			Name:      "dashboard-operator",
		}),
		WithMutateFunc(testf.Transform(`.spec.replicas = %d`, expectedReplica)),
		WithCondition(jq.Match(`.spec.replicas == %d`, expectedReplica)),
	)
}

// ValidateDataRegistryImageEnvVarInjection verifies that the data registry image
// reference is forwarded to the dashboard-operator Deployment.
func (tc *DashboardTestCtx) ValidateDataRegistryImageEnvVarInjection(t *testing.T) {
	t.Helper()

	skipUnless(t, Tier1)

	if !tc.IsXKS() {
		dsci := tc.FetchDSCInitialization()
		if dsci.Status.Release.Name == cluster.SelfManagedRhoai && dsci.Status.Release.Version.String() == "3.6.0-ea.2" {
			t.Skip("RHOAI 3.6 EA.2 does not publish RELATED_IMAGE_ODH_MOD_ARCH_DATA_REGISTRY_IMAGE (RHOAIENG-95347)")
		}
	}

	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Deployment, types.NamespacedName{
			Namespace: tc.AppsNamespace,
			Name:      "dashboard-operator",
		}),
		WithCondition(jq.Match(
			`.spec.template.spec.containers[] | select(.env != null) | .env[] | select(.name == "RELATED_IMAGE_ODH_MOD_ARCH_DATA_REGISTRY_IMAGE") | .value != null and .value != ""`,
		)),
		WithCustomErrorMsg("dashboard-operator Deployment should have a non-empty data registry image reference injected"),
	)
}

// ValidateDataRegistryImageEnvVarInjection verifies that the data registry image
// reference is forwarded to the dashboard-operator Deployment.
func (tc *DashboardTestCtx) ValidateDataConnectHubImageEnvVarInjection(t *testing.T) {
	t.Helper()

	skipUnless(t, Tier1)

	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Deployment, types.NamespacedName{
			Namespace: tc.AppsNamespace,
			Name:      "dashboard-operator",
		}),
		WithCondition(jq.Match(
			`.spec.template.spec.containers[] | select(.env != null) | .env[] | select(.name == "RELATED_IMAGE_ODH_MOD_ARCH_DATA_CONNECT_HUB_IMAGE") | .value != null and .value != ""`,
		)),
		WithCustomErrorMsg("dashboard-operator Deployment should have a non-empty data connect hub image reference injected"),
	)
}

// ValidateOperandsDynamicallyWatchedResources ensures that drifts on operands are
// repaired by the next dashboard-operator reconcile.
//
// The mutation is applied to an OdhApplication, but the reconciling event has to come
// from a resource kind the dashboard-operator actually watches (Deployments, Services,
// ServiceAccounts, NetworkPolicies, RBAC, PodDisruptionBudgets, ConfigMaps and the
// Dashboard CR itself). OdhApplications are deployed as generic unstructured resources
// and are not registered with Owns(), so an annotation-only edit to one of them never
// enqueues a reconcile on its own: the drift is only repaired when some other watched
// resource changes. Relying on that incidental churn made the assertion pass in the
// full suite (16 components churning) and time out in a dashboard-scoped E2E run,
// where the platform is otherwise quiet. Touch the Dashboard CR to make the reconcile
// deterministic instead.
func (tc *DashboardTestCtx) ValidateOperandsDynamicallyWatchedResources(t *testing.T) {
	t.Helper()

	skipUnless(t, Smoke)

	// Generate unique platform type values
	newPt := xid.New().String()
	oldPt := ""

	// Apply new platform type annotation and verify
	tc.EventuallyResourceCreatedOrUpdated(
		WithMinimalObject(gvk.OdhApplication, types.NamespacedName{Name: "jupyter", Namespace: tc.AppsNamespace}),
		WithMutateFunc(
			func(obj *unstructured.Unstructured) error {
				oldPt = resources.SetAnnotation(obj, annotations.PlatformType, newPt)
				return nil
			},
		),
	)

	// Enqueue a reconcile through the Dashboard CR, which the reconciliation loop
	// watches directly, so the repair does not depend on unrelated cluster churn.
	tc.EventuallyResourceCreatedOrUpdated(
		WithMinimalObject(gvk.Dashboard, tc.NamespacedName),
		WithMutateFunc(
			func(obj *unstructured.Unstructured) error {
				resources.SetAnnotation(obj, reconcileNudgeAnnotation, xid.New().String())
				return nil
			},
		),
	)

	// Ensure previously created resources retain their old platform type annotation
	tc.EnsureResourcesExist(
		WithMinimalObject(gvk.OdhApplication, types.NamespacedName{Namespace: tc.AppsNamespace}),
		WithListOptions(
			&client.ListOptions{
				Namespace: tc.AppsNamespace,
				LabelSelector: k8slabels.Set{
					labels.PlatformPartOf: strings.ToLower(gvk.Dashboard.Kind),
				}.AsSelector(),
			},
		),
		WithCondition(
			HaveEach(
				jq.Match(`.metadata.annotations."%s" == "%s"`, annotations.PlatformType, oldPt),
			),
		),
	)
}

// ValidateCRDReinstated ensures that required CRDs are reinstated if deleted.
func (tc *DashboardTestCtx) ValidateCRDReinstated(t *testing.T) {
	t.Helper()

	skipUnless(t, Tier1)

	crds := []CRD{
		{Name: "odhapplications.dashboard.opendatahub.io", Version: ""},
		{Name: "odhdocuments.dashboard.opendatahub.io", Version: ""},
	}

	tc.ValidateCRDsReinstated(t, crds)
}

// ValidateVAPBlocksDashboardCRCreation verifies that ValidatingAdmissionPolicy blocks
// creation of Dashboard HardwareProfile and AcceleratorProfile CRs.
func (tc *DashboardTestCtx) ValidateVAPBlocksDashboardCRCreation(t *testing.T) {
	t.Helper()

	skipUnless(t, Tier1)

	t.Run("HardwareProfile blocked", func(t *testing.T) {
		hwp := &unstructured.Unstructured{}
		hwp.SetGroupVersionKind(gvk.DashboardHardwareProfile)
		hwp.SetName("test-hwp-" + xid.New().String())
		hwp.SetNamespace(tc.AppsNamespace)
		hwp.Object["spec"] = map[string]any{
			"displayName": "Test HardwareProfile",
			"enabled":     true,
		}
		err := tc.Client().Create(tc.Context(), hwp)
		tc.g.Expect(err).To(HaveOccurred(), "Expected HardwareProfile creation to be blocked by VAP")
	})

	t.Run("AcceleratorProfile blocked", func(t *testing.T) {
		ap := &unstructured.Unstructured{}
		ap.SetGroupVersionKind(gvk.DashboardAcceleratorProfile)
		ap.SetName("test-ap-" + xid.New().String())
		ap.SetNamespace(tc.AppsNamespace)
		ap.Object["spec"] = map[string]any{
			"displayName": "Test AcceleratorProfile",
			"enabled":     true,
			"identifier":  "nvidia.com/gpu",
		}
		err := tc.Client().Create(tc.Context(), ap)
		tc.g.Expect(err).To(HaveOccurred(), "Expected AcceleratorProfile creation to be blocked by VAP")
	})
}

// moduleSlugToName maps the app.kubernetes.io/component label value (manifest
// slug) on a ConfigMap to the module name used in the Dashboard CR's
// status.moduleStatuses map.
var moduleSlugToName = map[string]string{
	"automl":         "automl",
	"autorag":        "autorag",
	"eval-hub":       "evalHub",
	"model-registry": "modelRegistry",
	"mlflow":         "mlflow",
	"agent-ops":      "agentOps",
	"notebooks":      "notebooks",
	"gen-ai":         "genAi",
	"maas":           "maas",
}

// modulePhase returns the phase reported for a module in the Dashboard CR's
// status.moduleStatuses, or an empty string when it cannot be determined. This
// reflects the fully resolved state including DSC component gates, explicit
// spec.modules overrides, and inter-module dependencies.
func (tc *DashboardTestCtx) modulePhase(slug string) string {
	moduleName, known := moduleSlugToName[slug]
	if !known {
		return ""
	}

	dashboard := tc.FetchResource(
		WithMinimalObject(gvk.Dashboard, tc.NamespacedName),
	)
	if dashboard == nil {
		return ""
	}

	statuses, found, err := unstructured.NestedMap(dashboard.Object, "status", "moduleStatuses", moduleName)
	if err != nil || !found {
		return ""
	}

	phase, _ := statuses["phase"].(string)

	return phase
}

// isModuleRedeployed reports whether the dashboard-operator re-applies a module's
// manifests, which is what makes a deleted ConfigMap recoverable.
//
// Only the Deployed phase is re-applied: deployModuleManifests() skips every
// other phase, while deleteModuleResources() keeps the resources of Deployed and
// Degraded modules. A Degraded module therefore keeps its ConfigMaps but never
// gets them back once deleted, so asserting deletion recovery for it can only
// time out (deletionRecoveryTimeout, 90s).
//
// Unknown modules, a missing Dashboard CR, or missing module status are treated
// as re-deployed so the assertion is still exercised whenever the state cannot
// be resolved.
func (tc *DashboardTestCtx) isModuleRedeployed(slug string) bool {
	if _, known := moduleSlugToName[slug]; !known {
		return true
	}

	phase := tc.modulePhase(slug)
	if phase == "" {
		return true
	}

	return phase == "Deployed"
}

// ValidateAllDeletionRecovery runs the standard set of deletion recovery tests.
// Before running, it waits for all dashboard-labeled deployments to complete any
// in-progress rollouts. Earlier tests (Validate_update_operand_resources,
// Validate_dynamically_watches_operands) can trigger a rhods-dashboard rollout
// that restarts the dashboard-operator pod; if deletion recovery runs while the
// operator is mid-restart, it cannot recreate deleted ConfigMaps in time.
//
// Dashboard modules gate on DSC component states (e.g. automl requires
// aipipelines=Managed). Prior tests or parallel suites may change those states.
// The dashboard-operator does not clean up ConfigMaps for disabled modules, so
// they still exist on the cluster but will not be recreated after deletion.
// This override excludes ConfigMaps belonging to disabled modules.
func (tc *DashboardTestCtx) ValidateAllDeletionRecovery(t *testing.T) {
	t.Helper()
	skipUnless(t, Smoke, Tier1)

	// Wait for all dashboard deployments to finish rolling out
	tc.EnsureResourcesExist(
		WithMinimalObject(gvk.Deployment, types.NamespacedName{Namespace: tc.AppsNamespace}),
		WithListOptions(
			&client.ListOptions{
				Namespace: tc.AppsNamespace,
				LabelSelector: k8slabels.Set{
					labels.PlatformPartOf: strings.ToLower(tc.GVK.Kind),
				}.AsSelector(),
			},
		),
		WithCondition(
			HaveEach(
				And(
					jq.Match(`.metadata.generation == .status.observedGeneration`),
					jq.Match(`.status.updatedReplicas == .spec.replicas`),
					jq.Match(`.status.availableReplicas == .spec.replicas`),
					jq.Match(`.status.readyReplicas == .spec.replicas`),
				),
			),
		),
		WithEventuallyTimeout(tc.TestTimeouts.defaultEventuallyTimeout),
		WithCustomErrorMsg("All dashboard deployments should be fully rolled out before testing deletion recovery"),
	)

	tc.validateDashboardDeletionRecovery(t)

	// Add Dashboard-specific recovery test
	t.Run("Route deletion recovery", func(t *testing.T) {
		tc.ValidateResourceDeletionRecovery(t, gvk.Route, types.NamespacedName{Namespace: tc.AppsNamespace})
	})
}

// validateDashboardDeletionRecovery runs the standard deletion recovery tests
// with a dashboard-specific ConfigMap handler that excludes disabled modules.
func (tc *DashboardTestCtx) validateDashboardDeletionRecovery(t *testing.T) {
	t.Helper()

	skipUnless(t, Smoke, Tier1)

	savedOpts := tc.DefaultResourceOpts
	tc.DefaultResourceOpts = []ResourceOpts{
		WithEventuallyTimeout(tc.TestTimeouts.deletionRecoveryTimeout),
		WithEventuallyPollingInterval(tc.TestTimeouts.defaultEventuallyPollInterval),
	}
	defer func() { tc.DefaultResourceOpts = savedOpts }()

	testCases := []TestCase{
		{"ConfigMap deletion recovery", tc.validateConfigMapDeletionRecovery},
		{"Service deletion recovery", func(t *testing.T) {
			t.Helper()
			tc.ValidateResourceDeletionRecovery(t, gvk.Service, types.NamespacedName{Namespace: tc.AppsNamespace})
		}},
		{"RBAC deletion recovery", tc.ValidateRBACDeletionRecovery},
		{"ServiceAccount deletion recovery", tc.ValidateServiceAccountDeletionRecovery},
		{"Deployment deletion recovery", tc.ValidateDeploymentDeletionRecovery},
	}

	RunTestCases(t, testCases)
}

// validateConfigMapDeletionRecovery tests that dashboard ConfigMaps are
// recreated after deletion. ConfigMaps whose app.kubernetes.io/component label
// identifies a module whose manifests are not re-applied by the dashboard-operator
// are skipped:
//
//   - Disabled/NotDeployed modules: the operator removes their resources, but
//     older revisions left their ConfigMaps behind as stale objects.
//   - Degraded modules: their resources are kept but never re-applied, so a
//     deleted ConfigMap is not recovered.
//
// In both cases the ConfigMap can still exist on the cluster while deletion
// recovery for it can only time out.
//
// Module state is read from the Dashboard CR's status.moduleStatuses
// immediately before each subtest, which reflects the fully resolved state
// including DSC component gates, explicit spec.modules overrides, and
// inter-module dependencies.
func (tc *DashboardTestCtx) validateConfigMapDeletionRecovery(t *testing.T) {
	t.Helper()

	nn := types.NamespacedName{Namespace: tc.AppsNamespace}
	listOptions := &client.ListOptions{
		LabelSelector: k8slabels.Set{
			labels.PlatformPartOf: strings.ToLower(tc.GVK.Kind),
		}.AsSelector(),
		Namespace: nn.Namespace,
	}

	existingResources := tc.FetchResources(
		WithMinimalObject(gvk.ConfigMap, nn),
		WithListOptions(listOptions),
	)

	if len(existingResources) == 0 {
		t.Logf("No ConfigMap resources found for component %s, skipping", tc.GVK.Kind)
		return
	}

	for _, resource := range existingResources {
		t.Run("ConfigMap_"+resource.GetName(), func(t *testing.T) {
			t.Helper()

			moduleSlug := resource.GetLabels()["app.kubernetes.io/component"]
			if moduleSlug != "" && !tc.isModuleRedeployed(moduleSlug) {
				t.Skipf("ConfigMap %s belongs to module %q in phase %q, whose manifests are not re-applied by the dashboard-operator",
					resource.GetName(), moduleSlug, tc.modulePhase(moduleSlug))
				return
			}

			tc.EnsureResourceDeletedThenRecreated(
				WithMinimalObject(gvk.ConfigMap, resources.NamespacedNameFromObject(&resource)),
			)
		})
	}
}

// restoreCoreDashboard puts the DSC back to the default shape used by the rest of
// the suite: core Dashboard Managed, MaaS Consumer Portal Removed.
func (tc *DashboardTestCtx) restoreCoreDashboard(t *testing.T) {
	t.Helper()

	tc.EventuallyResourcePatched(
		WithMinimalObject(gvk.DataScienceCluster, tc.DataScienceClusterNamespacedName),
		WithMutateFunc(testf.TransformPipeline(
			testf.Transform(`.spec.components.dashboard.standard.managementState = "Managed"`),
			testf.Transform(`.spec.components.dashboard.maasPortal.managementState = "Removed"`),
		)),
		WithCondition(And(
			jq.Match(`.spec.components.dashboard.standard.managementState == "Managed"`),
			jq.Match(`.spec.components.dashboard.maasPortal.managementState == "Removed"`),
		)),
	)
}

// ValidateV2DSCDashboardSelection exercises the same runtime through the
// deprecated DSC API. Core and portal are independent v2 inputs.
func (tc *DashboardTestCtx) ValidateV2DSCDashboardSelection(t *testing.T) {
	t.Helper()
	skipUnless(t, Tier3)
	if tc.IsXKS() {
		t.Skip("v2 DSC conversion smoke is not supported on XKS")
	}

	snapshotDSCFields(t, tc.TestContext, gvk.DataScienceClusterV2, []string{"spec", "components", "dashboard"})
	tc.EventuallyResourcePatched(
		WithMinimalObject(gvk.DataScienceClusterV2, tc.DataScienceClusterNamespacedName),
		WithMutateFunc(testf.TransformPipeline(
			testf.Transform(`.spec.components.dashboard.managementState = "Removed"`),
			testf.Transform(`.spec.components.dashboard.maasConsumerPortal.managementState = "Managed"`),
		)),
		WithCondition(And(
			jq.Match(`.spec.components.dashboard.managementState == "Removed"`),
			jq.Match(`.spec.components.dashboard.maasConsumerPortal.managementState == "Managed"`),
		)),
	)

	tc.EnsureResourceExists(
		WithMinimalObject(gvk.DataScienceCluster, tc.DataScienceClusterNamespacedName),
		WithCondition(And(
			jq.Match(`.spec.components.dashboard.standard.managementState == "Removed"`),
			jq.Match(`.spec.components.dashboard.maasPortal.managementState == "Managed"`),
		)),
	)
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Deployment, types.NamespacedName{Namespace: tc.AppsNamespace, Name: dashboardControllerDeployment}),
		WithEventuallyTimeout(tc.TestTimeouts.longEventuallyTimeout),
		WithCondition(jq.Match(`.status.readyReplicas >= 1`)),
	)
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Dashboard, types.NamespacedName{Name: componentApi.DashboardInstanceName}),
		WithEventuallyTimeout(tc.TestTimeouts.longEventuallyTimeout),
		WithCondition(And(
			jq.Match(`.spec.managementState == "Removed"`),
			jq.Match(`.spec.maasPortal.managementState == "Managed"`),
		)),
	)

	// Portal-only is ready only on self-managed RHOAI. ODH keeps the Dashboard
	// module and portal submodule Managed, but reports the removed core dashboard
	// and unsupported portal through each API version's condition names.
	v3StatusCondition := And(
		jq.Match(`.status.components.dashboard.managementState == "Managed"`),
		jq.Match(`.status.components.maasPortal.managementState == "Managed"`),
	)
	v2StatusCondition := And(
		jq.Match(`.status.components.dashboard.managementState == "Managed"`),
		jq.Match(`.status.components.maasConsumerPortal.managementState == "Managed"`),
	)
	if cluster.GetRelease().Name == cluster.SelfManagedRhoai {
		v3StatusCondition = And(
			v3StatusCondition,
			jq.Match(`.status.conditions[] | select(.type == "%s") | .status == "%s"`, dashboardReadyConditionType, metav1.ConditionTrue),
			jq.Match(`.status.conditions[] | select(.type == "%s") | .status == "%s"`, maasPortalConditionType, metav1.ConditionTrue),
		)
		v2StatusCondition = And(
			v2StatusCondition,
			jq.Match(`.status.conditions[] | select(.type == "%s") | .status == "%s"`, dashboardReadyConditionType, metav1.ConditionTrue),
			jq.Match(`.status.conditions[] | select(.type == "%s") | .status == "%s"`, maasConsumerPortalConditionType, metav1.ConditionTrue),
		)
	} else {
		v3StatusCondition = And(
			v3StatusCondition,
			jq.Match(`.status.conditions[] | select(.type == "%s") | .status == "%s"`, dashboardReadyConditionType, metav1.ConditionFalse),
			jq.Match(`.status.conditions[] | select(.type == "%s") | .reason == "%s"`, dashboardReadyConditionType, status.RemovedReason),
			jq.Match(`.status.conditions[] | select(.type == "%s") | .status == "%s"`, maasPortalConditionType, metav1.ConditionFalse),
			jq.Match(`.status.conditions[] | select(.type == "%s") | .reason == "%s"`, maasPortalConditionType, unsupportedPlatformReason),
		)
		v2StatusCondition = And(
			v2StatusCondition,
			jq.Match(`.status.conditions[] | select(.type == "%s") | .status == "%s"`, dashboardReadyConditionType, metav1.ConditionFalse),
			jq.Match(`.status.conditions[] | select(.type == "%s") | .reason == "%s"`, dashboardReadyConditionType, status.RemovedReason),
			jq.Match(`.status.conditions[] | select(.type == "%s") | .status == "%s"`, maasConsumerPortalConditionType, metav1.ConditionFalse),
			jq.Match(`.status.conditions[] | select(.type == "%s") | .reason == "%s"`, maasConsumerPortalConditionType, unsupportedPlatformReason),
		)
	}
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.DataScienceCluster, tc.DataScienceClusterNamespacedName),
		WithEventuallyTimeout(tc.TestTimeouts.longEventuallyTimeout),
		WithCondition(v3StatusCondition),
		WithCustomErrorMsg("v3 DSC should report the platform-specific portal-only lifecycle result"),
	)
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.DataScienceClusterV2, tc.DataScienceClusterNamespacedName),
		WithEventuallyTimeout(tc.TestTimeouts.longEventuallyTimeout),
		WithCondition(And(
			jq.Match(`.spec.components.dashboard.managementState == "Removed"`),
			jq.Match(`.spec.components.dashboard.maasConsumerPortal.managementState == "Managed"`),
			jq.Match(`.status.components.dashboard.managementState == "Managed"`),
			jq.Match(`.status.components.maasConsumerPortal.managementState == "Managed"`),
			v2StatusCondition,
		)),
		WithCustomErrorMsg("v2 DSC should report the platform-specific portal-only lifecycle result"),
	)
}

// ValidatePortalOnlyKeepsOperatorUp verifies the compound-OR contract: with the
// core Dashboard Removed but the MaaS Consumer Portal Managed, the shared
// dashboard-operator Deployment (and the Dashboard module CR) must stay up.
// MaaS Portal is supported only on self-managed RHOAI, so ODH must instead
// report the dashboard as Removed and the portal as UnsupportedPlatform.
func (tc *DashboardTestCtx) ValidatePortalOnlyKeepsOperatorUp(t *testing.T) {
	t.Helper()

	skipUnless(t, Tier1)

	controllerNN := types.NamespacedName{Namespace: tc.AppsNamespace, Name: dashboardControllerDeployment}
	moduleCRNN := types.NamespacedName{Name: componentApi.DashboardInstanceName}

	defer tc.restoreCoreDashboard(t)

	// Core Dashboard Removed, portal Managed.
	tc.EventuallyResourcePatched(
		WithMinimalObject(gvk.DataScienceCluster, tc.DataScienceClusterNamespacedName),
		WithMutateFunc(testf.TransformPipeline(
			testf.Transform(`.spec.components.dashboard.standard.managementState = "Removed"`),
			testf.Transform(`.spec.components.dashboard.maasPortal.managementState = "Managed"`),
		)),
		WithCondition(And(
			jq.Match(`.spec.components.dashboard.standard.managementState == "Removed"`),
			jq.Match(`.spec.components.dashboard.maasPortal.managementState == "Managed"`),
		)),
	)

	// The dashboard-operator Deployment must stay up for the portal alone.
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Deployment, controllerNN),
		WithEventuallyTimeout(tc.TestTimeouts.longEventuallyTimeout),
		WithCondition(jq.Match(`.status.readyReplicas >= 1`)),
		WithCustomErrorMsg("dashboard-operator Deployment should stay up when only the MaaS Portal is Managed"),
	)

	// The Dashboard module CR stays alive with the core Removed and the portal
	// Managed: the CR projects the standard state on spec.managementState and
	// the portal state on spec.maasPortal.managementState.
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Dashboard, moduleCRNN),
		WithEventuallyTimeout(tc.TestTimeouts.longEventuallyTimeout),
		WithCondition(And(
			jq.Match(`.spec.managementState == "Removed"`),
			jq.Match(`.spec.maasPortal.managementState == "Managed"`),
		)),
		WithCustomErrorMsg("Dashboard module CR should project standard Removed and maasPortal Managed"),
	)

	// DSC status must reflect the active Dashboard module and its Managed portal
	// submodule. Portal-only is an available workload only on self-managed RHOAI.
	statusCondition := And(
		jq.Match(`.status.components.dashboard.managementState == "Managed"`),
		jq.Match(`.status.components.maasPortal.managementState == "Managed"`),
	)
	if cluster.GetRelease().Name == cluster.SelfManagedRhoai {
		statusCondition = And(
			statusCondition,
			jq.Match(`.status.conditions[] | select(.type == "%s") | .status == "%s"`, dashboardReadyConditionType, metav1.ConditionTrue),
			jq.Match(`.status.conditions[] | select(.type == "%s") | .status == "%s"`, maasPortalConditionType, metav1.ConditionTrue),
		)
	} else {
		statusCondition = And(
			statusCondition,
			jq.Match(`.status.conditions[] | select(.type == "%s") | .status == "%s"`, dashboardReadyConditionType, metav1.ConditionFalse),
			jq.Match(`.status.conditions[] | select(.type == "%s") | .reason == "%s"`, dashboardReadyConditionType, status.RemovedReason),
			jq.Match(`.status.conditions[] | select(.type == "%s") | .status == "%s"`, maasPortalConditionType, metav1.ConditionFalse),
			jq.Match(`.status.conditions[] | select(.type == "%s") | .reason == "%s"`, maasPortalConditionType, unsupportedPlatformReason),
		)
	}

	tc.EnsureResourceExists(
		WithMinimalObject(gvk.DataScienceCluster, tc.DataScienceClusterNamespacedName),
		WithEventuallyTimeout(tc.TestTimeouts.longEventuallyTimeout),
		WithCondition(statusCondition),
		WithCustomErrorMsg("DSC should report the platform-specific portal-only lifecycle result"),
	)
}

// ValidatePortalDisabledWhileDashboardEnabled verifies that with the core
// Dashboard Managed but the portal Removed, the submodule condition and
// status.components entry both report Removed while the operator stays up.
func (tc *DashboardTestCtx) ValidatePortalDisabledWhileDashboardEnabled(t *testing.T) {
	t.Helper()

	skipUnless(t, Tier1)

	controllerNN := types.NamespacedName{Namespace: tc.AppsNamespace, Name: dashboardControllerDeployment}
	moduleCRNN := types.NamespacedName{Name: componentApi.DashboardInstanceName}

	tc.EventuallyResourcePatched(
		WithMinimalObject(gvk.DataScienceCluster, tc.DataScienceClusterNamespacedName),
		WithMutateFunc(testf.TransformPipeline(
			testf.Transform(`.spec.components.dashboard.standard.managementState = "Managed"`),
			testf.Transform(`.spec.components.dashboard.maasPortal.managementState = "Removed"`),
		)),
		WithCondition(And(
			jq.Match(`.spec.components.dashboard.standard.managementState == "Managed"`),
			jq.Match(`.spec.components.dashboard.maasPortal.managementState == "Removed"`),
		)),
	)

	// Operator stays up for the core Dashboard.
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Deployment, controllerNN),
		WithEventuallyTimeout(tc.TestTimeouts.longEventuallyTimeout),
		WithCondition(jq.Match(`.status.readyReplicas >= 1`)),
		WithCustomErrorMsg("dashboard-operator Deployment should stay up for the core Dashboard"),
	)

	// The Dashboard module CR projects the standard state on spec.managementState
	// and the removed portal on spec.maasPortal.managementState.
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Dashboard, moduleCRNN),
		WithEventuallyTimeout(tc.TestTimeouts.longEventuallyTimeout),
		WithCondition(And(
			jq.Match(`.spec.managementState == "Managed"`),
			jq.Match(`.spec.maasPortal.managementState == "Removed"`),
		)),
		WithCustomErrorMsg("Dashboard module CR should project standard Managed and maasPortal Removed"),
	)

	// Portal submodule condition and status must report Removed.
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.DataScienceCluster, tc.DataScienceClusterNamespacedName),
		WithEventuallyTimeout(tc.TestTimeouts.longEventuallyTimeout),
		WithCondition(And(
			jq.Match(`.status.components.dashboard.managementState == "Managed"`),
			jq.Match(`.status.components.maasPortal.managementState == "Removed"`),
			jq.Match(`.status.conditions[] | select(.type == "%s") | .status == "%s"`, dashboardReadyConditionType, metav1.ConditionTrue),
			jq.Match(`.status.conditions[] | select(.type == "%s") | .status == "%s"`, maasPortalConditionType, metav1.ConditionFalse),
			jq.Match(`.status.conditions[] | select(.type == "%s") | .reason == "%s"`, maasPortalConditionType, status.RemovedReason),
		)),
		WithCustomErrorMsg("DSC %s should be False/Removed when the portal submodule is disabled", maasPortalConditionType),
	)
}

// ValidateBothRemovedTearsDown verifies that when both the core Dashboard and the
// portal are Removed, the shared dashboard-operator Deployment and the Dashboard
// module CR are torn down.
// Must run on Smoke as well as Tier1: ValidateModuleDisabled (next case) only
// asserts Platform projection and does not disable the module itself.
func (tc *DashboardTestCtx) ValidateBothRemovedTearsDown(t *testing.T) {
	t.Helper()

	skipUnless(t, Smoke, Tier1)

	moduleCRNN := types.NamespacedName{Name: componentApi.DashboardInstanceName}

	tc.EventuallyResourcePatched(
		WithMinimalObject(gvk.DataScienceCluster, tc.DataScienceClusterNamespacedName),
		WithMutateFunc(testf.TransformPipeline(
			testf.Transform(`.spec.components.dashboard.standard.managementState = "Removed"`),
			testf.Transform(`.spec.components.dashboard.maasPortal.managementState = "Removed"`),
		)),
		WithCondition(And(
			jq.Match(`.spec.components.dashboard.standard.managementState == "Removed"`),
			jq.Match(`.spec.components.dashboard.maasPortal.managementState == "Removed"`),
		)),
	)

	tc.EnsureResourceGone(
		WithMinimalObject(gvk.Dashboard, moduleCRNN),
		WithEventuallyTimeout(tc.TestTimeouts.longEventuallyTimeout),
	)
	tc.EnsureResourcesGone(
		WithMinimalObject(gvk.Deployment, types.NamespacedName{Namespace: tc.AppsNamespace}),
		WithListOptions(
			&client.ListOptions{
				LabelSelector: k8slabels.Set{
					labels.PlatformPartOf: strings.ToLower(gvk.Dashboard.Kind),
				}.AsSelector(),
			},
		),
		WithEventuallyTimeout(tc.TestTimeouts.longEventuallyTimeout),
	)
}
