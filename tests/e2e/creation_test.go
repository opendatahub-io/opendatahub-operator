package e2e_test

import (
	"testing"

	"github.com/stretchr/testify/require"
	k8slabels "k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/status"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster/gvk"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/metadata/labels"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/utils/test/matchers/jq"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/utils/test/testf"

	. "github.com/onsi/gomega"
)

// DSCTestCtx holds the context for the DSCInitialization and DataScienceCluster management tests.
type DSCTestCtx struct {
	*TestContext
}

// dependantOperatorsManagementTestSuite runs the dependant operators management test suite.
func dependantOperatorsManagementTestSuite(t *testing.T) {
	t.Helper()

	// Dependency installation is a prerequisite of the production DAG and must
	// run regardless of the selected test tag. Legacy/full invocations retain
	// the Tier 3 gate because operator installation is disruptive.
	if testOpts.profile != ProfileDAG {
		skipUnless(t, Tier3)
	}

	// Initialize the test context.
	tc, err := NewTestContext(t)
	require.NoError(t, err, "Failed to initialize test context")

	// Create an instance of test context.
	dscTestCtx := DSCTestCtx{
		TestContext: tc,
	}

	// Define test cases.
	testCases := []TestCase{
		{"Ensure required operators are installed", dscTestCtx.ValidateOperatorsInstallation},
		{"Ensure required resources are created", dscTestCtx.ValidateResourcesCreation},
	}

	// Run the test suite.
	RunTestCases(t, testCases)
}

// dscManagementTestSuite runs the DataScienceCluster and DSCInitialization management test suite.
func dscManagementTestSuite(t *testing.T) {
	t.Helper()

	// Creation is idempotent and provides the baseline required by core Tier1
	// suites. Tier3 continues to exercise the same setup before destructive tests.
	skipUnless(t, Tier1, Tier3)

	// Initialize the test context.
	tc, err := NewTestContext(t)
	require.NoError(t, err, "Failed to initialize test context")

	// Create an instance of test context.
	dscTestCtx := DSCTestCtx{
		TestContext: tc,
	}

	// Define test cases.
	testCases := []TestCase{
		{"Validate creation of DSCInitialization instance", dscTestCtx.ValidateDSCICreation},
		{"Validate creation of DataScienceCluster instance", dscTestCtx.ValidateDSCCreation},
	}

	// Run the test suite.
	RunTestCases(t, testCases)
}

// dscValidationTestSuite runs the DataScienceCluster and DSCInitialization validation test suite.
func dscValidationTestSuite(t *testing.T) {
	t.Helper()

	// Initialize the test context.
	tc, err := NewTestContext(t)
	require.NoError(t, err, "Failed to initialize test context")

	// Create an instance of test context.
	dscTestCtx := DSCTestCtx{
		TestContext: tc,
	}

	// Define test cases.
	testCases := []TestCase{
		{"Validate HardwareProfile resource", dscTestCtx.ValidateHardwareProfileCR},
		{"Validate owned namespaces exist", dscTestCtx.ValidateOwnedNamespacesAllExist},
		{"Validate default NetworkPolicy exist", dscTestCtx.ValidateDefaultNetworkPolicyExists},
	}

	// Run the test suite.
	RunTestCases(t, testCases, WithParallel())

	webhookTestCases := []TestCase{
		{"Validate DSCI webhook denies invalid PEM on update", dscTestCtx.ValidateDSCIWebhookDeniesInvalidPEMOnUpdate},
		{"Validate DSCI webhook allows valid PEM on update", dscTestCtx.ValidateDSCIWebhookAllowsValidPEMOnUpdate},
		{"Validate DSCI webhook allows invalid PEM when Removed", dscTestCtx.ValidateDSCIWebhookAllowsInvalidPEMWhenRemoved},
	}

	RunTestCases(t, webhookTestCases)
}

// ValidateOperatorsInstallation ensures the required operators are installed.
func (tc *DSCTestCtx) ValidateOperatorsInstallation(t *testing.T) {
	t.Helper()

	// Define operators to be installed.
	operators := []Operator{
		{
			nn:                  types.NamespacedName{Name: certManagerOpName, Namespace: certManagerOpNamespace},
			skipOperatorGroup:   false,
			globalOperatorGroup: true,
			channel:             certManagerOpChannel,
			useOLMv1:            true,
			useOLMv1ByDefault:   false,
		},
		{nn: types.NamespacedName{Name: kuadrantOpName, Namespace: kuadrantNamespace}, skipOperatorGroup: false, globalOperatorGroup: true, channel: defaultOperatorChannel},
		{
			nn:                  types.NamespacedName{Name: kueueOpName, Namespace: kueueOcpOperatorNamespace},
			skipOperatorGroup:   false,
			globalOperatorGroup: true, // Kueue 1.5 supports only AllNamespaces OperatorGroup
			channel:             testOpts.kueueOperatorChannel,
			useOLMv1:            true,
			useOLMv1ByDefault:   false,
		},
		{
			nn:                  types.NamespacedName{Name: leaderWorkerSetOpName, Namespace: leaderWorkerSetNamespace},
			skipOperatorGroup:   false,
			globalOperatorGroup: false,
			channel:             leaderWorkerSetChannel,
			useOLMv1:            false, // The LWS bundle only supports OwnNamespace, which OLMv1 cannot target here.
			useOLMv1ByDefault:   false,
		},
		{nn: types.NamespacedName{Name: jobSetOpName, Namespace: jobSetOpNamespace}, skipOperatorGroup: false, globalOperatorGroup: false, channel: jobSetOpChannel},
	}

	tc.ensureOperatorsAreInstalled(t, operators)
}

// ValidateResourcesCreation validates the creation of the required resources.
func (tc *DSCTestCtx) ValidateResourcesCreation(t *testing.T) {
	t.Helper()

	tc.EventuallyResourceCreatedOrUpdated(
		WithObjectToCreate(CreateJobSetOperator()),
		WithCondition(jq.Match(`.status.conditions[] | select(.type == "Available") | .status == "True"`)),
		WithCustomErrorMsg("Failed to create JobSetOperator resource"),
	)
}

// ValidateDSCICreation validates the creation of a DSCInitialization.
func (tc *DSCTestCtx) ValidateDSCICreation(t *testing.T) {
	t.Helper()

	tc.SkipIfXKSCluster(t)

	tc.EventuallyResourceCreatedOrUpdated(
		WithObjectToCreate(CreateDSCI(tc.DSCInitializationNamespacedName.Name, tc.AppsNamespace, tc.MonitoringNamespace)),
		WithCondition(jq.Match(`.status.phase == "%s"`, status.ConditionTypeReady)),
		WithCustomErrorMsg("Failed to create DSCInitialization resource %s", tc.DSCInitializationNamespacedName.Name),

		// CR creation can be slow due to webhook setup and initial reconciliation
		WithEventuallyTimeout(tc.TestTimeouts.crCreationTimeout),
		WithEventuallyPollingInterval(tc.TestTimeouts.defaultEventuallyPollInterval),
	)
}

// ValidateDSCCreation validates the creation of a DataScienceCluster.
func (tc *DSCTestCtx) ValidateDSCCreation(t *testing.T) {
	t.Helper()

	tc.SkipIfXKSCluster(t)

	tc.EventuallyResourceCreatedOrUpdated(
		WithObjectToCreate(CreateDSC(tc.DataScienceClusterNamespacedName.Name, tc.WorkbenchesNamespace)),
		WithCondition(jq.Match(`.status.phase == "%s"`, status.ConditionTypeReady)),
		WithCustomErrorMsg("Failed to create DataScienceCluster resource %s", tc.DataScienceClusterNamespacedName.Name),

		// CR creation can be slow due to component reconciliation
		WithEventuallyTimeout(tc.TestTimeouts.crCreationTimeout),
		WithEventuallyPollingInterval(tc.TestTimeouts.defaultEventuallyPollInterval),
	)
}

// ValidateOwnedNamespacesAllExist verifies that the owned namespaces exist.
func (tc *DSCTestCtx) ValidateOwnedNamespacesAllExist(t *testing.T) {
	t.Helper()

	tc.SkipIfXKSCluster(t)

	skipUnless(t, Smoke)

	// Ensure namespaces with the owned namespace label exist.
	tc.EnsureResourcesExist(
		WithMinimalObject(gvk.Namespace, types.NamespacedName{}),
		WithListOptions(
			&client.ListOptions{
				LabelSelector: k8slabels.SelectorFromSet(
					k8slabels.Set{labels.ODH.OwnedNamespace: "true"},
				),
			}),
		WithCondition(BeNumerically(">=", ownedNamespaceNumber)),
		WithCustomErrorMsg("Expected at least %d owned namespaces with label '%s'.", ownedNamespaceNumber, labels.ODH.OwnedNamespace),
	)
}

// ValidateDefaultNetworkPolicyExists verifies that the default network policy exists.
func (tc *DSCTestCtx) ValidateDefaultNetworkPolicyExists(t *testing.T) {
	t.Helper()

	tc.SkipIfXKSCluster(t)

	skipUnless(t, Smoke)

	dsci := tc.FetchDSCInitialization()

	// Ensure namespaces with the owned namespace label exist.
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.NetworkPolicy, types.NamespacedName{Namespace: dsci.Spec.ApplicationsNamespace, Name: dsci.Spec.ApplicationsNamespace}),
		WithCondition(jq.Match(`any(.spec.ingress[].from[]?; .namespaceSelector.matchLabels["network.openshift.io/policy-group"] == "monitoring")`)),
		WithCustomErrorMsg("Default NetworkPolicy should allow User Workload Monitoring."),
	)
}

// ValidateDSCIWebhookDeniesInvalidPEMOnUpdate verifies that the webhook rejects
// an update with invalid PEM data in customCABundle when TrustedCABundle is Managed.
func (tc *DSCTestCtx) ValidateDSCIWebhookDeniesInvalidPEMOnUpdate(t *testing.T) {
	t.Helper()

	tc.EnsureWebhookBlocksResourceUpdate(
		WithMinimalObject(gvk.DSCInitialization, tc.DSCInitializationNamespacedName),
		WithMutateFunc(setCustomCABundle("not-a-valid-pem")),
		WithFieldName("customCABundle"),
		WithCustomErrorMsg("Webhook should deny update with invalid PEM in customCABundle"),
	)
}

// ValidateDSCIWebhookAllowsValidPEMOnUpdate verifies that the webhook allows
// an update with valid PEM data in customCABundle when TrustedCABundle is Managed.
func (tc *DSCTestCtx) ValidateDSCIWebhookAllowsValidPEMOnUpdate(t *testing.T) {
	t.Helper()

	validPEM := generateTestCertPEM(t)

	tc.EventuallyResourceCreatedOrUpdated(
		WithMinimalObject(gvk.DSCInitialization, tc.DSCInitializationNamespacedName),
		WithMutateFunc(setCustomCABundle(validPEM)),
		WithCondition(jq.Match(`.spec.trustedCABundle.customCABundle != ""`)),
		WithCustomErrorMsg("Webhook should allow update with valid PEM in customCABundle"),
	)

	// restore customCABundle to empty
	tc.EventuallyResourceCreatedOrUpdated(
		WithMinimalObject(gvk.DSCInitialization, tc.DSCInitializationNamespacedName),
		WithMutateFunc(setCustomCABundle("")),
		WithCondition(jq.Match(`.spec.trustedCABundle.customCABundle == ""`)),
		WithCustomErrorMsg("Failed to restore customCABundle to empty"),
	)
}

// ValidateDSCIWebhookAllowsInvalidPEMWhenRemoved verifies that the webhook skips
// PEM validation when TrustedCABundle ManagementState is Removed.
func (tc *DSCTestCtx) ValidateDSCIWebhookAllowsInvalidPEMWhenRemoved(t *testing.T) {
	t.Helper()

	tc.EventuallyResourceCreatedOrUpdated(
		WithMinimalObject(gvk.DSCInitialization, tc.DSCInitializationNamespacedName),
		WithMutateFunc(testf.Transform(`.spec.trustedCABundle.managementState = "Removed" | .spec.trustedCABundle.customCABundle = "not-a-valid-pem"`)),
		WithCondition(jq.Match(`.spec.trustedCABundle.managementState == "Removed" and .spec.trustedCABundle.customCABundle == "not-a-valid-pem"`)),
		WithCustomErrorMsg("Webhook should allow invalid PEM when TrustedCABundle is Removed"),
	)

	// restore to original state
	tc.EventuallyResourceCreatedOrUpdated(
		WithMinimalObject(gvk.DSCInitialization, tc.DSCInitializationNamespacedName),
		WithMutateFunc(testf.Transform(`.spec.trustedCABundle.managementState = "Managed" | .spec.trustedCABundle.customCABundle = ""`)),
		WithCondition(jq.Match(`.spec.trustedCABundle.managementState == "Managed"`)),
		WithCustomErrorMsg("Failed to restore TrustedCABundle state"),
	)
}

func (tc *DSCTestCtx) ValidateHardwareProfileCR(t *testing.T) {
	t.Helper()

	skipUnless(t, Smoke)

	// verified default hardwareprofile exists and api version is correct on v1.
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.HardwareProfile, types.NamespacedName{Name: "default-profile", Namespace: tc.AppsNamespace}),
		WithCondition(And(
			jq.Match(`.spec.identifiers[0].defaultCount == 2`),
			jq.Match(`.metadata.annotations["opendatahub.io/managed"] == "false"`),
			jq.Match(`.apiVersion == "infrastructure.opendatahub.io/v1"`),
		)),
		WithCustomErrorMsg("Default hardwareprofile should have defaultCount=2, managed=false, and use v1 API version"),
	)

	// update default hardwareprofile to different value and check it is updated.
	tc.EventuallyResourceCreatedOrUpdated(
		WithMinimalObject(gvk.HardwareProfile, types.NamespacedName{Name: "default-profile", Namespace: tc.AppsNamespace}),
		WithMutateFunc(testf.Transform(`
			.spec.identifiers[0].defaultCount = 4 |
			.metadata.annotations["opendatahub.io/managed"] = "false"
		`)),
		WithCondition(And(
			Succeed(),
			jq.Match(`.spec.identifiers[0].defaultCount == 4`),
			jq.Match(`.metadata.annotations["opendatahub.io/managed"] == "false"`),
		)),
		WithCustomErrorMsg("Failed to update defaultCount from 2 to 4"),
	)
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.HardwareProfile, types.NamespacedName{Name: "default-profile", Namespace: tc.AppsNamespace}),
		WithCondition(jq.Match(`.spec.identifiers[0].defaultCount == 4`)),
		WithCustomErrorMsg("Should have defaultCount to 4 but now got %s", jq.Match(`.spec.identifiers[0].defaultCount`)),
	)

	// delete default hardwareprofile and check it is recreated with default values.
	tc.DeleteResource(
		WithMinimalObject(gvk.HardwareProfile, types.NamespacedName{Name: "default-profile", Namespace: tc.AppsNamespace}),
	)

	tc.EventuallyResourceCreatedOrUpdated(
		WithMinimalObject(gvk.HardwareProfile, types.NamespacedName{Name: "default-profile", Namespace: tc.AppsNamespace}),
		WithCondition(And(
			jq.Match(`.spec.identifiers[0].defaultCount == 2`),
			jq.Match(`.metadata.annotations["opendatahub.io/managed"] == "false"`),
		)),
		WithCustomErrorMsg("Hardware profile was not recreated with default values"),
	)
}
