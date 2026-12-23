package e2e_test

import (
	"testing"

	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"

	componentApi "github.com/opendatahub-io/opendatahub-operator/v2/api/components/v1alpha1"
	trainingserviceModule "github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/modules/trainingservice"
	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/status"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster/gvk"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/utils/test/matchers/jq"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/utils/test/testf"

	. "github.com/onsi/gomega"
)

// Names as rendered from operator/charts/training-service-operator in
// opendatahub-io/training-service.
const (
	trainingServiceControllerDeployment = "training-service-operator-controller-manager"
	trainingServiceServiceAccount       = "training-service-operator-controller-manager"
	// The chart names its ClusterRoleBinding "training-service-operator-<release namespace>".
	trainingServiceClusterRoleBindingPrefix = "training-service-operator-"
)

func trainingServiceTestSuite(t *testing.T) {
	t.Helper()

	tc, err := NewModuleTestCtx(t, trainingserviceModule.NewHandler())
	require.NoError(t, err)

	// RHAII sets RHAI_DISABLE_TRAININGSERVICE_MODULE=true, so the handler is not
	// registered on XKS/KinD. OpenShift-only until the module is enabled there.
	tc.SkipIfXKSCluster(t)

	moduleGVK := schema.GroupVersionKind{
		Group:   componentApi.GroupVersion.Group,
		Version: componentApi.GroupVersion.Version,
		Kind:    componentApi.TrainingServiceKind,
	}
	moduleCRNN := types.NamespacedName{Name: componentApi.TrainingServiceInstanceName}
	controllerNN := types.NamespacedName{
		Namespace: tc.AppsNamespace,
		Name:      trainingServiceControllerDeployment,
	}

	testCases := []TestCase{
		{"Validate component enabled", func(t *testing.T) {
			t.Helper()
			skipUnless(t, Smoke, Tier1)

			tc.EventuallyResourcePatched(
				WithMinimalObject(gvk.DataScienceCluster, tc.DataScienceClusterNamespacedName),
				WithMutateFunc(testf.Transform(`.spec.components.trainingservice.managementState = "Removed"`)),
				WithCondition(jq.Match(`.spec.components.trainingservice.managementState == "Removed"`)),
			)
			tc.EnsureResourceGone(WithMinimalObject(moduleGVK, moduleCRNN))

			tc.EventuallyResourcePatched(
				WithMinimalObject(gvk.DataScienceCluster, tc.DataScienceClusterNamespacedName),
				WithMutateFunc(testf.Transform(`.spec.components.trainingservice.managementState = "Managed"`)),
				WithCondition(jq.Match(`.spec.components.trainingservice.managementState == "Managed"`)),
			)

			tc.EnsureResourceExists(
				WithMinimalObject(moduleGVK, moduleCRNN),
				WithEventuallyTimeout(tc.TestTimeouts.longEventuallyTimeout),
				WithCondition(And(
					jq.Match(`.status.conditions[] | select(.type == "%s") | .status == "%s"`, status.ConditionTypeReady, metav1.ConditionTrue),
					jq.Match(`.status.conditions[] | select(.type == "%s") | .status == "%s"`, status.ConditionTypeProvisioningSucceeded, metav1.ConditionTrue),
				)),
			)

			tc.EnsureResourceExists(
				WithMinimalObject(gvk.Deployment, controllerNN),
				WithEventuallyTimeout(tc.TestTimeouts.longEventuallyTimeout),
				WithCondition(jq.Match(`.status.readyReplicas >= 1`)),
			)

			tc.EnsureResourceExists(
				WithMinimalObject(gvk.DataScienceCluster, tc.DataScienceClusterNamespacedName),
				WithEventuallyTimeout(tc.TestTimeouts.longEventuallyTimeout),
				WithCondition(jq.Match(`.status.conditions[] | select(.type == "%sReady") | .status == "%s"`, componentApi.TrainingServiceKind, metav1.ConditionTrue)),
				WithCustomErrorMsg("DataScienceCluster should have %sReady condition set to True", componentApi.TrainingServiceKind),
			)
		}},
		{"Validate module enabled", tc.ValidateModuleEnabled},
		{"Validate module handler projects DSC config to Module CR", func(t *testing.T) {
			t.Helper()
			skipUnless(t, Tier1)

			tc.EnsureResourceExists(
				WithMinimalObject(moduleGVK, moduleCRNN),
				WithCondition(And(
					jq.Match(`.spec.managementState == null`),
					jq.Match(`.spec.appNamespace == "%s"`, tc.AppsNamespace),
					jq.Match(`.metadata.ownerReferences[0].kind == "DataScienceCluster"`),
				)),
				WithCustomErrorMsg("TrainingService CR should carry appNamespace, no managementState, and be owned by the DSC"),
			)
		}},
		{"Validate module operator bootstrap resources", func(t *testing.T) {
			t.Helper()
			skipUnless(t, Tier1)

			tc.EnsureResourceExists(
				WithMinimalObject(gvk.ServiceAccount, types.NamespacedName{
					Namespace: tc.AppsNamespace,
					Name:      trainingServiceServiceAccount,
				}),
				WithCustomErrorMsg("ServiceAccount %s should exist in %s", trainingServiceServiceAccount, tc.AppsNamespace),
			)

			crbName := trainingServiceClusterRoleBindingPrefix + tc.AppsNamespace
			tc.EnsureResourceExists(
				WithMinimalObject(gvk.ClusterRoleBinding, types.NamespacedName{Name: crbName}),
				WithCustomErrorMsg("ClusterRoleBinding %s should exist", crbName),
			)
		}},
		{"Validate env var injection", func(t *testing.T) {
			t.Helper()
			skipUnless(t, Tier1)

			tc.EnsureResourceExists(
				WithMinimalObject(gvk.Deployment, controllerNN),
				WithCondition(jq.Match(
					`.spec.template.spec.containers[] | select(.env != null) | .env[] | select(.name == "APPLICATIONS_NAMESPACE") | .value == "%s"`,
					tc.AppsNamespace,
				)),
				WithCustomErrorMsg("Module operator Deployment should have APPLICATIONS_NAMESPACE=%s injected", tc.AppsNamespace),
			)
		}},
		{"Validate module CR deletion recovery", func(t *testing.T) {
			t.Helper()
			skipUnless(t, Tier1)

			tc.EventuallyResourcePatched(
				WithMinimalObject(gvk.DataScienceCluster, tc.DataScienceClusterNamespacedName),
				WithMutateFunc(testf.Transform(`.spec.components.trainingservice.managementState = "Managed"`)),
				WithCondition(jq.Match(`.spec.components.trainingservice.managementState == "Managed"`)),
			)

			tc.EnsureResourceDeletedThenRecreated(WithMinimalObject(moduleGVK, moduleCRNN))

			tc.EnsureResourceExists(
				WithMinimalObject(gvk.DataScienceCluster, tc.DataScienceClusterNamespacedName),
				WithEventuallyTimeout(tc.TestTimeouts.longEventuallyTimeout),
				WithCondition(jq.Match(`.status.conditions[] | select(.type == "%sReady") | .status == "%s"`, componentApi.TrainingServiceKind, metav1.ConditionTrue)),
				WithCustomErrorMsg("DSC %sReady should recover to True after module CR recreation", componentApi.TrainingServiceKind),
			)
		}},
		{"Validate module operator Deployment deletion recovery", func(t *testing.T) {
			t.Helper()
			skipUnless(t, Tier1)

			tc.EventuallyResourcePatched(
				WithMinimalObject(gvk.DataScienceCluster, tc.DataScienceClusterNamespacedName),
				WithMutateFunc(testf.Transform(`.spec.components.trainingservice.managementState = "Managed"`)),
				WithCondition(jq.Match(`.spec.components.trainingservice.managementState == "Managed"`)),
			)

			tc.EnsureResourceDeletedThenRecreated(WithMinimalObject(gvk.Deployment, controllerNN))

			tc.EnsureResourceExists(
				WithMinimalObject(gvk.Deployment, controllerNN),
				WithEventuallyTimeout(tc.TestTimeouts.longEventuallyTimeout),
				WithCondition(jq.Match(`.status.readyReplicas >= 1`)),
				WithCustomErrorMsg("Module operator Deployment should be recreated and become ready after deletion"),
			)
		}},
		{"Validate component disabled", func(t *testing.T) {
			t.Helper()
			skipUnless(t, Smoke, Tier1)

			tc.EventuallyResourcePatched(
				WithMinimalObject(gvk.DataScienceCluster, tc.DataScienceClusterNamespacedName),
				WithMutateFunc(testf.Transform(`.spec.components.trainingservice.managementState = "Removed"`)),
				WithCondition(jq.Match(`.spec.components.trainingservice.managementState == "Removed"`)),
			)

			tc.EnsureResourceGone(WithMinimalObject(moduleGVK, moduleCRNN))
			tc.EnsureResourceGone(WithMinimalObject(gvk.Deployment, controllerNN))

			tc.EnsureResourceExists(
				WithMinimalObject(gvk.DataScienceCluster, tc.DataScienceClusterNamespacedName),
				WithCondition(And(
					jq.Match(`.status.conditions[] | select(.type == "%sReady") | .status == "%s"`, componentApi.TrainingServiceKind, metav1.ConditionFalse),
					jq.Match(`.status.conditions[] | select(.type == "%sReady") | .reason == "%s"`, componentApi.TrainingServiceKind, status.RemovedReason),
				)),
				WithCustomErrorMsg("DataScienceCluster should have %sReady condition set to False/Removed", componentApi.TrainingServiceKind),
			)
		}},
		{"Validate module disabled", tc.ValidateModuleDisabled},
	}

	RunTestCases(t, testCases)
}
