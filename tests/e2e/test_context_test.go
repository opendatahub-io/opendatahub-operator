package e2e_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/blang/semver/v4"
	"github.com/onsi/gomega/gstruct"
	gTypes "github.com/onsi/gomega/types"
	"github.com/opendatahub-io/odh-platform-utilities/pkg/cluster/olm"
	configv1 "github.com/openshift/api/config/v1"
	operatorv1 "github.com/openshift/api/operator/v1"
	operatorsv1 "github.com/operator-framework/api/pkg/operators/v1"
	ofapi "github.com/operator-framework/api/pkg/operators/v1alpha1"
	"github.com/rs/xid"
	admissionregistrationv1 "k8s.io/api/admissionregistration/v1"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apiextv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	k8serr "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/rest"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	ctrlcfg "sigs.k8s.io/controller-runtime/pkg/client/config"

	"github.com/opendatahub-io/opendatahub-operator/v2/api/common"
	componentApi "github.com/opendatahub-io/opendatahub-operator/v2/api/components/v1alpha1"
	dscApi "github.com/opendatahub-io/opendatahub-operator/v2/api/datasciencecluster/v3"
	dsciv2 "github.com/opendatahub-io/opendatahub-operator/v2/api/dscinitialization/v2"
	serviceApi "github.com/opendatahub-io/opendatahub-operator/v2/api/services/v1alpha1"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster/gvk"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/operatorconfig"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/resources"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/utils/test/matchers/jq"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/utils/test/testf"

	. "github.com/onsi/gomega"
)

type Logger interface {
	Logf(format string, args ...any)
	Helper()
}

// TestContext holds shared context and utilities used during E2E test execution.
type TestContext struct {
	// Embeds the common test context (e.g., cluster clients, config)
	*testf.TestContext

	// REST config used to create clients with a test-specific identity.
	restConfig *rest.Config

	// Shared Gomega wrapper for making assertions in tests.
	g *testf.WithT

	// Logger for test output.
	logger Logger

	// Test timeouts
	TestTimeouts TestTimeouts

	// Namespace where the operator components are deployed.
	OperatorNamespace string

	// Namespace where application workloads are deployed.
	AppsNamespace string

	// Legacy DSC workbenchNamespace value projected onto the module CR.
	// Operand deploy target is AppsNamespace (APPLICATIONS_NAMESPACE).
	WorkbenchesNamespace string

	// Namespace where the monitoring components are deployed.
	MonitoringNamespace string

	// ForceOLMVersion overrides OLM install path for all operators: v0, v1, or default (per-component flag).
	ForceOLMVersion string

	// Namespaced name of the DSCInitialization custom resource used for testing.
	DSCInitializationNamespacedName types.NamespacedName

	// Namespaced name of the DataScienceCluster custom resource used for testing.
	DataScienceClusterNamespacedName types.NamespacedName

	// Namespaced name of the Platform custom resource used for testing.
	PlatformNamespacedName types.NamespacedName

	// DefaultResourceOpts are applied as a baseline to every NewResourceOptions call.
	// Individual per-operation opts (e.g., WithEventuallyTimeout) override these defaults.
	DefaultResourceOpts []ResourceOpts
}

// NewTestContext creates and initializes a new TestContext instance.
//
// It wraps the underlying test framework context (`testf.TestContext`) and sets up
// common testing parameters like default timeouts and polling intervals for Gomega assertions.
// This function is typically used at the beginning of a test to prepare a consistent test environment.
//
// Parameters:
//   - t (*testing.T): The standard Go testing instance for the current test.
//
// Returns:
//   - *TestContext: A fully initialized test context with Gomega and test options pre-configured.
//   - error: An error if the internal test context fails to initialize.
func NewTestContext(t *testing.T) (*TestContext, error) { //nolint:thelper
	return newTestContext(t, nil)
}

func newTestContext(t *testing.T, ctx context.Context) (*TestContext, error) { //nolint:thelper
	restConfig, err := ctrlcfg.GetConfig()
	if err != nil {
		return nil, fmt.Errorf("failed to load Kubernetes REST config: %w", err)
	}

	opts := []testf.TestContextOpt{
		testf.WithRestConfig(restConfig),
		testf.WithTOptions(
			testf.WithEventuallyTimeout(testOpts.TestTimeouts.defaultEventuallyTimeout),
			testf.WithEventuallyPollingInterval(testOpts.TestTimeouts.defaultEventuallyPollInterval),
			testf.WithConsistentlyDuration(testOpts.TestTimeouts.defaultConsistentlyTimeout),
			testf.WithConsistentlyPollingInterval(testOpts.TestTimeouts.defaultConsistentlyPollInterval),
		),
	}
	if ctx != nil {
		opts = append(opts, testf.WithContext(ctx))
	}

	tcf, err := testf.NewTestContext(opts...)

	if err != nil {
		return nil, err
	}

	// Initialize the cluster config for detecting the platform
	//nolint:contextcheck // A cleanup context intentionally survives t.Cleanup cancellation.
	err = cluster.Init(tcf.Context(), tcf.Client(), operatorconfig.OperatorSettings{
		OperatorNamespace: testOpts.operatorNamespace,
	})
	if err != nil {
		t.Logf("Warning: cluster.Init failed: %v", err)
	}

	// Set up the global debug client for panic handling
	SetGlobalDebugClient(tcf.Client())

	return &TestContext{
		TestContext:                      tcf,
		restConfig:                       restConfig,
		g:                                tcf.NewWithT(t),
		logger:                           t,
		DSCInitializationNamespacedName:  types.NamespacedName{Name: dsciInstanceName},
		DataScienceClusterNamespacedName: types.NamespacedName{Name: dscInstanceName},
		PlatformNamespacedName:           types.NamespacedName{Name: platformInstanceName},
		OperatorNamespace:                testOpts.operatorNamespace,
		AppsNamespace:                    testOpts.appsNamespace,
		WorkbenchesNamespace:             testOpts.workbenchesNamespace,
		MonitoringNamespace:              testOpts.monitoringNamespace,
		ForceOLMVersion:                  testOpts.forceOLMVersion,
		TestTimeouts:                     testOpts.TestTimeouts,
	}, nil
}

// RestConfig returns a copy of the REST config used by this test context.
func (tc *TestContext) RestConfig() *rest.Config {
	return rest.CopyConfig(tc.restConfig)
}

const statusFreezeAdmissionMessage = "e2e: external operator status writes are frozen by test"

// ServiceAccountRef identifies the service account whose status writes should be frozen.
type ServiceAccountRef struct {
	Namespace string
	Name      string
}

// Username returns the Kubernetes username for this service account.
func (sa ServiceAccountRef) Username() string {
	return "system:serviceaccount:" + sa.Namespace + ":" + sa.Name
}

type freezeStatusWritesOptions struct {
	resourceName string
	freezeName   string
}

// FreezeOption configures a status-write freeze policy.
type FreezeOption func(*freezeStatusWritesOptions)

// WithFrozenResourceName restricts the policy to one resource by name.
func WithFrozenResourceName(name string) FreezeOption {
	return func(opts *freezeStatusWritesOptions) {
		opts.resourceName = name
	}
}

// WithFreezeName sets the names shared by the admission policy and its binding.
func WithFreezeName(name string) FreezeOption {
	return func(opts *freezeStatusWritesOptions) {
		opts.freezeName = name
	}
}

// buildStatusFreezeResources creates the policy and binding used to deny status updates
// by one service account. Keeping the resource construction separate makes it unit-testable.
func buildStatusFreezeResources(
	target schema.GroupVersionKind,
	resourcePlural string,
	writer ServiceAccountRef,
	defaultName string,
	opts ...FreezeOption,
) (*admissionregistrationv1.ValidatingAdmissionPolicy, *admissionregistrationv1.ValidatingAdmissionPolicyBinding) {
	options := freezeStatusWritesOptions{freezeName: defaultName}
	for _, opt := range opts {
		opt(&options)
	}

	matchConditions := []admissionregistrationv1.MatchCondition{{
		Name:       "only-writer-service-account",
		Expression: fmt.Sprintf("request.userInfo.username == %q", writer.Username()),
	}}
	if options.resourceName != "" {
		matchConditions = append(matchConditions, admissionregistrationv1.MatchCondition{
			Name:       "only-frozen-resource",
			Expression: fmt.Sprintf("request.name == %q", options.resourceName),
		})
	}

	policy := &admissionregistrationv1.ValidatingAdmissionPolicy{
		ObjectMeta: metav1.ObjectMeta{Name: options.freezeName},
		Spec: admissionregistrationv1.ValidatingAdmissionPolicySpec{
			FailurePolicy: ptr.To(admissionregistrationv1.Fail),
			MatchConstraints: &admissionregistrationv1.MatchResources{
				ResourceRules: []admissionregistrationv1.NamedRuleWithOperations{{
					RuleWithOperations: admissionregistrationv1.RuleWithOperations{
						Operations: []admissionregistrationv1.OperationType{admissionregistrationv1.Update},
						Rule: admissionregistrationv1.Rule{
							APIGroups:   []string{target.Group},
							APIVersions: []string{target.Version},
							Resources:   []string{resourcePlural, resourcePlural + "/status"},
						},
					},
				}},
			},
			MatchConditions: matchConditions,
			Validations: []admissionregistrationv1.Validation{{
				Expression: "false",
				Message:    statusFreezeAdmissionMessage,
			}},
		},
	}

	binding := &admissionregistrationv1.ValidatingAdmissionPolicyBinding{
		ObjectMeta: metav1.ObjectMeta{Name: options.freezeName},
		Spec: admissionregistrationv1.ValidatingAdmissionPolicyBindingSpec{
			PolicyName:        options.freezeName,
			ValidationActions: []admissionregistrationv1.ValidationAction{admissionregistrationv1.Deny},
		},
	}

	return policy, binding
}

// FreezeStatusWrites installs a policy that denies UPDATE requests for the target
// resource from the specified service account. The policy and binding are deleted by
// test cleanup. This does not modify an OLM-owned Deployment, so it works with OLMv0
// and OLMv1 installations.
func (tc *TestContext) FreezeStatusWrites(
	t *testing.T,
	target schema.GroupVersionKind,
	resourcePlural string,
	writer ServiceAccountRef,
	opts ...FreezeOption,
) {
	t.Helper()
	if target.Version == "" || target.Kind == "" {
		t.Fatalf("freeze target must include an API version and kind: %#v", target)
	}
	if resourcePlural == "" {
		t.Fatal("freeze target resource plural must not be empty")
	}
	if writer.Namespace == "" || writer.Name == "" {
		t.Fatalf("freeze writer must include a namespace and service account name: %#v", writer)
	}

	defaultName := fmt.Sprintf("e2e-freeze-%s-%s", strings.ToLower(target.Kind), xid.New().String())
	policy, binding := buildStatusFreezeResources(target, resourcePlural, writer, defaultName, opts...)
	name := policy.Name

	deleteResources := func(ctx context.Context) error {
		var errs []error
		for _, obj := range []client.Object{binding, policy} {
			if err := tc.Client().Delete(ctx, obj); err != nil && !k8serr.IsNotFound(err) {
				errs = append(errs, err)
			}
		}
		if len(errs) > 0 {
			return errors.Join(errs...)
		}
		return nil
	}
	waitForDeletion := func(ctx context.Context) error {
		return wait.PollUntilContextTimeout(ctx, time.Second, 30*time.Second, true, func(ctx context.Context) (bool, error) {
			for _, obj := range []client.Object{
				&admissionregistrationv1.ValidatingAdmissionPolicyBinding{ObjectMeta: metav1.ObjectMeta{Name: name}},
				&admissionregistrationv1.ValidatingAdmissionPolicy{ObjectMeta: metav1.ObjectMeta{Name: name}},
			} {
				err := tc.Client().Get(ctx, types.NamespacedName{Name: name}, obj)
				if err == nil {
					return false, nil
				}
				if !k8serr.IsNotFound(err) {
					return false, err
				}
			}
			return true, nil
		})
	}

	// Clear a leftover policy from an interrupted prior run before installing this one.
	startCtx, cancel := context.WithTimeout(context.WithoutCancel(tc.Context()), 30*time.Second)
	defer cancel()
	if err := deleteResources(startCtx); err != nil {
		t.Fatalf("failed to remove stale status freeze %q: %v", name, err)
	}
	if err := waitForDeletion(startCtx); err != nil {
		t.Fatalf("stale status freeze %q was not removed: %v", name, err)
	}

	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(tc.Context()), 30*time.Second)
		defer cancel()
		if err := deleteResources(cleanupCtx); err != nil {
			t.Errorf("failed to remove status freeze %q: %v", name, err)
			return
		}
		if err := waitForDeletion(cleanupCtx); err != nil {
			t.Errorf("status freeze %q was not removed: %v", name, err)
		}
	})

	if err := tc.Client().Create(tc.Context(), policy); err != nil {
		t.Fatalf("failed to create status freeze policy %q: %v", name, err)
	}
	if err := tc.Client().Create(tc.Context(), binding); err != nil {
		t.Fatalf("failed to create status freeze binding %q: %v", name, err)
	}
}

// Logf logs a formatted message to the test output.
func (tc *TestContext) Logf(format string, args ...any) {
	tc.logger.Helper()
	tc.logger.Logf(format, args...)
}

// NewResourceOptions creates and returns a ResourceOptions object
// It configures a ResourceOptions object by applying the provided ResourceOpts.
func (tc *TestContext) NewResourceOptions(opts ...ResourceOpts) *ResourceOptions {
	ro := &ResourceOptions{tc: tc}

	// Ensure ListOptions is not nil before using it
	if ro.ListOptions == nil {
		ro.ListOptions = &client.ListOptions{}
	}

	// Ensure ClientDeleteOptions is not nil before using it
	if ro.ClientDeleteOptions == nil {
		ro.ClientDeleteOptions = &client.DeleteOptions{}
	}

	// Initialize DeleteAllOfOptions if nil
	if ro.DeleteAllOfOptions == nil {
		ro.DeleteAllOfOptions = make([]client.DeleteAllOfOption, 0)
	}

	// Ensure IgnoreNotFound is true by default
	ro.IgnoreNotFound = true

	// Apply context-level defaults first (can be overridden by explicit opts)
	for _, opt := range tc.DefaultResourceOpts {
		opt(ro)
	}
	for _, opt := range opts {
		opt(ro)
	}

	// Ensure ObjFn is set and fetch the object.
	if ro.Obj == nil && ro.ObjFn != nil {
		// If Obj is not provided, call ObjFn to get the object.
		ro.Obj = ro.ObjFn(tc)
	}

	// Ensure that Obj is not nil before returning the options.
	if ro.Obj == nil {
		panic("Obj must be set in ResourceOptions") // Panics if Obj is nil to enforce validation.
	}

	return ro
}

// EnsureResourceExists verifies whether a specific Kubernetes resource exists in the cluster and optionally matches a given condition.
// If the resource exists and matches the condition (if provided), it will return the object.
//
// Parameters:
//   - opts (...ResourceOpts): Optional functional arguments that customize the behavior of the operation.
//
// Returns:
//   - *unstructured.Unstructured: The resource object if it exists and meets the condition (if provided).
func (tc *TestContext) EnsureResourceExists(opts ...ResourceOpts) *unstructured.Unstructured {
	// Create a ResourceOptions object based on the provided opts.
	ro := tc.NewResourceOptions(opts...)

	var u *unstructured.Unstructured

	eventually := tc.g.Eventually(func(g Gomega) {
		// Use fetchResourceSync to avoid nested Eventually calls
		var fetchErr error
		u, fetchErr = fetchResourceSync(ro)
		g.Expect(fetchErr).NotTo(
			HaveOccurred(),
			defaultErrorMessageIfNone(resourceFetchErrorMsg, []any{ro.ResourceID, ro.GVK.Kind, fetchErr}, ro.CustomErrorArgs)...,
		)

		// Ensure that the resource object is not nil
		g.Expect(u).NotTo(
			BeNil(),
			defaultErrorMessageIfNone(resourceNotFoundErrorMsg, []any{ro.ResourceID, ro.GVK.Kind}, ro.CustomErrorArgs)...,
		)

		// If a condition is provided via WithCondition, apply it inside the Eventually block
		if ro.Condition != nil {
			// Apply the provided condition matcher to the resource.
			applyMatchers(g, ro.ResourceID, ro.GVK, u, nil, ro.Condition, ro.CustomErrorArgs)
		}
	})

	ro.applyEventuallyTimeouts(eventually).Should(Succeed())

	return u
}

// EnsureResourceExistsConsistently verifies that a Kubernetes resource exists and
// consistently matches a specified condition over a period of time.
//
// It repeatedly checks the resource using the provided condition for the specified `timeout` and `polling`
// intervals, ensuring the condition holds true consistently within the given time frame.
//
// Parameters:
//   - opts (...ResourceOpts): Optional functional arguments that customize the behavior of the operation.
//
// Returns:
//   - *unstructured.Unstructured: The resource that was found and matched.
func (tc *TestContext) EnsureResourceExistsConsistently(opts ...ResourceOpts) *unstructured.Unstructured {
	// Create a ResourceOptions object based on the provided opts.
	ro := tc.NewResourceOptions(opts...)

	var u *unstructured.Unstructured

	// Ensure the resource exists and matches the condition consistently over the specified period.
	consistently := tc.g.Consistently(func(g Gomega) {
		// Use fetchResourceSync to avoid nested Eventually inside Consistently
		var fetchErr error
		u, fetchErr = fetchResourceSync(ro)
		g.Expect(fetchErr).NotTo(
			HaveOccurred(),
			defaultErrorMessageIfNone(resourceFetchErrorMsg, []any{ro.ResourceID, ro.GVK.Kind, fetchErr}, ro.CustomErrorArgs)...,
		)

		// Ensure that the resource object is not nil
		g.Expect(u).NotTo(
			BeNil(),
			defaultErrorMessageIfNone(resourceNotFoundErrorMsg, []any{ro.ResourceID, ro.GVK.Kind}, ro.CustomErrorArgs)...,
		)

		// If a condition is provided via WithCondition, apply it inside the Consistently block
		if ro.Condition != nil {
			// Apply the provided condition matcher to the resource.
			applyMatchers(g, ro.ResourceID, ro.GVK, u, nil, ro.Condition, ro.CustomErrorArgs)
		}
	})

	ro.applyConsistentlyTimeouts(consistently).Should(Succeed())

	return u
}

// EventuallyResourceCreated attempts to create a new Kubernetes resource.
// This function calls Create() directly and will fail if the resource already exists.
// Use EventuallyResourceCreatedOrUpdated if you need creation-or-update semantics.
//
// Behavior is controlled by the following optional flags:
//   - WithObjectToCreate: Specifies the resource object to create (required).
//   - WithCondition: Validates the resource state after creation.
//
// Parameters:
//   - opts (...ResourceOpts): Optional functional arguments that customize the behavior of the operation.
//
// Returns:
//   - *unstructured.Unstructured: The newly created resource object.
func (tc *TestContext) EventuallyResourceCreated(opts ...ResourceOpts) *unstructured.Unstructured {
	// Create a ResourceOptions object based on the provided opts.
	ro := tc.NewResourceOptions(opts...)

	// Default the condition to Succeed() if it's not provided.
	if ro.Condition == nil {
		ro.Condition = Succeed()
	}

	// Create adapter function to match the signature
	createFn := func(obj *unstructured.Unstructured, fn ...func(obj *unstructured.Unstructured) error) *testf.EventuallyValue[*unstructured.Unstructured] {
		if len(fn) > 0 && fn[0] != nil {
			if err := fn[0](obj); err != nil {
				tc.g.Expect(err).NotTo(HaveOccurred(), "failed to apply create mutation")
			}
		}
		return tc.g.Create(obj, ro.NN)
	}

	return eventuallyResourceApplied(ro, createFn)
}

// EventuallyResourceUpdated attempts to update an existing Kubernetes resource.
// This function calls Update() directly and will fail if the resource doesn't exist.
// Use EventuallyResourceCreatedOrUpdated if you need creation-or-update semantics.
//
// Behavior is controlled by the following optional flags:
//   - WithMutateFunc: Defines how to modify the resource during update (optional; if omitted, a no-op update is attempted).
//   - WithCondition: Validates the resource state after update.
//
// Parameters:
//   - opts (...ResourceOpts): Optional functional arguments that customize the behavior of the operation.
//
// Returns:
//   - *unstructured.Unstructured: The updated resource object.
func (tc *TestContext) EventuallyResourceUpdated(opts ...ResourceOpts) *unstructured.Unstructured {
	// Create a ResourceOptions object based on the provided opts.
	ro := tc.NewResourceOptions(opts...)

	// Default the condition to Succeed() if it's not provided.
	if ro.Condition == nil {
		ro.Condition = Succeed()
	}

	updateFn := func(obj *unstructured.Unstructured, fn ...func(obj *unstructured.Unstructured) error) *testf.EventuallyValue[*unstructured.Unstructured] {
		// Default to no-op if no function provided
		mutationFn := func(obj *unstructured.Unstructured) error { return nil }
		if len(fn) > 0 && fn[0] != nil {
			mutationFn = fn[0]
		}
		return tc.g.Update(ro.GVK, ro.NN, mutationFn)
	}

	return eventuallyResourceApplied(ro, updateFn)
}

// EventuallyResourcePatched attempts to patch an existing Kubernetes resource.
// This function calls Patch() directly and will fail if the resource doesn't exist.
// Use EventuallyResourceCreatedOrPatched if you need creation-or-patch semantics.
//
// Behavior is controlled by the following optional flags:
//   - WithMutateFunc: Defines how to modify the resource during patch (required).
//   - WithCondition: Validates the resource state after patch.
//
// Parameters:
//   - opts (...ResourceOpts): Optional functional arguments that customize the behavior of the operation.
//
// Returns:
//   - *unstructured.Unstructured: The patched resource object.
func (tc *TestContext) EventuallyResourcePatched(opts ...ResourceOpts) *unstructured.Unstructured {
	// Create a ResourceOptions object based on the provided opts.
	ro := tc.NewResourceOptions(opts...)

	// Default the condition to Succeed() if it's not provided.
	if ro.Condition == nil {
		ro.Condition = Succeed()
	}

	// Create adapter function to match the signature
	patchFn := func(obj *unstructured.Unstructured, fn ...func(obj *unstructured.Unstructured) error) *testf.EventuallyValue[*unstructured.Unstructured] {
		// Default to no-op if no function provided
		mutationFn := func(obj *unstructured.Unstructured) error { return nil }
		if len(fn) > 0 && fn[0] != nil {
			mutationFn = fn[0]
		}

		return tc.g.Patch(ro.GVK, ro.NN, mutationFn)
	}

	// Apply the resource using eventuallyResourceApplied with CreateOrPatch.
	return eventuallyResourceApplied(ro, patchFn)
}

// EventuallyResourceCreatedOrUpdated ensures that a given Kubernetes resource exists.
// If the resource is missing, it will be created; if it already exists, it will be updated
// using the provided mutation function. This function retries until the operation succeeds.
//
// Behavior is controlled by the following optional flags:
//   - WithObjectToCreate: Specifies the resource object to create or update.
//   - WithMutateFunc: Defines how to modify the resource during update operations.
//   - WithCondition: Validates the resource state after creation/update.
//   - WithIgnoreNotFound: Continues operation even if intermediate fetches fail.
//
// Parameters:
//   - opts (...ResourceOpts): Optional functional arguments that customize the behavior of the operation.
//
// Returns:
//   - *unstructured.Unstructured: The existing or newly created (updated) resource object.
func (tc *TestContext) EventuallyResourceCreatedOrUpdated(opts ...ResourceOpts) *unstructured.Unstructured {
	// Create a ResourceOptions object based on the provided opts.
	ro := tc.NewResourceOptions(opts...)

	// Default the condition to Succeed() if it's not provided.
	if ro.Condition == nil {
		ro.Condition = Succeed()
	}

	// Apply the resource using eventuallyResourceApplied.
	return eventuallyResourceApplied(ro, tc.g.CreateOrUpdate)
}

// ConsistentlyResourceCreatedOrUpdated ensures that a given Kubernetes resource exists.
// If the resource is missing, it will be created; if it already exists, it will be updated
// using the provided mutation function. If a mutation function is provided, it applies the mutation
// once using Eventually, then verifies the resource consistently meets the expected condition over time
// using Consistently.
//
// Behavior is controlled by the following optional flags:
//   - WithObjectToCreate: Specifies the resource object to create or update.
//   - WithMutateFunc: Defines how to modify the resource during update operations (applied once using Eventually).
//   - WithCondition: Validates the resource state after creation/update using Consistently.
//   - WithIgnoreNotFound: Continues operation even if intermediate fetches fail.
//
// Parameters:
//   - opts (...ResourceOpts): Optional functional arguments that customize the behavior of the operation.
//
// Returns:
//   - *unstructured.Unstructured: The existing or newly created (updated) resource object.
func (tc *TestContext) ConsistentlyResourceCreatedOrUpdated(opts ...ResourceOpts) *unstructured.Unstructured {
	// Create a ResourceOptions object based on the provided opts.
	ro := tc.NewResourceOptions(opts...)

	// Default the condition to Succeed() if it's not provided.
	if ro.Condition == nil {
		ro.Condition = Succeed()
	}

	// Apply the resource using consistentlyResourceApplied.
	return consistentlyResourceApplied(ro, tc.g.CreateOrUpdate)
}

// EventuallyResourceCreatedOrPatched ensures that a given Kubernetes resource exists.
// If the resource is missing, it will be created; if it already exists, it will be patched.
// If a condition is provided, it will be evaluated; otherwise, Succeed() is used.
//
// Parameters:
//   - opts (...ResourceOpts): Optional functional arguments that customize the behavior of the operation.
//
// Returns:
//   - *unstructured.Unstructured: The existing or newly created (patched) resource object.
func (tc *TestContext) EventuallyResourceCreatedOrPatched(opts ...ResourceOpts) *unstructured.Unstructured {
	// Create a ResourceOptions object based on the provided opts.
	ro := tc.NewResourceOptions(opts...)

	// Default the condition to Succeed() if it's not provided
	if ro.Condition == nil {
		ro.Condition = Succeed()
	}

	// Apply the resource using eventuallyResourceApplied
	return eventuallyResourceApplied(ro, tc.g.CreateOrPatch)
}

// ConsistentlyResourceCreatedOrPatched ensures that a given Kubernetes resource exists.
// If the resource is missing, it will be created; if it already exists, it will be patched.
// If a mutation function is provided, it applies the mutation once using Eventually, then verifies
// the resource consistently meets the expected condition over time using Consistently.
//
// Behavior is controlled by the following optional flags:
//   - WithObjectToCreate: Specifies the resource object to create or patch.
//   - WithMutateFunc: Defines how to modify the resource during patch operations (applied once using Eventually).
//   - WithCondition: Validates the resource state after creation/patch using Consistently.
//   - WithIgnoreNotFound: Continues operation even if intermediate fetches fail.
//
// Parameters:
//   - opts (...ResourceOpts): Optional functional arguments that customize the behavior of the operation.
//
// Returns:
//   - *unstructured.Unstructured: The existing or newly created (patched) resource object.
func (tc *TestContext) ConsistentlyResourceCreatedOrPatched(opts ...ResourceOpts) *unstructured.Unstructured {
	// Create a ResourceOptions object based on the provided opts.
	ro := tc.NewResourceOptions(opts...)

	// Default the condition to Succeed() if it's not provided.
	if ro.Condition == nil {
		ro.Condition = Succeed()
	}

	// Apply the resource using consistentlyResourceApplied.
	return consistentlyResourceApplied(ro, tc.g.CreateOrPatch)
}

// EnsureResourceDoesNotExist performs a one-time check to verify that a resource does not exist in the cluster.
//
// This function fetches the resource once and fails the test immediately if it exists.
// If an acceptable error is provided via WithAcceptableErr, it validates the error.
//
// Parameters:
//   - opts (...ResourceOpts): Optional functional arguments that customize the behavior of the operation.
//
// This function does not retry; use EnsureResourceGone if you need to wait for deletion.
func (tc *TestContext) EnsureResourceDoesNotExist(opts ...ResourceOpts) {
	// Create a ResourceOptions object based on the provided opts.
	ro := tc.NewResourceOptions(opts...)

	err := tc.ensureResourceDoesNotExist(tc.g, ro)

	// Validate the error if an expected error is set
	if ro.AcceptableErrMatcher != nil {
		tc.g.Expect(err).To(ro.AcceptableErrMatcher, unexpectedErrorMismatchMsg, ro.AcceptableErrMatcher, err, ro.GVK.Kind)
	} else {
		tc.g.Expect(err).ToNot(HaveOccurred(), unexpectedErrorMismatchMsg, ro.GVK.Kind, err)
	}
}

// EnsureResourceGone retries checking a resource until it is deleted or times out.
// If the resource still exists after the timeout, the test will fail.
//
// Behavior is controlled by the following optional flags:
//   - WithAcceptableErr: If provided, validates that the deletion produces the acceptable error.
//   - WithCustomErrorMsg: Customizes the error message if the resource is not deleted in time.
//
// Parameters:
//   - opts (...ResourceOpts): Optional functional arguments that customize the behavior of the operation.
func (tc *TestContext) EnsureResourceGone(opts ...ResourceOpts) {
	// Create a ResourceOptions object based on the provided opts.
	ro := tc.NewResourceOptions(opts...)

	// For deletion scenarios, treat "not found" as success
	ro.IgnoreNotFound = true

	// Use Eventually to retry checking the resource until it disappears or timeout occurs
	eventually := tc.g.Eventually(func(g Gomega) {
		err := tc.ensureResourceDoesNotExist(g, ro)

		// Validate the error if an expected error is set
		if ro.AcceptableErrMatcher != nil {
			g.Expect(err).To(ro.AcceptableErrMatcher, unexpectedErrorMismatchMsg, ro.AcceptableErrMatcher, err, ro.GVK.Kind)
			return
		}

		// For deletion checks, we expect no error (resource should be gone)
		g.Expect(err).NotTo(HaveOccurred())
	})

	ro.applyEventuallyTimeouts(eventually).Should(Succeed())
}

// EnsureResourcesExist ensures that a specific list of Kubernetes resources exists in the cluster.
// It will retry fetching the resources until they are found or the timeout occurs.
// If a condition is provided, it will retry the condition check on the resources until the condition is satisfied.
//
// Parameters:
//   - opts (...ResourceOpts): Optional functional arguments that customize the behavior of the operation.
//
// Returns:
//   - []unstructured.Unstructured: The list of resources if they exist and meet the condition (if provided).
func (tc *TestContext) EnsureResourcesExist(opts ...ResourceOpts) []unstructured.Unstructured {
	// Create a ResourceOptions object based on the provided opts.
	ro := tc.NewResourceOptions(opts...)

	var resourcesList []unstructured.Unstructured

	eventually := tc.g.Eventually(func(g Gomega) {
		resourcesList, _ = fetchResourcesSync(ro)

		// If a condition is provided via WithCondition, apply it inside the Eventually block
		if ro.Condition != nil {
			// Apply the condition matcher (e.g., length check, label check, etc.)
			applyMatchers(g, ro.ResourceID, ro.GVK, resourcesList, nil, ro.Condition, ro.CustomErrorArgs)
		}

		// If no condition is provided, simply ensure the list is not empty
		g.Expect(resourcesList).NotTo(BeEmpty(), resourceEmptyErrorMsg, ro.ResourceID, ro.GVK.Kind)
	})

	ro.applyEventuallyTimeouts(eventually).Should(Succeed())

	return resourcesList
}

// EnsureResourcesDoNotExist performs a one-time check to verify that a list of resources does not exist in the cluster.
//
// This function fetches the resources once and fails the test immediately if any exist.
//
// Parameters:
//   - opts (...ResourceOpts): Optional functional arguments that customize the behavior of the operation.
//
// This function does not retry; use EnsureResourcesGone if you need to wait for deletion.
func (tc *TestContext) EnsureResourcesDoNotExist(opts ...ResourceOpts) {
	// Create a ResourceOptions object based on the provided opts
	ro := tc.NewResourceOptions(opts...)

	_ = tc.ensureResourcesDoNotExist(tc.g, ro)
}

// EnsureResourcesGone waits for a list of resources to be deleted, retrying the check until they no longer exist.
//
// This function repeatedly checks if the resources are gone, failing the test only if they still exist after the timeout.
//
// Behavior is controlled by the following optional flags:
//   - WithDeleteAllOfOptions: Configures which resources to check for deletion (e.g., label selectors).
//   - WithCustomErrorMsg: Customizes the error message if resources are not deleted in time.
//
// Parameters:
//   - opts (...ResourceOpts): Optional functional arguments that customize the behavior of the operation.
func (tc *TestContext) EnsureResourcesGone(opts ...ResourceOpts) {
	// Create a ResourceOptions object based on the provided opts.
	ro := tc.NewResourceOptions(opts...)

	// For deletion scenarios, treat "not found" as success
	ro.IgnoreNotFound = true

	// Use Eventually to retry checking the resource until it disappears or timeout occurs
	eventually := tc.g.Eventually(func(g Gomega) {
		err := tc.ensureResourcesDoNotExist(g, ro)
		g.Expect(err).NotTo(HaveOccurred())
	})

	ro.applyEventuallyTimeouts(eventually).Should(Succeed())
}

// FetchActualSubscription gets a Subscription if it exists.
// It does not use eventually
//
// Parameters:
//   - nn (types.NamespacedName): The namespace and name of the Subscription.
//
// Returns:
//   - *ofapi.Subscription: The existing Subscription or nil if not found.
//   - error: Any error encountered during retrieval.
func (tc *TestContext) FetchActualSubscription(nn types.NamespacedName) (*ofapi.Subscription, error) {
	// Fetch Subscription synchronously to avoid nested Eventually.
	subU, err := fetchResourceSync(tc.NewResourceOptions(
		WithMinimalObject(gvk.Subscription, nn),
		WithCustomErrorMsg("Failed to fetch Subscription %s/%s", nn.Namespace, nn.Name),
	))
	if err != nil {
		if meta.IsNoMatchError(err) {
			return nil, nil
		}
		return nil, err
	}
	if subU == nil {
		return nil, nil
	}
	sub := &ofapi.Subscription{}
	tc.convertToResource(subU, sub)

	return sub, nil
}

// resolveOperatorChannel returns a non-empty channelName unchanged and resolves an
// empty one from the package's PackageManifest defaultChannel (empty again when
// unresolvable, letting OLM pick the default). This keeps tests working across
// catalog channel restructuring, e.g. redhat-operator-index:v5.0 defaulting
// rhcl-operator to "stable-1.5" instead of "stable".
func (tc *TestContext) resolveOperatorChannel(packageName, channelName string) string {
	if channelName != "" {
		return channelName
	}

	u, err := fetchResourceSync(tc.NewResourceOptions(
		WithMinimalObject(gvk.PackageManifest, types.NamespacedName{
			Name:      packageName,
			Namespace: marketplaceNamespace,
		}),
		WithCustomErrorMsg("Failed to fetch PackageManifest %s", packageName),
	))
	if err != nil || u == nil {
		tc.Logf("could not resolve default channel for package %s, letting OLM pick it: %v", packageName, err)

		return ""
	}

	defaultChannel, found, _ := unstructured.NestedString(u.Object, "status", "defaultChannel")
	if !found {
		tc.Logf("PackageManifest %s has no defaultChannel, letting OLM pick the channel", packageName)

		return ""
	}

	tc.Logf("resolved default channel %q for package %s", defaultChannel, packageName)

	return defaultChannel
}

// EnsureSubscriptionExistsOrCreate ensures that the specified Subscription exists.
// If the Subscription is missing, it will be created; if it already exists, no action is taken.
// This function reuses the `EventuallyResourceCreatedOrUpdated` logic to guarantee that the Subscription
// exists or is created.
//
// Parameters:
//   - nn (types.NamespacedName): The namespace and name of the Subscription.
//
// Returns:
//   - *unstructured.Unstructured: The existing or newly created Subscription object.
func (tc *TestContext) EnsureSubscriptionExistsOrCreate(nn types.NamespacedName, channelName string) *unstructured.Unstructured {
	// Construct a resource identifier.
	resourceID := resources.FormatNamespacedName(nn)

	// An empty channel selects the package's default channel.
	channelName = tc.resolveOperatorChannel(nn.Name, channelName)

	// Create the subscription object using the necessary values (adapt as needed)
	sub := tc.createSubscription(nn, channelName)

	// Ensure the Subscription exists or create it if missing
	return tc.EventuallyResourceCreatedOrUpdated(
		WithObjectToCreate(sub),
		WithMutateFunc(testf.TransformSpecToUnstructured(sub.Spec)),
		WithCondition(jq.Match(`.status | has("installPlanRef")`)),
		WithCustomErrorMsg("Failed to ensure Subscription '%s' exists", resourceID),
	)
}

// EnsureResourcesAreEqual asserts that two resource objects are identical.
// Uses Gomega's `BeEquivalentTo` for a flexible deep comparison.
//
// Parameters:
//   - actualResource (interface{}): The resource to be compared.
//   - expectedResource (interface{}): The expected resource.
//   - args (...interface{}): Optional Gomega assertion message arguments.
func (tc *TestContext) EnsureResourcesAreEqual(actualResource, expectedResource any, args ...any) {
	// Use Gomega's BeEquivalentTo for flexible deep comparison
	tc.g.Expect(actualResource).To(
		BeEquivalentTo(expectedResource),
		defaultErrorMessageIfNone(
			"Expected resource to be equal to the actual resource, but they differ.\nActual: %v\nExpected: %v", []any{actualResource, expectedResource},
			args,
		)...,
	)
}

// EnsureResourceNotNil verifies that the given resource is not nil and fails the test if it is.
//
// Parameters:
//   - obj (*unstructured.Unstructured): The resource object to check.
//   - args (...interface{}): Optional Gomega assertion message arguments.
func (tc *TestContext) EnsureResourceNotNil(obj any, args ...any) {
	tc.EnsureResourceConditionMet(obj, Not(BeNil()), args...)
}

// EnsureResourceConditionMet verifies that a given resource satisfies a specified condition.
// Callers should explicitly use `Not(matcher)` if they need to assert a negative condition.
//
// Parameters:
//   - obj (any): The resource object to check.
//   - condition: A Gomega matcher specifying the expected condition (e.g., BeEmpty(), Not(BeEmpty())).
//   - args (...interface{}): Optional Gomega assertion message arguments. If not provided, a default message is used.
func (tc *TestContext) EnsureResourceConditionMet(obj any, condition gTypes.GomegaMatcher, args ...any) {
	// Ensure obj is not nil before proceeding
	tc.g.Expect(obj).NotTo(BeNil(), resourceNotNilErrorMsg)

	// Convert the input object to unstructured
	u, err := resources.ToUnstructured(obj)
	tc.g.Expect(err).NotTo(HaveOccurred())

	// Construct a meaningful resource identifier
	resourceID := resources.FormatUnstructuredName(u)

	// Perform the assertion using the custom condition
	tc.g.Expect(obj).To(
		condition,
		defaultErrorMessageIfNone(
			"Expected resource '%s' of kind '%s' to satisfy condition '%v' but did not.",
			[]any{resourceID, u.GetKind()},
			args,
		)...,
	)
}

// EnsureDeploymentReady ensures that the specified Deployment is ready by checking its status and conditions.
//
// This function performs the following steps:
// 1. Ensures that the deployment resource exists using `EnsureResourceExists`.
// 2. Converts the `Unstructured` resource into a `Deployment` object using Kubernetes' runtime conversion.
// 3. Asserts that the `Deployment` condition `DeploymentAvailable` is `True`.
// 4. Verifies that the number of ready replicas in the deployment matches the expected count.
//
// Parameters:
//   - nn (types.NamespacedName): The namespace and name of the deployment to check.
//   - replicas (int32): The expected number of ready replicas for the deployment.
func (tc *TestContext) EnsureDeploymentReady(nn types.NamespacedName, replicas int32) {
	// Construct a resource identifier.
	resourceID := resources.FormatNamespacedName(nn)

	// Ensure the deployment exists and retrieve the object.
	deployment := &appsv1.Deployment{}
	tc.FetchTypedResource(
		deployment,
		WithMinimalObject(gvk.Deployment, nn),
		WithCustomErrorMsg("Deployment %s was expected to exist but was not found", resourceID),
	)

	// Assert that the deployment contains the necessary condition (DeploymentAvailable) with status "True"
	tc.g.Expect(deployment.Status.Conditions).To(
		ContainElement(
			gstruct.MatchFields(gstruct.IgnoreExtras, gstruct.Fields{
				"Type":   Equal(appsv1.DeploymentAvailable),
				"Status": Equal(corev1.ConditionTrue),
			}),
		), "Expected DeploymentAvailable condition to be True for deployment %s", resourceID)

	// Assert the number of ready replicas matches the expected count
	tc.g.Expect(deployment.Status.ReadyReplicas).To(
		Equal(replicas),
		"Expected %d ready replicas for deployment, but got %d", replicas, deployment.Status.ReadyReplicas)
}

// EnsureCRDEstablished ensures that the specified CustomResourceDefinition is fully established.
//
// This function performs the following steps:
// 1. Ensures that the CRD resource exists using `EnsureResourceExists`.
// 2. Converts the `Unstructured` resource into a `CustomResourceDefinition` object using Kubernetes' runtime conversion.
// 3. Asserts that the CRD condition `Established` is `True`.
//
// Parameters:
//   - name (string): The name of the CRD to check.
func (tc *TestContext) EnsureCRDEstablished(name string) {
	// Ensure the CustomResourceDefinition exists and retrieve the object
	crd := &apiextv1.CustomResourceDefinition{}
	tc.FetchTypedResource(
		crd,
		WithMinimalObject(gvk.CustomResourceDefinition, types.NamespacedName{Name: name}),
		WithCustomErrorMsg("CRD %s was expected to exist but was not found", name),
	)

	// Assert that the CustomResourceDefinition contains the necessary condition (Established) with status "True"
	tc.g.Expect(crd.Status.Conditions).To(
		ContainElement(
			gstruct.MatchFields(gstruct.IgnoreExtras, gstruct.Fields{
				"Type":   Equal(apiextv1.Established),
				"Status": Equal(apiextv1.ConditionTrue),
			}),
		), "Expected CRD condition 'Established' to be True for CRD %s", name)
}

func (tc *TestContext) GetInstanceName(gvk schema.GroupVersionKind) string {
	return fmt.Sprintf("default-%s", strings.ToLower(gvk.Kind))
}

func (tc *TestContext) CreateComponent(gvk schema.GroupVersionKind) *unstructured.Unstructured {
	instanceName := tc.GetInstanceName(gvk)
	return &unstructured.Unstructured{
		Object: map[string]any{
			"apiVersion": gvk.GroupVersion().String(),
			"kind":       gvk.Kind,
			"metadata":   map[string]any{"name": instanceName},
			"spec":       map[string]any{},
		},
	}
}

// CheckComponentResourceExistsOrNotWithKind validates if a component resource's state and readiness match the expected values.
func (tc *TestContext) CheckComponentResourceExistsOrNotWithKind(shouldExist bool, gvk schema.GroupVersionKind) {
	instanceName := tc.GetInstanceName(gvk)

	// Check if the component CR exists or not depending on the shouldExist flag
	if shouldExist {
		// Define common conditions to match when the component cr should exist
		existConditions := []gTypes.GomegaMatcher{
			// Validate the "Ready" condition for the component CR
			jq.Match(`.status.conditions[] | select(.type == "Ready") | .status == "%s"`, metav1.ConditionTrue),
		}
		// Check if the component CR exists with the specified conditions
		tc.EnsureResourceExists(
			WithMinimalObject(gvk, types.NamespacedName{Name: instanceName}),
			WithCondition(And(existConditions...)))
	} else {
		// Check if the component CR does not exist
		tc.EnsureResourceDoesNotExist(
			WithMinimalObject(gvk, types.NamespacedName{Name: instanceName}),
		)
	}
}

// UpdateComponentStateInDataScienceClusterWithKind updates the management state of a specified component kind in the DataScienceCluster.
//
// This function updates the component's management state in the DataScienceCluster and validates
// that both the spec and status are updated correctly, including the component's Ready condition.
//
// Parameters:
//   - state (operatorv1.ManagementState): The desired management state (e.g., Managed, Removed).
//   - kind (string): The component kind (e.g., "Dashboard", "Workbenches").
func (tc *TestContext) UpdateComponentStateInDataScienceClusterWithKind(state operatorv1.ManagementState, kind string) {
	componentName, conditionKind := getComponentNameFromKind(kind)
	var specPath string
	switch kind {
	case componentApi.DashboardKind:
		specPath = ".spec.components.dashboard.standard.managementState"
	case gvk.AIHub.Kind:
		specPath = ".spec.components.aiHub.managementState"
		conditionKind = "AIHub"
	case componentApi.FeastOperatorKind:
		specPath = ".spec.components.data.featureStore.managementState"
		conditionKind = "Data"
	default:
		specPath = ".spec.components." + componentName + ".managementState"
	}

	readyCondition := metav1.ConditionFalse
	if state == operatorv1.Managed {
		readyCondition = metav1.ConditionTrue
	}

	// Define common conditions to match.
	conditions := []gTypes.GomegaMatcher{
		// Validate that the component's management state is updated correctly
		jq.Match(`%s == "%s"`, specPath, state),

		// Validate the "Ready" condition for the component
		jq.Match(`.status.conditions[] | select(.type == "%sReady") | .status == "%s"`, conditionKind, readyCondition),
	}

	// Update the management state of the component in the DataScienceCluster.
	tc.EventuallyResourcePatched(
		WithMinimalObject(gvk.DataScienceCluster, tc.DataScienceClusterNamespacedName),
		WithMutateFunc(testf.Transform(`%s = "%s"`, specPath, state)),
		WithCondition(And(conditions...)),
	)
}

// EnsureOperatorInstalledWithChannel ensures that an operator is installed via OLM with a specific channel.
//
// This function performs the following steps:
//  1. Creates the operator's namespace if it doesn't exist
//  2. Creates a Subscription for the operator with the specified channel
//  3. Waits for the CSV (ClusterServiceVersion) to reach "Succeeded" phase
//
// Parameters:
//   - nn (types.NamespacedName): The namespace and name of the operator being installed.
//   - channelName (string): The OLM channel to use for the operator installation (e.g., "stable", "alpha").
func (tc *TestContext) EnsureOperatorInstalledWithChannel(nn types.NamespacedName, channelName string) {
	tc.EnsureOperatorHealthy(nn, channelName, nil)
}

// EnsureOperatorInstalledWithGlobalOperatorGroupAndChannel ensures that an operator is installed via OLM with a specific channel.
//
// This function performs the following steps:
//  1. Creates the operator's namespace if it doesn't exist
//  2. Creates an OperatorGroup with global scope in the namespace
//  3. Creates a Subscription for the operator with the specified channel
//  4. Waits for the CSV (ClusterServiceVersion) to reach "Succeeded" phase
//
// Parameters:
//   - nn (types.NamespacedName): The namespace and name of the operator being installed.
//   - channelName (string): The OLM channel to use for the operator installation (e.g., "stable", "alpha").
func (tc *TestContext) EnsureOperatorInstalledWithGlobalOperatorGroupAndChannel(nn types.NamespacedName, channelName string) {
	tc.EnsureOperatorHealthy(nn, channelName, nil)
}

// EnsureOperatorInstalledWithLocalOperatorGroupAndChannel ensures that an operator is installed via OLM with a specific channel.
//
// This function performs the following steps:
//  1. Creates the operator's namespace if it doesn't exist
//  2. Creates an OperatorGroup targeting operator's namespace
//  3. Creates a Subscription for the operator with the specified channel
//  4. Waits for the CSV (ClusterServiceVersion) to reach "Succeeded" phase
//
// Parameters:
//   - nn (types.NamespacedName): The namespace and name of the operator being installed.
//   - channelName (string): The OLM channel to use for the operator installation (e.g., "stable", "alpha").
func (tc *TestContext) EnsureOperatorInstalledWithLocalOperatorGroupAndChannel(nn types.NamespacedName, channelName string) {
	tc.EnsureOperatorHealthy(nn, channelName, []string{nn.Namespace})
}

// EnsureOperatorHealthy validates that an operator is installed and healthy.
// If the operator is not present or unhealthy, it will be installed.
// This function is idempotent and works regardless of how the operator was initially installed.
func (tc *TestContext) EnsureOperatorHealthy(nn types.NamespacedName, channel string, targetNamespaces []string) {
	// Quick health check - if already healthy, we're done
	if tc.isOperatorHealthy(nn, false) {
		return
	}

	// Not healthy - ensure installation
	tc.ensureOperatorInstalled(nn, channel, targetNamespaces, false)

	// Wait for the operator to become healthy
	tc.ensureCSVSucceeded(nn)
}

// ensureOperatorHealthyViaSubscription is like EnsureOperatorHealthy but requires a Subscription —
// a ready ClusterExtension alone is not accepted as healthy. targetNamespaces is the
// OperatorGroup scope to enforce (nil means AllNamespaces). Use this whenever OLMv0 is
// explicitly forced, so a ClusterExtension left from an earlier install cannot hide a missing Subscription.
func (tc *TestContext) ensureOperatorHealthyViaSubscription(nn types.NamespacedName, channel string, targetNamespaces []string) {
	tc.ensureOperatorHealthyViaSubscriptionWithScope(nn, channel, targetNamespaces, true)
}

func (tc *TestContext) ensureOperatorHealthyViaSubscriptionWithScope(
	nn types.NamespacedName,
	channel string,
	targetNamespaces []string,
	correctTargetNamespaces bool,
) {
	// Apply the OperatorGroup scope policy before a healthy Subscription can short-circuit this path.
	tc.ensureOperatorNamespaceExists(nn.Namespace)
	tc.ensureOperatorGroupExists(nn, targetNamespaces, correctTargetNamespaces)

	if tc.isOperatorHealthy(nn, true) {
		return
	}
	tc.ensureOperatorInstalled(nn, channel, targetNamespaces, correctTargetNamespaces)
	tc.ensureCSVSucceeded(nn)
}

// isOperatorHealthy checks if operator CSV is in Succeeded phase.
// When requireSubscription is true, a ready ClusterExtension alone is not considered healthy;
// a Subscription must exist and its CSV must have reached the Succeeded phase.
func (tc *TestContext) isOperatorHealthy(nn types.NamespacedName, requireSubscription bool) bool {
	sub, err := tc.FetchActualSubscription(nn)
	if err != nil || sub == nil {
		if requireSubscription {
			return false
		}
		ready, ceErr := tc.isClusterExtensionReady(nn.Name)
		if ceErr != nil {
			tc.Logf("isOperatorHealthy: ClusterExtension check failed for %s: %v", nn.Name, ceErr)
			return false
		}
		return ready
	}

	// Determine CSV name from subscription status (supports both currentCSV and installedCSV)
	csvName := extractSubscriptionCSVName(sub)
	if csvName == "" {
		return false
	}

	csv, err := fetchResourceSync(
		tc.NewResourceOptions(
			WithMinimalObject(gvk.ClusterServiceVersion, types.NamespacedName{
				Namespace: nn.Namespace,
				Name:      csvName,
			}),
		),
	)

	if err != nil || csv == nil {
		return false
	}

	clusterServiceVersion := &ofapi.ClusterServiceVersion{}
	tc.convertToResource(csv, clusterServiceVersion)

	return clusterServiceVersion.Status.Phase == ofapi.CSVPhaseSucceeded
}

// isClusterExtensionReady returns true if a ClusterExtension with the given name exists
// and reports Installed=True for the current metadata.generation. Non-NotFound/non-NoMatch
// errors are propagated.
func (tc *TestContext) isClusterExtensionReady(name string) (bool, error) {
	obj, err := fetchResourceSync(tc.NewResourceOptions(
		// ClusterExtensions in this codebase are named by exact package name (e.g. "kueue-operator"),
		// so an exact-name Get is correct here.
		WithMinimalObject(gvk.ClusterExtension, types.NamespacedName{Name: name}),
	))
	if err != nil {
		if k8serr.IsNotFound(err) || meta.IsNoMatchError(err) {
			return false, nil
		}
		return false, err
	}
	if obj == nil {
		return false, nil
	}
	return clusterExtensionInstalledAndCurrent(obj), nil
}

// clusterExtensionInstalledAndCurrent reports Installed=True only when the condition's
// observedGeneration matches metadata.generation. Missing or invalid generation values
// are treated as not ready (stale status).
func clusterExtensionInstalledAndCurrent(obj *unstructured.Unstructured) bool {
	generation, found, err := unstructured.NestedInt64(obj.Object, "metadata", "generation")
	if err != nil || !found {
		return false
	}
	conditions, _, _ := unstructured.NestedSlice(obj.Object, "status", "conditions")
	for _, c := range conditions {
		condition, ok := c.(map[string]any)
		if !ok {
			continue
		}
		if condition["type"] != "Installed" || condition["status"] != "True" {
			continue
		}
		observedGen, found, err := unstructured.NestedInt64(condition, "observedGeneration")
		if err != nil || !found || observedGen != generation {
			return false
		}
		return true
	}
	return false
}

// ensureOperatorInstalled performs operator installation, handling pre-existing resources.
func (tc *TestContext) ensureOperatorInstalled(nn types.NamespacedName, channel string, targetNamespaces []string, correctTargetNamespaces bool) {
	tc.ensureOperatorNamespaceExists(nn.Namespace)

	tc.ensureOperatorGroupExists(nn, targetNamespaces, correctTargetNamespaces)
	tc.ensureInstallPlan(nn, channel)
}

func (tc *TestContext) ensureOperatorNamespaceExists(namespace string) {
	tc.EventuallyResourceCreatedOrUpdated(
		WithMinimalObject(gvk.Namespace, types.NamespacedName{Name: namespace}),
		WithCustomErrorMsg("Failed to create namespace '%s'", namespace),
	)
}

// ensureOperatorGroupExists reuses a matching OperatorGroup or creates one. It only
// corrects an existing group's scope when correctTargetNamespaces is true.
func (tc *TestContext) ensureOperatorGroupExists(nn types.NamespacedName, targetNamespaces []string, correctTargetNamespaces bool) {
	existingOG := tc.fetchOperatorGroupInNamespace(nn.Namespace)
	if existingOG != nil {
		// AllNamespaces scope requires both TargetNamespaces and Selector to be absent.
		scopeMatches := slices.Equal(existingOG.Spec.TargetNamespaces, targetNamespaces) &&
			(len(targetNamespaces) != 0 || existingOG.Spec.Selector == nil)
		if scopeMatches || !correctTargetNamespaces {
			return // Preserve an existing group unless scope correction was requested.
		}
	}

	operatorGroupNN := nn
	if existingOG != nil {
		operatorGroupNN.Name = existingOG.Name
	}
	resourceID := resources.FormatNamespacedName(operatorGroupNN)

	tc.EventuallyResourceCreatedOrUpdated(
		WithObjectToCreate(tc.createOperatorGroup(operatorGroupNN, targetNamespaces)),
		WithMutateFunc(func(obj *unstructured.Unstructured) error {
			if len(targetNamespaces) == 0 {
				unstructured.RemoveNestedField(obj.Object, "spec", "targetNamespaces")
				unstructured.RemoveNestedField(obj.Object, "spec", "selector")
				return nil
			}
			return unstructured.SetNestedStringSlice(obj.Object, targetNamespaces, "spec", "targetNamespaces")
		}),
		WithCustomErrorMsg("Failed to create operator group '%s'", resourceID),
	)
}

// fetchOperatorGroupInNamespace discovers any OperatorGroup in the namespace.
func (tc *TestContext) fetchOperatorGroupInNamespace(namespace string) *operatorsv1.OperatorGroup {
	operatorGroups := tc.FetchResources(
		WithMinimalObject(gvk.OperatorGroup, types.NamespacedName{Namespace: namespace}),
		WithListOptions(&client.ListOptions{Namespace: namespace}),
	)

	if len(operatorGroups) == 0 {
		return nil
	}

	og := &operatorsv1.OperatorGroup{}
	tc.convertToResource(&operatorGroups[0], og)

	return og
}

// ensureCSVSucceeded waits for CSV to reach the Succeeded phase.
func (tc *TestContext) ensureCSVSucceeded(nn types.NamespacedName) {
	resourceID := resources.FormatNamespacedName(nn)

	// Fetch Subscription
	subscription := &ofapi.Subscription{}
	tc.FetchTypedResource(subscription,
		WithMinimalObject(gvk.Subscription, nn),
		WithCustomErrorMsg("Failed to fetch Subscription %s", resourceID),
	)

	// Extract CSV name
	csvName := extractSubscriptionCSVName(subscription)
	tc.g.Expect(csvName).NotTo(BeEmpty(), "Subscription %s has no current/installed CSV", resourceID)

	tc.g.Eventually(func(g Gomega) {
		// Fetch CSV
		csv, err := tc.FetchActualClusterServiceVersion(types.NamespacedName{Namespace: nn.Namespace, Name: csvName})
		g.Expect(err).NotTo(HaveOccurred(), "error fetching CSV %s/%s", nn.Namespace, csvName)
		g.Expect(csv).NotTo(BeNil(), "CSV %s/%s not found", nn.Namespace, csvName)
		g.Expect(csv.Status.Phase).To(Equal(ofapi.CSVPhaseSucceeded),
			"CSV %s is not Succeeded: %s", csvName, csv.Status.Phase)
	}).WithTimeout(tc.TestTimeouts.olmOperationTimeout).
		WithPolling(tc.TestTimeouts.defaultEventuallyPollInterval).
		Should(Succeed())
}

// ensureInstallPlan is a helper function that retrieves and approves an operator's InstallPlan,
// then waits for the associated ClusterServiceVersion (CSV) to reach the 'Succeeded' phase.
//
// This function performs the following steps:
//  1. Creates a Subscription for the operator with the specified channel
//  2. Approves the InstallPlan if it's not already approved (required in CI environments)
//  3. Extracts the CSV name from the InstallPlan
//  4. Waits for the CSV to reach 'Succeeded' phase, indicating successful installation
//
// Parameters:
//   - nn (types.NamespacedName): The namespace and name of the operator subscription.
//   - channelName (string): The OLM channel used for the operator installation.
func (tc *TestContext) ensureInstallPlan(nn types.NamespacedName, channelName string) {
	// Construct a resource identifier.
	resourceID := resources.FormatNamespacedName(nn)

	// Retrieve the InstallPlan
	plan := tc.FetchInstallPlan(nn, channelName)

	// in CI InstallPlan is in Manual mode
	if !plan.Spec.Approved {
		tc.ApproveInstallPlan(plan)
	}

	// Retrieve the CSV name from the InstallPlan and ensure it reaches 'Succeeded' phase.
	tc.g.Expect(plan.Spec.ClusterServiceVersionNames).NotTo(BeEmpty(), "No CSV found in InstallPlan for operator '%s'", resourceID)
	csvName := plan.Spec.ClusterServiceVersionNames[0] // Assuming first in the list

	tc.g.Eventually(func(g Gomega) {
		// Fetch CSV
		csv, err := tc.FetchActualClusterServiceVersion(types.NamespacedName{Namespace: nn.Namespace, Name: csvName})
		g.Expect(err).NotTo(HaveOccurred(), "error fetching CSV %s/%s", nn.Namespace, csvName)
		g.Expect(csv).NotTo(BeNil(), "CSV %s/%s not found", nn.Namespace, csvName)

		g.Expect(csv.Status.Phase).To(
			Equal(ofapi.CSVPhaseSucceeded),
			"CSV %s did not reach 'Succeeded' phase", resourceID,
		)
	}).WithTimeout(tc.TestTimeouts.olmOperationTimeout).
		WithPolling(tc.TestTimeouts.defaultEventuallyPollInterval).
		Should(Succeed())
}

// EnsureOperatorInstalledViaClusterExtension installs an operator via OLMv1 ClusterExtension
// and waits for the Installed condition to become True.
// If ClusterExtension CRD is not available on the cluster, skips installation gracefully.
// This allows tests to continue on clusters where OLMv1 is not enabled.
//
//   - nn.Name      = OLM package name (also ClusterExtension resource name)
//   - nn.Namespace = install namespace (where operator pods land)
//   - channel      = OLM channel (e.g. "stable-v1.4")
func (tc *TestContext) EnsureOperatorInstalledViaClusterExtension(nn types.NamespacedName, channel string) {
	// Probe for OLMv1 availability: fetch minimal ClusterExtension to check if CRD exists
	_, err := fetchResourceSync(tc.NewResourceOptions(
		WithMinimalObject(gvk.ClusterExtension, types.NamespacedName{Name: "probe"}),
	))

	// If ClusterExtension CRD doesn't exist, OLMv1 is not available — fall back to OLMv0
	if meta.IsNoMatchError(err) {
		if tc.ForceOLMVersion == "v1" {
			tc.g.Expect(err).NotTo(HaveOccurred(),
				"--force-olm-version=v1 requires OLMv1 support but ClusterExtension CRD is not available on this cluster")
			return
		}
		tc.Logf("OLMv1 not available on this cluster; falling back to OLMv0 for %s", nn.Name)
		// Use global OperatorGroup for OLMv0 fallback since operators like Kueue require AllNamespaces mode
		tc.EnsureOperatorInstalledWithGlobalOperatorGroupAndChannel(nn, channel)
		return
	}

	// Fail on any other error during probe (not just missing CRD)
	tc.g.Expect(err).NotTo(HaveOccurred(), "failed to probe for OLMv1 availability")

	// OLMv1 is available, proceed with ClusterExtension install
	tc.ensureClusterExtensionSAExists(nn)
	tc.ensureClusterExtensionInstalled(nn, channel)
	tc.ensureClusterExtensionReady(nn.Name)
}

// clusterExtensionSAName returns the ServiceAccount / ClusterRoleBinding name for a ClusterExtension installer.
func clusterExtensionSAName(packageName string) string {
	return "olmv1-installer-" + packageName
}

// ensureClusterExtensionSAExists creates the ServiceAccount and ClusterRoleBinding required
// by ClusterExtension.spec.serviceAccount (mandatory in operator-controller v1.7.0 / OCP 4.20).
// Uses cluster-admin for simplicity. When spec.serviceAccount is removed in
// operator-controller v1.11 (OCP 4.22+), drop the SA and ClusterRoleBinding.
func (tc *TestContext) ensureClusterExtensionSAExists(nn types.NamespacedName) {
	tc.EventuallyResourceCreatedOrUpdated(
		WithMinimalObject(gvk.Namespace, types.NamespacedName{Name: nn.Namespace}),
	)
	saName := clusterExtensionSAName(nn.Name)
	tc.EventuallyResourceCreatedOrUpdated(
		WithObjectToCreate(&corev1.ServiceAccount{
			ObjectMeta: metav1.ObjectMeta{Name: saName, Namespace: nn.Namespace},
		}),
	)
	tc.EventuallyResourceCreatedOrUpdated(
		WithObjectToCreate(&rbacv1.ClusterRoleBinding{
			ObjectMeta: metav1.ObjectMeta{Name: saName},
			RoleRef:    rbacv1.RoleRef{APIGroup: "rbac.authorization.k8s.io", Kind: "ClusterRole", Name: "cluster-admin"},
			Subjects:   []rbacv1.Subject{{Kind: "ServiceAccount", Name: saName, Namespace: nn.Namespace}},
		}),
	)
}

// ensureClusterExtensionInstalled creates a ClusterExtension for the given operator.
// Assumes OLMv1 is available (caller probes in EnsureOperatorInstalledViaClusterExtension).
// Fetch-first: spec.namespace and spec.serviceAccount.name are immutable (CEL self == oldSelf).
// EventuallyResourceCreatedOrUpdated must not be used when the resource may already exist.
func (tc *TestContext) ensureClusterExtensionInstalled(nn types.NamespacedName, channel string) {
	existing, err := fetchResourceSync(tc.NewResourceOptions(
		WithMinimalObject(gvk.ClusterExtension, types.NamespacedName{Name: nn.Name}),
	))
	tc.g.Expect(err).NotTo(HaveOccurred())
	if err == nil && existing != nil {
		return
	}
	tc.EventuallyResourceCreatedOrUpdated(
		WithObjectToCreate(&unstructured.Unstructured{
			Object: map[string]any{
				"apiVersion": "olm.operatorframework.io/v1",
				"kind":       "ClusterExtension",
				"metadata":   map[string]any{"name": nn.Name},
				"spec": map[string]any{
					"namespace":      nn.Namespace,
					"serviceAccount": map[string]any{"name": clusterExtensionSAName(nn.Name)},
					"source": map[string]any{
						"sourceType": "Catalog",
						"catalog": map[string]any{
							"packageName": nn.Name,
							"channels":    []any{channel},
							"selector": map[string]any{
								"matchLabels": map[string]any{
									"olm.operatorframework.io/metadata.name": "openshift-redhat-operators",
								},
							},
						},
					},
				},
			},
		}),
		WithCustomErrorMsg("Failed to create ClusterExtension '%s'", nn.Name),
	)
}

// ensureClusterExtensionReady waits for the ClusterExtension to report Installed=True
// with observedGeneration matching metadata.generation.
func (tc *TestContext) ensureClusterExtensionReady(name string) {
	tc.EnsureResourceExists(
		WithMinimalObject(gvk.ClusterExtension, types.NamespacedName{Name: name}),
		WithCondition(jq.Match(
			`.metadata.generation as $generation | .status.conditions[] | select(.type == "Installed") | .status == "True" and .observedGeneration == $generation`,
		)),
		WithCustomErrorMsg("ClusterExtension '%s' did not reach Installed=True for current generation", name),
		WithEventuallyTimeout(tc.TestTimeouts.olmOperationTimeout),
	)
}

// registerCleanup registers a t.Cleanup() handler that deletes a resource when the test completes.
// This ensures resources are cleaned up even on test failure or timeout.
// Cleanup is best-effort and non-fatal: errors are logged but never asserted,
// so a cleanup failure cannot mask the original test failure.
func (tc *TestContext) registerCleanup(ro *ResourceOptions) {
	// Capture GVK and NN to avoid closure over the mutable ResourceOptions
	cleanupGVK := ro.GVK
	cleanupNN := ro.NN
	ro.CleanupT.Cleanup(func() {
		tc.bestEffortDeleteResource(cleanupGVK, cleanupNN)
	})
}

// bestEffortDeleteResource removes finalizers, issues a delete, and waits for the
// resource to be gone. It never calls tc.g.Expect, so it is safe to use inside
// t.Cleanup handlers where assertion failures would mask the original test failure.
// NotFound/NoMatch errors are silently ignored; all other errors are logged.
func (tc *TestContext) bestEffortDeleteResource(resGVK schema.GroupVersionKind, nn types.NamespacedName) {
	defer func() {
		if r := recover(); r != nil {
			tc.Logf("cleanup: best-effort delete panicked for %s %s: %v", resGVK, nn, r)
		}
	}()

	// Remove finalizers before deletion (best-effort, errors are intentionally ignored)
	tc.tryRemoveFinalizers(resGVK, nn)

	// Issue the delete without assertions — use the raw error return
	err := tc.g.Delete(resGVK, nn).Get()
	if err != nil {
		if meta.IsNoMatchError(err) || k8serr.IsNotFound(err) {
			return // CRD or resource already gone — nothing to clean up
		}
		tc.Logf("cleanup: best-effort delete failed for %s %s: %v", resGVK, nn, err)
		return
	}

	// Poll until the resource is gone, without Gomega assertions
	tc.waitForDeletionBestEffort(resGVK, nn)
}

// waitForDeletionBestEffort polls until a resource is fully deleted.
// It never calls tc.g.Expect, so a timeout here is logged but does not fail the test.
func (tc *TestContext) waitForDeletionBestEffort(gvk schema.GroupVersionKind, nn types.NamespacedName) {
	timeout := tc.TestTimeouts.mediumEventuallyTimeout
	interval := tc.TestTimeouts.defaultEventuallyPollInterval

	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		u := resources.GvkToUnstructured(gvk)
		err := tc.g.Client().Get(tc.g.Context(), nn, u)
		if k8serr.IsNotFound(err) || meta.IsNoMatchError(err) {
			return // Resource is gone
		}
		if err != nil {
			tc.Logf("cleanup: unexpected error polling for deletion of %s %s: %v", gvk, nn, err)
			return
		}
		time.Sleep(interval)
	}
	tc.Logf("cleanup: timed out waiting for %s %s to be deleted", gvk, nn)
}

// DeleteResource deletes a specific Kubernetes resource by name.
//
// Behavior is controlled by the following optional flags:
//   - WithIgnoreNotFound: If true, skips existence check and ignores NotFound errors during deletion.
//   - WithWaitForDeletion: If true, waits until the resource is fully deleted from the cluster.
//   - WithWaitForRecreation: If true, waits for the resource to be recreated after deletion (useful for managed resources).
//   - WithRemoveFinalizersOnDelete: If true, removes all finalizers after deletion (while Terminating) to prevent stuck deletions.
//   - WithClientDeleteOptions: Configures deletion behavior (e.g., propagation policy).
//
// Parameters:
//   - opts(...ResourceOpts): Optional options for configuring the resource and deletion behavior.
func (tc *TestContext) DeleteResource(opts ...ResourceOpts) {
	// Create a ResourceOptions object based on the provided opts.
	ro := tc.NewResourceOptions(opts...)

	if !ro.IgnoreNotFound {
		// Ensure the resource exists before attempting deletion
		tc.EnsureResourceExists(
			WithMinimalObject(ro.GVK, ro.NN),
			WithCustomErrorMsg("Expected %s instance %s to exist before attempting deletion", ro.GVK.Kind, ro.ResourceID),
		)
	}

	// Perform the delete and handle errors appropriately
	err := tc.g.Delete(ro.GVK, ro.NN, ro.ClientDeleteOptions).Get()

	// Handle errors that should cause early return when IgnoreNotFound is true
	if err != nil && ro.IgnoreNotFound {
		if meta.IsNoMatchError(err) || k8serr.IsNotFound(err) {
			return // CRD doesn't exist or resource already gone - nothing to delete or wait for
		}
	}

	// For all remaining cases, expect success
	tc.g.Expect(err).NotTo(HaveOccurred(), "Failed to delete %s instance %s", ro.GVK.Kind, ro.ResourceID)

	// Remove finalizers AFTER the delete so the resource already has a
	// deletionTimestamp. This prevents a running controller from re-adding
	// its finalizer between the strip and the delete.
	if ro.RemoveFinalizersOnDelete {
		tc.tryRemoveFinalizers(ro.GVK, ro.NN)
	}

	if ro.WaitForDeletion {
		opts = append(opts, WithCustomErrorMsg("Resource %s instance %s was not fully deleted", ro.GVK.Kind, ro.ResourceID))
		tc.EnsureResourceGone(opts...)
	}

	if ro.WaitForRecreation {
		// Wait for the resource to be recreated after deletion
		// This helps with controllers that immediately recreate managed resources
		tc.EnsureResourceExists(
			WithMinimalObject(ro.GVK, ro.NN),
			WithCustomErrorMsg("Resource %s instance %s was not recreated after deletion", ro.GVK.Kind, ro.ResourceID),
		)
	}
}

// DeleteResources deletes all Kubernetes resources of a specific type matching the given criteria.
// It uses DeleteAllOf internally for efficient bulk deletion without requiring pre-fetching.
//
// Important: When deleting resources in a specific namespace, use WithNamespaceFilter() instead of setting
// the Namespace field in WithMinimalObject(). The Namespace in NamespacedName is ignored for bulk operations.
//
// Behavior is controlled by the following optional flags:
//   - WithAcceptableErrMatcher: If set, errors matching the provided matcher are treated as acceptable.
//   - WithNamespaceFilter: Filters deletion to resources in a specific namespace.
//   - WithDeleteAllOfOptions: Configures the bulk deletion criteria (e.g., label selectors, field selectors).
//   - WithWaitForDeletion: If true, waits until all matching resources are fully deleted from the cluster.
//
// Parameters:
//   - opts(...ResourceOpts): Optional options for configuring the resource type and deletion behavior.
func (tc *TestContext) DeleteResources(opts ...ResourceOpts) {
	// Create a ResourceOptions object based on the provided opts.
	ro := tc.NewResourceOptions(opts...)

	// Perform the bulk delete using the configured DeleteAllOfOptions
	err := tc.g.DeleteAll(
		ro.GVK,
		ro.DeleteAllOfOptions...,
	).Get()

	if err != nil && ro.AcceptableErrMatcher != nil {
		tc.g.Expect(err).To(ro.AcceptableErrMatcher, unexpectedErrorMismatchMsg, ro.AcceptableErrMatcher, err, ro.GVK.Kind)

		return
	}

	tc.g.Expect(err).NotTo(HaveOccurred(), "Failed to delete %s resources", ro.GVK.Kind)

	if ro.WaitForDeletion {
		// Wait for all matching resources to be gone
		tc.EnsureResourcesGone(opts...)
	}
}

// EnsureResourceDeletedThenRecreated provides a robust deletion-recreation test pattern
// that handles the race condition between client deletion and controller recreation.
//
// This function:
//  1. Captures the original resource's UID and ResourceVersion
//  2. Deletes the resource using DeleteResource (respects all deletion options)
//  3. Waits for the controller to recreate it with a new UID/ResourceVersion
//  4. Verifies the recreated resource has different identity metadata
//
// Behavior is controlled by the following optional flags:
//   - All DeleteResource options are supported for the deletion phase.
//
// Parameters:
//   - opts(...ResourceOpts): Optional options for configuring the deletion and recreation behavior.
//
// Returns:
//   - *unstructured.Unstructured: The recreated resource with new UID and ResourceVersion.
func (tc *TestContext) EnsureResourceDeletedThenRecreated(opts ...ResourceOpts) *unstructured.Unstructured {
	ro := tc.NewResourceOptions(opts...)

	// Step 1: Capture original resource metadata
	originalResource, err := fetchResourceSync(ro)
	if err != nil {
		tc.g.Expect(err).NotTo(HaveOccurred(), "Failed to fetch resource %s %s before deletion", ro.GVK.Kind, ro.ResourceID)
	}
	tc.g.Expect(originalResource).NotTo(BeNil(), "Resource %s %s should exist before deletion", ro.GVK.Kind, ro.ResourceID)

	originalUID := originalResource.GetUID()
	originalResourceVersion := originalResource.GetResourceVersion()

	// Step 2: Delete the resource using standard deletion
	tc.DeleteResource(opts...)

	// Step 2.5: Ensure the resource is actually deleted before looking for recreation
	deletionCheck := tc.g.Eventually(func(g Gomega) {
		// Use direct client.Get() instead of fetchResource() to avoid nested Eventually calls
		u, err := fetchResourceSync(ro)
		if err != nil {
			// For NotFound errors, the resource is successfully deleted
			if k8serr.IsNotFound(err) {
				return // Resource is successfully deleted
			}
			g.Expect(err).NotTo(HaveOccurred(), "Failed to fetch %s %s during deletion check", ro.GVK.Kind, ro.ResourceID)
			return // This fails the Eventually iteration, causing retry
		}
		if u == nil {
			return // Resource is successfully deleted or not found
		}
		// If resource still exists, check if it has the same UID (deletion not acknowledged yet)
		g.Expect(u.GetUID()).NotTo(Equal(originalUID),
			"Resource deletion not yet acknowledged: resource still exists with original UID")
		// If it has a different UID, it was already recreated, which is fine
	})

	ro.applyEventuallyTimeouts(deletionCheck).Should(Succeed(), "Resource %s %s deletion was not acknowledged within timeout", ro.GVK.Kind, ro.ResourceID)

	// Step 3: Wait for controller to recreate with new identity
	// (UID-based verification automatically handles deletion acknowledgment)

	// Brief wait to allow controller-runtime cache to update after deletion
	// This prevents cache staleness issues where operator thinks deleted resource still exists
	time.Sleep(controllerCacheRefreshDelay)

	var recreatedResource *unstructured.Unstructured
	var recreationAborted bool
	var recreationAbortReason string

	recreationCheck := tc.g.Eventually(func(g Gomega) {
		// Stop polling normally when the caller reports that recreation is no longer
		// expected. The test is skipped after the assertion returns so we do not call
		// runtime.Goexit from inside the Gomega polling callback.
		if stop, reason := ro.checkRecreationAbort(); stop {
			recreationAborted = true
			recreationAbortReason = reason
			return
		}

		// Poll without nesting Eventually to avoid compounded timeouts
		// Use direct client.Get() instead of fetchResource() to avoid nested Eventually calls
		u, err := fetchResourceSync(ro)
		g.Expect(err).NotTo(HaveOccurred(), "Failed to fetch %s %s", ro.GVK.Kind, ro.ResourceID)
		g.Expect(u).NotTo(BeNil(), "Expected %s %s to be recreated", ro.GVK.Kind, ro.ResourceID)
		recreatedResource = u

		// Verify it's actually a new resource (different UID)
		newUID := recreatedResource.GetUID()
		newResourceVersion := recreatedResource.GetResourceVersion()

		g.Expect(newUID).NotTo(Equal(originalUID),
			"Recreated resource should have different UID. Original: %s, New: %s", originalUID, newUID)
		g.Expect(newResourceVersion).NotTo(Equal(originalResourceVersion),
			"Recreated resource should have different ResourceVersion. Original: %s, New: %s",
			originalResourceVersion, newResourceVersion)

		// If a condition is provided, check it on the recreated resource
		if ro.Condition != nil {
			applyMatchers(g, ro.ResourceID, ro.GVK, recreatedResource, nil, ro.Condition, ro.CustomErrorArgs)
		}
	})

	ro.applyEventuallyTimeouts(recreationCheck).Should(Succeed(),
		"Resource %s %s was not properly recreated with new identity", ro.GVK.Kind, ro.ResourceID)

	if recreationAborted {
		ro.RecreationAbortT.Skipf(
			"Skipping deletion recovery for %s %s: %s",
			ro.GVK.Kind, ro.ResourceID, recreationAbortReason,
		)
	}

	return recreatedResource
}

// FetchInstallPlanName retrieves the name of the InstallPlan associated with a subscription.
// It ensures that the subscription exists (or is created) and then retrieves the InstallPlan name.
// This function does not return an error, it will panic if anything goes wrong (such as a missing InstallPlanRef).
//
// Parameters:
//   - name (string): The name of the Subscription to check.
//   - ns (string): The namespace of the Subscription.
//
// Returns:
//   - string: The name of the InstallPlan associated with the Subscription.
func (tc *TestContext) FetchInstallPlanName(nn types.NamespacedName, channelName string) string {
	// Ensure the subscription exists or is created
	u := tc.EnsureSubscriptionExistsOrCreate(nn, channelName)

	// Convert the Unstructured object to Subscription and assert no error
	sub := &ofapi.Subscription{}
	tc.convertToResource(u, sub)

	// Return the name of the InstallPlan
	return sub.Status.InstallPlanRef.Name
}

// FetchInstallPlan retrieves the InstallPlan associated with a Subscription by its name and namespace.
// It ensures the Subscription exists (or is created) and fetches the InstallPlan object by its name and namespace.
//
// Parameters:
//   - name (string): The name of the Subscription to check.
//   - ns (string): The namespace of the Subscription.
//
// Returns:
//   - *ofapi.InstallPlan: The InstallPlan associated with the Subscription.
func (tc *TestContext) FetchInstallPlan(nn types.NamespacedName, channelName string) *ofapi.InstallPlan {
	// Retrieve the InstallPlan name using getInstallPlanName (ensuring Subscription exists if necessary)
	planName := tc.FetchInstallPlanName(nn, channelName)

	// Ensure the InstallPlan exists and retrieve the object.
	installPlan := &ofapi.InstallPlan{}
	tc.FetchTypedResource(
		installPlan,
		WithMinimalObject(gvk.InstallPlan, types.NamespacedName{Namespace: nn.Namespace, Name: planName}),
		WithCustomErrorMsg("InstallPlan %s was expected to exist but was not found", planName),
	)

	// Return the InstallPlan object
	return installPlan
}

// FetchActualClusterServiceVersion retrieves a ClusterServiceVersion (CSV) for an operator by name and namespace.
// If the CSV does not exist, the function will fail the test using Gomega assertions.
// It does not use eventually
//
// Parameters:
//   - nn (types.NamespacedName): The coordinates of the ClusterServiceVersion to retrieve.
//
// Returns:
//   - *ofapi.ClusterServiceVersion: A pointer to the retrieved ClusterServiceVersion object.
func (tc *TestContext) FetchActualClusterServiceVersion(nn types.NamespacedName) (*ofapi.ClusterServiceVersion, error) {
	// Fetch CSV synchronously to avoid nested Eventually.
	csvU, err := fetchResourceSync(tc.NewResourceOptions(
		WithMinimalObject(gvk.ClusterServiceVersion, nn),
		WithCustomErrorMsg("Failed to fetch CSV %s/%s", nn.Namespace, nn.Name),
	))
	if err != nil {
		if meta.IsNoMatchError(err) {
			return nil, nil
		}
		return nil, err
	}
	if csvU == nil {
		return nil, nil
	}
	csv := &ofapi.ClusterServiceVersion{}
	tc.convertToResource(csvU, csv)

	return csv, nil
}

// FetchClusterVersion retrieves the ClusterVersion for the cluster.
// If the ClusterVersion does not exist, the function will fail the test using Gomega assertions.
//
// Returns:
//   - *configv1.ClusterVersion: A pointer to the retrieved ClusterVersion object.
func (tc *TestContext) FetchClusterVersion() *configv1.ClusterVersion {
	// Retrieve the ClusterVersion
	cv := &configv1.ClusterVersion{}
	tc.FetchTypedResource(cv, WithMinimalObject(gvk.ClusterVersion, types.NamespacedName{Name: cluster.OpenShiftVersionObj}))

	// Assert that we found the ClusterVersion
	tc.g.Expect(cv).NotTo(BeNil(), "ClusterVersion not found")

	return cv
}

// FetchPlatformRelease retrieves the platform release name from the DSCInitialization resource.
//
// This function ensures that the DSCInitialization resource and its status exist before accessing
// the release name. If any required field is missing, the function will fail the test using Gomega assertions.
//
// Returns:
//   - common.Platform: The platform release name retrieved from the DSCInitialization resource.
func (tc *TestContext) FetchPlatformRelease() common.Platform {
	// In XKS platform (KinD), the platform release name is XKS
	if tc.IsXKS() {
		return cluster.XKS
	}

	// Fetch the DSCInitialization object
	dsci := tc.FetchDSCInitialization()

	// Ensure that the DSCInitialization object has a non-nil release name
	tc.g.Expect(dsci.Status.Release.Name).NotTo(BeEmpty(), "DSCI release name should not be empty")

	return dsci.Status.Release.Name
}

// FetchDSCInitialization retrieves the DSCInitialization resource.
//
// This function ensures that the DSCInitialization resource exists and then retrieves it
// as a strongly typed object.
//
// Returns:
//   - *dsciv2.DSCInitialization: The retrieved DSCInitialization object.
func (tc *TestContext) FetchDSCInitialization() *dsciv2.DSCInitialization {
	// In XKS, DSCInitialization does not exist, so returning nil
	if tc.IsXKS() {
		return nil
	}

	// Ensure the DSCInitialization exists and retrieve the object
	dsci := &dsciv2.DSCInitialization{}
	tc.FetchTypedResource(dsci, WithMinimalObject(gvk.DSCInitialization, tc.DSCInitializationNamespacedName))

	return dsci
}

// FetchDataScienceCluster retrieves the DataScienceCluster resource.
//
// This function ensures that the DataScienceCluster resource exists and then retrieves it
// as a strongly typed object.
//
// Returns:
//   - *dsciv2.DataScienceCluster: The retrieved DataScienceCluster object.
func (tc *TestContext) FetchDataScienceCluster() *dscApi.DataScienceCluster {
	// In XKS, DataScienceCluster does not exist, so returning nil
	if tc.IsXKS() {
		return nil
	}

	// Ensure the DataScienceCluster exists and retrieve the object
	dsc := &dscApi.DataScienceCluster{}
	tc.FetchTypedResource(dsc, WithMinimalObject(gvk.DataScienceCluster, tc.DataScienceClusterNamespacedName))

	return dsc
}

// IsXKS checks if the platform is XKS (External Kubernetes Service)
//
//	Returns:
//	  - bool: True if the platform is XKS, false otherwise.
func (tc *TestContext) IsXKS() bool {
	// In XKS platform (KinD), the cluster type is Kubernetes
	return cluster.GetClusterInfo().Type == cluster.ClusterTypeKubernetes
}

// SkipIfXKSCluster is used to skip a test if the platform where its being executed is XKS.
func (tc *TestContext) SkipIfXKSCluster(t *testing.T) {
	t.Helper()

	if tc.IsXKS() {
		t.Skip("Skipping test because it is not supported on XKS platform")
	}
}

// EnsurePlatformCR creates the Platform CR if it does not exist. On
// OpenShift the DSC controller creates it via syncPlatformCR; on xKS
// there is no DSC controller so the E2E test must create it.
func (tc *TestContext) EnsurePlatformCR(t *testing.T) {
	t.Helper()

	platform := &unstructured.Unstructured{
		Object: map[string]any{
			"apiVersion": gvk.Platform.GroupVersion().String(),
			"kind":       gvk.Platform.Kind,
			"metadata":   map[string]any{"name": platformInstanceName},
			"spec":       map[string]any{},
		},
	}

	tc.EventuallyResourceCreatedOrUpdated(
		WithObjectToCreate(platform),
		WithEventuallyTimeout(30*time.Second),
	)
}

// SetModuleStateInPlatformCR patches the Platform CR to set a module's
// managementState. Used on xKS to enable/disable modules via the Platform CR.
func (tc *TestContext) SetModuleStateInPlatformCR(t *testing.T, moduleName string, state operatorv1.ManagementState) {
	t.Helper()

	tc.EventuallyResourcePatched(
		WithMinimalObject(gvk.Platform, tc.PlatformNamespacedName),
		WithMutateFunc(testf.Transform(`.spec.modules.%s.managementState = "%s"`, moduleName, state)),
	)
}

// FetchResource ensures a Kubernetes resource exists and retrieves it as an Unstructured object.
//
// Parameters:
//   - opts(...ResourceOpts): Functional options to configure the resource retrieval.
//
// Returns:
//   - *unstructured.Unstructured: The retrieved resource in unstructured format.
func (tc *TestContext) FetchResource(opts ...ResourceOpts) *unstructured.Unstructured {
	// Create a ResourceOptions object based on the provided opts.
	ro := tc.NewResourceOptions(opts...)

	// Use fetchResource to attempt to fetch the resources with retries
	r, _ := fetchResource(ro)

	return r
}

// FetchTypedResource ensures a Kubernetes resource exists and retrieves it as a typed object.
//
// This function first ensures the resource exists using `EnsureResourceExists`, then converts
// the Unstructured object into the provided typed object.
//
// Parameters:
//   - obj (client.Object): The target object where the retrieved resource should be stored.
//   - opts(...ResourceOpts): Functional options to configure the resource retrieval.
//
// Panics:
//   - If the resource does not exist.
//   - If conversion from Unstructured to the typed object fails.
func (tc *TestContext) FetchTypedResource(obj client.Object, opts ...ResourceOpts) {
	// Ensure the resource exists and retrieve the object
	u := tc.EnsureResourceExists(opts...)

	// Convert and store it in the provided object
	tc.convertToResource(u, obj)
}

// FetchResources fetches a list of Kubernetes resources from the cluster and fails the test if retrieval fails.
//
// Parameters:
//   - opts(...ResourceOpts): Optional functional arguments that customize the behavior of the operation.
//
// Returns:
//   - []unstructured.Unstructured: A list of resources fetched from the cluster.
func (tc *TestContext) FetchResources(opts ...ResourceOpts) []unstructured.Unstructured {
	// Create a ResourceOptions object based on the provided opts.
	ro := tc.NewResourceOptions(opts...)

	// Use fetchResources to attempt to fetch the resources with retries
	resourcesList, _ := fetchResources(ro)

	return resourcesList
}

// ApproveInstallPlan approves the provided InstallPlan by applying a patch to update its approval status.
//
// This function performs the following steps:
// 1. Prepares the InstallPlan object with the necessary changes to approve it.
// 2. Sets up patch options, including force applying the patch with the specified field manager.
// 3. Applies the patch to update the InstallPlan, marking it as approved automatically.
// 4. Asserts that no error occurs during the patch application process.
//
// Parameters:
//   - plan (*ofapi.InstallPlan): The InstallPlan object that needs to be approved.
func (tc *TestContext) ApproveInstallPlan(plan *ofapi.InstallPlan) {
	// Prepare the InstallPlan object to be approved
	obj := tc.createInstallPlan(plan.Name, plan.Namespace, plan.Spec.ClusterServiceVersionNames)

	// Convert InstallPlan to unstructured and use new Apply API
	u, err := runtime.DefaultUnstructuredConverter.ToUnstructured(obj)
	if err != nil {
		tc.g.Expect(err).NotTo(HaveOccurred(), "Failed to convert InstallPlan to unstructured: %v", err)
		return
	}
	unstrObj := &unstructured.Unstructured{Object: u}

	// Apply using new client.Apply API with typed options
	err = tc.Client().Apply(tc.Context(),
		client.ApplyConfigurationFromUnstructured(unstrObj),
		client.FieldOwner(dscInstanceName),
		client.ForceOwnership,
	)
	tc.g.Expect(err).
		NotTo(
			HaveOccurred(),
			"Failed to approve InstallPlan %s in namespace %s: %v", obj.Name, obj.Namespace, err,
		)
}

// CheckOperatorExists checks if an operator with name starting with operatorNamePrefix exists.
//
// This function searches for operators (CSVs) in the cluster that match the given name prefix.
// It's commonly used to verify operator installation status before performing operator-dependent tests.
//
// Parameters:
//   - operatorNamePrefix (string): The prefix of the operator name to search for.
//
// Returns:
//   - bool: True if an operator matching the prefix is found, false otherwise.
//   - error: Any error encountered during the search operation.
func (tc *TestContext) CheckOperatorExists(operatorNamePrefix string) (bool, error) {
	operatorInfo, err := olm.OperatorExists(tc.Context(), tc.Client(), operatorNamePrefix)
	if err != nil {
		if errors.Is(err, olm.ErrOperatorNotInstalled) || meta.IsNoMatchError(err) {
			return tc.isClusterExtensionReady(operatorNamePrefix)
		}
		return false, err
	}
	return operatorInfo != nil, nil
}

// EnsureWebhookBlocksResourceCreation verifies that webhook validation blocks creation of resources with invalid values.
//
// This function attempts to create a resource and expects the operation to fail with a BadRequest error from the webhook.
// It validates that the error message contains expected content such as field names and invalid values.
//
// Parameters:
//   - opts (...ResourceOpts): Optional functional arguments that customize the behavior of the operation.
func (tc *TestContext) EnsureWebhookBlocksResourceCreation(opts ...ResourceOpts) {
	tc.EnsureWebhookBlocksOperation(func() error {
		ro := tc.NewResourceOptions(opts...)
		_, err := tc.g.Create(ro.Obj, ro.NN).Get()
		return err
	}, "creation", opts...)
}

// EnsureWebhookBlocksResourceUpdate verifies that webhook validation blocks updates to resources with invalid values.
//
// This function attempts to update a resource using the provided mutation function and expects the operation to fail
// with a Forbidden error from the webhook. It validates that the error message contains expected invalid values.
//
// Parameters:
//   - opts (...ResourceOpts): Optional functional arguments that customize the behavior of the operation.
func (tc *TestContext) EnsureWebhookBlocksResourceUpdate(opts ...ResourceOpts) {
	tc.EnsureWebhookBlocksOperation(func() error {
		ro := tc.NewResourceOptions(opts...)
		_, err := tc.g.Update(ro.GVK, ro.NN, ro.MutateFunc).Get()
		return err
	}, "update", opts...)
}

// convertToResource converts an Unstructured object to the specified resource type.
// It asserts that no error occurs during the conversion.
// EnsureWebhookBlocksOperation verifies that webhook validation blocks a specific operation.
//
// This is the core generic function that handles webhook validation testing for any operation.
// It expects the operation to fail with a Forbidden error from the webhook and validates
// that the error message contains expected patterns.
//
// Parameters:
//   - operation (func() error): The operation function that should be blocked by the webhook.
//   - operationType (string): A descriptive name for the operation type (e.g., "creation", "update").
//   - opts (...ResourceOpts): Optional functional arguments that customize the behavior.
func (tc *TestContext) EnsureWebhookBlocksOperation(operation func() error, operationType string, opts ...ResourceOpts) {
	// Create a ResourceOptions object based on the provided opts.
	ro := tc.NewResourceOptions(opts...)

	eventually := tc.g.Eventually(func(g Gomega) {
		// Execute the operation that should be blocked
		err := operation()

		// Handle error validation based on WithAcceptableErr or default webhook validation
		if ro.AcceptableErrMatcher != nil {
			// WithAcceptableErr was specified - validate specific error type
			g.Expect(err).To(ro.AcceptableErrMatcher, "Expected specific error type but got: %v", err)
			return
		}

		// Default webhook validation behavior
		// Expect the operation to fail
		g.Expect(err).To(HaveOccurred(),
			defaultErrorMessageIfNone(
				"Expected %s of %s resource to fail due to webhook validation",
				[]any{operationType, ro.GVK.Kind},
				ro.CustomErrorArgs,
			)...)

		// Validate that it's a webhook validation error, not an infrastructure issue
		tc.validateWebhookError(g, err, operationType, ro)
	})

	ro.applyEventuallyTimeouts(eventually).Should(Succeed(), defaultErrorMessageIfNone(
		"Failed to validate webhook blocking behavior for %s of %s resource",
		[]any{operationType, ro.GVK.Kind},
		ro.CustomErrorArgs,
	)...)
}

// UninstallOperator uninstalls an operator installed via OLMv0 (Subscription/CSV/InstallPlan)
// and/or OLMv1 (ClusterExtension). Missing resources are ignored so this is safe for cleanup
// regardless of which install path was used.
//
// OLMv0:
//  1. Fetch Subscription if present
//  2. Delete Subscription, then related CSV and InstallPlan
//
// OLMv1:
//  1. Delete ClusterExtension named after the package (nn.Name)
//  2. Delete the installer ServiceAccount and ClusterRoleBinding created at install time
//
// Parameters:
//   - operatorNamespacedName (types.NamespacedName): package/subscription name and install namespace
//   - opts (variadic ResourceOpts): Optional resource options. ClusterExtension deletion waits
//     by default (WithWaitForDeletion(true)); pass WithWaitForDeletion(false) to override.
func (tc *TestContext) UninstallOperator(operatorNamespacedName types.NamespacedName, opts ...ResourceOpts) {
	tc.uninstallOperatorViaSubscription(operatorNamespacedName, opts...)
	tc.uninstallOperatorViaClusterExtension(operatorNamespacedName, opts...)
}

// uninstallOperatorViaSubscription removes OLMv0 Subscription, CSV, and InstallPlan.
// Gracefully handles missing operators (common in cleanup).
func (tc *TestContext) uninstallOperatorViaSubscription(operatorNamespacedName types.NamespacedName, opts ...ResourceOpts) {
	// Construct a resource identifier.
	resourceID := resources.FormatNamespacedName(operatorNamespacedName)

	// Create subscription options with default settings
	subscriptionOpts := make([]ResourceOpts, 0, 2+len(opts))
	subscriptionOpts = append(subscriptionOpts,
		WithMinimalObject(gvk.Subscription, operatorNamespacedName),
		WithIgnoreNotFound(true),
	)
	// Merge with provided options (provided options override defaults)
	subscriptionOpts = append(subscriptionOpts, opts...)

	// Fetch the subscription if it exists.
	sub, err := tc.FetchActualSubscription(operatorNamespacedName)
	if err != nil {
		// Log error but don't fail immediately, as this is often used in cleanup
		tc.Logf("Error fetching Subscription %s: %v", resourceID, err)
		return
	}
	if sub == nil {
		return
	}

	// Extract CSV and InstallPlan names with proper error handling
	csv := extractSubscriptionCSVName(sub)
	foundCSV := csv != ""

	installPlan := ""
	if sub.Status.InstallPlanRef != nil {
		installPlan = sub.Status.InstallPlanRef.Name
	}

	namespace := sub.Namespace
	tc.g.Expect(namespace).NotTo(BeEmpty(),
		"Subscription %s should have a namespace", operatorNamespacedName.Name)

	// Delete subscription first - this prevents new installations
	tc.DeleteResource(subscriptionOpts...)

	// Delete CSV if found and valid
	if foundCSV {
		csvOpts := make([]ResourceOpts, 0, 2+len(opts))
		csvOpts = append(csvOpts, WithIgnoreNotFound(true), WithMinimalObject(gvk.ClusterServiceVersion, types.NamespacedName{Name: csv, Namespace: namespace}))
		csvOpts = append(csvOpts, opts...) // Add user-provided options
		tc.DeleteResource(csvOpts...)
	}

	// Delete InstallPlan if found and valid
	if installPlan != "" {
		installPlanOpts := make([]ResourceOpts, 0, 2+len(opts))
		installPlanOpts = append(installPlanOpts, WithIgnoreNotFound(true), WithMinimalObject(gvk.InstallPlan, types.NamespacedName{Name: installPlan, Namespace: namespace}))
		installPlanOpts = append(installPlanOpts, opts...) // Add user-provided options
		tc.DeleteResource(installPlanOpts...)
	}
}

// uninstallOperatorViaClusterExtension removes an OLMv1 ClusterExtension and its installer SA/CRB.
// nn.Name is the ClusterExtension / package name; nn.Namespace is the install namespace for the SA.
// Uses WithIgnoreNotFound so a missing CE (OLMv0-only install) is a no-op.
func (tc *TestContext) uninstallOperatorViaClusterExtension(nn types.NamespacedName, opts ...ResourceOpts) {
	// Delete ClusterExtension first and wait until it is gone — operator-controller uses the
	// installer SA during teardown, so SA/CRB must not be removed until the CE is fully deleted.
	// WithWaitForDeletion(true) is the default when no opts are passed; user-provided opts
	// appended after can override it (e.g. WithWaitForDeletion(false)).
	ceOpts := make([]ResourceOpts, 0, 3+len(opts))
	ceOpts = append(ceOpts,
		WithMinimalObject(gvk.ClusterExtension, types.NamespacedName{Name: nn.Name}),
		WithIgnoreNotFound(true),
		WithWaitForDeletion(true),
	)
	ceOpts = append(ceOpts, opts...) // Add user-provided options
	tc.DeleteResource(ceOpts...)

	// Delete installer SA/CRB created by ensureClusterExtensionSAExists. These are best-effort:
	// they are installer infra (per-operator named, idempotently recreated on the next install),
	// so a failed delete must not fail the test.
	saName := clusterExtensionSAName(nn.Name)
	tc.bestEffortDeleteResource(gvk.ServiceAccount, types.NamespacedName{Name: saName, Namespace: nn.Namespace})
	tc.bestEffortDeleteResource(gvk.ClusterRoleBinding, types.NamespacedName{Name: saName})
}

// extractSubscriptionCSVName returns the CSV name referenced by a Subscription status.
func extractSubscriptionCSVName(subscription *ofapi.Subscription) string {
	if subscription == nil {
		return ""
	}
	if subscription.Status.CurrentCSV != "" {
		return subscription.Status.CurrentCSV
	}
	if subscription.Status.InstalledCSV != "" {
		return subscription.Status.InstalledCSV
	}
	return ""
}

func (tc *TestContext) convertToResource(u *unstructured.Unstructured, obj client.Object) {
	// Convert Unstructured object to the given resource object
	err := resources.ObjectFromUnstructured(tc.Scheme(), u, obj)
	tc.g.Expect(err).NotTo(HaveOccurred(), "Failed converting %T from Unstructured.Object: %v", obj, u)
}

// ensureResourceDoesNotExist attempts to retrieve a Kubernetes resource and checks if it does not exist.
// It uses Gomega assertions to ensure the resource is not found and fails the test if it is found.
//
// Parameters:
//   - g (Gomega): The Gomega assertion wrapper.
//   - ro (*ResourceOptions): Metadata and retrieval logic for the resource.
//
// Returns:
//   - error: An error if the resource is found, or nil if the resource does not exist.
func (tc *TestContext) ensureResourceDoesNotExist(g Gomega, ro *ResourceOptions) error {
	// Use fetchResourceSync to avoid nested Eventually calls.
	// When called from EnsureResourceGone (inside Eventually), the outer Eventually handles retries.
	u, err := fetchResourceSync(ro)

	if err != nil {
		// For deletion checks, NotFound/NoMatch means the resource (or its CRD) is gone (success)
		if ro.IgnoreNotFound && (k8serr.IsNotFound(err) || meta.IsNoMatchError(err)) {
			return nil
		}
		// Transient errors bubble up so the caller (or outer Eventually) can retry
		return err
	}

	// Assert that the resource does not exist - if it exists, test fails here
	g.Expect(u).To(BeNil(), resourceFoundErrorMsg, ro.ResourceID, ro.GVK.Kind)

	return nil // Only reached if assertion passes (u == nil)
}

// ensureResourcesDoNotExist is a helper function that retrieves a list of Kubernetes resources
// and checks if the resources do not exist (i.e., the list is empty). It performs an assertion
// to ensure that the list of resources is empty. If any resources are found, it fails the test.
//
// Parameters:
//   - g (Gomega): The Gomega assertion wrapper.
//   - ro (*ResourceOptions): Metadata and retrieval logic for the resource.
//
// Returns:
//   - error: An error if the resource is found in the cluster, or nil if the resource does not exist.
func (tc *TestContext) ensureResourcesDoNotExist(g Gomega, ro *ResourceOptions) error {
	resourcesList, err := fetchResourcesSync(ro)

	// Handle "not found"/"no match" errors based on IgnoreNotFound setting
	if ro.IgnoreNotFound && (k8serr.IsNotFound(err) || meta.IsNoMatchError(err)) {
		// For deletion scenarios, "not found" or missing CRD means success - resource is gone
		return nil
	}

	if err != nil {
		return err
	}

	// Ensure that the resources list is empty (resources should not exist)
	g.Expect(resourcesList).To(BeEmpty(), resourceListNotEmptyErrorMsg, ro.ResourceID, ro.GVK.Kind)

	return nil
}

// createSubscription creates a Subscription object.
func (tc *TestContext) createSubscription(nn types.NamespacedName, channelName string) *ofapi.Subscription {
	subscription := &ofapi.Subscription{
		TypeMeta: metav1.TypeMeta{
			Kind:       ofapi.SubscriptionKind,
			APIVersion: ofapi.SubscriptionCRDAPIVersion,
		},
		ObjectMeta: metav1.ObjectMeta{
			Name:      nn.Name,
			Namespace: nn.Namespace,
		},
		Spec: &ofapi.SubscriptionSpec{
			CatalogSource:          "redhat-operators",
			CatalogSourceNamespace: marketplaceNamespace,
			Channel:                channelName,
			Package:                nn.Name,
			InstallPlanApproval:    ofapi.ApprovalAutomatic,
		},
	}

	return subscription
}

// createOperatorGroup creates an OperatorGroup object.
func (tc *TestContext) createOperatorGroup(nn types.NamespacedName, targetNamespaces []string) *operatorsv1.OperatorGroup {
	operatorGroup := &operatorsv1.OperatorGroup{
		TypeMeta: metav1.TypeMeta{
			Kind:       operatorsv1.OperatorGroupKind,
			APIVersion: operatorsv1.SchemeGroupVersion.String(),
		},
		ObjectMeta: metav1.ObjectMeta{
			Name:      nn.Name,
			Namespace: nn.Namespace,
		},
	}

	if len(targetNamespaces) > 0 {
		operatorGroup.Spec = operatorsv1.OperatorGroupSpec{
			TargetNamespaces: targetNamespaces,
		}
	}

	return operatorGroup
}

// createInstallPlan creates an InstallPlan object.
func (tc *TestContext) createInstallPlan(name string, ns string, csvNames []string) *ofapi.InstallPlan {
	return &ofapi.InstallPlan{
		TypeMeta: metav1.TypeMeta{
			Kind:       ofapi.InstallPlanKind,
			APIVersion: ofapi.InstallPlanAPIVersion,
		},
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: ns,
		},
		Spec: ofapi.InstallPlanSpec{
			Approved:                   true,
			Approval:                   ofapi.ApprovalAutomatic,
			ClusterServiceVersionNames: csvNames,
		},
	}
}

// validateWebhookError validates that an error is a proper webhook validation error.
//
// This helper function checks that the error is a Forbidden (HTTP 403) error from webhook
// validation and validates that the error message contains expected patterns.
//
// Parameters:
//   - g (Gomega): The Gomega assertion wrapper.
//   - err (error): The error to validate.
//   - operationType (string): A descriptive name for the operation type.
//   - ro (*ResourceOptions): Resource options containing validation criteria.
func (tc *TestContext) validateWebhookError(g Gomega, err error, operationType string, ro *ResourceOptions) {
	// admission.Denied() returns HTTP 403 Forbidden, admission.Errored() returns 400/500
	isValidWebhookError := k8serr.IsForbidden(err) || k8serr.IsBadRequest(err) || k8serr.IsInternalError(err)
	g.Expect(isValidWebhookError).To(BeTrue(),
		defaultErrorMessageIfNone(
			"Expected webhook validation error (403 Forbidden, 400 Bad Request, or 500 Internal Server Error) for %s, got: %v",
			[]any{operationType, err},
			ro.CustomErrorArgs,
		)...)

	// Validate error message content
	errorMsg := err.Error()

	// Field name validation if provided
	if ro.FieldName != "" {
		g.Expect(errorMsg).To(Or(
			ContainSubstring(ro.FieldName),
			ContainSubstring(strings.ToLower(ro.FieldName)),
		), defaultErrorMessageIfNone(
			"Expected error message to reference field '%s' for %s, got: %s",
			[]any{ro.FieldName, operationType, errorMsg},
			ro.CustomErrorArgs,
		)...)
	}

	// Invalid value validation if provided
	if ro.InvalidValue != "" {
		g.Expect(errorMsg).To(ContainSubstring(ro.InvalidValue),
			defaultErrorMessageIfNone(
				"Expected error message to contain invalid value '%s' for %s, got: %s",
				[]any{ro.InvalidValue, operationType, errorMsg},
				ro.CustomErrorArgs,
			)...)
	}
}

// tryRemoveFinalizers attempts to remove finalizers from a resource in a best-effort manner.
// If the operation fails (e.g., due to validation errors, resource not found, etc.),
// it logs the failure but does not propagate the error, allowing deletion to proceed.
func (tc *TestContext) tryRemoveFinalizers(gvk schema.GroupVersionKind, nn types.NamespacedName) {
	defer func() {
		if r := recover(); r != nil {
			// Intentionally suppress panics from tryRemoveFinalizers to prevent
			// cleanup failures from breaking test execution
			_ = r // Explicitly ignore the recovered value
		}
	}()

	tc.EventuallyResourcePatched(
		WithMinimalObject(gvk, nn),
		WithMutateFunc(testf.Transform(`.metadata.finalizers = []`)),
		WithIgnoreNotFound(true),
		WithAcceptableErr(func(err error) bool {
			if err == nil {
				return false
			}
			// Accept various cleanup-related errors to make tryRemoveFinalizers more robust
			return meta.IsNoMatchError(err) || // CRD doesn't exist
				k8serr.IsNotFound(err) || // Resource doesn't exist
				k8serr.IsInvalid(err) || // Resource validation errors
				k8serr.IsConflict(err) || // Resource version conflicts
				runtime.IsMissingKind(err) || // Unstructured object has no kind (e.g., CRD removed during cleanup)
				runtime.IsMissingVersion(err) || // Unstructured object has no version (e.g., CRD removed during cleanup)
				strings.Contains(err.Error(), "resourceVersion should not be set on objects to be created") // Generic resource version creation errors
		}, "AcceptableCleanupError"),
	)
}

// CheckMinOCPVersion checks if the OpenShift cluster version meets the minimum required version.
//
// This helper function checks if the current OpenShift cluster version is greater than or equal
// to the specified minimum version. It's useful for skipping tests or enabling features based
// on OpenShift version requirements.
//
// Parameters:
//   - minVersion (string): The minimum required version in semver format (e.g., "4.18.0", "4.17.9")
//
// Returns:
//   - bool: true if the cluster version meets the minimum requirement, false otherwise
//   - error: error if version parsing fails
func (tc *TestContext) CheckMinOCPVersion(minVersion string) (bool, error) {
	currentVersion := cluster.GetClusterInfo().Version
	requiredVersion, err := semver.ParseTolerant(minVersion)
	if err != nil {
		// If we can't parse the version, log error and return false for safety
		return false, fmt.Errorf("failed to parse minimum version requirement %s: %w", minVersion, err)
	}

	// Check if current version is greater than or equal to required version
	return currentVersion.GTE(requiredVersion), nil
}

// SkipIfBYOIDC skips the current test if the cluster uses external OIDC authentication (BYOIDC).
// This is useful for tests that verify IntegratedOAuth-specific resources (e.g., OAuthClient)
// which are not created on BYOIDC clusters.
func (tc *TestContext) SkipIfBYOIDC(t *testing.T) {
	t.Helper()
	if tc.isBYOIDC(t) {
		t.Skip("Skipping test: not applicable on BYOIDC clusters (cluster uses external OIDC authentication)")
	}
}

// SkipUnlessBYOIDC skips the current test unless the cluster uses external OIDC authentication (BYOIDC).
// This is useful for tests that validate BYOIDC-specific behavior.
func (tc *TestContext) SkipUnlessBYOIDC(t *testing.T) {
	t.Helper()
	if !tc.isBYOIDC(t) {
		t.Skip("Skipping test: only applicable on BYOIDC clusters")
	}
}

// isBYOIDC detects whether the cluster uses BYOIDC authentication.
// On OpenShift it reads the Authentication CR; on XKS (where that CRD is absent)
// it falls back to checking whether the GatewayConfig has an OIDC stanza.
func (tc *TestContext) isBYOIDC(t *testing.T) bool {
	t.Helper()

	authMode, err := cluster.GetClusterAuthenticationMode(tc.Context(), tc.Client())
	if err == nil {
		return authMode == cluster.AuthModeOIDC
	}

	if !k8serr.IsNotFound(err) {
		tc.g.Expect(err).ShouldNot(HaveOccurred(), "Failed to detect cluster authentication mode")
	}

	// Authentication CRD not found (XKS) — check GatewayConfig for OIDC stanza
	gwc := &unstructured.Unstructured{}
	gwc.SetGroupVersionKind(gvk.GatewayConfig)
	if getErr := tc.Client().Get(tc.Context(), types.NamespacedName{Name: serviceApi.GatewayConfigName}, gwc); getErr != nil {
		t.Logf("GatewayConfig not found, assuming non-BYOIDC: %v", getErr)
		return false
	}

	oidc, _, _ := unstructured.NestedMap(gwc.Object, "spec", "oidc")
	return oidc != nil
}

// SkipIfOCPVersionBelow is a test helper that skips the current test if the OpenShift cluster
// version is below the specified minimum version.
//
// This is a convenience wrapper around CheckMinOCPVersion specifically designed for test skipping.
// It automatically calls t.Skipf() with a descriptive message when the version requirement is not met.
//
// Parameters:
//   - t (*testing.T): The test instance to skip
//   - minVersion (string): The minimum required version in semver format (e.g., "4.18.0")
//   - reason (string): Description of why this version is required (appears in skip message)
func (tc *TestContext) SkipIfOCPVersionBelow(t *testing.T, minVersion string, reason string) {
	t.Helper()
	meets, err := tc.CheckMinOCPVersion(minVersion)
	tc.g.Expect(err).ShouldNot(HaveOccurred(), "Failed to check OCP version")
	if !meets {
		t.Skipf("Skipping test: requires OpenShift %s or above for %s, current version: %s",
			minVersion, reason, cluster.GetClusterInfo().Version.String())
	}
}

// FetchSingleResourceOfKind fetches the first resource of a given GVK in a namespace.
// This is useful for external operator CRs where the name may vary.
func (tc *TestContext) FetchSingleResourceOfKind(resourceGVK schema.GroupVersionKind, namespace string) *unstructured.Unstructured {
	tc.Logf("Fetching single %s resource in namespace %q.", resourceGVK.Kind, namespace)
	var result *unstructured.Unstructured

	tc.g.Eventually(func(g Gomega) {
		list := &unstructured.UnstructuredList{}
		list.SetGroupVersionKind(resourceGVK)

		err := tc.Client().List(tc.Context(), list, client.InNamespace(namespace))
		g.Expect(err).NotTo(HaveOccurred(), "Failed to list %s resources in namespace %s", resourceGVK.Kind, namespace)

		g.Expect(list.Items).To(HaveLen(1), "Expected exactly one %s resource in namespace %s, got %d", resourceGVK.Kind, namespace, len(list.Items))

		result = &list.Items[0]
	}).Should(Succeed(), "Failed to fetch single %s resource in namespace %s", resourceGVK.Kind, namespace)

	return result
}

// InjectConditionIntoResourceStatus injects a condition into a resource's status.conditions field.
// This is useful for testing things such as external operator degradation scenarios.
func (tc *TestContext) InjectConditionIntoResourceStatus(
	resource *unstructured.Unstructured,
	conditionType string,
	conditionStatus metav1.ConditionStatus,
	reason, message string,
) {
	tc.Logf("Injecting condition %s=%s into resource %s/%s.", conditionType, conditionStatus, resource.GetNamespace(), resource.GetName())

	tc.g.Eventually(func(g Gomega) {
		// Refresh, mutate, update, then re-fetch and assert final state in one Eventually
		err := testf.RefreshResource(tc.Context(), tc.Client(), resource)
		g.Expect(err).NotTo(HaveOccurred(), "Failed to refresh resource %s/%s", resource.GetNamespace(), resource.GetName())

		conditions, err := testf.ExtractTypedConditions(resource)
		g.Expect(err).NotTo(HaveOccurred(), "Failed to extract conditions from resource")

		meta.SetStatusCondition(&conditions, metav1.Condition{
			Type:    conditionType,
			Status:  conditionStatus,
			Reason:  reason,
			Message: message,
		})
		err = testf.SetTypedConditions(resource, conditions)
		g.Expect(err).NotTo(HaveOccurred(), "Failed to set conditions on resource")

		err = tc.Client().Status().Update(tc.Context(), resource)
		g.Expect(err).NotTo(HaveOccurred(), "Failed to update resource status with condition %s=%s", conditionType, conditionStatus)

		// Re-fetch and assert the condition is present with expected status/reason/message
		err = testf.RefreshResource(tc.Context(), tc.Client(), resource)
		g.Expect(err).NotTo(HaveOccurred(), "Failed to re-fetch resource %s/%s after update", resource.GetNamespace(), resource.GetName())

		conditions, err = testf.ExtractTypedConditions(resource)
		g.Expect(err).NotTo(HaveOccurred(), "Failed to re-extract conditions from resource")

		found := meta.FindStatusCondition(conditions, conditionType)
		g.Expect(found).NotTo(BeNil(), "Expected condition %s to be present", conditionType)
		g.Expect(found.Status).To(Equal(conditionStatus), "Expected condition %s status %s", conditionType, conditionStatus)
		if reason != "" {
			g.Expect(found.Reason).To(Equal(reason), "Expected condition %s reason %s", conditionType, reason)
		}
		if message != "" {
			g.Expect(found.Message).To(ContainSubstring(message), "Expected condition %s message to contain %q", conditionType, message)
		}
	}).Should(Succeed(), "Failed to inject condition %s=%s into resource %s/%s",
		conditionType, conditionStatus, resource.GetNamespace(), resource.GetName())
}

// RemoveConditionFromResourceStatus removes a condition from a resource's status.conditions field.
// This is useful for testing recovery from external operator degradation scenarios.
func (tc *TestContext) RemoveConditionFromResourceStatus(
	resource *unstructured.Unstructured,
	conditionType string,
) {
	tc.Logf("Removing condition %s from resource %s/%s.", conditionType, resource.GetNamespace(), resource.GetName())

	tc.g.Eventually(func(g Gomega) {
		// Refresh, mutate, update, then re-fetch and assert absence in one Eventually
		err := testf.RefreshResource(tc.Context(), tc.Client(), resource)
		g.Expect(err).NotTo(HaveOccurred(), "Failed to refresh resource %s/%s", resource.GetNamespace(), resource.GetName())

		conditions, err := testf.ExtractTypedConditions(resource)
		g.Expect(err).NotTo(HaveOccurred(), "Failed to extract conditions from resource")

		meta.RemoveStatusCondition(&conditions, conditionType)
		err = testf.SetTypedConditions(resource, conditions)
		g.Expect(err).NotTo(HaveOccurred(), "Failed to set conditions on resource")

		err = tc.Client().Status().Update(tc.Context(), resource)
		g.Expect(err).NotTo(HaveOccurred(), "Failed to update resource status to remove condition %s", conditionType)

		// Re-fetch and assert the condition is absent
		err = testf.RefreshResource(tc.Context(), tc.Client(), resource)
		g.Expect(err).NotTo(HaveOccurred(), "Failed to re-fetch resource %s/%s after update", resource.GetNamespace(), resource.GetName())

		conditions, err = testf.ExtractTypedConditions(resource)
		g.Expect(err).NotTo(HaveOccurred(), "Failed to re-extract conditions from resource")
		found := meta.FindStatusCondition(conditions, conditionType)
		g.Expect(found).To(BeNil(), "Expected condition %s to be absent", conditionType)
	}).Should(Succeed(), "Failed to remove condition %s from resource %s/%s",
		conditionType, resource.GetNamespace(), resource.GetName())
}

// ClearAllConditionsFromResourceStatus removes all conditions from a resource's status.conditions.
// Useful to start tests from a clean slate when the external operator is paused.
func (tc *TestContext) ClearAllConditionsFromResourceStatus(
	resource *unstructured.Unstructured,
) {
	tc.Logf("Clearing all conditions from resource %s/%s.", resource.GetNamespace(), resource.GetName())

	tc.g.Eventually(func(g Gomega) {
		// Refresh, clear, update, then re-fetch and assert empty in one Eventually
		err := testf.RefreshResource(tc.Context(), tc.Client(), resource)
		g.Expect(err).NotTo(HaveOccurred(), "Failed to refresh resource %s/%s", resource.GetNamespace(), resource.GetName())

		conditions := []metav1.Condition{}
		err = testf.SetTypedConditions(resource, conditions)
		g.Expect(err).NotTo(HaveOccurred(), "Failed to clear conditions on resource")

		err = tc.Client().Status().Update(tc.Context(), resource)
		g.Expect(err).NotTo(HaveOccurred(), "Failed to update resource status after clearing conditions")

		// Re-fetch and assert conditions are empty/absent
		err = testf.RefreshResource(tc.Context(), tc.Client(), resource)
		g.Expect(err).NotTo(HaveOccurred(), "Failed to re-fetch resource %s/%s after update", resource.GetNamespace(), resource.GetName())

		conditions, err = testf.ExtractTypedConditions(resource)
		g.Expect(err).NotTo(HaveOccurred(), "Failed to re-extract conditions from resource")
		g.Expect(conditions).To(BeEmpty(), "Expected no conditions after clear on %s/%s", resource.GetNamespace(), resource.GetName())
	}).Should(Succeed(), "Failed to clear all conditions from resource %s/%s",
		resource.GetNamespace(), resource.GetName())
}

// ScaleCSVDeploymentReplicas patches a ClusterServiceVersion to change the replica count
// of a specific deployment. This method blocks until the deployment reaches the target replica count.
//
// This is useful for testing scenarios where we need, for e.g., to scale down an external dependency to 0 replicas, without removing the operator.
//
// Parameters:
//   - namespace: The namespace where the CSV is installed
//   - csvNamePrefix: Prefix to match the CSV name (e.g., "kueue" matches "kueue.v0.10.0")
//   - deploymentName: The name of the deployment within the CSV to scale
//   - replicas: The target replica count
//
// Returns:
//   - int: The replica count of the deployment before scaling
func (tc *TestContext) ScaleCSVDeploymentReplicas(
	namespace string,
	csvNamePrefix string,
	deploymentName string,
	replicas int32,
) int32 {
	tc.Logf("Listing CSVs in namespace %s to find one with prefix %q.", namespace, csvNamePrefix)
	csvList := &ofapi.ClusterServiceVersionList{}
	err := tc.Client().List(tc.Context(), csvList, client.InNamespace(namespace))
	tc.g.Expect(err).NotTo(HaveOccurred(), "Failed to list CSVs in namespace %s", namespace)

	csvIdx := slices.IndexFunc(csvList.Items, func(csv ofapi.ClusterServiceVersion) bool {
		return strings.HasPrefix(csv.Name, csvNamePrefix)
	})
	tc.g.Expect(csvIdx).NotTo(Equal(-1), "No CSV found with prefix %s in namespace %s", csvNamePrefix, namespace)
	targetCSV := &csvList.Items[csvIdx]
	tc.Logf("Found CSV %s.", targetCSV.Name)

	tc.Logf("Looking for deployment %s in CSV spec.", deploymentName)
	deployments := targetCSV.Spec.InstallStrategy.StrategySpec.DeploymentSpecs
	depIdx := slices.IndexFunc(deployments, func(d ofapi.StrategyDeploymentSpec) bool {
		return d.Name == deploymentName
	})
	tc.g.Expect(depIdx).NotTo(Equal(-1), "Deployment %s not found in CSV %s", deploymentName, targetCSV.Name)

	spec := &deployments[depIdx].Spec
	originalReplicas := ptr.Deref(spec.Replicas, 1)
	spec.Replicas = new(replicas)
	tc.Logf("Scaling deployment %s from %d to %d replicas.", deploymentName, originalReplicas, replicas)

	tc.Logf("Updating CSV %s.", targetCSV.Name)
	err = tc.Client().Update(tc.Context(), targetCSV)
	tc.g.Expect(err).NotTo(HaveOccurred(), "Failed to update CSV %s", targetCSV.Name)

	tc.Logf("Waiting for deployment %s to reach %d replicas.", deploymentName, replicas)
	deploymentNN := types.NamespacedName{Name: deploymentName, Namespace: namespace}
	if replicas == 0 {
		tc.EnsureResourceExists(
			WithMinimalObject(gvk.Deployment, deploymentNN),
			WithCondition(jq.Match(`.status.replicas == 0 or .status.replicas == null`)),
			WithCustomErrorMsg("Deployment %s should have 0 replicas", deploymentName),
		)
	} else {
		tc.EnsureResourceExists(
			WithMinimalObject(gvk.Deployment, deploymentNN),
			WithCondition(jq.Match(`.status.readyReplicas == %d`, replicas)),
			WithCustomErrorMsg("Deployment %s should have %d ready replicas", deploymentName, replicas),
		)
	}

	return originalReplicas
}

func getComponentNameFromKind(kind string) (string, string) {
	componentName := strings.ToLower(kind)

	componentFieldName := componentName
	conditionKind := kind
	const dataSciencePipelinesKind = "DataSciencePipelines"
	const aiPipelinesFieldName = "aipipelines"
	if kind == dataSciencePipelinesKind {
		componentFieldName = aiPipelinesFieldName
		conditionKind = "AIPipelines"
	}

	return componentFieldName, conditionKind
}

func TestBuildStatusFreezeResources(t *testing.T) {
	target := schema.GroupVersionKind{
		Group:   "kueue.openshift.io",
		Version: "v1",
		Kind:    "Kueue",
	}
	writer := ServiceAccountRef{Namespace: "operators", Name: "kueue-controller"}
	policy, binding := buildStatusFreezeResources(
		target,
		"kueues",
		writer,
		"base-freeze-name",
		WithFrozenResourceName("cluster"),
		WithFreezeName("custom-freeze-name"),
	)

	if got, want := writer.Username(), "system:serviceaccount:operators:kueue-controller"; got != want {
		t.Fatalf("unexpected service account username: got %q, want %q", got, want)
	}
	if policy.Name != "custom-freeze-name" || binding.Name != policy.Name {
		t.Fatalf("freeze resources should share the configured name: policy=%q binding=%q", policy.Name, binding.Name)
	}
	if policy.Spec.FailurePolicy == nil || *policy.Spec.FailurePolicy != admissionregistrationv1.Fail {
		t.Fatalf("freeze policy should fail closed, got failurePolicy=%v", policy.Spec.FailurePolicy)
	}
	if policy.Spec.MatchConstraints == nil || len(policy.Spec.MatchConstraints.ResourceRules) != 1 {
		t.Fatalf("freeze policy should contain one resource rule, got %#v", policy.Spec.MatchConstraints)
	}
	rule := policy.Spec.MatchConstraints.ResourceRules[0]
	if !slices.Equal(rule.APIGroups, []string{target.Group}) || !slices.Equal(rule.APIVersions, []string{target.Version}) {
		t.Fatalf("freeze policy targets unexpected API group/version: %#v", rule)
	}
	if !slices.Equal(rule.Resources, []string{"kueues", "kueues/status"}) || !slices.Equal(rule.Operations, []admissionregistrationv1.OperationType{admissionregistrationv1.Update}) {
		t.Fatalf("freeze policy targets unexpected resources/operations: %#v", rule)
	}
	if len(policy.Spec.MatchConditions) != 2 {
		t.Fatalf("freeze policy should constrain writer and resource name, got %#v", policy.Spec.MatchConditions)
	}
	if got, want := policy.Spec.MatchConditions[0].Expression, `request.userInfo.username == "system:serviceaccount:operators:kueue-controller"`; got != want {
		t.Fatalf("unexpected writer match condition: got %q, want %q", got, want)
	}
	if got, want := policy.Spec.MatchConditions[1].Expression, `request.name == "cluster"`; got != want {
		t.Fatalf("unexpected resource-name match condition: got %q, want %q", got, want)
	}
	if len(policy.Spec.Validations) != 1 || policy.Spec.Validations[0].Expression != "false" || policy.Spec.Validations[0].Message == "" {
		t.Fatalf("freeze policy should deny matching writes with an explicit message, got %#v", policy.Spec.Validations)
	}
	if binding.Spec.PolicyName != policy.Name || !slices.Equal(binding.Spec.ValidationActions, []admissionregistrationv1.ValidationAction{admissionregistrationv1.Deny}) {
		t.Fatalf("freeze binding should deny through its policy, got %#v", binding.Spec)
	}
}

func TestBuildStatusFreezeResourcesDoesNotConstrainResourceNameByDefault(t *testing.T) {
	policy, _ := buildStatusFreezeResources(
		schema.GroupVersionKind{Group: "example.io", Version: "v1", Kind: "Widget"},
		"widgets",
		ServiceAccountRef{Namespace: "operators", Name: "widget-controller"},
		"default-freeze-name",
	)

	if policy.Name != "default-freeze-name" {
		t.Fatalf("expected default name to be retained, got %q", policy.Name)
	}
	if len(policy.Spec.MatchConditions) != 1 || policy.Spec.MatchConditions[0].Name != "only-writer-service-account" {
		t.Fatalf("expected only the writer condition by default, got %#v", policy.Spec.MatchConditions)
	}
}
