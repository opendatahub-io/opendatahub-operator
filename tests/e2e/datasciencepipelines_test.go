package e2e_test

import (
	"testing"

	operatorv1 "github.com/openshift/api/operator/v1"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/types"

	componentApi "github.com/opendatahub-io/opendatahub-operator/v2/api/components/v1alpha1"
	configApi "github.com/opendatahub-io/opendatahub-operator/v2/api/config/v1alpha2"
	aipipelinesModule "github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/modules/aipipelines"
	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/status"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster/gvk"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/utils/test/matchers/jq"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/utils/test/testf"

	. "github.com/onsi/gomega"
)

type DataSciencePipelinesTestCtx struct {
	*ComponentTestCtx
}

func aiPipelinesTestSuite(t *testing.T) {
	t.Helper()

	ct, err := NewModuleTestCtx(t, aipipelinesModule.NewHandler())
	require.NoError(t, err)

	componentCtx := DataSciencePipelinesTestCtx{
		ComponentTestCtx: ct,
	}

	// Define test cases.
	testCases := []TestCase{
		{"Validate component enabled", componentCtx.ValidateComponentEnabled},
		{"Validate module enabled", componentCtx.ValidateModuleEnabled},
		{"Validate component conditions", componentCtx.ValidateConditions},
		{"Validate operands have OwnerReferences", componentCtx.ValidateOperandsOwnerReferences},
		{"Validate related image injection", componentCtx.ValidateRelatedImageInjection},
		{"Validate update operand resources", componentCtx.ValidateUpdateDeploymentResources},
		{"Validate component releases", componentCtx.ValidateComponentReleases},
		{"Validate platform release", componentCtx.ValidatePlatformRelease},
		{"Validate argoWorkflowsControllers options", componentCtx.ValidateArgoWorkflowsControllersOptions},
		{"Validate resource deletion recovery", componentCtx.ValidateAllDeletionRecovery},
		{"Validate component disabled", componentCtx.ValidateComponentDisabled},
		{"Validate module disabled", componentCtx.ValidateModuleDisabled},
	}

	// Run the test suite.
	RunTestCases(t, testCases)
}

// ValidateUpdateDeploymentResources verifies that the AI Pipelines module
// controller Deployment accepts resource updates.
func (tc *DataSciencePipelinesTestCtx) ValidateUpdateDeploymentResources(t *testing.T) {
	t.Helper()

	skipUnless(t, Smoke)

	deployment := tc.EnsureResourceExists(
		WithMinimalObject(gvk.Deployment, types.NamespacedName{
			Namespace: tc.AppsNamespace,
			Name:      aipipelinesModule.ControllerDeploymentName,
		}),
	)
	tc.validateUpdateDeploymentsResources(t, *deployment)
}

// ValidateRelatedImageInjection verifies that the AI Pipelines module
// controller Deployment receives the AutoRAG inference related image.
func (tc *DataSciencePipelinesTestCtx) ValidateRelatedImageInjection(t *testing.T) {
	t.Helper()

	skipUnless(t, Smoke)

	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Deployment, types.NamespacedName{
			Namespace: tc.AppsNamespace,
			Name:      aipipelinesModule.ControllerDeploymentName,
		}),
		WithCondition(jq.Match(
			`any(.spec.template.spec.containers[]; any(.env[]?; `+
				`.name == "RELATED_IMAGE_ODH_AUTORAG_INFERENCE_IMAGE" and .value != null and .value != ""))`,
		)),
		WithCustomErrorMsg("AI Pipelines module operator Deployment should have RELATED_IMAGE_ODH_AUTORAG_INFERENCE_IMAGE injected"),
	)
}

// ValidateConditions validates that the AIPipelines module is ready.
func (tc *DataSciencePipelinesTestCtx) ValidateConditions(t *testing.T) {
	t.Helper()

	skipUnless(t, Smoke)

	tc.ValidateComponentCondition(
		gvk.AIPipelines,
		componentApi.AIPipelinesInstanceName,
		status.ConditionTypeReady,
	)
}

// ValidateOperandsOwnerReferences verifies that the module operator Deployment
// is controlled by the current PlatformModule tracker.
func (tc *DataSciencePipelinesTestCtx) ValidateOperandsOwnerReferences(t *testing.T) {
	t.Helper()

	skipUnless(t, Smoke)

	tracker := &configApi.PlatformModule{}
	tc.FetchTypedResource(tracker, WithMinimalObject(gvk.PlatformModule, types.NamespacedName{Name: tc.ModuleHandler.GetName()}))
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Deployment, types.NamespacedName{
			Namespace: tc.AppsNamespace,
			Name:      aipipelinesModule.ControllerDeploymentName,
		}),
		WithCondition(jq.Match(
			`any(.metadata.ownerReferences[]?; .controller == true and .apiVersion == "%s"`+
				` and .kind == "%s" and .name == "%s" and .uid == "%s")`,
			gvk.PlatformModule.GroupVersion().String(), gvk.PlatformModule.Kind, tracker.Name, tracker.UID,
		)),
		WithCustomErrorMsg("AI Pipelines module operator Deployment should be controlled by its PlatformModule tracker"),
	)
}

// ValidateArgoWorkflowsControllersOptionsV2 ensures the DataSciencePipelines component is ready if the
// argoWorkflowsControllersSpec options are set to "Removed" when using v2 API (aipipelines field).
func (tc *DataSciencePipelinesTestCtx) ValidateArgoWorkflowsControllersOptions(t *testing.T) {
	t.Helper()

	skipUnless(t, Tier1)

	tc.EventuallyResourcePatched(
		WithMinimalObject(gvk.DataScienceCluster, tc.DataScienceClusterNamespacedName),
		WithMutateFunc(testf.Transform(`.spec.components.aipipelines.argoWorkflowsControllers.managementState = "%s"`, operatorv1.Removed)),
		WithCondition(
			And(
				// Verify v2 condition type exists
				jq.Match(`.status.conditions[] | select(.type == "AIPipelinesReady") | .status == "True"`),
				// Verify v1 condition type does NOT exist
				jq.Match(`[.status.conditions[] | select(.type == "DataSciencePipelinesReady")] | length == 0`),
			),
		),
	)
}
