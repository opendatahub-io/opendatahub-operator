package e2e_test

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	operatorv1 "github.com/openshift/api/operator/v1"
	routev1 "github.com/openshift/api/route/v1"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	eventsv1 "k8s.io/api/events/v1"
	k8serr "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/client-go/util/retry"
	"sigs.k8s.io/controller-runtime/pkg/client"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/opendatahub-io/opendatahub-operator/pkg/clusterhealth"
	componentApi "github.com/opendatahub-io/opendatahub-operator/v2/api/components/v1alpha1"
	dscv2 "github.com/opendatahub-io/opendatahub-operator/v2/api/datasciencecluster/v2"
	dscApi "github.com/opendatahub-io/opendatahub-operator/v2/api/datasciencecluster/v3"
	serviceApi "github.com/opendatahub-io/opendatahub-operator/v2/api/services/v1alpha1"
	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/services/gateway"
	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/status"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster/gvk"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/resources"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/storagemigration"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/utils/test/matchers/jq"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/utils/test/testf"

	. "github.com/onsi/gomega"
)

type OperatorResilienceTestCtx struct {
	*TestContext
}

const (
	expectedReplicas     = 3                        // Number of replicas for the deployment
	restrictiveQuotaName = "test-restrictive-quota" // Restrictive quota name
)

// operatorResilienceTestSuite runs operator resilience and failure recovery tests.
func operatorResilienceTestSuite(t *testing.T) {
	t.Helper()

	// Initialize the test context to check platform early.
	tc, err := NewTestContext(t)
	require.NoError(t, err, "Failed to initialize test context")

	// Resilience tests often rely on DSC/DSCI which don't exist in XKS/KinD.
	tc.SkipIfXKSCluster(t)

	// Create an instance of resilience test context.
	resilienceTestCtx := OperatorResilienceTestCtx{
		TestContext: tc,
	}

	// Define resilience test cases.
	testCases := []TestCase{
		{"Validate operator deployment health", resilienceTestCtx.ValidateOperatorDeployment},
		{"Validate leader election behavior", resilienceTestCtx.ValidateLeaderElectionBehavior},
		{"Validate storage version migration events", resilienceTestCtx.ValidateStorageVersionMigrationEvents},
		{"Validate components deployment success", resilienceTestCtx.ValidateComponentsDeploymentSuccess},
		{"Validate components deployment failure", resilienceTestCtx.ValidateComponentsDeploymentFailure},
		{"Validate missing CRD handling", resilienceTestCtx.ValidateMissingComponentsCRDHandling},
		{"Validate RBAC restriction handling", resilienceTestCtx.ValidateRBACRestrictionHandling},
		{"Validate additional ingress resilience across operator restart", resilienceTestCtx.ValidateAdditionalIngressRestartResilience},
		{"Validate additional ingress auth persistence across operator restart", resilienceTestCtx.ValidateAdditionalIngressAuthPersistenceAcrossOperatorRestart},
	}

	// Run the test suite.
	RunTestCases(t, testCases)
}

// ValidateOperatorDeployment checks if the operator deployment exists and is correctly configured.
// This runs in resilience tests where platform detection works properly.
func (tc *OperatorResilienceTestCtx) ValidateOperatorDeployment(t *testing.T) {
	t.Helper()

	skipUnless(t, Tier1)

	deploymentName := tc.getControllerDeploymentName()

	// Verify if the operator deployment is created and healthy
	tc.EnsureDeploymentReady(types.NamespacedName{
		Namespace: tc.OperatorNamespace,
		Name:      deploymentName,
	}, expectedReplicas)
}

// ValidateLeaderElectionBehavior validates that leader election works correctly when the current leader pod is deleted.
func (tc *OperatorResilienceTestCtx) ValidateLeaderElectionBehavior(t *testing.T) {
	t.Helper()

	skipUnless(t, Tier1)

	// Find and delete current leader
	originalLeader := tc.findLeaderPodFromLeases()
	tc.g.Expect(originalLeader).ShouldNot(BeEmpty(), "Failed to find leader pod")

	tc.DeleteResource(
		WithMinimalObject(gvk.Pod, types.NamespacedName{
			Name:      originalLeader,
			Namespace: tc.OperatorNamespace,
		}),
		WithWaitForDeletion(true),
	)

	// Verify new leader elected
	tc.g.Eventually(func() string {
		return tc.findLeaderPodFromLeases()
	}).Should(And(
		Not(BeEmpty()),
		Not(Equal(originalLeader)),
	), "New leader should be elected")

	// Ensure system still works
	tc.validateDeploymentHealth(t)
	tc.validateSystemHealth(t)
}

// ValidateStorageVersionMigrationEvents checks startup events after an operator deployment restart.
func (tc *OperatorResilienceTestCtx) ValidateStorageVersionMigrationEvents(t *testing.T) {
	t.Helper()

	skipUnless(t, Tier1)

	g := tc.NewWithT(t)
	ctx := t.Context()

	// Discover the deployment without requiring DSC or DSCI instances.
	deployment, err := clusterhealth.FindOperatorDeploymentInNamespace(ctx, tc.Client(), tc.OperatorNamespace)
	g.Expect(err).To(Succeed())
	g.Expect(deployment).NotTo(BeNil(), "Operator deployment must exist in namespace %s", tc.OperatorNamespace)
	g.Expect(*deployment.Spec.Replicas).To(BeNumerically(">", 0), "Operator deployment must be running")

	t.Log("Snapshotting all storage migration event UIDs")
	eventSelector := client.MatchingFields{
		"reportingController": storagemigration.EventReporter,
	}
	previousEvents := &eventsv1.EventList{}
	g.Expect(tc.Client().List(ctx, previousEvents, eventSelector)).To(Succeed())

	previousEventUIDs := sets.New[types.UID]()
	for _, event := range previousEvents.Items {
		previousEventUIDs.Insert(event.UID)
	}

	g.Expect(deployment.Spec.Selector.MatchLabels).NotTo(BeEmpty(), "Operator deployment must have a pod selector")
	podOptions := []client.ListOption{
		client.InNamespace(deployment.Namespace),
		client.MatchingLabels(deployment.Spec.Selector.MatchLabels),
	}
	previousPods := &corev1.PodList{}
	g.Expect(tc.Client().List(ctx, previousPods, podOptions...)).To(Succeed())
	g.Expect(previousPods.Items).NotTo(BeEmpty(), "Operator deployment must have pods to restart")

	previousPodUIDs := sets.New[types.UID]()
	for _, pod := range previousPods.Items {
		previousPodUIDs.Insert(pod.UID)
	}

	// Reuse the resilience restart helper without changing OLM's deployment template.
	tc.deletePodsForDeployment(t, client.ObjectKeyFromObject(deployment))

	t.Log("Waiting for replacement operator pods to become ready")
	g.Eventually(func(g Gomega) {
		currentPods := &corev1.PodList{}
		g.Expect(tc.Client().List(ctx, currentPods, podOptions...)).To(Succeed())
		g.Expect(currentPods.Items).To(HaveLen(int(*deployment.Spec.Replicas)))

		for _, pod := range currentPods.Items {
			g.Expect(previousPodUIDs.Has(pod.UID)).To(BeFalse(), "Old operator pod %s must be replaced", pod.Name)
			g.Expect(pod.DeletionTimestamp).To(BeNil())
			g.Expect(pod.Status.Conditions).To(ContainElement(And(
				HaveField("Type", Equal(corev1.PodReady)),
				HaveField("Status", Equal(corev1.ConditionTrue)),
			)))
		}
	}).Should(Succeed())

	t.Log("Checking for fresh storage migration no-op events for all three CRDs")
	expectedCRDs := sets.New(
		gvk.DataScienceClusterCRDName,
		gvk.DSCInitializationCRDName,
		gvk.PlatformCRDName,
	)

	g.Eventually(func(g Gomega) {
		events := &eventsv1.EventList{}
		g.Expect(tc.Client().List(ctx, events, eventSelector)).To(Succeed())

		missingCRDs := expectedCRDs.Clone()
		for _, event := range events.Items {
			switch {
			case previousEventUIDs.Has(event.UID):
				continue
			case event.Type != corev1.EventTypeNormal:
				continue
			case event.Reason != storagemigration.EventReasonNotNeeded:
				continue
			case event.Action != storagemigration.EventActionValidate:
				continue
			case event.Regarding.APIVersion != gvk.CustomResourceDefinition.GroupVersion().String():
				continue
			case event.Regarding.Kind != gvk.CustomResourceDefinition.Kind:
				continue
			default:
				missingCRDs.Delete(event.Regarding.Name)
			}
		}

		g.Expect(sets.List(missingCRDs)).To(BeEmpty(), "CRDs missing fresh StorageVersionMigrationNotNeeded events")
	}).Should(Succeed())
}

func (tc *OperatorResilienceTestCtx) ValidateComponentsDeploymentSuccess(t *testing.T) {
	t.Helper()

	skipUnless(t, Tier1)

	tc.EventuallyResourcePatched(
		WithMinimalObject(gvk.DataScienceCluster, tc.DataScienceClusterNamespacedName),
		WithMutateFunc(testf.Transform(`.spec.components.dashboard.standard.managementState = "%s"`, operatorv1.Managed)),
		WithCondition(And(
			jq.Match(`.status.conditions[] | select(.type == "%s") | .status == "%s"`, status.ConditionTypeModulesReady, metav1.ConditionTrue),
			jq.Match(`.status.conditions[] | select(.type == "%s") | .status == "%s"`, status.ConditionTypeProvisioningSucceeded, metav1.ConditionTrue),
		)),
	)
}

// ValidateComponentsDeploymentFailure simulates component deployment failure using restrictive resource quota.
func (tc *OperatorResilienceTestCtx) ValidateComponentsDeploymentFailure(t *testing.T) {
	t.Helper()

	skipUnless(t, Tier1)

	// To handle upstream/downstream i trimmed prefix(odh) from few controller names
	componentToControllerMap := map[string]string{
		// componentApi.TrustyAIComponentName:             "trustyai-service-operator-controller-manager",
	}
	moduleToControllerMap := map[string]string{
		componentApi.AIPipelinesComponentName:     "data-science-pipelines-operator-controller-manager",
		componentApi.RayComponentName:             "ray-module-operator-controller-manager",
		componentApi.TrainingServiceComponentName: trainingServiceControllerDeployment,
	}

	// Error message includes components + internal components name
	var internalComponentToControllerMap = map[string]string{}

	components := slices.Collect(maps.Keys(componentToControllerMap))
	componentsLength := len(components)

	t.Log("Verifying component count matches DSC Components struct")

	expectedComponentCount := reflect.TypeFor[dscApi.Components]().NumField()
	// TrustyAI is excluded because it is a module (reports TrustyAIReady via ModulesReady, not
	// ComponentsReady) and, separately, was already excluded from quota failure testing due to
	// its InferenceServices CRD dependency
	// Kueue is excluded because it does not have any deployment to manage anymore
	// AIHub is excluded because it is a module and reports status through ModulesReady
	// Data is excluded because its FeatureStore submodule reports status through ModulesReady
	// AIGateway is excluded because it is a module (reports AIGatewayReady via ModulesReady, not ComponentsReady)
	// Dashboard is excluded because it is a module so it does not report DSC ComponentsReady condition
	// MCPLifecycleOperator is excluded because it is a module so it does not report DSC ComponentsReady condition
	// MLflowOperator is excluded because it is a module so it does not report DSC ComponentsReady condition
	// Kserve is excluded because it is a module so it does not report DSC ComponentsReady condition
	// Workbenches is excluded because it is a module so it does not report DSC ComponentsReady condition
	// OGX is excluded because it is a module so it does not report DSC ComponentsReady condition
	// Trainer is excluded because it is a module so it does not report DSC ComponentsReady condition
	// SparkOperator is excluded because it is a module (reports SparkOperatorReady via ModulesReady, not ComponentsReady)
	// Data is excluded because it is a module so it does not report DSC ComponentsReady condition
	// AIPipelines is excluded because it is a module (reports AIPipelinesReady via ModulesReady, not ComponentsReady)
	// Ray is excluded because it is a module (reports RayReady via ModulesReady, not ComponentsReady)
	// DatabaseService is excluded because it is a module so it does not report DSC ComponentsReady condition
	// TrainingService is excluded because it is a module so it does not report DSC ComponentsReady condition
	//nolint:mnd // explicit count of excluded components
	excludedComponents := 17
	expectedTestableComponents := expectedComponentCount - excludedComponents
	tc.g.Expect(componentsLength).Should(Equal(expectedTestableComponents),
		"allComponents list is out of sync with DSC Components struct. "+
			"Expected %d testable components but found %d. "+
			"(Total DSC components: %d, Excluded: %d - TrustyAI due to InferenceServices CRD dependency, "+
			"Kueue because it does not manage any deployment, and module-backed components that report via ModulesReady)",
		expectedTestableComponents, componentsLength, expectedComponentCount, excludedComponents)

	// Ensure clean initial state by disabling all components first
	t.Log("Ensuring clean initial state - disabling all components")
	moduleNames := slices.Collect(maps.Keys(moduleToControllerMap))
	managedNames := slices.Concat(components, moduleNames)
	// Set everything to Removed
	tc.EventuallyResourceCreatedOrUpdated(
		WithMinimalObject(gvk.DataScienceCluster, tc.DataScienceClusterNamespacedName),
		WithMutateFunc(testf.Mutate[*dscApi.DataScienceCluster](tc.Scheme(), func(dsc *dscApi.DataScienceCluster) error {
			dsc.Spec = CreateDSC(tc.DataScienceClusterNamespacedName.Name, tc.WorkbenchesNamespace).Spec
			return nil
		})),
	)
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.DataScienceCluster, tc.DataScienceClusterNamespacedName),
		WithCondition(jq.Match(`any(.status.conditions[]; .type == "%s" and .status == "%s")`, status.ConditionTypeComponentsReady, metav1.ConditionTrue)),
		WithCustomErrorMsg("All components should be cleanly removed before quota test"),
	)

	t.Log("Creating zero-pod quota (blocks everything)")
	tc.createZeroPodQuotaForOperator()
	t.Cleanup(func() { tc.deleteZeroPodQuotaForOperator() })

	allControllers := slices.Concat(
		slices.Collect(maps.Values(componentToControllerMap)),
		slices.Collect(maps.Values(moduleToControllerMap)),
		slices.Collect(maps.Values(internalComponentToControllerMap)),
	)

	t.Log("Deleting existing pods to trigger resource quota enforcement")
	tc.deletePodsForDeployments(t, allControllers)

	t.Log("Enabling all components in DataScienceCluster")
	tc.EventuallyResourcePatched(
		WithMinimalObject(gvk.DataScienceCluster, tc.DataScienceClusterNamespacedName),
		WithMutateFunc(updateAllComponentsTransform(managedNames, operatorv1.Managed)),
	)

	t.Log("Verifying component deployments are stuck due to quota")
	tc.verifyDeploymentsStuckDueToQuota(t, allControllers)

	t.Log("Verifying DSC reports all failed components")
	allComponents := slices.Concat(
		components,
		slices.Collect(maps.Keys(internalComponentToControllerMap)),
	)
	sort.Strings(allComponents)
	if len(allComponents) == 0 {
		tc.EnsureResourceExists(
			WithMinimalObject(gvk.DataScienceCluster, tc.DataScienceClusterNamespacedName),
			WithCondition(jq.Match(
				`any(.status.conditions[]; .type == "%s" and .status == "%s")`,
				status.ConditionTypeComponentsReady,
				metav1.ConditionTrue,
			)),
		)
	} else {
		expectedMsgComponents := fmt.Sprintf(`["%s"]`, strings.Join(allComponents, `","`))
		tc.EnsureResourceExists(
			WithMinimalObject(gvk.DataScienceCluster, tc.DataScienceClusterNamespacedName),
			WithCondition(
				jq.Match(
					`any(.status.conditions[];
            .type == "%s" and .status == "%s" and
            (.message as $msg | %s | all(.[]; ($msg | contains(.)))))`,
					status.ConditionTypeComponentsReady,
					metav1.ConditionFalse,
					expectedMsgComponents,
				),
			),
		)
	}

	sort.Strings(moduleNames)
	expectedMsgModules := fmt.Sprintf(`["%s"]`, strings.Join(moduleNames, `","`))
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.DataScienceCluster, tc.DataScienceClusterNamespacedName),
		WithCondition(
			jq.Match(
				`any(.status.conditions[];
            .type == "%s" and .status == "%s" and
            (.message as $msg | %s | all(.[]; ($msg | contains(.)))))`,
				status.ConditionTypeModulesReady,
				metav1.ConditionFalse,
				expectedMsgModules,
			),
		),
	)

	t.Log("Disabling all components and verifying no managed components are reported")
	tc.EventuallyResourcePatched(
		WithMinimalObject(gvk.DataScienceCluster, tc.DataScienceClusterNamespacedName),
		WithMutateFunc(updateAllComponentsTransform(managedNames, operatorv1.Removed)),
	)
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.DataScienceCluster, tc.DataScienceClusterNamespacedName),
		WithCondition(jq.Match(
			`.status.conditions[] | select(.type == "%s" and .status == "%s")`+
				` | (.reason | test("nomanagedcomponents"; "i"))`+
				` and (.message | test("All registered components have ManagementState Removed"; "i"))`,
			status.ConditionTypeComponentsReady,
			metav1.ConditionTrue,
		)),
		WithCustomErrorMsg("All components should be cleanly removed"),
	)

	t.Log("Cleaning up restrictive quota")
	tc.deleteZeroPodQuotaForOperator()
}

func (tc *OperatorResilienceTestCtx) ValidateMissingComponentsCRDHandling(t *testing.T) {
	t.Helper()

	skipUnless(t, Tier1)

	// Use Kueue as the last in-tree component here because this test validates ComponentsReady's
	// handling of a missing component CRD.
	crdTestingName := fmt.Sprintf("%ss.%s", componentApi.KueueComponentName, componentApi.GroupVersion.Group)
	crd := tc.FetchResource(
		WithMinimalObject(gvk.CustomResourceDefinition, types.NamespacedName{Name: crdTestingName}),
	)

	if crd == nil {
		t.Skipf("CRD %s not found, skipping test", crdTestingName)
		return
	}

	// Save a backup copy of the CRD
	crdBackup := resources.StripServerMetadata(crd)
	crdRestored := false
	restoreCRD := func() {
		if crdRestored {
			return
		}

		tc.EventuallyResourceCreatedOrUpdated(
			WithObjectToCreate(crdBackup),
			WithCustomErrorMsg("Failed to restore CRD from backup"),
		)
		crdRestored = true
	}
	t.Cleanup(restoreCRD)

	// Delete the CRD
	tc.DeleteResource(
		WithMinimalObject(gvk.CustomResourceDefinition, types.NamespacedName{
			Name: crd.GetName(),
		}),
		WithWaitForDeletion(true),
	)

	// Validate pod health and system health
	componentKind, _, _ := unstructured.NestedString(crd.Object, "spec", "names", "kind")
	componentName := strings.ToLower(componentKind)
	componentReadyCondition := componentKind + "Ready"

	tc.EventuallyResourceCreatedOrUpdated(
		WithMinimalObject(gvk.DataScienceCluster, tc.DataScienceClusterNamespacedName),
		WithMutateFunc(
			testf.Transform(`.spec.components.%s.managementState = "%s"`, componentName, operatorv1.Unmanaged),
		),
		WithCondition(jq.Match(`.spec.components.%s.managementState == "%s"`, componentName, operatorv1.Unmanaged)),
	)

	// Verify the system is unhealthy
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.DataScienceCluster, tc.DataScienceClusterNamespacedName),
		WithCondition(And(
			jq.Match(`.status.conditions[]
			| select(.type == "%s")
			| .status == "%s"`, "Ready", metav1.ConditionFalse),
			jq.Match(`.status.conditions[]
			| select(.type == "%s")
			| .status == "%s"`, "ProvisioningSucceeded", metav1.ConditionFalse),
			jq.Match(`.status.conditions[]
			| select(.type == "%s")
			| .status == "%s"`, "ComponentsReady", metav1.ConditionFalse),
			jq.Match(`.status.conditions[]
			| select(.type == "%s")
			| .status == "%s"`, componentReadyCondition, metav1.ConditionFalse),
		)),
		WithCustomErrorMsg("DSC should be unhealthy due to missing CRD"),
	)

	tc.EventuallyResourceCreatedOrUpdated(
		WithMinimalObject(gvk.DataScienceCluster, tc.DataScienceClusterNamespacedName),
		WithMutateFunc(
			testf.Transform(`.spec.components.%s.managementState = "%s"`, componentName, operatorv1.Removed),
		),
		WithCondition(jq.Match(`.spec.components.%s.managementState == "%s"`, componentName, operatorv1.Removed)),
	)

	// Restore the CRD before validating final system health. The cleanup above
	// also restores it if an earlier assertion fails.
	restoreCRD()
	tc.validateSystemHealth(t)
}

func (tc *OperatorResilienceTestCtx) ValidateRBACRestrictionHandling(t *testing.T) {
	t.Helper()

	skipUnless(t, Tier1)

	// Get the predictable ServiceAccount name based on deployment name
	deploymentName := tc.getControllerDeploymentName()

	operatorDeployment := tc.FetchResource(
		WithMinimalObject(gvk.Deployment, types.NamespacedName{Namespace: tc.OperatorNamespace, Name: tc.getControllerDeploymentName()}),
	)
	tc.g.Expect(operatorDeployment).NotTo(BeNil(), "Operator deployment not found")

	// Find the ClusterRoleBinding that references our ServiceAccount
	crbBackups, crbNames := tc.findAndBackupAllCRBsForServiceAccount(operatorDeployment)
	if len(crbBackups) == 0 {
		t.Fatalf("No ClusterRoleBinding found for ServiceAccount %s", deploymentName)
	}

	// Verify operator is initially healthy
	tc.validateDeploymentHealth(t)

	// Deleting all ClusterRoleBinding to simulate RBAC restriction
	t.Log("Deleting all ClusterRoleBinding")
	for _, crbName := range crbNames {
		tc.DeleteResource(WithMinimalObject(gvk.ClusterRoleBinding, types.NamespacedName{Name: crbName}))
	}

	// Extract the pods label name from operator deployment labels
	operatorName, ok := operatorDeployment.GetLabels()["name"]
	tc.g.Expect(ok).To(BeTrue(), "name not found in operator deployment")

	// Delete the Operator Pods individually (API doesn't support bulk pod deletion)
	t.Log("Deleting operator Pods to force a restart")

	// First, fetch the pods that match our criteria
	pods := tc.FetchResources(
		WithMinimalObject(gvk.Pod, types.NamespacedName{Namespace: tc.OperatorNamespace}),
		WithListOptions(&client.ListOptions{
			Namespace: tc.OperatorNamespace,
			LabelSelector: labels.SelectorFromSet(map[string]string{
				"name": operatorName,
			}),
		}),
	)

	// Delete each pod individually using DeleteResource
	for _, pod := range pods {
		tc.DeleteResource(
			WithMinimalObject(gvk.Pod, types.NamespacedName{
				Namespace: pod.GetNamespace(),
				Name:      pod.GetName(),
			}),
			WithWaitForDeletion(true),
		)
	}

	// Verify operator becomes unhealthy
	t.Log("Verifying operator becomes unhealthy")
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Deployment, types.NamespacedName{
			Namespace: tc.OperatorNamespace,
			Name:      deploymentName,
		}),
		WithCondition(jq.Match(`.status.readyReplicas != %d`, expectedReplicas)),
		WithEventuallyTimeout(tc.TestTimeouts.longEventuallyTimeout),
		WithCustomErrorMsg("Operator should fail without ClusterRoleBinding"),
	)

	// Restore all ClusterRoleBinding from backups
	t.Log("Restoring all ClusterRoleBinding")
	for _, crbBackup := range crbBackups {
		tc.EventuallyResourceCreatedOrUpdated(WithObjectToCreate(crbBackup))
	}

	// Verify operator recovers
	tc.validateDeploymentHealth(t)
	tc.validateSystemHealth(t)
}

// ValidateAdditionalIngressRestartResilience verifies that an operator restart does not
// churn additional-ingress resources and that drift introduced while the operator
// restarts converges once it is back: the additional Gateway, bridge Route, TLS Secret
// and provider Service keep their UIDs, an infrastructure ConfigMap deleted during the
// restart is recreated, and the ingress returns to Ready at the same generation.
//
// It lives in the resilience suite rather than the gateway suite because restarting the
// operator inside a services spec would disturb every later spec of that suite.
func (tc *OperatorResilienceTestCtx) ValidateAdditionalIngressRestartResilience(t *testing.T) {
	t.Helper()
	skipUnless(t, Tier1)

	// The per-ingress validation helpers are methods on GatewayTestCtx; reuse them over
	// the shared TestContext instead of duplicating them in this suite.
	gtc := &GatewayTestCtx{TestContext: tc.TestContext}
	if !gtc.isOcpRouteMode(t) {
		t.Skip("additional Gateways require OcpRoute mode")
	}
	gtc.SkipIfBYOIDC(t)

	g := NewWithT(t)
	ctx := gtc.Context()
	gatewayConfig := &serviceApi.GatewayConfig{}
	require.NoError(t, gtc.Client().Get(ctx, types.NamespacedName{Name: gatewayConfigName}, gatewayConfig))
	original := gatewayConfig.DeepCopy()
	originalGateway, err := gtc.getGateway(ctx)
	require.NoError(t, err)
	// The default-host redirect is only served while the dashboard HTTPRoute is attached
	// to the Gateway; the services suites typically leave the dashboard Removed.
	dsc := &dscv2.DataScienceCluster{}
	require.NoError(t, gtc.Client().Get(ctx, gtc.DataScienceClusterNamespacedName, dsc))
	originalDashboardState := dsc.Spec.Components.Dashboard.ManagementState
	if originalDashboardState != operatorv1.Managed {
		gtc.UpdateComponentStateInDataScienceClusterWithKind(operatorv1.Managed, componentApi.DashboardKind)
		t.Cleanup(func() {
			gtc.UpdateComponentStateInDataScienceClusterWithKind(originalDashboardState, componentApi.DashboardKind)
		})
	}
	gtc.waitForDashboardHTTPRoute(t)
	defaultRoute := &routev1.Route{}
	defaultRouteKey := types.NamespacedName{Name: gtc.gatewayName(), Namespace: gtc.gatewayNamespace()}
	require.NoError(t, gtc.Client().Get(ctx, defaultRouteKey, defaultRoute))
	require.NotEmpty(t, defaultRoute.Spec.Host)
	checkDefault := func() {
		gtc.assertDefaultGatewayContinuity(ctx, t, originalGateway.UID, defaultRoute.UID, defaultRoute.Spec.Host)
	}

	controllerName := fmt.Sprintf("e2e-restart-shard-%x", time.Now().UnixNano())
	controllerKey := types.NamespacedName{Name: controllerName, Namespace: cluster.IngressControllerName.Namespace}
	alpha := serviceApi.AdditionalIngress{
		Name:                  "e2e-restart-alpha",
		Hostname:              controllerName + ".e2e.invalid",
		IngressControllerName: controllerName,
		RouteLabels:           map[string]string{"example.com/ingress": "e2e-restart-alpha"},
	}
	// Register the cleanups before creating the IngressController so an aborted setup
	// still removes it, and so the evidence dump runs before the restore mutates state.
	t.Cleanup(func() {
		restoreAdditionalIngressGatewayTest(t, gtc, original, originalGateway, []string{alpha.Name}, controllerKey)
	})
	t.Cleanup(func() { gtc.logAdditionalIngressEvidence(t, controllerKey) })

	replicas := int32(1)
	require.NoError(t, gtc.Client().Create(ctx, &operatorv1.IngressController{
		ObjectMeta: metav1.ObjectMeta{Name: controllerName, Namespace: controllerKey.Namespace},
		Spec: operatorv1.IngressControllerSpec{
			Domain: alpha.Hostname, Replicas: &replicas,
			EndpointPublishingStrategy: &operatorv1.EndpointPublishingStrategy{Type: operatorv1.PrivateStrategyType},
			RouteSelector:              &metav1.LabelSelector{MatchLabels: alpha.RouteLabels},
		},
	}), "create temporary private IngressController %s", controllerName)

	update := func(additional serviceApi.AdditionalIngresses) {
		g.Expect(retry.RetryOnConflict(retry.DefaultBackoff, func() error {
			current := &serviceApi.GatewayConfig{}
			if err := gtc.Client().Get(ctx, types.NamespacedName{Name: gatewayConfigName}, current); err != nil {
				return err
			}
			current.Spec.AdditionalIngresses = additional
			return gtc.Client().Update(ctx, current)
		})).To(Succeed())
	}

	update(serviceApi.AdditionalIngresses{alpha})
	gtc.validateAdditionalGatewayAndRoute(t, alpha)
	gtc.validateAdditionalGatewayStatus(t, 1, alpha.Name, alpha.Hostname)
	alphaRouteKey := types.NamespacedName{Name: alpha.Name, Namespace: gtc.gatewayNamespace()}
	validateAdditionalIngressRouteAdmissionStatus(t, gtc, alphaRouteKey, alpha.Name, alpha.Hostname, controllerName)
	checkDefault()

	// Snapshot the resources that must survive the restart in place. Only resources whose
	// existence validateAdditionalGatewayAndRoute already asserts are included. The
	// Gateway and the bridge Route share their name and namespace, so the pairs are kept
	// in a slice rather than a map keyed by NamespacedName, where they would collide.
	type stableResource struct {
		obj client.Object
		uid types.UID
	}
	namespace := gtc.gatewayNamespace()
	stableResources := []stableResource{
		{obj: &gwapiv1.Gateway{ObjectMeta: metav1.ObjectMeta{Name: alpha.Name, Namespace: namespace}}},
		{obj: &routev1.Route{ObjectMeta: metav1.ObjectMeta{Name: alpha.Name, Namespace: namespace}}},
		{obj: &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: alpha.Name + "-service-tls", Namespace: namespace}}},
		{obj: &corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: gateway.GetGatewayServiceFullName(alpha.Name), Namespace: namespace}}},
	}
	for i, resource := range stableResources {
		key := client.ObjectKeyFromObject(resource.obj)
		require.NoError(t, gtc.Client().Get(ctx, key, resource.obj), "snapshot %T %s", resource.obj, key)
		stableResources[i].uid = resource.obj.GetUID()
	}

	// Restart the operator. Wait until every pre-restart pod is gone before asserting
	// anything, so the assertions run against the restarted operator and not against a
	// gracefully terminating one (the deployment reports ready replicas during the
	// termination grace period).
	deploymentName := tc.getControllerDeploymentName()
	deployment := tc.getDeployment(t, types.NamespacedName{Namespace: tc.OperatorNamespace, Name: deploymentName})
	require.NotNil(t, deployment, "operator deployment not found")
	matchLabels, found, err := unstructured.NestedStringMap(deployment.Object, "spec", "selector", "matchLabels")
	require.NoError(t, err)
	require.True(t, found && len(matchLabels) > 0, "operator deployment has no pod selector")
	oldPods := tc.FetchResources(
		WithMinimalObject(gvk.Pod, types.NamespacedName{Namespace: tc.OperatorNamespace}),
		WithListOptions(&client.ListOptions{
			Namespace:     tc.OperatorNamespace,
			LabelSelector: labels.SelectorFromSet(matchLabels),
		}),
	)
	oldPodKeys := make([]types.NamespacedName, 0, len(oldPods))
	for _, pod := range oldPods {
		oldPodKeys = append(oldPodKeys, types.NamespacedName{Namespace: pod.GetNamespace(), Name: pod.GetName()})
	}
	tc.deletePodsForDeployment(t, types.NamespacedName{Namespace: tc.OperatorNamespace, Name: deploymentName})
	g.Eventually(func() bool {
		for _, key := range oldPodKeys {
			if err := gtc.Client().Get(ctx, key, &corev1.Pod{}); !k8serr.IsNotFound(err) {
				return false
			}
		}
		return true
	}, gtc.TestTimeouts.authGatewayTimeout, 2*time.Second).Should(BeTrue(),
		"every pre-restart operator pod should be replaced")

	// With the old operator gone, delete the infrastructure ConfigMap out of band: the
	// converged state must come back, not merely be preserved.
	configMapKey := types.NamespacedName{Name: alpha.Name + "-config", Namespace: namespace}
	require.NoError(t, gtc.Client().Delete(ctx, &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{
		Name: configMapKey.Name, Namespace: configMapKey.Namespace,
	}}), "delete the infrastructure ConfigMap after the restart")

	// Wait for the operator to be back before asserting convergence.
	tc.validateDeploymentHealth(t)

	for _, resource := range stableResources {
		key := client.ObjectKeyFromObject(resource.obj)
		require.NoError(t, gtc.Client().Get(ctx, key, resource.obj), "refetch %T %s after restart", resource.obj, key)
		g.Expect(resource.obj.GetUID()).To(Equal(resource.uid), "operator restart must not recreate %T %s", resource.obj, key)
	}
	g.Eventually(func(g Gomega) {
		configMap := &corev1.ConfigMap{}
		g.Expect(gtc.Client().Get(ctx, configMapKey, configMap)).To(Succeed())
		g.Expect(configMap.Data).To(HaveKey("service"), "recreated ConfigMap must restore the gateway service definition")
	}, gtc.TestTimeouts.authGatewayTimeout, 2*time.Second).Should(Succeed())
	gtc.validateAdditionalGatewayAndRoute(t, alpha)
	gtc.validateAdditionalGatewayStatus(t, 1, alpha.Name, alpha.Hostname)
	validateAdditionalIngressRouteAdmissionStatus(t, gtc, alphaRouteKey, alpha.Name, alpha.Hostname, controllerName)
	checkDefault()

	// Removal and orphan verification run in the restore cleanup.
}

// findLeaderPodFromLeases finds current leader pod name from lease resources.
func (tc *OperatorResilienceTestCtx) findLeaderPodFromLeases() string {
	leases := tc.FetchResources(
		WithMinimalObject(gvk.Lease, types.NamespacedName{Namespace: tc.OperatorNamespace}),
		WithListOptions(&client.ListOptions{Namespace: tc.OperatorNamespace}),
	)

	for _, lease := range leases {
		if leaderPod := tc.extractLeaderFromLease(lease); leaderPod != "" {
			return leaderPod
		}
	}

	return ""
}

// extractLeaderFromLease extracts leader pod name from a lease object.
func (tc *OperatorResilienceTestCtx) extractLeaderFromLease(lease unstructured.Unstructured) string {
	holderIdentity, _, _ := unstructured.NestedString(lease.Object, "spec", "holderIdentity")

	controllerDeployment := tc.getControllerDeploymentName()
	if holderIdentity != "" && strings.Contains(holderIdentity, controllerDeployment) {
		// holderIdentity format is typically: "podname_uuid"
		// Extract the pod name (everything before the last underscore)
		lastUnderscoreIndex := strings.LastIndex(holderIdentity, "_")
		if lastUnderscoreIndex > 0 {
			podName := holderIdentity[:lastUnderscoreIndex]
			// Verify the pod name contains the deployment name
			if strings.Contains(podName, controllerDeployment) {
				return podName
			}
		}
	}

	return ""
}

// validateDeploymentHealth checks deployment readiness and replica counts.
func (tc *OperatorResilienceTestCtx) validateDeploymentHealth(t *testing.T) {
	t.Helper()

	controllerDeployment := tc.getControllerDeploymentName()
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Deployment, types.NamespacedName{
			Namespace: tc.OperatorNamespace,
			Name:      controllerDeployment,
		}),
		WithCondition(
			And(
				jq.Match(`.status.readyReplicas == .status.replicas`),
				jq.Match(`.status.availableReplicas == .status.replicas`),
			),
		),
		WithCustomErrorMsg("Deployment should be healthy with all replicas ready"),
	)
}

// validateSystemHealth ensures DSCI and DSC remain ready after operations.
func (tc *OperatorResilienceTestCtx) validateSystemHealth(t *testing.T) {
	t.Helper()

	tc.EnsureResourceExists(
		WithMinimalObject(gvk.DSCInitialization, tc.DSCInitializationNamespacedName),
		WithCondition(jq.Match(`.status.phase == "%s"`, status.ConditionTypeReady)),
		WithCustomErrorMsg("DSCI should remain Ready after pod operations"),
	)

	tc.EnsureResourceExists(
		WithMinimalObject(gvk.DataScienceCluster, tc.DataScienceClusterNamespacedName),
		WithCondition(jq.Match(`.status.phase == "%s"`, status.ConditionTypeReady)),
		WithCustomErrorMsg("DSC should remain Ready after pod operations"),
	)
}

// verifyDeploymentsStuckDueToQuota validates that deployments are stuck due to resource quota restrictions.
func (tc *OperatorResilienceTestCtx) verifyDeploymentsStuckDueToQuota(t *testing.T, allControllers []string) {
	t.Helper()

	expectedCount := len(allControllers)
	allControllersMatch := strings.Join(allControllers, "|")

	// Components span multiple DAG runlevels (RL20, RL31, RL32). The DAG
	// stuck-tracker uses a 10-minute timeout per runlevel before advancing
	// to the next batch. With the zero-pod quota blocking all pods,
	// higher-runlevel components won't be provisioned until each preceding
	// runlevel times out. Use a timeout that accommodates multiple
	// runlevel timeouts (3 batches × 10 min = 30 min worst case).
	dagAwareTimeout := 35 * time.Minute

	// Then check that the matching deployments have 0 ready replicas
	tc.EnsureResourcesExist(
		WithMinimalObject(gvk.Deployment, types.NamespacedName{Namespace: tc.AppsNamespace}),
		WithCondition(jq.Match(`
			[.[] | select(
				(.metadata.name | test("^(%s)$"; "i")) or
				(.metadata.name | test("^odh-(%s)$"; "i")) or
				(.metadata.name | test("^rhods-(%s)$"; "i"))
			) | select((.status.readyReplicas // 0) == 0)] |
        	length == %d
		`, allControllersMatch, allControllersMatch, allControllersMatch, expectedCount)),
		WithCustomErrorMsg(fmt.Sprintf("Expected all %d component deployments to have 0 ready replicas due to quota", expectedCount)),
		WithEventuallyTimeout(dagAwareTimeout),
	)
}

// createZeroPodQuotaForOperator creates a ResourceQuota that completely blocks all pod creation.
// This ensures no pods can start before quota enforcement, eliminating race conditions.
func (tc *OperatorResilienceTestCtx) createZeroPodQuotaForOperator() {
	quota := &corev1.ResourceQuota{
		TypeMeta: metav1.TypeMeta{
			APIVersion: gvk.ResourceQuota.Version,
			Kind:       gvk.ResourceQuota.Kind,
		},
		ObjectMeta: metav1.ObjectMeta{
			Name:      restrictiveQuotaName,
			Namespace: tc.AppsNamespace,
		},
		Spec: corev1.ResourceQuotaSpec{
			Hard: corev1.ResourceList{
				// Only count pods - much faster than CPU/memory calculations
				corev1.ResourcePods: resource.MustParse("0"),
			},
		},
	}

	// First, ensure the ResourceQuota is created
	tc.EventuallyResourceCreated(WithObjectToCreate(quota))

	// Then, wait for the ResourceQuota to become active (status populated by controller)
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.ResourceQuota, types.NamespacedName{
			Namespace: tc.AppsNamespace,
			Name:      restrictiveQuotaName,
		}),
		WithCondition(jq.Match(`.status.hard != null`)),
		WithEventuallyTimeout(tc.TestTimeouts.mediumEventuallyTimeout),
		WithCustomErrorMsg("ResourceQuota should be active with hard limits set"),
	)
}

func (tc *OperatorResilienceTestCtx) deleteZeroPodQuotaForOperator() {
	tc.DeleteResource(
		WithMinimalObject(
			gvk.ResourceQuota,
			types.NamespacedName{Namespace: tc.AppsNamespace, Name: restrictiveQuotaName},
		),
		WithIgnoreNotFound(true),
		WithWaitForDeletion(true),
	)
}

// updateAllComponentsTransform creates a transform function to update all component management states.
func updateAllComponentsTransform(components []string, state operatorv1.ManagementState) testf.TransformFn {
	transformParts := make([]string, len(components))
	for i, component := range components {
		// Map datasciencepipelines to aipipelines for v2 API
		componentFieldName := component
		if component == dataSciencePipelinesComponentName {
			componentFieldName = aiPipelinesFieldName
		}
		transformParts[i] = fmt.Sprintf(`.spec.components.%s.managementState = "%s"`, componentFieldName, state)
	}

	return testf.Transform("%s", strings.Join(transformParts, " | "))
}

// findAndBackupAllCRBsForServiceAccount finds all ClusterRoleBindings referencing the given ServiceAccount and returns backup copies with their names.
func (tc *OperatorResilienceTestCtx) findAndBackupAllCRBsForServiceAccount(operatorDeployment *unstructured.Unstructured) ([]*unstructured.Unstructured, []string) {
	crbs := tc.FetchResources(
		WithMinimalObject(gvk.ClusterRoleBinding, types.NamespacedName{}),
	)

	saName, ok, err := unstructured.NestedString(operatorDeployment.Object, "spec", "template", "spec", "serviceAccountName")
	tc.g.Expect(err).NotTo(HaveOccurred(), "Failed to get serviceAccountName from operator deployment")
	tc.g.Expect(ok).To(BeTrue(), "serviceAccountName not found in operator deployment")

	var crbBackups []*unstructured.Unstructured
	var crbNames []string

	for _, obj := range crbs {
		subjects, found, _ := unstructured.NestedSlice(obj.Object, "subjects")
		if !found {
			continue
		}

		// Check if any subject matches our ServiceAccount
		for _, subject := range subjects {
			subj, ok := subject.(map[string]any)
			if !ok {
				continue
			}

			kind, _ := subj["kind"].(string)
			if kind != gvk.ServiceAccount.Kind {
				continue
			}

			namespace, _ := subj["namespace"].(string)
			if namespace != tc.OperatorNamespace {
				continue
			}

			if name, _ := subj["name"].(string); name == saName {
				crbNames = append(crbNames, obj.GetName())
				crbBackups = append(crbBackups, resources.StripServerMetadata(&obj))
				break
			}
		}
	}

	return crbBackups, crbNames
}

// deletePodsForDeployment deletes all pods belonging to a deployment.
// This is used instead of rollout restart to avoid quota issues where
// rolling updates get stuck waiting for new pods to be created.
func (tc *OperatorResilienceTestCtx) deletePodsForDeployment(t *testing.T, nn types.NamespacedName) {
	t.Helper()

	deployment := tc.getDeployment(t, nn)
	if deployment == nil {
		t.Logf("Deployment %s or odh-%s or rhods-%s not found, skipping pod deletion", nn.Name, nn.Name, nn.Name)
		return
	}

	// Extract matchLabels from deployment spec.selector
	matchLabels, found, err := unstructured.NestedStringMap(deployment.Object, "spec", "selector", "matchLabels")
	if err != nil || !found || len(matchLabels) == 0 {
		t.Logf("No matchLabels found for deployment %s, skipping pod deletion", nn.Name)
		return
	}

	t.Logf("Deleting pods for deployment %s with labels: %v", nn.Name, matchLabels)

	tc.DeleteResources(
		WithMinimalObject(gvk.Pod, types.NamespacedName{}),
		WithNamespaceFilter(nn.Namespace),
		WithDeleteAllOfOptions(client.MatchingLabels(matchLabels)),
	)
}

func (tc *OperatorResilienceTestCtx) getDeployment(t *testing.T, nn types.NamespacedName) *unstructured.Unstructured {
	t.Helper()

	// Fetch the deployment to get its actual selector labels
	deployment := tc.FetchResource(
		WithMinimalObject(gvk.Deployment, nn),
	)
	if deployment != nil {
		return deployment
	}

	t.Logf("Deployment %s not found, checking for odh- prefix", nn.Name)

	deployment = tc.FetchResource(
		WithMinimalObject(gvk.Deployment, types.NamespacedName{Namespace: nn.Namespace, Name: "odh-" + nn.Name}),
	)
	if deployment != nil {
		return deployment
	}

	t.Logf("Deployment %s not found, checking for rhods- prefix", nn.Name)

	deployment = tc.FetchResource(
		WithMinimalObject(gvk.Deployment, types.NamespacedName{Namespace: nn.Namespace, Name: "rhods-" + nn.Name}),
	)

	return deployment
}

// deletePodsForDeployments deletes pods for all specified deployments.
func (tc *OperatorResilienceTestCtx) deletePodsForDeployments(t *testing.T, allControllers []string) {
	t.Helper()

	for _, deployment := range allControllers {
		tc.deletePodsForDeployment(t, types.NamespacedName{Namespace: tc.AppsNamespace, Name: deployment})
	}
}
