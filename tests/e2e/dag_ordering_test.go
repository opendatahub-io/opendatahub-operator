package e2e_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	operatorv1 "github.com/openshift/api/operator/v1"
	ofapi "github.com/operator-framework/api/pkg/operators/v1alpha1"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	k8serr "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/client-go/dynamic"
	"sigs.k8s.io/controller-runtime/pkg/client"
	ctrlcfg "sigs.k8s.io/controller-runtime/pkg/client/config"

	"github.com/opendatahub-io/opendatahub-operator/pkg/clusterhealth"
	"github.com/opendatahub-io/opendatahub-operator/v2/api/common"
	componentApi "github.com/opendatahub-io/opendatahub-operator/v2/api/components/v1alpha1"
	dscApi "github.com/opendatahub-io/opendatahub-operator/v2/api/datasciencecluster/v3"
	serviceApi "github.com/opendatahub-io/opendatahub-operator/v2/api/services/v1alpha1"
	modulecontroller "github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/modules"
	modulebuiltin "github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/modules/builtin"
	kserveModule "github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/modules/kserve"
	workbenchesModule "github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/modules/workbenches"
	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/status"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster/gvk"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/gates"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/metadata/annotations"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/utils/test/matchers/jq"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/utils/test/testf"

	. "github.com/onsi/gomega"
)

type DAGOrderingTestCtx struct {
	*TestContext

	dagClassificationReportWritten bool
	dagUnattributedFailure         bool
	dagLaterStagesSucceeded        bool
	dagCleanupSucceeded            bool
}

type componentBatch struct {
	name       string
	runlevel   int
	components []componentEntry
}

type componentEntry struct {
	name           string
	gvk            schema.GroupVersionKind
	Enable         func(*dscApi.DataScienceCluster)
	Disable        func(*dscApi.DataScienceCluster)
	internal       bool // component readiness is reported through its module CR
	dsciConfigured bool // configured via DSCI spec, not DSC — cleanup requires patching DSCI
}

// dagBatches mirrors the runlevel assignments from cmd/main.go.
// The ordering here defines the expected provisioning order.
var dagBatches = []componentBatch{
	{
		name:     "Batch20",
		runlevel: 20,
		components: []componentEntry{
			{
				name:     componentApi.DashboardComponentName,
				gvk:      gvk.Dashboard,
				internal: true,
				Enable: func(dsc *dscApi.DataScienceCluster) {
					dsc.Spec.Components.Dashboard.Standard.ManagementState = operatorv1.Managed
					dsc.Spec.Components.Dashboard.MaaSPortal.ManagementState = operatorv1.Removed
				},
				Disable: func(dsc *dscApi.DataScienceCluster) {
					dsc.Spec.Components.Dashboard.Standard.ManagementState = operatorv1.Removed
					dsc.Spec.Components.Dashboard.MaaSPortal.ManagementState = operatorv1.Removed
				},
			},
			{
				name:           serviceApi.MonitoringServiceName,
				gvk:            gvk.Monitoring,
				internal:       true,
				dsciConfigured: true,
			},
			{
				name:     componentApi.AIPipelinesComponentName,
				gvk:      gvk.AIPipelines,
				internal: true,
				Enable: func(dsc *dscApi.DataScienceCluster) {
					dsc.Spec.Components.AIPipelines.ManagementState = operatorv1.Managed
				},
				Disable: func(dsc *dscApi.DataScienceCluster) {
					dsc.Spec.Components.AIPipelines.ManagementState = operatorv1.Removed
				},
			},
			// AIHub is an out-of-tree module whose CR is the shared
			// cluster-scoped AIHub singleton "default-aihub"; it is referenced
			// directly via gvk.AIHub and routed through the module-readiness
			// (Ready=True) path like the other modules (mlflow, spark).
			{
				name:     componentApi.AIHubModuleName,
				gvk:      gvk.AIHub,
				internal: true,
				Enable: func(dsc *dscApi.DataScienceCluster) {
					dsc.Spec.Components.AIHub.ManagementState = operatorv1.Managed
				},
				Disable: func(dsc *dscApi.DataScienceCluster) {
					dsc.Spec.Components.AIHub.ManagementState = operatorv1.Removed
				},
			},
			{
				name:     componentApi.RayComponentName,
				gvk:      gvk.Ray,
				internal: true,
				Enable: func(dsc *dscApi.DataScienceCluster) {
					dsc.Spec.Components.Ray.ManagementState = operatorv1.Managed
				},
				Disable: func(dsc *dscApi.DataScienceCluster) {
					dsc.Spec.Components.Ray.ManagementState = operatorv1.Removed
				},
			},
			{
				name:     componentApi.TrainerComponentName,
				gvk:      gvk.Trainer,
				internal: true,
				Enable: func(dsc *dscApi.DataScienceCluster) {
					dsc.Spec.Components.Trainer.ManagementState = operatorv1.Managed
				},
				Disable: func(dsc *dscApi.DataScienceCluster) {
					dsc.Spec.Components.Trainer.ManagementState = operatorv1.Removed
				},
			},
			{
				name:     componentApi.WorkbenchesComponentName,
				gvk:      gvk.Workbenches,
				internal: true,
				Enable: func(dsc *dscApi.DataScienceCluster) {
					dsc.Spec.Components.Workbenches.ManagementState = operatorv1.Managed
				},
				Disable: func(dsc *dscApi.DataScienceCluster) {
					dsc.Spec.Components.Workbenches.ManagementState = operatorv1.Removed
				},
			},
			{
				name:     componentApi.MCPLifecycleOperatorComponentName,
				gvk:      gvk.MCPLifecycleOperator,
				internal: true,
				Enable: func(dsc *dscApi.DataScienceCluster) {
					dsc.Spec.Components.MCPLifecycleOperator.ManagementState = operatorv1.Managed
				},
				Disable: func(dsc *dscApi.DataScienceCluster) {
					dsc.Spec.Components.MCPLifecycleOperator.ManagementState = operatorv1.Removed
				},
			},
		},
	},
	{
		name:     "Batch31",
		runlevel: 31,
		components: []componentEntry{
			{
				name:     componentApi.KserveComponentName,
				gvk:      gvk.Kserve,
				internal: true,
				Enable: func(dsc *dscApi.DataScienceCluster) {
					dsc.Spec.Components.Kserve.ManagementState = operatorv1.Managed
				},
				Disable: func(dsc *dscApi.DataScienceCluster) {
					dsc.Spec.Components.Kserve.ManagementState = operatorv1.Removed
				},
			},
			{
				name:     componentApi.KueueComponentName,
				gvk:      gvk.Kueue,
				internal: true,
				Enable: func(dsc *dscApi.DataScienceCluster) {
					dsc.Spec.Components.Kueue.ManagementState = operatorv1.Managed
				},
				Disable: func(dsc *dscApi.DataScienceCluster) {
					dsc.Spec.Components.Kueue.ManagementState = operatorv1.Removed
				},
			},
		},
	},
	{
		name:     "Batch32",
		runlevel: 32,
		components: []componentEntry{
			{
				name:     componentApi.DataModuleName,
				gvk:      gvk.FeastOperator,
				internal: true,
				Enable: func(dsc *dscApi.DataScienceCluster) {
					dsc.Spec.Components.Data.FeatureStore.ManagementState = operatorv1.Managed
					dsc.Spec.Components.Data.DataRegistry.ManagementState = operatorv1.Removed
				},
				Disable: func(dsc *dscApi.DataScienceCluster) {
					dsc.Spec.Components.Data.FeatureStore.ManagementState = operatorv1.Removed
					dsc.Spec.Components.Data.DataRegistry.ManagementState = operatorv1.Removed
				},
			},
			{
				name:     componentApi.MLflowOperatorComponentName,
				gvk:      gvk.MLflowOperator,
				internal: true,
				Enable: func(dsc *dscApi.DataScienceCluster) {
					dsc.Spec.Components.MLflowOperator.ManagementState = operatorv1.Managed
				},
				Disable: func(dsc *dscApi.DataScienceCluster) {
					dsc.Spec.Components.MLflowOperator.ManagementState = operatorv1.Removed
				},
			},
			{
				name:     componentApi.OGXComponentName,
				gvk:      gvk.OGX,
				internal: true,
				Enable: func(dsc *dscApi.DataScienceCluster) {
					dsc.Spec.Components.OGX.ManagementState = operatorv1.Managed
				},
				Disable: func(dsc *dscApi.DataScienceCluster) {
					dsc.Spec.Components.OGX.ManagementState = operatorv1.Removed
				},
			},
			{
				name:     componentApi.SparkOperatorComponentName,
				gvk:      gvk.SparkOperator,
				internal: true,
				Enable: func(dsc *dscApi.DataScienceCluster) {
					dsc.Spec.Components.SparkOperator.ManagementState = operatorv1.Managed
				},
				Disable: func(dsc *dscApi.DataScienceCluster) {
					dsc.Spec.Components.SparkOperator.ManagementState = operatorv1.Removed
				},
			},
			{
				name:     componentApi.AIGatewayComponentName,
				gvk:      gvk.AIGateway,
				internal: true,
				Enable: func(dsc *dscApi.DataScienceCluster) {
					dsc.Spec.Components.AIGateway.ManagementState = operatorv1.Managed
				},
				Disable: func(dsc *dscApi.DataScienceCluster) {
					dsc.Spec.Components.AIGateway.ManagementState = operatorv1.Removed
				},
			},
		},
	},
	{
		name:     "Batch33",
		runlevel: 33,
		components: []componentEntry{
			{
				name:     componentApi.TrustyAIComponentName,
				gvk:      gvk.TrustyAI,
				internal: true,
				Enable: func(dsc *dscApi.DataScienceCluster) {
					dsc.Spec.Components.TrustyAI.ManagementState = operatorv1.Managed
				},
				Disable: func(dsc *dscApi.DataScienceCluster) {
					dsc.Spec.Components.TrustyAI.ManagementState = operatorv1.Removed
				},
			},
		},
	},
}

// dscComponentsExcludedFromManagedDAGTests lists component names skipped
// when enabling all components during DAG tests.
var dscComponentsExcludedFromManagedDAGTests = []string{
	componentApi.KueueComponentName, // validating webhook rejects managementState=Managed
}

const (
	dagQuotaName   = "dag-test-restrictive-quota"
	dagTestVersion = "99.0.0-dag-test"
)

// dagOrderingTestSuite runs the DAG runlevel gating test suite. OpenShift
// and xKS clusters enable components through different resources (the
// DataScienceCluster on OpenShift, the Platform CR directly on xKS, which
// has no DataScienceCluster), so each cluster type runs its own set of
// scenarios below.
func dagOrderingTestSuite(t *testing.T) {
	t.Helper()

	skipUnless(t, Tier2)

	tc, err := NewTestContext(t)
	require.NoError(t, err, "Failed to initialize test context")

	ctx := DAGOrderingTestCtx{TestContext: tc}

	if tc.IsXKS() {
		ctx.runXKSTestCases(t)
		return
	}

	// The default combined flow leaves these resources behind from core, but a
	// direct e2e-test-dag invocation must be self-contained. Creation is
	// idempotent, so this safely reuses an existing core baseline when present.
	t.Log("Ensuring DSCInitialization and DataScienceCluster exist for DAG tests")
	dscCtx := &DSCTestCtx{TestContext: tc}
	dscCtx.ValidateDSCICreation(t)
	dscCtx.ValidateDSCCreation(t)

	ctx.runOpenShiftTestCases(t)
}

// runXKSTestCases exercises DAG runlevel gating on xKS clusters, which
// have no DataScienceCluster. Component enablement and runlevel gating
// both go through the Platform CR on this platform.
func (tc *DAGOrderingTestCtx) runXKSTestCases(t *testing.T) {
	t.Helper()

	RunTestCases(t, []TestCase{
		{"Validate Kserve DAG gating unblocks via Platform CR", tc.ValidateXKSRunlevelGating},
	})
}

// runOpenShiftTestCases exercises DAG runlevel gating on OpenShift
// clusters, where component enablement goes through the
// DataScienceCluster (DSC).
func (tc *DAGOrderingTestCtx) runOpenShiftTestCases(t *testing.T) {
	t.Helper()

	t.Log("Ensuring clean slate: deleting stale quota and setting all components to Removed")
	tc.deleteDAGQuota()
	tc.setAllRemoved(t)
	tc.removeOperatorEnvVars(t, "RHAI_VERSION", "CI")

	// Register the fail-closed report decision first so it runs after every
	// other cleanup. A report is eligible only when all later stages and the
	// tracked cleanup complete successfully.
	t.Cleanup(func() {
		finalizeDAGClassificationReport(t, tc)
	})
	// This fallback covers fatal exits before the explicitly tracked cleanup.
	// It intentionally does not mark cleanup successful: an interrupted flow
	// cannot prove that report-preserving finalization completed.
	t.Cleanup(func() {
		if !tc.dagCleanupSucceeded {
			tc.cleanupDAGTestState(t)
		}
	})
	// LIFO ordering captures failure evidence before fallback cleanup removes
	// module CRs, Deployments, Pods, and events.
	t.Cleanup(func() {
		captureDAGClassificationReport(t, tc)
	})

	// Tests are ordered to minimise expensive enable/disable cycles.
	// Each test's end state feeds the next test's start state.
	//
	// Phase 1: Gate tests (no upgrade simulation needed)
	//   InTreeGates (→Removed) → AdminAckGates (→Removed)
	//
	// Phase 2: Deploy + gating with version handshake
	//   PartialEnablement (→Removed) →
	//   RunlevelGating (enables, converges, then upgrade + quota proves
	//     gating and batch-sequential ordering, converges at new version
	//     → AllReady)
	//
	// Phase 3: Steady-state and cross-controller integration tests
	//   DashboardRedirectIntegration (→AllReady) →
	//   ComponentStability (→AllReady, toggles KServe) →
	//   DAGCleanup (→Removed)

	// Phase 1: gate tests
	RunTestCases(t, []TestCase{
		{"Validate in-tree gates block and unblock provisioning", tc.ValidateInTreeGates},
		{"Validate admin ack gates block and unblock provisioning", tc.ValidateAdminAckGates},
	})
	if t.Failed() {
		tc.dagUnattributedFailure = true
	}

	// Phase 2: deploy + gating with version upgrade. Track partial enablement
	// independently so a later module-attributed failure cannot hide it.
	if !tc.runTrackedDAGStage(t, "Validate partial enablement", tc.ValidatePartialEnablement) {
		tc.dagUnattributedFailure = true
	}
	tc.runTrackedDAGStage(t, "Validate runlevel gating and convergence", tc.ValidateRunlevelGatingAndConvergence)

	tc.dagLaterStagesSucceeded = tc.runTrackedDAGStage(t, "Restore operator and validate Phase 3", func(t *testing.T) {
		t.Helper()
		// Restore operator to original version after Phase 2 upgrade.
		// Components have platform release = 99.0.0. Restoring triggers
		// another gating cycle (version mismatch) until components reconcile.
		t.Log("Restoring operator to original version for Phase 3")
		tc.removeOperatorEnvVars(t, "RHAI_VERSION", "CI")

		t.Log("Waiting for DSC to fully reconcile at original version")
		tc.EnsureResourceExists(
			WithMinimalObject(gvk.DataScienceCluster, tc.DataScienceClusterNamespacedName),
			WithCondition(And(
				jq.Match(`.status.observedGeneration == .metadata.generation`),
				jq.Match(
					`any(.status.conditions[]; .type == "%s" and .status == "%s")`,
					status.ConditionTypeComponentsReady, metav1.ConditionTrue,
				),
				jq.Match(
					`any(.status.conditions[]; .type == "%s" and .status == "%s")`,
					status.ConditionTypeModulesReady, metav1.ConditionTrue,
				),
			)),
			WithEventuallyTimeout(5*time.Minute),
			WithEventuallyPollingInterval(15*time.Second),
		)

		// Phase 3: steady-state and cross-controller integration tests
		RunTestCases(t, []TestCase{
			{"Validate Gateway and Dashboard redirect integration", tc.ValidateDashboardRedirectIntegration},
			{"Validate component stability across enable/disable cycles (RHOAIENG-73142)", tc.ValidateComponentStability},
			{"Validate DAG cleanup", tc.ValidateDAGCleanup},
		})
	})

	// Capture any still-unreported failure before the explicit cleanup. The
	// Phase-2 child cleanup remains the earliest capture point and runs while
	// the restrictive quota and attributed failure evidence still exist.
	captureDAGClassificationReport(t, tc)
	tc.dagCleanupSucceeded = tc.runTrackedDAGStage(t, "Finalize DAG test resources", tc.cleanupDAGTestState)
}

func (tc *DAGOrderingTestCtx) runTrackedDAGStage(t *testing.T, name string, testFn func(*testing.T)) bool {
	t.Helper()
	return t.Run(name, func(t *testing.T) {
		previousG, previousLogger := tc.g, tc.logger
		tc.g = tc.NewWithT(t)
		tc.logger = t
		defer func() {
			tc.g = previousG
			tc.logger = previousLogger
		}()
		testFn(t)
	})
}

func (tc *DAGOrderingTestCtx) cleanupDAGTestState(t *testing.T) {
	t.Helper()
	t.Log("Cleanup: setting all components to Removed, deleting quota, and restoring operator env vars")
	tc.setAllRemoved(t)
	tc.deleteDAGQuota()
	tc.removeOperatorEnvVars(t, "RHAI_VERSION", "CI")
}

// ValidateDashboardRedirectIntegration runs the cross-controller redirect
// contract only after the DAG has converged all production components. Keeping
// it out of the core Services group prevents core and synthetic contract runs
// from deploying Dashboard as an implicit test dependency.
func (tc *DAGOrderingTestCtx) ValidateDashboardRedirectIntegration(t *testing.T) {
	t.Helper()

	gatewayCtx := &GatewayTestCtx{TestContext: tc.TestContext}
	gatewayCtx.DashboardRedirectIntegrationTestSuite(t)
}

// ValidateXKSRunlevelGating exercises DAG runlevel gating on xKS
// clusters, which have no DataScienceCluster. It enables the Kserve
// module (runlevel 31) through the Platform CR and asserts Kserve
// reaches Ready=True, proving the DAG walk that clears runlevels runs
// against the Platform CR on this platform.
func (tc *DAGOrderingTestCtx) ValidateXKSRunlevelGating(t *testing.T) {
	t.Helper()

	t.Cleanup(func() {
		tc.DeleteResource(
			WithMinimalObject(gvk.Kserve, types.NamespacedName{Name: tc.GetInstanceName(gvk.Kserve)}),
			WithForegroundDeletion(),
			WithIgnoreNotFound(true),
			WithWaitForDeletion(true),
		)
		tc.SetModuleStateInPlatformCR(t, "kserve", operatorv1.Removed)
	})

	t.Log("Enabling Kserve module via Platform CR")
	tc.SetModuleStateInPlatformCR(t, "kserve", operatorv1.Managed)

	t.Log("Creating Kserve CR for the module operator to reconcile")
	tc.EventuallyResourceCreatedOrUpdated(
		WithObjectToCreate(tc.CreateComponent(gvk.Kserve)),
	)

	t.Log("Waiting for Kserve module CR to reach Ready=True")
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Kserve, types.NamespacedName{Name: tc.GetInstanceName(gvk.Kserve)}),
		WithCondition(jq.Match(`any(.status.conditions[]; .type == "Ready" and .status == "True")`)),
		WithEventuallyTimeout(tc.TestTimeouts.longEventuallyTimeout),
		WithEventuallyPollingInterval(15*time.Second),
		WithCustomErrorMsg("Kserve should reach Ready=True on xKS after the Platform controller processes runlevel 31"),
	)

	t.Log("Verifying Platform CR ProvisioningProgress=True")
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Platform, tc.PlatformNamespacedName),
		WithCondition(jq.Match(
			`any(.status.conditions[]; .type == "%s" and .status == "%s")`,
			status.ConditionTypeProvisioningProgress, metav1.ConditionTrue,
		)),
		WithEventuallyTimeout(2*time.Minute),
		WithEventuallyPollingInterval(tc.TestTimeouts.defaultEventuallyPollInterval),
	)
}

// ValidateRunlevelGatingAndConvergence proves that the DAG readiness
// gating mechanism works end-to-end. It first deploys all components at
// the original version, then simulates a version upgrade under a
// zero-pod quota. The version change makes the readiness checker detect
// a platform release mismatch on component CRs (old version != new
// operator version), blocking DAG advancement. The quota prevents
// batch-20 components from reconciling at the new version, keeping them
// stuck. The Platform gate event, unchanged Workbenches release, and
// unchanged KServe operator Deployment version prove that runlevel 31
// cannot advance while batch 20 is blocked. Removing the quota lets
// both runlevels reconcile, proving convergence.
//
// The test leaves the operator at version 99.0.0-dag-test for
// subsequent tests (BatchOrdering). The suite restores the original
// version after Phase 2.
func (tc *DAGOrderingTestCtx) ValidateRunlevelGatingAndConvergence(t *testing.T) {
	t.Helper()

	// Guard against leftover quota from a prior crashed/interrupted run.
	tc.deleteDAGQuota()

	// Step 1: Deploy all components at the original version.
	// This establishes platform release version in component CR status.
	t.Log("Enabling all components and monitoring for initial deployment and waiting for initial convergence (ComponentsReady=True and ModulesReady=True on DSC)")
	tc.setDSCIMonitoringState(t, operatorv1.Managed)
	tc.EventuallyResourcePatched(
		WithMinimalObject(gvk.DataScienceCluster, tc.DataScienceClusterNamespacedName),
		WithMutateFunc(testf.Mutate[*dscApi.DataScienceCluster](tc.Scheme(), allComponentsManagedMutation)),
		WithCondition(And(
			jq.Match(`.status.observedGeneration == .metadata.generation`),
			jq.Match(
				`any(.status.conditions[]; .type == "%s" and .status == "%s")`,
				status.ConditionTypeComponentsReady, metav1.ConditionTrue,
			),
			jq.Match(
				`any(.status.conditions[]; .type == "%s" and .status == "%s")`,
				status.ConditionTypeModulesReady, metav1.ConditionTrue,
			),
		)),
		WithEventuallyTimeout(15*time.Minute),
		WithEventuallyPollingInterval(15*time.Second),
	)
	tc.waitForMonitoringReady(t)
	originalVersion := tc.getDeployedVersion(t)
	workbenchesNN := types.NamespacedName{Name: tc.GetInstanceName(gvk.Workbenches)}
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Workbenches, workbenchesNN),
		WithCondition(jq.Match(
			`any(.status.releases[]?; .name == "%s" and .version == "%s")`,
			common.PlatformReleaseName, originalVersion,
		)),
		WithEventuallyTimeout(2*time.Minute),
	)
	kserveDeploymentNN := types.NamespacedName{Namespace: tc.AppsNamespace, Name: kserveModule.NewHandler().GetDeploymentName()}
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Deployment, kserveDeploymentNN),
		WithCondition(jq.Match(`.metadata.annotations."%s" == "%s"`, annotations.PlatformVersion, originalVersion)),
		WithEventuallyTimeout(2*time.Minute),
	)
	platform := tc.EnsureResourceExists(
		WithMinimalObject(gvk.Platform, tc.PlatformNamespacedName),
		WithCondition(jq.Match(
			`any(.status.conditions[]; .type == "%s" and .status == "%s")`,
			status.ConditionTypeProvisioningProgress, metav1.ConditionTrue,
		)),
		WithEventuallyTimeout(2*time.Minute),
	)
	platformResourceVersion := platform.GetResourceVersion()
	gateResult := tc.startRunlevelGateWatch(t, platformResourceVersion)

	// Step 2: Apply quota and simulate version upgrade.
	// Quota blocks new pod creation. Version change triggers readiness
	// gating: component CRs have the old platform release version which
	// no longer matches the new operator version.
	t.Log("Applying zero-pod quota to block deployments")
	tc.createDAGQuota()
	t.Cleanup(tc.deleteDAGQuota)
	// RunTestCases captures failure diagnostics in a defer before testing runs
	// child cleanups. Register this after quota cleanup so LIFO ordering writes
	// the report from that captured state while the quota is still present.
	t.Cleanup(func() {
		if shouldWriteDAGClassificationReport(t.Failed(), tc.dagClassificationReportWritten) {
			writeDAGClassificationReport(t, tc)
		}
	})

	// Existing pods survive a new quota. Stop the batch-20 Workbenches
	// operator so it cannot read the new platformVersion ConfigMap or advance
	// its CR release until the quota is removed and its pod is recreated.
	t.Log("Deleting workbenches-operator pods while quota blocks replacements")
	workbenchesDeploymentNN := types.NamespacedName{Namespace: tc.AppsNamespace, Name: workbenchesModule.ControllerDeploymentName}
	tc.deleteDeploymentPods(t, workbenchesDeploymentNN)

	t.Log("Simulating version upgrade")
	tc.setOperatorEnvVars(t,
		corev1.EnvVar{Name: "CI", Value: "true"},
		corev1.EnvVar{Name: "RHAI_VERSION", Value: dagTestVersion},
	)

	// Step 3: Verify the DAG stopped at an earlier runlevel. The watch
	// started before the upgrade, so it catches a short-lived condition
	// even if it clears while setOperatorEnvVars waits for the new pod.
	t.Log("Watching for ProvisioningProgress=False/AwaitingReadiness on Platform CR")
	tc.waitForRunlevelGate(t, gateResult)
	t.Log("Verifying Workbenches remains at the original release while quota blocks batch 20")
	tc.EnsureResourceExistsConsistently(
		WithMinimalObject(gvk.Workbenches, workbenchesNN),
		WithCondition(jq.Match(
			`any(.status.releases[]?; .name == "%s" and .version == "%s")`,
			common.PlatformReleaseName, originalVersion,
		)),
		WithConsistentlyDuration(20*time.Second),
		WithConsistentlyPollingInterval(5*time.Second),
	)
	// While batch 20 is gated, the runlevel-31 KServe operator Deployment must
	// not advance to the new version. Gating defers runlevel 31 out of the
	// reconciler's desired set, so the declarative GC transiently removes the
	// existing Deployment during the gated upgrade and re-creates it once the
	// gate clears. Tolerate that absence: only a Deployment that is present AND
	// already carrying the new platform version proves gating failed to hold
	// back runlevel 31.
	t.Log("Verifying the runlevel-31 KServe operator Deployment does not advance to the new version while batch 20 is blocked")
	var kserveVersionAsserted bool
	tc.g.Consistently(func(g Gomega) {
		kserveDeployment := tc.FetchResource(
			WithMinimalObject(gvk.Deployment, kserveDeploymentNN),
		)
		if kserveDeployment == nil {
			return // absence while gated is acceptable
		}
		kserveVersionAsserted = true
		g.Expect(kserveDeployment).To(
			jq.Match(`.metadata.annotations."%s" != "%s"`, annotations.PlatformVersion, dagTestVersion),
			"KServe operator Deployment advanced to %s while runlevel 20 was still gated", dagTestVersion,
		)
	}).WithTimeout(20 * time.Second).WithPolling(5 * time.Second).Should(Succeed())
	if !kserveVersionAsserted {
		t.Log("KServe Deployment was absent for the entire gating window; version oracle did not fire — GC removed it before the check ran")
	}

	// Step 4: Remove quota and verify convergence at new version.
	t.Log("Removing quota to unblock deployments")
	tc.deleteDAGQuota()
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Deployment, workbenchesDeploymentNN),
		WithCondition(jq.Match(`(.status.readyReplicas // 0) > 0`)),
		WithEventuallyTimeout(15*time.Minute),
		WithEventuallyPollingInterval(15*time.Second),
	)
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Workbenches, workbenchesNN),
		WithCondition(jq.Match(
			`any(.status.releases[]?; .name == "%s" and .version == "%s")`,
			common.PlatformReleaseName, dagTestVersion,
		)),
		WithEventuallyTimeout(15*time.Minute),
		WithEventuallyPollingInterval(15*time.Second),
	)
	t.Log("Waiting for the runlevel-31 KServe operator Deployment to advance to the new version")
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Deployment, kserveDeploymentNN),
		WithCondition(jq.Match(`.metadata.annotations."%s" == "%s"`, annotations.PlatformVersion, dagTestVersion)),
		WithEventuallyTimeout(15*time.Minute),
		WithEventuallyPollingInterval(15*time.Second),
	)

	t.Log("Waiting for DAG convergence (ProvisioningProgress=True on Platform CR)")
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Platform, tc.PlatformNamespacedName),
		WithCondition(jq.Match(
			`any(.status.conditions[]; .type == "%s" and .status == "%s")`,
			status.ConditionTypeProvisioningProgress, metav1.ConditionTrue,
		)),
		WithEventuallyTimeout(15*time.Minute),
		WithEventuallyPollingInterval(15*time.Second),
	)

	t.Log("Verifying ModulesReady=True on Platform CR")
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Platform, tc.PlatformNamespacedName),
		WithCondition(jq.Match(
			`any(.status.conditions[]; .type == "%s" and .status == "%s")`,
			status.ConditionTypeModulesReady, metav1.ConditionTrue,
		)),
		WithEventuallyTimeout(2*time.Minute),
		WithEventuallyPollingInterval(10*time.Second),
	)

	t.Log("Verifying module CRs are Ready")
	for _, batch := range dagBatches {
		for _, comp := range batch.components {
			if !comp.internal {
				continue
			}
			if !expectsModuleCR(comp) {
				t.Logf("Skipping %s readiness: component is explicitly excluded from managed DAG tests", comp.name)
				continue
			}
			instanceName := tc.findFirstCRName(t, comp.gvk)
			require.NotEmpty(t, instanceName, "expected enabled production module %s CR after convergence", comp.gvk.Kind)
			t.Logf("Waiting for %s to have Ready=True", comp.name)
			tc.EnsureResourceExists(
				WithMinimalObject(comp.gvk, types.NamespacedName{Name: instanceName}),
				WithCondition(jq.Match(
					`any(.status.conditions[]; .type == "Ready" and .status == "True")`,
				)),
				WithEventuallyTimeout(2*time.Minute),
				WithEventuallyPollingInterval(10*time.Second),
				WithCustomErrorMsg("module %s should have Ready=True after convergence", comp.name),
			)
		}
	}
	tc.validateManagedModuleControllerDeployments(t)
	t.Log("DAG gating, controller deployment, and version handshake verified")
}

func (tc *DAGOrderingTestCtx) deleteDeploymentPods(t *testing.T, nn types.NamespacedName) {
	t.Helper()

	deployment := tc.EnsureResourceExists(WithMinimalObject(gvk.Deployment, nn))
	matchLabels, found, err := unstructured.NestedStringMap(deployment.Object, "spec", "selector", "matchLabels")
	require.NoError(t, err, "failed to read selector for %s", nn)
	require.True(t, found, "deployment %s has no matchLabels selector", nn)
	require.NotEmpty(t, matchLabels, "deployment %s has an empty matchLabels selector", nn)

	// The deletion wait lists pods via ListOptions, independently of DeleteAllOfOptions.
	tc.DeleteResources(
		WithMinimalObject(gvk.Pod, types.NamespacedName{}),
		WithNamespaceFilter(nn.Namespace),
		WithDeleteAllOfOptions(client.MatchingLabels(matchLabels)),
		WithListOptions(&client.ListOptions{
			Namespace:     nn.Namespace,
			LabelSelector: labels.SelectorFromSet(matchLabels),
		}),
		WithWaitForDeletion(true),
		WithEventuallyTimeout(2*time.Minute),
		WithEventuallyPollingInterval(5*time.Second),
	)
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Deployment, nn),
		WithCondition(jq.Match(`(.status.readyReplicas // 0) == 0`)),
		WithEventuallyTimeout(2*time.Minute),
		WithEventuallyPollingInterval(5*time.Second),
	)
}

func (tc *DAGOrderingTestCtx) startRunlevelGateWatch(t *testing.T, resourceVersion string) <-chan error {
	t.Helper()

	config, err := ctrlcfg.GetConfig()
	require.NoError(t, err, "failed to get Kubernetes config for Platform watch")
	dynamicClient, err := dynamic.NewForConfig(config)
	require.NoError(t, err, "failed to create client for Platform watch")

	ctx, cancel := context.WithCancel(tc.Context())
	t.Cleanup(cancel)

	options := metav1.ListOptions{
		FieldSelector:       fields.OneTermEqualSelector("metadata.name", tc.PlatformNamespacedName.Name).String(),
		ResourceVersion:     resourceVersion,
		AllowWatchBookmarks: true,
	}
	// Runlevel gating surfaces ProvisioningProgress=False with either
	// AwaitingReadinessReason (while within the runlevel timeout window) or
	// RunlevelTimeoutExceededReason (once the timeout elapses and gating
	// advances past the stuck batch). Accept both so the watch cannot miss a
	// gating event that happens to settle into the timeout-exceeded state.
	matcher := jq.Match(
		`any(.status.conditions[]; .type == "%s" and .status == "%s" and (.reason == "%s" or .reason == "%s"))`,
		status.ConditionTypeProvisioningProgress, metav1.ConditionFalse,
		status.AwaitingReadinessReason, status.RunlevelTimeoutExceededReason,
	)
	platforms := dynamicClient.Resource(gvk.Platform.GroupVersion().WithResource("platforms"))

	result := make(chan error, 1)
	go func() {
		// The watch is established inside the loop (stream starts nil) so that a
		// stale/compacted starting resourceVersion is recovered through the same
		// IsResourceExpired/IsGone path as a mid-stream expiry, rather than
		// failing the test outright. Watching from resourceVersion replays every
		// event since then, so establishing the watch here loses no gating event.
		var stream watch.Interface
		defer func() {
			if stream != nil {
				stream.Stop()
			}
		}()
		refreshPlatform := func() (bool, error) {
			current, getErr := platforms.Get(ctx, tc.PlatformNamespacedName.Name, metav1.GetOptions{})
			if getErr != nil {
				return false, fmt.Errorf("failed to get current Platform after watch expiry: %w", getErr)
			}
			matched, matchErr := matcher.Match(current)
			if matchErr != nil {
				return false, fmt.Errorf("failed to inspect current Platform conditions: %w", matchErr)
			}
			options.ResourceVersion = current.GetResourceVersion()
			return matched, nil
		}
		for ctx.Err() == nil {
			if stream == nil {
				var watchErr error
				stream, watchErr = platforms.Watch(ctx, options)
				if watchErr != nil {
					if !k8serr.IsResourceExpired(watchErr) && !k8serr.IsGone(watchErr) {
						result <- fmt.Errorf("failed to watch Platform from resource version %s: %w", options.ResourceVersion, watchErr)
						return
					}
					matched, refreshErr := refreshPlatform()
					if refreshErr != nil {
						result <- refreshErr
						return
					}
					if matched {
						result <- nil
						return
					}
					continue
				}
			}
			select {
			case <-ctx.Done():
				return
			case event, ok := <-stream.ResultChan():
				if !ok {
					stream.Stop()
					stream = nil
					continue
				}
				if event.Type == watch.Error {
					watchErr := k8serr.FromObject(event.Object)
					if !k8serr.IsResourceExpired(watchErr) && !k8serr.IsGone(watchErr) {
						result <- fmt.Errorf("Platform watch failed: %w", watchErr)
						return
					}
					matched, refreshErr := refreshPlatform()
					if refreshErr != nil {
						result <- refreshErr
						return
					}
					if matched {
						result <- nil
						return
					}
					stream.Stop()
					stream = nil
					continue
				}
				if event.Type == watch.Bookmark {
					bookmark, accessorErr := meta.Accessor(event.Object)
					if accessorErr != nil {
						result <- fmt.Errorf("failed to inspect Platform watch bookmark: %w", accessorErr)
						return
					}
					options.ResourceVersion = bookmark.GetResourceVersion()
					continue
				}
				platform, isPlatform := event.Object.(*unstructured.Unstructured)
				if !isPlatform {
					result <- fmt.Errorf("unexpected Platform watch object %T", event.Object)
					return
				}
				options.ResourceVersion = platform.GetResourceVersion()
				matched, matchErr := matcher.Match(platform)
				if matchErr != nil {
					result <- fmt.Errorf("failed to inspect Platform conditions: %w", matchErr)
					return
				}
				if matched {
					result <- nil
					return
				}
			}
		}
	}()
	return result
}

func (tc *DAGOrderingTestCtx) waitForRunlevelGate(t *testing.T, result <-chan error) {
	t.Helper()
	select {
	case err := <-result:
		require.NoError(t, err)
	case <-time.After(5 * time.Minute):
		t.Fatal("timed out waiting for Platform runlevel gate")
	case <-tc.Context().Done():
		t.Fatalf("timed out waiting for Platform runlevel gate: %v", tc.Context().Err())
	}
}

// ValidateComponentStability verifies that toggling one component's
// ManagementState does not cause unrelated higher-RL components to be
// recreated (RHOAIENG-73142). Starting from AllReady state, it records
// SparkOperator CR UID, sets KServe to Removed then back to Managed,
// and asserts SparkOperator CR UID is unchanged.
func (tc *DAGOrderingTestCtx) ValidateComponentStability(t *testing.T) {
	t.Helper()

	t.Log("Ensuring KServe and SparkOperator are Managed")
	tc.EventuallyResourcePatched(
		WithMinimalObject(gvk.DataScienceCluster, tc.DataScienceClusterNamespacedName),
		WithMutateFunc(testf.Mutate[*dscApi.DataScienceCluster](tc.Scheme(), func(dsc *dscApi.DataScienceCluster) error {
			componentEntryByName(componentApi.KserveComponentName).Enable(dsc)
			componentEntryByName(componentApi.SparkOperatorComponentName).Enable(dsc)
			return nil
		})),
	)

	sparkInstanceName := tc.GetInstanceName(gvk.SparkOperator)

	t.Log("Waiting for SparkOperator CR to exist and be Ready")
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.SparkOperator, types.NamespacedName{Name: sparkInstanceName}),
		WithCondition(jq.Match(
			`any(.status.conditions[]; .type == "Ready" and .status == "True")`,
		)),
		WithEventuallyTimeout(10*time.Minute),
		WithEventuallyPollingInterval(15*time.Second),
	)

	t.Log("Recording SparkOperator CR UID before toggle")
	sparkBefore := tc.FetchResource(
		WithMinimalObject(gvk.SparkOperator, types.NamespacedName{Name: sparkInstanceName}),
	)
	require.NotNil(t, sparkBefore, "SparkOperator CR should exist in AllReady state")
	uidBefore := sparkBefore.GetUID()
	require.NotEmpty(t, uidBefore, "SparkOperator CR should have a UID")

	t.Log("Setting KServe to Removed")
	tc.EventuallyResourcePatched(
		WithMinimalObject(gvk.DataScienceCluster, tc.DataScienceClusterNamespacedName),
		WithMutateFunc(testf.Mutate[*dscApi.DataScienceCluster](tc.Scheme(), func(dsc *dscApi.DataScienceCluster) error {
			componentEntryByName(componentApi.KserveComponentName).Disable(dsc)
			return nil
		})),
	)

	t.Log("Waiting for KServe CR to be deleted")
	tc.EnsureResourceGone(
		WithMinimalObject(gvk.Kserve, types.NamespacedName{Name: tc.GetInstanceName(gvk.Kserve)}),
		WithEventuallyTimeout(5*time.Minute),
		WithEventuallyPollingInterval(10*time.Second),
	)

	t.Log("Waiting for DSC to reflect KServe removal")
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.DataScienceCluster, tc.DataScienceClusterNamespacedName),
		WithCondition(jq.Match(
			`any(.status.conditions[]; .type == "KserveReady" and .status == "False" and .reason == "Removed")`,
		)),
		WithEventuallyTimeout(2*time.Minute),
		WithEventuallyPollingInterval(10*time.Second),
	)

	t.Log("Setting KServe back to Managed")
	tc.EventuallyResourcePatched(
		WithMinimalObject(gvk.DataScienceCluster, tc.DataScienceClusterNamespacedName),
		WithMutateFunc(testf.Mutate[*dscApi.DataScienceCluster](tc.Scheme(), func(dsc *dscApi.DataScienceCluster) error {
			componentEntryByName(componentApi.KserveComponentName).Enable(dsc)
			return nil
		})),
		WithCondition(jq.Match(
			`.status.components.kserve.managementState == "%s"`,
			string(operatorv1.Managed),
		)),
	)

	t.Log("Waiting for KServe CR to be recreated and Ready")
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Kserve, types.NamespacedName{Name: tc.GetInstanceName(gvk.Kserve)}),
		WithCondition(jq.Match(
			`any(.status.conditions[]; .type == "Ready" and .status == "True")`,
		)),
		WithEventuallyTimeout(10*time.Minute),
		WithEventuallyPollingInterval(15*time.Second),
	)

	t.Log("Verifying SparkOperator CR UID is unchanged")
	sparkAfter := tc.FetchResource(
		WithMinimalObject(gvk.SparkOperator, types.NamespacedName{Name: sparkInstanceName}),
	)
	require.NotNil(t, sparkAfter, "SparkOperator CR should still exist")
	require.Equal(t, uidBefore, sparkAfter.GetUID(),
		"SparkOperator CR was recreated (UID changed) — RHOAIENG-73142 regression")
	t.Log("SparkOperator CR UID stable across KServe toggle")
}

// ValidateDAGCleanup sets all components to Removed, waits for the DSC
// to reach Ready, and verifies that all component CRs are cleaned up
// with no orphans.
//
// NOTE: Reverse-batch cleanup ordering (ReverseBatches) is implemented
// in the modules controller path but not in the current mixed
// component/module environment where the DSC GC action deletes all
// stale component CRs in a single pass. Once the migration to modules
// is complete, this test should be extended to assert reverse-batch
// deletion ordering.
func (tc *DAGOrderingTestCtx) ValidateDAGCleanup(t *testing.T) {
	t.Helper()

	tc.setAllRemoved(t)

	t.Log("Verifying all component CRs are cleaned up (no orphans)")
	tc.ensureAllRemovedComponentsGone(t)
}

// ValidatePartialEnablement enables a subset of components spanning
// multiple batches and verifies that disabled components don't block
// the DAG. It also guards against RHOAIENG-93536, where quickly toggling a
// module's managementState Removed -> Managed -> Removed left its CR orphaned.
func (tc *DAGOrderingTestCtx) ValidatePartialEnablement(t *testing.T) {
	t.Helper()

	// Prior test (AdminAckGates) leaves all components Removed.

	t.Log("Enabling partial set: dashboard (batch 20), kserve (batch 31), AI Hub (batch 20)")
	tc.EventuallyResourcePatched(
		WithMinimalObject(gvk.DataScienceCluster, tc.DataScienceClusterNamespacedName),
		WithMutateFunc(testf.Mutate[*dscApi.DataScienceCluster](tc.Scheme(), func(dsc *dscApi.DataScienceCluster) error {
			componentEntryByName(componentApi.DashboardComponentName).Enable(dsc)
			componentEntryByName(componentApi.KserveComponentName).Enable(dsc)
			componentEntryByName(componentApi.AIHubModuleName).Enable(dsc)
			return nil
		})),
	)

	// Regression check (RHOAIENG-93536): flipping a module's managementState
	// Managed -> Removed again before it settles used to leave its CR (and
	// operator resources) orphaned forever.
	t.Log("Immediately disabling AI Hub again (fast Removed->Managed->Removed toggle)")
	tc.EventuallyResourcePatched(
		WithMinimalObject(gvk.DataScienceCluster, tc.DataScienceClusterNamespacedName),
		WithMutateFunc(testf.Mutate[*dscApi.DataScienceCluster](tc.Scheme(), func(dsc *dscApi.DataScienceCluster) error {
			componentEntryByName(componentApi.AIHubModuleName).Disable(dsc)
			return nil
		})),
	)

	t.Log("Verifying enabled component CRs are created")
	enabledGVKs := []schema.GroupVersionKind{gvk.Dashboard, gvk.Kserve}
	for _, g := range enabledGVKs {
		instanceName := tc.GetInstanceName(g)
		tc.EnsureResourceExists(
			WithMinimalObject(g, types.NamespacedName{Name: instanceName}),
			WithEventuallyTimeout(5*time.Minute),
			WithEventuallyPollingInterval(10*time.Second),
			WithCustomErrorMsg("Enabled component CR %s should exist", g.Kind),
		)
	}

	t.Log("Verifying disabled component CRs are not created")
	disabledGVKs := []schema.GroupVersionKind{
		gvk.Ray, gvk.FeastOperator, gvk.SparkOperator, gvk.TrustyAI, gvk.AIHub,
	}
	for _, g := range disabledGVKs {
		instanceName := tc.GetInstanceName(g)
		tc.EnsureResourceGone(
			WithMinimalObject(g, types.NamespacedName{Name: instanceName}),
			WithEventuallyTimeout(3*time.Minute),
			WithEventuallyPollingInterval(10*time.Second),
			WithCustomErrorMsg("Disabled component CR %s should not exist", g.Kind),
		)
	}

	t.Log("Cleaning up: setting all components to Removed")
	tc.setAllRemoved(t)
}

// ValidateInTreeGates verifies that gate entries compiled into the
// operator binary (from pkg/controller/gates/resources/gates.yaml)
// block provisioning and can be acknowledged. The test self-discovers
// in-tree entries for the current version and skips if none exist.
func (tc *DAGOrderingTestCtx) ValidateInTreeGates(t *testing.T) {
	t.Helper()

	operatorVersion := tc.getDeployedVersion(t)

	intreeGates, err := gates.LoadInTreeGates(operatorVersion)
	require.NoError(t, err, "Failed to load in-tree gates")

	if len(intreeGates) == 0 {
		t.Skipf("No in-tree gates for version %s, skipping", operatorVersion)
	}

	t.Logf("Found %d in-tree gate(s) for version %s", len(intreeGates), operatorVersion)

	// Suite-level setup (or prior test) leaves all components Removed.

	gateKeys := make([]string, 0, len(intreeGates))
	for k := range intreeGates {
		gateKeys = append(gateKeys, k)
		t.Logf("  gate: %s = %q", k, intreeGates[k])
	}

	tc.clearStaleAcks(t, gateKeys...)

	t.Log("Enabling dashboard and aigateway to trigger a reconcile (in-tree gates should be discovered)")
	tc.EventuallyResourcePatched(
		WithMinimalObject(gvk.DataScienceCluster, tc.DataScienceClusterNamespacedName),
		WithMutateFunc(testf.Mutate[*dscApi.DataScienceCluster](tc.Scheme(), func(dsc *dscApi.DataScienceCluster) error {
			componentEntryByName(componentApi.DashboardComponentName).Enable(dsc)
			componentEntryByName(componentApi.AIGatewayComponentName).Enable(dsc)
			return nil
		})),
	)

	t.Log("Waiting for ProvisioningProgress=False with reason AdminAckRequired")
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.DataScienceCluster, tc.DataScienceClusterNamespacedName),
		WithCondition(jq.Match(
			`any(.status.conditions[]; .type == "%s" and .status == "%s" and .reason == "%s")`,
			status.ConditionTypeProvisioningProgress, metav1.ConditionFalse, status.AdminAckRequiredReason,
		)),
		WithEventuallyTimeout(3*time.Minute),
		WithEventuallyPollingInterval(10*time.Second),
	)
	t.Log("Confirmed: provisioning blocked by in-tree gates (components and modules)")

	t.Log("Verifying gate descriptions were written to odh-upgrade-acks")
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.ConfigMap, types.NamespacedName{
			Namespace: tc.OperatorNamespace,
			Name:      gates.AcksConfigMap,
		}),
		WithCondition(jq.Match(`.data["%s"] != null and .data["%s"] != "true"`, gateKeys[0], gateKeys[0])),
		WithEventuallyTimeout(30*time.Second),
		WithEventuallyPollingInterval(5*time.Second),
	)
	t.Log("Confirmed: in-tree gate descriptions present in odh-upgrade-acks ConfigMap")

	t.Log("Acknowledging all in-tree gates")
	for _, key := range gateKeys {
		tc.patchAcksConfigMap(t, key, "true")
	}

	t.Log("Waiting for provisioning to resume")
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.DataScienceCluster, tc.DataScienceClusterNamespacedName),
		WithCondition(jq.Match(
			`any(.status.conditions[]; .type == "%s" and .reason != "%s")`,
			status.ConditionTypeProvisioningProgress, status.AdminAckRequiredReason,
		)),
		WithEventuallyTimeout(5*time.Minute),
		WithEventuallyPollingInterval(10*time.Second),
	)
	t.Log("Confirmed: provisioning resumed after in-tree gates acknowledged")

	t.Log("Cleaning up: setting all components to Removed")
	tc.setAllRemoved(t)
}

// ValidateAdminAckGates creates labeled source ConfigMaps (simulating
// gate declarations from component/module charts), enables a component,
// and verifies that the operator discovers them, writes descriptions
// to odh-upgrade-acks, and blocks provisioning with AdminAckRequired.
// It then partially acks (verifying blocking continues) and fully acks
// (verifying provisioning resumes).
func (tc *DAGOrderingTestCtx) ValidateAdminAckGates(t *testing.T) {
	t.Helper()

	// Prior test (InTreeGates) leaves all components Removed.

	operatorVersion := tc.getDeployedVersion(t)
	gateKey1 := "ack-" + operatorVersion + "-e2e-api-change"
	gateKey2 := "ack-" + operatorVersion + "-e2e-storage-migration"

	tc.clearStaleAcks(t, gateKey1, gateKey2)

	t.Log("Creating labeled gate source ConfigMaps (simulating component/module chart output)")

	source1 := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "e2e-gate-source-1",
			Namespace: tc.OperatorNamespace,
			Labels:    map[string]string{gates.UpgradeGateLabel: "true"},
		},
		Data: map[string]string{
			gateKey1: "API change: review migration guide before proceeding",
		},
	}
	source2 := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "e2e-gate-source-2",
			Namespace: tc.OperatorNamespace,
			Labels:    map[string]string{gates.UpgradeGateLabel: "true"},
		},
		Data: map[string]string{
			gateKey2: "Storage migration: back up data before proceeding",
		},
	}

	tc.EventuallyResourceCreatedOrUpdated(WithObjectToCreate(source1))
	tc.EventuallyResourceCreatedOrUpdated(WithObjectToCreate(source2))

	defer tc.deleteGateSourceCMs(t, "e2e-gate-source-1", "e2e-gate-source-2")

	t.Log("Enabling dashboard and aigateway to trigger a reconcile")
	tc.EventuallyResourcePatched(
		WithMinimalObject(gvk.DataScienceCluster, tc.DataScienceClusterNamespacedName),
		WithMutateFunc(testf.Mutate[*dscApi.DataScienceCluster](tc.Scheme(), func(dsc *dscApi.DataScienceCluster) error {
			componentEntryByName(componentApi.DashboardComponentName).Enable(dsc)
			componentEntryByName(componentApi.AIGatewayComponentName).Enable(dsc)
			return nil
		})),
	)

	t.Log("Waiting for ProvisioningProgress=False with reason AdminAckRequired on Platform CR")
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Platform, tc.PlatformNamespacedName),
		WithCondition(jq.Match(
			`any(.status.conditions[]; .type == "%s" and .status == "%s" and .reason == "%s")`,
			status.ConditionTypeProvisioningProgress, metav1.ConditionFalse, status.AdminAckRequiredReason,
		)),
		WithEventuallyTimeout(3*time.Minute),
		WithEventuallyPollingInterval(10*time.Second),
	)
	t.Log("Confirmed: provisioning blocked by two unacknowledged gates")

	t.Logf("Acknowledging only the first gate: %s", gateKey1)
	tc.patchAcksConfigMap(t, gateKey1, "true")

	t.Log("Verifying provisioning remains blocked (second gate still unacknowledged)")
	tc.EnsureResourceExistsConsistently(
		WithMinimalObject(gvk.Platform, tc.PlatformNamespacedName),
		WithCondition(jq.Match(
			`any(.status.conditions[]; .type == "%s" and .status == "%s" and .reason == "%s")`,
			status.ConditionTypeProvisioningProgress, metav1.ConditionFalse, status.AdminAckRequiredReason,
		)),
		WithConsistentlyDuration(20*time.Second),
		WithConsistentlyPollingInterval(5*time.Second),
	)
	t.Log("Confirmed: still blocked with one gate remaining")

	t.Logf("Acknowledging second gate: %s", gateKey2)
	tc.patchAcksConfigMap(t, gateKey2, "true")

	t.Log("Waiting for provisioning to resume (all gates acknowledged)")
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Platform, tc.PlatformNamespacedName),
		WithCondition(jq.Match(
			`any(.status.conditions[]; .type == "%s" and .reason != "%s")`,
			status.ConditionTypeProvisioningProgress, status.AdminAckRequiredReason,
		)),
		WithEventuallyTimeout(5*time.Minute),
		WithEventuallyPollingInterval(10*time.Second),
	)
	t.Log("Confirmed: provisioning resumed after all gates acknowledged")

	t.Log("Cleaning up: setting all components to Removed")
	tc.setAllRemoved(t)
}

func (tc *DAGOrderingTestCtx) clearStaleAcks(t *testing.T, keys ...string) {
	t.Helper()

	t.Logf("Clearing stale acks for keys %v (if present)", keys)
	tc.EventuallyResourcePatched(
		WithMinimalObject(gvk.ConfigMap, types.NamespacedName{
			Namespace: tc.OperatorNamespace,
			Name:      gates.AcksConfigMap,
		}),
		WithMutateFunc(func(obj *unstructured.Unstructured) error {
			data, _, _ := unstructured.NestedStringMap(obj.Object, "data")
			if data != nil {
				for _, k := range keys {
					delete(data, k)
				}
			}
			return unstructured.SetNestedStringMap(obj.Object, data, "data")
		}),
	)
}

func (tc *DAGOrderingTestCtx) patchAcksConfigMap(t *testing.T, key, value string) {
	t.Helper()

	tc.EventuallyResourcePatched(
		WithMinimalObject(gvk.ConfigMap, types.NamespacedName{
			Namespace: tc.OperatorNamespace,
			Name:      gates.AcksConfigMap,
		}),
		WithMutateFunc(func(obj *unstructured.Unstructured) error {
			return unstructured.SetNestedField(obj.Object, value, "data", key)
		}),
	)
}

func (tc *DAGOrderingTestCtx) deleteGateSourceCMs(t *testing.T, names ...string) {
	t.Helper()

	for _, name := range names {
		t.Logf("Removing gate source ConfigMap %s (if present)", name)
		tc.DeleteResource(
			WithMinimalObject(gvk.ConfigMap, types.NamespacedName{
				Namespace: tc.OperatorNamespace,
				Name:      name,
			}),
			WithIgnoreNotFound(true),
			WithWaitForDeletion(true),
		)
	}
}

// --- helpers ---

func allComponentsManagedMutation(dsc *dscApi.DataScienceCluster) error {
	for _, batch := range dagBatches {
		for _, component := range batch.components {
			switch {
			case component.Enable == nil:
				continue
			case slices.Contains(dscComponentsExcludedFromManagedDAGTests, component.name):
				continue
			default:
				component.Enable(dsc)
			}
		}
	}
	return nil
}

func allComponentsRemovedMutation(dsc *dscApi.DataScienceCluster) error {
	for _, batch := range dagBatches {
		for _, component := range batch.components {
			if component.Disable != nil {
				component.Disable(dsc)
			}
		}
	}
	return nil
}

func expectsModuleCR(component componentEntry) bool {
	return !slices.Contains(dscComponentsExcludedFromManagedDAGTests, component.name)
}

func componentEntryByName(name string) componentEntry {
	for _, batch := range dagBatches {
		for _, component := range batch.components {
			if component.name == name {
				return component
			}
		}
	}
	panic(fmt.Sprintf("component %q not found in DAG test entries", name))
}

// setDSCIMonitoringState patches the DSCI to set monitoring management state.
func (tc *DAGOrderingTestCtx) setDSCIMonitoringState(t *testing.T, state operatorv1.ManagementState) {
	t.Helper()
	tc.EventuallyResourcePatched(
		WithMinimalObject(gvk.DSCInitialization, tc.DSCInitializationNamespacedName),
		WithMutateFunc(func(obj *unstructured.Unstructured) error {
			return unstructured.SetNestedField(obj.Object, string(state), "spec", "monitoring", "managementState")
		}),
	)
}

// waitForMonitoringReady waits for the Monitoring CR after DSCI enablement.
// DSC ModulesReady does not include ConfigFromDSCI modules, so the shared
// DSC wait is not enough before the upgrade starts. After convergence the
// generic internal-module loop covers Ready=True.
func (tc *DAGOrderingTestCtx) waitForMonitoringReady(t *testing.T) {
	t.Helper()

	t.Log("Waiting for Monitoring CR Ready=True")
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Monitoring, types.NamespacedName{Name: serviceApi.MonitoringInstanceName}),
		WithCondition(jq.Match(`any(.status.conditions[]; .type == "Ready" and .status == "True")`)),
		WithEventuallyTimeout(15*time.Minute),
		WithEventuallyPollingInterval(15*time.Second),
		WithCustomErrorMsg("Monitoring CR %s should exist and have Ready=True", serviceApi.MonitoringInstanceName),
	)

	t.Log("Waiting for DSCI MonitoringReady=True")
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.DSCInitialization, tc.DSCInitializationNamespacedName),
		WithCondition(jq.Match(
			`any(.status.conditions[]; .type == "%s" and .status == "%s")`,
			status.ConditionMonitoringReady, metav1.ConditionTrue,
		)),
		WithEventuallyTimeout(5*time.Minute),
		WithEventuallyPollingInterval(10*time.Second),
		WithCustomErrorMsg("DSCI should have MonitoringReady=True when monitoring is Managed"),
	)
}

// setAllRemoved is a reusable helper that sets all components to Removed,
// waits for Ready=True, and verifies all component CRs are deleted.
func (tc *DAGOrderingTestCtx) setAllRemoved(t *testing.T) {
	t.Helper()

	tc.setDSCIMonitoringState(t, operatorv1.Removed)

	tc.EventuallyResourcePatched(
		WithMinimalObject(gvk.DataScienceCluster, tc.DataScienceClusterNamespacedName),
		WithMutateFunc(testf.Mutate[*dscApi.DataScienceCluster](tc.Scheme(), allComponentsRemovedMutation)),
	)

	tc.EnsureResourceExists(
		WithMinimalObject(gvk.DataScienceCluster, tc.DataScienceClusterNamespacedName),
		WithCondition(jq.Match(
			`any(.status.conditions[]; .type == "%s" and .status == "%s")`,
			status.ConditionTypeReady, metav1.ConditionTrue,
		)),
		WithEventuallyTimeout(10*time.Minute),
		WithEventuallyPollingInterval(15*time.Second),
	)

	tc.ensureAllRemovedComponentsGone(t)
}

// ensureAllRemovedComponentsGone verifies that every componentEntry actually
// driven to Removed has its CR deleted. Monitoring is removed via the DSCI
// (setDSCIMonitoringState), not the DSC spec.components fields below, so it
// is checked explicitly. Kueue is set to Removed during cleanup even though
// its validation webhook prevents enabling it in the all-managed scenario.
func (tc *DAGOrderingTestCtx) ensureAllRemovedComponentsGone(t *testing.T) {
	t.Helper()

	for _, batch := range dagBatches {
		for _, comp := range batch.components {
			removed := comp.dsciConfigured || comp.Disable != nil
			if !removed {
				t.Logf("Skipping gone-check for %s: not meant to be Removed", comp.name)
				continue
			}

			instanceName := tc.GetInstanceName(comp.gvk)
			tc.EnsureResourceGone(
				WithMinimalObject(comp.gvk, types.NamespacedName{Name: instanceName}),
				WithEventuallyTimeout(5*time.Minute),
				WithEventuallyPollingInterval(10*time.Second),
			)
		}
	}
}

func (tc *DAGOrderingTestCtx) createDAGQuota() {
	quota := &corev1.ResourceQuota{
		TypeMeta: metav1.TypeMeta{
			APIVersion: gvk.ResourceQuota.Version,
			Kind:       gvk.ResourceQuota.Kind,
		},
		ObjectMeta: metav1.ObjectMeta{
			Name:      dagQuotaName,
			Namespace: tc.AppsNamespace,
		},
		Spec: corev1.ResourceQuotaSpec{
			Hard: corev1.ResourceList{
				corev1.ResourcePods: resource.MustParse("0"),
			},
		},
	}

	tc.EventuallyResourceCreated(WithObjectToCreate(quota))

	tc.EnsureResourceExists(
		WithMinimalObject(gvk.ResourceQuota, types.NamespacedName{
			Namespace: tc.AppsNamespace,
			Name:      dagQuotaName,
		}),
		WithCondition(jq.Match(`.status.hard != null`)),
		WithEventuallyTimeout(tc.TestTimeouts.mediumEventuallyTimeout),
	)
}

// getDeployedVersion reads the operator release version from the DSC
// status on the cluster. This avoids relying on cluster.GetRelease()
// which returns 0.0.0 when CI=true short-circuits version detection
// in the e2e test binary.
func (tc *DAGOrderingTestCtx) getDeployedVersion(t *testing.T) string {
	t.Helper()

	dsc := tc.FetchResource(
		WithMinimalObject(gvk.DataScienceCluster, tc.DataScienceClusterNamespacedName),
	)
	require.NotNil(t, dsc, "DSC must exist to read deployed version")

	ver, _, _ := unstructured.NestedString(dsc.Object, "status", "release", "version")
	require.NotEmpty(t, ver, "DSC .status.release.version must be populated")

	t.Logf("Using deployed operator version from DSC status: %s", ver)

	return ver
}

func (tc *DAGOrderingTestCtx) deleteDAGQuota() {
	tc.DeleteResource(
		WithMinimalObject(
			gvk.ResourceQuota,
			types.NamespacedName{Namespace: tc.AppsNamespace, Name: dagQuotaName},
		),
		WithIgnoreNotFound(true),
		WithWaitForDeletion(true),
	)
}

type operatorEnvSnapshot struct {
	values  []corev1.EnvVar
	missing []string
}

type operatorEnvPatchResult struct {
	found   bool
	changed bool
}

func (tc *DAGOrderingTestCtx) snapshotOperatorEnvVars(t *testing.T, names ...string) operatorEnvSnapshot {
	t.Helper()

	wanted := make(map[string]struct{}, len(names))
	for _, name := range names {
		wanted[name] = struct{}{}
	}

	var current []corev1.EnvVar
	if sub := tc.findSubscription(t); sub != nil && sub.Spec.Config != nil {
		current = sub.Spec.Config.Env
	} else {
		deployment := tc.FetchResource(WithMinimalObject(gvk.Deployment, tc.operatorDeploymentNN()))
		containers, found, err := unstructured.NestedSlice(deployment.Object, "spec", "template", "spec", "containers")
		require.NoError(t, err)
		require.True(t, found)
		require.NotEmpty(t, containers)
		containerMap, ok := containers[0].(map[string]any)
		require.True(t, ok)
		var container corev1.Container
		require.NoError(t, runtime.DefaultUnstructuredConverter.FromUnstructured(containerMap, &container))
		current = container.Env
	}

	snapshot := operatorEnvSnapshot{}
	for _, env := range current {
		if _, found := wanted[env.Name]; !found {
			continue
		}
		snapshot.values = append(snapshot.values, env)
		delete(wanted, env.Name)
	}
	for _, name := range names {
		if _, found := wanted[name]; found {
			snapshot.missing = append(snapshot.missing, name)
		}
	}
	return snapshot
}

func (tc *DAGOrderingTestCtx) restoreOperatorEnvVars(t *testing.T, snapshot operatorEnvSnapshot) {
	t.Helper()

	generation := tc.operatorDeploymentGeneration(t)
	var changed bool
	if sub := tc.findSubscription(t); sub != nil {
		if sub.Spec.Config == nil {
			sub.Spec.Config = &ofapi.SubscriptionConfig{}
		}
		before := slices.Clone(sub.Spec.Config.Env)
		names := append(envVarNames(snapshot.values), snapshot.missing...)
		sub.Spec.Config.Env = slices.DeleteFunc(sub.Spec.Config.Env, func(env corev1.EnvVar) bool {
			return slices.Contains(names, env.Name)
		})
		sub.Spec.Config.Env = append(sub.Spec.Config.Env, snapshot.values...)
		changed = !reflect.DeepEqual(before, sub.Spec.Config.Env)
		if changed {
			require.NoError(t, tc.Client().Update(tc.Context(), sub), "Failed to restore Subscription %s environment", sub.Name)
		}
	} else {
		changed = tc.patchDeploymentEnvVars(t, snapshot.values, snapshot.missing)
	}

	tc.waitForOperatorReady(t, generation, changed)
}

// setOperatorEnvVars sets environment variables on the operator, triggering
// a single pod restart. For OLM installs it patches the CSV (OLM propagates to
// the Deployment). For non-OLM installs it patches the Deployment directly.
func (tc *DAGOrderingTestCtx) setOperatorEnvVars(t *testing.T, envs ...corev1.EnvVar) {
	t.Helper()

	generation := tc.operatorDeploymentGeneration(t)
	result := tc.patchSubscriptionEnvVars(t, envs)
	if result.found {
		t.Logf("Patched Subscription to set env vars: %v", envVarNames(envs))
	} else {
		t.Logf("No OLM Subscription found, patching Deployment directly")
		result.changed = tc.patchDeploymentEnvVars(t, envs, nil)
	}

	tc.waitForOperatorReady(t, generation, result.changed)
}

// removeOperatorEnvVars removes environment variables from the operator
// and waits for the pod to restart.
func (tc *DAGOrderingTestCtx) removeOperatorEnvVars(t *testing.T, envNames ...string) {
	t.Helper()

	generation := tc.operatorDeploymentGeneration(t)
	result := tc.patchSubscriptionEnvVarRemovals(t, envNames)
	if result.found {
		t.Logf("Patched Subscription to remove env vars: %v", envNames)
	} else {
		t.Logf("No OLM Subscription found, patching Deployment directly")
		result.changed = tc.patchDeploymentEnvVars(t, nil, envNames)
	}

	tc.waitForOperatorReady(t, generation, result.changed)
}

// patchSubscriptionEnvVars patches the operator Subscription to set env vars
// via spec.config.env. OLM propagates this to the CSV and Deployment.
// Returns false if no Subscription is found (non-OLM install).
func (tc *DAGOrderingTestCtx) patchSubscriptionEnvVars(t *testing.T, envs []corev1.EnvVar) operatorEnvPatchResult {
	t.Helper()

	sub := tc.findSubscription(t)
	if sub == nil {
		return operatorEnvPatchResult{}
	}

	if sub.Spec.Config == nil {
		sub.Spec.Config = &ofapi.SubscriptionConfig{}
	}
	before := slices.Clone(sub.Spec.Config.Env)

	for _, env := range envs {
		sub.Spec.Config.Env = slices.DeleteFunc(sub.Spec.Config.Env, func(e corev1.EnvVar) bool {
			return e.Name == env.Name
		})
		sub.Spec.Config.Env = append(sub.Spec.Config.Env, env)
	}

	changed := !reflect.DeepEqual(before, sub.Spec.Config.Env)
	if changed {
		err := tc.Client().Update(tc.Context(), sub)
		require.NoError(t, err, "Failed to update Subscription %s", sub.Name)
	}

	return operatorEnvPatchResult{found: true, changed: changed}
}

// patchSubscriptionEnvVarRemovals patches the operator Subscription to remove
// env vars. Returns false if no Subscription is found (non-OLM install).
func (tc *DAGOrderingTestCtx) patchSubscriptionEnvVarRemovals(t *testing.T, envNames []string) operatorEnvPatchResult {
	t.Helper()

	sub := tc.findSubscription(t)
	if sub == nil {
		return operatorEnvPatchResult{}
	}

	if sub.Spec.Config == nil {
		return operatorEnvPatchResult{found: true}
	}
	before := slices.Clone(sub.Spec.Config.Env)

	for _, name := range envNames {
		sub.Spec.Config.Env = slices.DeleteFunc(sub.Spec.Config.Env, func(e corev1.EnvVar) bool {
			return e.Name == name
		})
	}

	changed := !reflect.DeepEqual(before, sub.Spec.Config.Env)
	if changed {
		err := tc.Client().Update(tc.Context(), sub)
		require.NoError(t, err, "Failed to update Subscription %s", sub.Name)
	}

	return operatorEnvPatchResult{found: true, changed: changed}
}

// findFirstCRName lists CRs of the given GVK and returns the name of the first one.
// Returns empty string if none exist.
func (tc *DAGOrderingTestCtx) findFirstCRName(t *testing.T, gvk schema.GroupVersionKind) string {
	t.Helper()

	list := &unstructured.UnstructuredList{}
	list.SetGroupVersionKind(gvk.GroupVersion().WithKind(gvk.Kind + "List"))

	if err := tc.Client().List(tc.Context(), list); err != nil {
		if meta.IsNoMatchError(err) {
			t.Logf("CRD for %s not found, skipping", gvk.Kind)
			return ""
		}
		require.NoError(t, err, "failed to list %s CRs", gvk.Kind)
	}

	if len(list.Items) == 0 {
		return ""
	}

	return list.Items[0].GetName()
}

// findSubscription returns the operator Subscription, or nil if not found.
func (tc *DAGOrderingTestCtx) findSubscription(t *testing.T) *ofapi.Subscription {
	t.Helper()

	subList := &ofapi.SubscriptionList{}
	err := tc.Client().List(tc.Context(), subList, client.InNamespace(tc.OperatorNamespace))
	if err != nil {
		if k8serr.IsNotFound(err) || meta.IsNoMatchError(err) {
			return nil
		}
		require.NoError(t, err, "failed to list Subscriptions")
	}

	// Match on the package (spec.name) as well as the object name: the
	// Subscription is conventionally named "opendatahub"/"rhods", but some
	// installs use a different object name (e.g. "rhoai-operator-dev") while
	// the package stays "rhods-operator"/"opendatahub-operator". Matching only
	// the object name there would miss the Subscription and silently fall back
	// to patching the Deployment directly, which OLM owns and immediately
	// reverts — making env-var mutations a no-op.
	matches := func(s string) bool {
		return strings.Contains(s, "opendatahub") || strings.Contains(s, "rhods")
	}
	subIdx := slices.IndexFunc(subList.Items, func(sub ofapi.Subscription) bool {
		return matches(sub.Name) || matches(sub.Spec.Package)
	})
	if subIdx == -1 {
		return nil
	}

	return &subList.Items[subIdx]
}

// patchDeploymentEnvVars patches the operator Deployment to add/remove env vars
// in a single mutation. toSet are added/updated, toRemove are removed by name.
func (tc *DAGOrderingTestCtx) patchDeploymentEnvVars(t *testing.T, toSet []corev1.EnvVar, toRemove []string) bool {
	t.Helper()

	removeSet := make(map[string]bool, len(toRemove))
	for _, name := range toRemove {
		removeSet[name] = true
	}
	for _, env := range toSet {
		removeSet[env.Name] = true
	}

	changed := false
	tc.EventuallyResourcePatched(
		WithMinimalObject(gvk.Deployment, tc.operatorDeploymentNN()),
		WithMutateFunc(func(obj *unstructured.Unstructured) error {
			containers, _, _ := unstructured.NestedSlice(obj.Object, "spec", "template", "spec", "containers")
			if len(containers) == 0 {
				return errors.New("operator Deployment has no containers")
			}
			container, ok := containers[0].(map[string]any)
			if !ok {
				return errors.New("first container is not a map[string]any")
			}
			env, _ := container["env"].([]any)
			filtered, err := mergeDeploymentEnvVars(env, toSet, removeSet)
			if err != nil {
				return err
			}
			changed = !reflect.DeepEqual(env, filtered)

			container["env"] = filtered
			containers[0] = container
			return unstructured.SetNestedSlice(obj.Object, containers, "spec", "template", "spec", "containers")
		}),
	)
	return changed
}

func mergeDeploymentEnvVars(existing []any, toSet []corev1.EnvVar, removeSet map[string]bool) ([]any, error) {
	filtered := make([]any, 0, len(existing)+len(toSet))
	for _, env := range existing {
		if entry, ok := env.(map[string]any); ok {
			if name, _ := entry["name"].(string); removeSet[name] {
				continue
			}
		}
		filtered = append(filtered, env)
	}

	for _, env := range toSet {
		value, err := runtime.DefaultUnstructuredConverter.ToUnstructured(&env)
		if err != nil {
			return nil, fmt.Errorf("convert environment variable %q to unstructured: %w", env.Name, err)
		}
		filtered = append(filtered, value)
	}

	return filtered, nil
}

func envVarNames(envs []corev1.EnvVar) []string {
	names := make([]string, 0, len(envs))
	for _, e := range envs {
		names = append(names, e.Name)
	}
	return names
}

func (tc *DAGOrderingTestCtx) operatorDeploymentGeneration(t *testing.T) int64 {
	t.Helper()
	return tc.EnsureResourceExists(
		WithMinimalObject(gvk.Deployment, tc.operatorDeploymentNN()),
	).GetGeneration()
}

// waitForOperatorReady waits for the operator deployment rollout triggered by
// an environment change. Idempotent patches only require the current rollout.
func (tc *DAGOrderingTestCtx) waitForOperatorReady(t *testing.T, previousGeneration int64, changed bool) {
	t.Helper()

	minimumGeneration := previousGeneration
	if changed {
		minimumGeneration++
	}
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.Deployment, tc.operatorDeploymentNN()),
		WithCondition(jq.Match(
			`.metadata.generation >= %d and `+
				`.status.observedGeneration >= .metadata.generation and `+
				`.status.readyReplicas == .status.replicas and `+
				`.status.updatedReplicas == .status.replicas`,
			minimumGeneration,
		)),
		WithEventuallyTimeout(5*time.Minute),
		WithEventuallyPollingInterval(10*time.Second),
	)
}

func (tc *DAGOrderingTestCtx) validateManagedModuleControllerDeployments(t *testing.T) {
	t.Helper()
	platform := tc.FetchResource(WithMinimalObject(gvk.Platform, tc.PlatformNamespacedName))
	require.NotNil(t, platform, "Platform must exist before validating managed module controller Deployments")

	for _, registration := range modulebuiltin.Registrations() {
		handler := registration.Handler
		state, _, err := unstructured.NestedString(platform.Object, "spec", "modules", handler.GetName(), "managementState")
		require.NoError(t, err, "read %s management state", handler.GetName())
		if state != string(operatorv1.Managed) {
			continue
		}

		deploymentName := handler.GetName()
		if named, ok := handler.(modulecontroller.DeploymentNamer); ok && named.GetDeploymentName() != "" {
			deploymentName = named.GetDeploymentName()
		}
		tc.EnsureResourceExists(
			WithMinimalObject(gvk.Deployment, types.NamespacedName{Namespace: tc.AppsNamespace, Name: deploymentName}),
			WithEventuallyTimeout(5*time.Minute),
			WithCondition(jq.Match(`.status.availableReplicas >= 1`)),
			WithCustomErrorMsg("managed module %s controller Deployment %s should be available", handler.GetName(), deploymentName),
		)
	}
}

func (tc *DAGOrderingTestCtx) operatorDeploymentName() string {
	if cluster.GetRelease().Name == cluster.SelfManagedRhoai {
		return controllerDeploymentRhoai
	}
	return controllerDeploymentODH
}

type dagFailureEvidence struct {
	Module                 string `json:"module,omitempty"`
	PossibleModuleFailure  bool   `json:"possibleModuleFailure,omitempty"`
	Domain                 string `json:"domain"`
	Stage                  string `json:"stage,omitempty"`
	LastSuccessfulBoundary string `json:"lastSuccessfulBoundary,omitempty"`
	Message                string `json:"message,omitempty"`
}

type dagFailureEvidenceReport struct {
	Failures []dagFailureEvidence `json:"failures"`
}

func writeDAGClassificationReport(t *testing.T, tc *DAGOrderingTestCtx) {
	t.Helper()
	path := os.Getenv("E2E_DAG_REPORT_PATH")
	classification := lastClassification.Load()
	if path == "" || classification == nil {
		return
	}

	domain := "unknown"
	module := ""
	stage := "diagnostics"
	boundary := "cluster diagnostics collected"
	message := fmt.Sprintf(
		"%s: %s (code=%d confidence=%s)",
		classification.Subcategory,
		strings.Join(classification.Evidence, "; "),
		classification.ErrorCode,
		classification.Confidence,
	)

	if classification.Category == "infrastructure" {
		domain = "test-infrastructure"
	}
	possibleModule := firstUnhealthyManagedModule(tc)

	if classification.Subcategory == "image-pull" {
		attribution := moduleWithImagePullFailure(tc, classification.Evidence)
		module = attribution.module
		if module != "" {
			stage = "deployment"
			boundary = "platform applied rendered module Deployment"
			if attribution.invalidImage {
				domain = "module-configuration"
			}
		}
	}

	if shouldApplyTentativeModuleAttribution(classification.Category, possibleModule.module) {
		module = possibleModule.module
		domain = "module-configuration"
		stage = possibleModule.stage
		boundary = possibleModule.boundary
		message += fmt.Sprintf("; tentative module attribution: %s", possibleModule.message)
	}

	report := dagFailureEvidenceReport{Failures: []dagFailureEvidence{{
		Module:                 module,
		Domain:                 domain,
		Stage:                  stage,
		LastSuccessfulBoundary: boundary,
		PossibleModuleFailure:  shouldApplyTentativeModuleAttribution(classification.Category, possibleModule.module),
		Message:                message,
	}}}
	data, err := json.MarshalIndent(report, "", "  ")
	require.NoError(t, err, "marshal classified DAG failure report")
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o750), "create DAG report directory")                //nolint:gosec
	require.NoError(t, os.WriteFile(path, append(data, '\n'), 0o600), "write classified DAG failure report") //nolint:gosec
	tc.dagClassificationReportWritten = true
	t.Logf("Wrote classified DAG failure report to %s", path)
}

func captureDAGClassificationReport(t *testing.T, tc *DAGOrderingTestCtx) {
	t.Helper()
	if !shouldWriteDAGClassificationReport(t.Failed(), tc.dagClassificationReportWritten) {
		return
	}

	runDiagnosticsAndClassify("DAG Ordering E2E Tests")
	writeDAGClassificationReport(t, tc)
}

func finalizeDAGClassificationReport(t *testing.T, tc *DAGOrderingTestCtx) {
	t.Helper()
	if shouldPreserveDAGClassificationReport(
		tc.dagClassificationReportWritten,
		tc.dagUnattributedFailure,
		tc.dagLaterStagesSucceeded,
		tc.dagCleanupSucceeded,
	) {
		return
	}
	if !tc.dagClassificationReportWritten {
		return
	}

	path := os.Getenv("E2E_DAG_REPORT_PATH")
	if path == "" {
		return
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) { //nolint:gosec // Path is explicitly configured by the e2e harness.
		t.Errorf("invalidate DAG classification report after incomplete finalization: %v", err)
		return
	}
	tc.dagClassificationReportWritten = false
	t.Logf("Invalidated DAG classification report because later stages or cleanup failed: %s", path)
}

func shouldWriteDAGClassificationReport(failed, reportWritten bool) bool {
	return failed && !reportWritten
}

func shouldPreserveDAGClassificationReport(reportWritten, unattributedFailure, laterStagesSucceeded, cleanupSucceeded bool) bool {
	return reportWritten && !unattributedFailure && laterStagesSucceeded && cleanupSucceeded
}

func shouldApplyTentativeModuleAttribution(category, module string) bool {
	return module != "" && category != "infrastructure"
}

type moduleHealth int

const (
	moduleHealthUnknown moduleHealth = iota
	moduleHealthHealthy
	moduleHealthUnhealthy
)

type managedModuleHealth struct {
	name     string
	runlevel int
	health   moduleHealth
	stage    string
	message  string
}

type moduleFailureCandidate struct {
	module   string
	stage    string
	boundary string
	message  string
}

func moduleHealthFromList(err error, items []unstructured.Unstructured) moduleHealth {
	return moduleInstallationHealth(err, items, nil, nil, "").health
}

func moduleInstallationHealth(
	moduleListErr error,
	moduleCRs []unstructured.Unstructured,
	deploymentErr error,
	deployment *unstructured.Unstructured,
	expectedPlatformVersion string,
) managedModuleHealth {
	switch {
	case moduleListErr != nil && (meta.IsNoMatchError(moduleListErr) || k8serr.IsNotFound(moduleListErr)):
		return managedModuleHealth{
			health:  moduleHealthUnhealthy,
			stage:   "crd-establishment",
			message: "module CRD is missing or not established",
		}
	case moduleListErr != nil:
		return managedModuleHealth{health: moduleHealthUnknown, stage: "diagnostics", message: "module CR API could not be queried"}
	case len(moduleCRs) == 0:
		return managedModuleHealth{health: moduleHealthUnknown, stage: "module-cr-creation", message: "module CRD exists but module CR is missing"}
	case len(moduleCRs) > 1:
		return managedModuleHealth{health: moduleHealthUnknown, stage: "module-cr-creation", message: "multiple singleton module CRs exist"}
	case deploymentErr != nil && k8serr.IsNotFound(deploymentErr):
		return managedModuleHealth{
			health:  moduleHealthUnhealthy,
			stage:   "controller-deployment",
			message: "module controller Deployment was not applied",
		}
	case deploymentErr != nil:
		return managedModuleHealth{health: moduleHealthUnknown, stage: "diagnostics", message: "module controller Deployment could not be queried"}
	case deployment == nil:
		// Unit callers that only need CR status can omit Deployment evidence.
	case deploymentAvailableReplicas(deployment) < 1:
		return managedModuleHealth{
			health:  moduleHealthUnhealthy,
			stage:   "controller-deployment",
			message: "module controller Deployment has no available replicas",
		}
	}

	moduleCR := &moduleCRs[0]
	if moduleConditionStatus(moduleCR, status.ConditionTypeReady) != string(metav1.ConditionTrue) ||
		moduleConditionStatus(moduleCR, status.ConditionTypeDegraded) == string(metav1.ConditionTrue) {
		return managedModuleHealth{
			health:  moduleHealthUnhealthy,
			stage:   "module-status",
			message: "module CR is not Ready or reports Degraded",
		}
	}
	if observedGeneration, found, _ := unstructured.NestedInt64(moduleCR.Object, "status", "observedGeneration"); found && observedGeneration != moduleCR.GetGeneration() {
		return managedModuleHealth{
			health:  moduleHealthUnhealthy,
			stage:   "module-status",
			message: "module CR status has a stale observedGeneration",
		}
	}
	if expectedPlatformVersion != "" && moduleReleaseVersion(moduleCR) != expectedPlatformVersion {
		return managedModuleHealth{
			health: moduleHealthUnhealthy,
			stage:  "release-handshake",
			message: fmt.Sprintf(
				"module platform release %q does not match expected version %q",
				moduleReleaseVersion(moduleCR),
				expectedPlatformVersion,
			),
		}
	}
	return managedModuleHealth{health: moduleHealthHealthy}
}

func deploymentAvailableReplicas(deployment *unstructured.Unstructured) int64 {
	available, _, _ := unstructured.NestedInt64(deployment.Object, "status", "availableReplicas")
	return available
}

func firstUnhealthyRunlevel(modules []managedModuleHealth) moduleFailureCandidate {
	for start := 0; start < len(modules); {
		runlevel := modules[start].runlevel
		end := start
		var unhealthy []managedModuleHealth
		hasUnknown := false
		for end < len(modules) && modules[end].runlevel == runlevel {
			switch modules[end].health {
			case moduleHealthUnknown:
				hasUnknown = true
			case moduleHealthUnhealthy:
				unhealthy = append(unhealthy, modules[end])
			case moduleHealthHealthy:
			}
			end++
		}
		if hasUnknown || len(unhealthy) > 1 {
			return moduleFailureCandidate{}
		}
		if len(unhealthy) == 1 {
			failure := unhealthy[0]
			return moduleFailureCandidate{
				module:   failure.name,
				stage:    failure.stage,
				boundary: fmt.Sprintf("all managed modules before runlevel %d are healthy", runlevel),
				message: fmt.Sprintf(
					"%s is the only unhealthy module in the first failing runlevel %d: %s; later runlevels may be blocked",
					failure.name,
					runlevel,
					failure.message,
				),
			}
		}
		start = end
	}
	return moduleFailureCandidate{}
}

func firstUnhealthyManagedModule(tc *DAGOrderingTestCtx) moduleFailureCandidate {
	platform := &unstructured.Unstructured{}
	platform.SetGroupVersionKind(gvk.Platform)
	if err := tc.Client().Get(tc.Context(), tc.PlatformNamespacedName, platform); err != nil {
		return moduleFailureCandidate{}
	}

	expectedPlatformVersion := platform.GetAnnotations()[annotations.PlatformVersion]
	moduleHealthEvidence := make([]managedModuleHealth, 0)
	for _, registration := range modulebuiltin.Registrations() {
		handler := registration.Handler
		state, _, _ := unstructured.NestedString(platform.Object, "spec", "modules", handler.GetName(), "managementState")
		if state != string(operatorv1.Managed) {
			continue
		}

		list := &unstructured.UnstructuredList{}
		list.SetGroupVersionKind(handler.GetGVK().GroupVersion().WithKind(handler.GetGVK().Kind + "List"))
		moduleListErr := tc.Client().List(tc.Context(), list)

		deploymentName := handler.GetName()
		if named, ok := handler.(modulecontroller.DeploymentNamer); ok && named.GetDeploymentName() != "" {
			deploymentName = named.GetDeploymentName()
		}
		deployment := &unstructured.Unstructured{}
		deployment.SetGroupVersionKind(gvk.Deployment)
		deploymentErr := tc.Client().Get(
			tc.Context(),
			types.NamespacedName{Namespace: tc.AppsNamespace, Name: deploymentName},
			deployment,
		)

		evidence := moduleInstallationHealth(moduleListErr, list.Items, deploymentErr, deployment, expectedPlatformVersion)
		evidence.name = handler.GetName()
		evidence.runlevel = registration.Runlevel.Order
		moduleHealthEvidence = append(moduleHealthEvidence, evidence)
	}
	return firstUnhealthyRunlevel(moduleHealthEvidence)
}

type moduleDeploymentEvidence struct {
	module    string
	namespace string
	name      string
	uid       types.UID
	selector  map[string]string
}

type moduleImagePullAttribution struct {
	module       string
	invalidImage bool
}

type imagePullSource struct {
	namespace string
	pod       string
	evidence  []string
}

func moduleWithImagePullFailure(tc *DAGOrderingTestCtx, evidence []string) moduleImagePullAttribution {
	report := lastHealthReport.Load()
	if report == nil {
		return moduleImagePullAttribution{}
	}

	moduleDeployments := make([]moduleDeploymentEvidence, 0)
	for _, registration := range modulebuiltin.Registrations() {
		handler := registration.Handler
		deploymentName := handler.GetName()
		if named, ok := handler.(modulecontroller.DeploymentNamer); ok && named.GetDeploymentName() != "" {
			deploymentName = named.GetDeploymentName()
		}
		for _, deployment := range report.Deployments.Data.Data {
			if deployment.Namespace != tc.AppsNamespace || deployment.Name != deploymentName || deployment.Spec.Selector == nil {
				continue
			}
			moduleDeployments = append(moduleDeployments, moduleDeploymentEvidence{
				module:    handler.GetName(),
				namespace: deployment.Namespace,
				name:      deployment.Name,
				uid:       deployment.UID,
				selector:  deployment.Spec.Selector.MatchLabels,
			})
		}
	}

	// ReplicaSets are not part of clusterhealth.Report. Query them immediately
	// after diagnostics and rely on immutable UIDs across all three resources;
	// any rollout race produces a missing/mismatched chain and fails closed.
	replicaSets := &appsv1.ReplicaSetList{}
	if err := tc.Client().List(tc.Context(), replicaSets, client.InNamespace(tc.AppsNamespace)); err != nil {
		return moduleImagePullAttribution{}
	}

	return correlateModuleImagePullFailure(report, evidence, moduleDeployments, replicaSets.Items)
}

func correlateModuleImagePullFailure(
	report *clusterhealth.Report,
	evidence []string,
	moduleDeployments []moduleDeploymentEvidence,
	replicaSets []appsv1.ReplicaSet,
) moduleImagePullAttribution {
	if report == nil || len(evidence) == 0 {
		return moduleImagePullAttribution{}
	}

	wantedEvidence := make(map[string]struct{}, len(evidence))
	for _, item := range evidence {
		wantedEvidence[item] = struct{}{}
	}

	sources := make(map[string]*imagePullSource)
	addSource := func(namespace, pod, item string) {
		key := namespace + "/" + pod
		source, found := sources[key]
		if !found {
			source = &imagePullSource{namespace: namespace, pod: pod}
			sources[key] = source
		}
		source.evidence = append(source.evidence, item)
	}

	for namespace, pods := range report.Pods.Data.ByNamespace {
		for _, pod := range pods {
			podNamespace := pod.Namespace
			if podNamespace == "" {
				podNamespace = namespace
			}
			for _, container := range pod.Containers {
				if !strings.Contains(container.Waiting, "ImagePullBackOff") && !strings.Contains(container.Waiting, "ErrImagePull") {
					continue
				}
				item := fmt.Sprintf("container %s/%s waiting: %s", pod.Name, container.Name, container.Waiting)
				if _, found := wantedEvidence[item]; found {
					addSource(podNamespace, pod.Name, item)
				}
			}
		}
	}
	for _, event := range report.Events.Data.Events {
		if event.Kind != "Pod" {
			continue
		}
		item := fmt.Sprintf("event %s/%s: %s - %s", event.Kind, event.Name, event.Reason, event.Message)
		if _, found := wantedEvidence[item]; found {
			addSource(event.Namespace, event.Name, item)
		}
	}

	if len(sources) != 1 {
		return moduleImagePullAttribution{}
	}
	var source *imagePullSource
	for _, candidate := range sources {
		source = candidate
	}

	var matchedPod *corev1.Pod
	for i := range report.Pods.Data.Data {
		pod := &report.Pods.Data.Data[i]
		if pod.Namespace != source.namespace || pod.Name != source.pod {
			continue
		}
		if matchedPod != nil {
			return moduleImagePullAttribution{}
		}
		matchedPod = pod
	}
	if matchedPod == nil {
		return moduleImagePullAttribution{}
	}

	matchedModule := moduleForOwnedPod(matchedPod, moduleDeployments, replicaSets)
	if matchedModule == "" {
		return moduleImagePullAttribution{}
	}

	return moduleImagePullAttribution{
		module:       matchedModule,
		invalidImage: imageReferenceLooksInvalid(strings.Join(source.evidence, " ")),
	}
}

func moduleForOwnedPod(
	pod *corev1.Pod,
	moduleDeployments []moduleDeploymentEvidence,
	replicaSets []appsv1.ReplicaSet,
) string {
	podOwner, found := uniqueControllerOwner(pod.OwnerReferences, "ReplicaSet")
	if !found {
		return ""
	}

	var matchedReplicaSet *appsv1.ReplicaSet
	for i := range replicaSets {
		replicaSet := &replicaSets[i]
		if replicaSet.Namespace != pod.Namespace || replicaSet.Name != podOwner.Name || replicaSet.UID != podOwner.UID {
			continue
		}
		if matchedReplicaSet != nil {
			return ""
		}
		matchedReplicaSet = replicaSet
	}
	if matchedReplicaSet == nil {
		return ""
	}

	deploymentOwner, found := uniqueControllerOwner(matchedReplicaSet.OwnerReferences, "Deployment")
	if !found {
		return ""
	}

	var matchedModule string
	for _, deployment := range moduleDeployments {
		if deployment.namespace != pod.Namespace ||
			deployment.name != deploymentOwner.Name ||
			deployment.uid == "" ||
			deployment.uid != deploymentOwner.UID ||
			!selectorMatches(deployment.selector, pod.Labels) {
			continue
		}
		if matchedModule != "" {
			return ""
		}
		matchedModule = deployment.module
	}
	return matchedModule
}

func uniqueControllerOwner(ownerReferences []metav1.OwnerReference, kind string) (metav1.OwnerReference, bool) {
	var owner *metav1.OwnerReference
	for i := range ownerReferences {
		candidate := &ownerReferences[i]
		if candidate.Controller == nil || !*candidate.Controller {
			continue
		}
		if owner != nil {
			return metav1.OwnerReference{}, false
		}
		owner = candidate
	}
	if owner == nil || owner.Kind != kind || owner.Name == "" || owner.UID == "" {
		return metav1.OwnerReference{}, false
	}
	return *owner, true
}

func selectorMatches(selector, labels map[string]string) bool {
	for key, value := range selector {
		if labels[key] != value {
			return false
		}
	}
	return len(selector) > 0
}

func imageReferenceLooksInvalid(evidence string) bool {
	lower := strings.ToLower(evidence)
	for _, marker := range []string{"manifest unknown", "invalid reference", "invalidimagename"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func conditionStatus(obj *unstructured.Unstructured, conditionType string) string {
	conditions, _, _ := unstructured.NestedSlice(obj.Object, "status", "conditions")
	for _, raw := range conditions {
		condition, ok := raw.(map[string]any)
		if ok && condition["type"] == conditionType {
			value, _ := condition["status"].(string)
			return value
		}
	}
	return ""
}

func moduleConditionStatus(obj *unstructured.Unstructured, conditionType string) string {
	return conditionStatus(obj, conditionType)
}

func moduleReleaseVersion(obj *unstructured.Unstructured) string {
	releases, _, _ := unstructured.NestedSlice(obj.Object, "status", "releases")
	for _, raw := range releases {
		release, ok := raw.(map[string]any)
		if ok && release["name"] == "platform" {
			value, _ := release["version"].(string)
			return value
		}
	}
	return ""
}

func (tc *DAGOrderingTestCtx) operatorDeploymentNN() types.NamespacedName {
	return types.NamespacedName{Name: tc.operatorDeploymentName(), Namespace: tc.OperatorNamespace}
}
