//nolint:testpackage
package datasciencecluster

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/go-logr/logr/funcr"
	operatorv1 "github.com/openshift/api/operator/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	k8serr "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	"github.com/opendatahub-io/opendatahub-operator/v2/api/common"
	componentApi "github.com/opendatahub-io/opendatahub-operator/v2/api/components/v1alpha1"
	configApi "github.com/opendatahub-io/opendatahub-operator/v2/api/config/v1alpha2"
	dsciv2 "github.com/opendatahub-io/opendatahub-operator/v2/api/dscinitialization/v2"
	serviceApi "github.com/opendatahub-io/opendatahub-operator/v2/api/services/v1alpha1"
	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/modules"
	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/modules/aihub"
	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/modules/dashboard"
	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/modules/workbenches"
	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/status"
	conditionstest "github.com/opendatahub-io/opendatahub-operator/v2/internal/testutil/conditions"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster/gvk"
	odherrors "github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/actions/errors"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/dag"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/provision"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/types"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/utils/test/fakeclient"

	. "github.com/onsi/gomega"
)

func logCapturingContext(t *testing.T) (context.Context, *[]string) {
	t.Helper()
	var logged []string
	logger := funcr.New(func(_, args string) {
		logged = append(logged, args)
	}, funcr.Options{})
	return logf.IntoContext(t.Context(), logger), &logged
}

type mockModuleHandler struct {
	modules.BaseHandler

	deleteErr error
}

func (m *mockModuleHandler) IsEnabled(_ *configApi.PlatformModules) bool { return false }

func (m *mockModuleHandler) BuildModuleCR(_ context.Context, _ client.Client, _ *modules.DSCContext, _ *modules.ModuleCRConfig) (*unstructured.Unstructured, error) {
	return nil, nil
}
func (m *mockModuleHandler) DeleteModuleCR(_ context.Context, _ client.Client) error {
	return m.deleteErr
}

var _ modules.ModuleHandler = (*mockModuleHandler)(nil)

func TestCheckPreConditionsStopsDuringUninstall(t *testing.T) {
	g := NewWithT(t)

	dsc := newDSC()
	dsci := &dsciv2.DSCInitialization{}

	cli, err := fakeclient.New(fakeclient.WithObjects(dsc, dsci))
	g.Expect(err).ShouldNot(HaveOccurred())

	rr := &types.ReconciliationRequest{
		Client:   cli,
		Instance: dsc,
	}
	rr.Conditions = conditionstest.NewManager(
		dsc,
		status.ConditionTypeReady,
		status.ConditionTypeComponentsReady,
		status.ConditionTypeModulesReady,
	)
	dsc.Status.Conditions = []common.Condition{{
		Type:    status.ConditionTypeReady,
		Status:  metav1.ConditionFalse,
		Reason:  status.UninstallInProgressReason,
		Message: status.UninstallInProgressMessage,
	}}

	err = checkPreConditions(t.Context(), rr)

	var stopErr odherrors.StopError
	g.Expect(errors.As(err, &stopErr)).To(BeTrue())
	g.Expect(stopErr.RequeueAfter()).To(BeNumerically(">", 0))
	rr.Conditions.CleanupStaleConditions()
	rr.Conditions.RecomputeHappiness()

	ready := rr.Conditions.GetTopLevelCondition()
	g.Expect(ready.Status).To(Equal(metav1.ConditionFalse))
	g.Expect(ready.Reason).To(Equal(status.UninstallInProgressReason))
	g.Expect(ready.Message).To(Equal(status.UninstallInProgressMessage))
}

func TestCheckPreConditionsAllowsNonUninstallReadyCondition(t *testing.T) {
	g := NewWithT(t)

	dsc := newDSC()
	dsc.Status.Conditions = []common.Condition{{
		Type:   status.ConditionTypeReady,
		Status: metav1.ConditionFalse,
		Reason: status.NotReadyReason,
	}}
	dsci := &dsciv2.DSCInitialization{}

	cli, err := fakeclient.New(fakeclient.WithObjects(dsc, dsci))
	g.Expect(err).ShouldNot(HaveOccurred())

	rr := &types.ReconciliationRequest{
		Client:   cli,
		Instance: dsc,
	}

	g.Expect(checkPreConditions(t.Context(), rr)).Should(Succeed())
}

func TestCheckPreConditionsErrorMessages(t *testing.T) {
	t.Run("missing DSCInitialization reports DSCInitialization instance", func(t *testing.T) {
		g := NewWithT(t)

		cli, err := fakeclient.New()
		g.Expect(err).ShouldNot(HaveOccurred())

		rr := &types.ReconciliationRequest{
			Client:   cli,
			Instance: newDSC(),
		}

		err = checkPreConditions(t.Context(), rr)
		g.Expect(err).Should(HaveOccurred())
		g.Expect(err.Error()).To(ContainSubstring("DSCInitialization instance"))
		g.Expect(err.Error()).NotTo(ContainSubstring("DataScienceCluster instance"))
	})

	t.Run("missing DataScienceCluster reports DataScienceCluster instance", func(t *testing.T) {
		g := NewWithT(t)

		cli, err := fakeclient.New(fakeclient.WithObjects(&dsciv2.DSCInitialization{}))
		g.Expect(err).ShouldNot(HaveOccurred())

		rr := &types.ReconciliationRequest{
			Client:   cli,
			Instance: newDSC(),
		}

		err = checkPreConditions(t.Context(), rr)
		g.Expect(err).Should(HaveOccurred())
		g.Expect(err.Error()).To(ContainSubstring("DataScienceCluster instance"))
		g.Expect(err.Error()).NotTo(ContainSubstring("DSCInitialization instance"))
	})
}

type recordingModuleHandler struct {
	modules.ModuleHandler

	config *modules.ModuleCRConfig
}

// DSC provisioning uses projected management states, independently of handler policy.
func (h *recordingModuleHandler) IsEnabled(_ *configApi.PlatformModules) bool { return false }

func (h *recordingModuleHandler) BuildModuleCR(ctx context.Context, cli client.Client, dsc *modules.DSCContext, cfg *modules.ModuleCRConfig) (*unstructured.Unstructured, error) {
	h.config = cfg
	return h.ModuleHandler.BuildModuleCR(ctx, cli, dsc, cfg)
}

func TestProvisionModuleCRsGatewayConfig(t *testing.T) {
	readErr := errors.New("gateway read failed")
	for _, tc := range []struct {
		name    string
		present bool
		readErr error
	}{
		{name: "present", present: true},
		{name: "missing"},
		{name: "read failure", present: true, readErr: readErr},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := NewWithT(t)
			reg := &modules.Registry{}
			handlers := []*recordingModuleHandler{
				{ModuleHandler: workbenches.NewHandler()},
				{ModuleHandler: dashboard.NewHandler()},
				{ModuleHandler: aihub.NewHandler()},
			}
			for _, h := range handlers {
				reg.Add(h)
			}
			dsc := newDSC()
			dsc.Spec.Components.Workbenches.ManagementState = operatorv1.Managed
			dsc.Spec.Components.Workbenches.WorkbenchNamespace = "test-apps"
			dsc.Spec.Components.Dashboard.Standard.ManagementState = operatorv1.Managed
			dsc.Spec.Components.AIHub.ManagementState = operatorv1.Removed
			objects := []client.Object{&dsciv2.DSCInitialization{
				ObjectMeta: metav1.ObjectMeta{Name: "default-dsci"},
				Spec:       dsciv2.DSCInitializationSpec{ApplicationsNamespace: "test-apps"},
			}}
			gatewayConfig := &serviceApi.GatewayConfig{
				ObjectMeta: metav1.ObjectMeta{Name: serviceApi.GatewayConfigName},
				Status:     serviceApi.GatewayConfigStatus{Domain: "apps.example.com"},
			}
			if tc.present {
				objects = append(objects, gatewayConfig)
			}
			gatewayReads := 0
			var gatewaySnapshot *serviceApi.GatewayConfig
			cli, err := fakeclient.New(fakeclient.WithObjects(objects...),
				fakeclient.WithInterceptorFuncs(interceptor.Funcs{
					Get: func(ctx context.Context, cli client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
						if config, ok := obj.(*serviceApi.GatewayConfig); ok {
							gatewayReads++
							gatewaySnapshot = config
							if tc.readErr != nil {
								return tc.readErr
							}
						}
						return cli.Get(ctx, key, obj, opts...)
					},
				}))
			g.Expect(err).NotTo(HaveOccurred())
			rr := &types.ReconciliationRequest{Instance: dsc, Client: cli}
			nameIndex := func(obj client.Object) []string { return []string{obj.GetName()} }
			grantClient := fake.NewClientBuilder().WithScheme(cli.Scheme()).
				WithIndex(&rbacv1.Role{}, "metadata.name", nameIndex).
				WithIndex(&rbacv1.RoleBinding{}, "metadata.name", nameIndex).Build()
			err = provisionModuleCRsWith(t.Context(), rr, reg, grantClient)
			g.Expect(gatewayReads).To(Equal(1))
			if !tc.present || tc.readErr != nil {
				g.Expect(err).To(MatchError(ContainSubstring("get GatewayConfig for module CRs")))
				if tc.readErr != nil {
					g.Expect(errors.Is(err, tc.readErr)).To(BeTrue())
				} else {
					g.Expect(k8serr.IsNotFound(err)).To(BeTrue())
				}
				g.Expect(rr.Resources).To(BeEmpty())
				for _, h := range handlers {
					g.Expect(h.config).To(BeNil())
				}
				return
			}
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(rr.Resources).To(HaveLen(2))
			g.Expect(handlers[0].config).NotTo(BeNil())
			g.Expect(handlers[0].config.GatewayConfig).To(BeIdenticalTo(gatewaySnapshot))
			g.Expect(handlers[1].config).To(BeIdenticalTo(handlers[0].config))
			g.Expect(handlers[2].config).To(BeNil())
		})
	}
}

func TestProvisionModuleCRsRetainsResourcesWhenDashboardGrantIsUnavailable(t *testing.T) {
	for _, tc := range []struct {
		name    string
		objects []client.Object
	}{
		{name: "namespace missing"},
		{name: "grant name in use", objects: []client.Object{
			&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "notebooks"}},
			&rbacv1.Role{ObjectMeta: metav1.ObjectMeta{Name: "dashboard-operator-target-secrets", Namespace: "notebooks"}},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := NewWithT(t)
			reg := &modules.Registry{}
			reg.Add(workbenches.NewHandler())
			reg.Add(dashboard.NewHandler())
			dsc := newDSC()
			dsc.Spec.Components.Dashboard.Standard.ManagementState = operatorv1.Managed
			dsc.Spec.Components.Workbenches.ManagementState = operatorv1.Managed
			dsc.Spec.Components.Workbenches.WorkbenchNamespace = "notebooks"
			cli, err := fakeclient.New(fakeclient.WithObjects(
				&dsciv2.DSCInitialization{
					ObjectMeta: metav1.ObjectMeta{Name: "default-dsci"},
					Spec:       dsciv2.DSCInitializationSpec{ApplicationsNamespace: "test-apps"},
				},
				&serviceApi.GatewayConfig{ObjectMeta: metav1.ObjectMeta{Name: serviceApi.GatewayConfigName}},
			))
			g.Expect(err).NotTo(HaveOccurred())
			nameIndex := func(obj client.Object) []string { return []string{obj.GetName()} }
			grantClient := fake.NewClientBuilder().WithScheme(cli.Scheme()).WithObjects(tc.objects...).
				WithIndex(&rbacv1.Role{}, "metadata.name", nameIndex).
				WithIndex(&rbacv1.RoleBinding{}, "metadata.name", nameIndex).Build()
			rr := &types.ReconciliationRequest{Instance: dsc, Client: cli}

			err = provisionModuleCRsWith(t.Context(), rr, reg, grantClient)
			var requeue odherrors.RequeueAfterError
			g.Expect(errors.As(err, &requeue)).To(BeTrue(), "expected deployment to continue with a retry, got %v", err)
			g.Expect(requeue.After).To(Equal(time.Minute))
			g.Expect(rr.Resources).To(HaveLen(2))
			g.Expect(rr.Resources[0].GroupVersionKind()).To(Equal(gvk.Workbenches))
			g.Expect(rr.Resources[1].GroupVersionKind()).To(Equal(gvk.Dashboard))
			g.Expect(rr.Resources[1].Object["spec"]).NotTo(HaveKey("notebooksNamespace"))
		})
	}
}

func TestProvisionComponentsErrorLogs(t *testing.T) {
	tests := []struct {
		name          string
		handler       *mockHandler
		newClient     func() client.Client
		wantMsg       string
		wantComponent string
	}{
		{
			name:          "NewCRObject failure is logged with structured fields",
			handler:       &mockHandler{name: "newcr-fail", enabled: true, newCRErr: errors.New("boom")},
			newClient:     func() client.Client { return nil },
			wantMsg:       "NewCRObject failed",
			wantComponent: "newcr-fail",
		},
		{
			name:    "AddResources failure is logged with structured fields",
			handler: &mockHandler{name: "addresources-fail", enabled: true, newCRObj: &componentApi.Kueue{}},
			// An empty scheme cannot resolve the returned object's GVK, so
			// rr.AddResources fails and provisionComponents logs the error.
			newClient:     func() client.Client { return fake.NewClientBuilder().WithScheme(runtime.NewScheme()).Build() },
			wantMsg:       "AddResources failed",
			wantComponent: "addresources-fail",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := NewWithT(t)
			dsc := newDSC()

			ctx, logged := logCapturingContext(t)
			rr := &types.ReconciliationRequest{
				Instance:   dsc,
				Client:     tt.newClient(),
				Conditions: conditionstest.NewManager(dsc, status.ConditionTypeComponentsReady),
			}

			err := provisionComponentsWith(ctx, rr, newRegistry(tt.handler))

			g.Expect(err).To(HaveOccurred())
			g.Expect(*logged).To(ContainElement(And(
				ContainSubstring(`"msg"="`+tt.wantMsg+`"`),
				ContainSubstring(`"component"="`+tt.wantComponent+`"`),
			)))
		})
	}
}

func TestProvisionComponentsAggregatesFailedComponents(t *testing.T) {
	g := NewWithT(t)
	dsc := newDSC()

	handlers := []*mockHandler{
		{name: "agg-newcr-fail", enabled: true, newCRErr: errors.New("boom")},
		{name: "agg-addresources-fail", enabled: true, newCRObj: &componentApi.Kueue{}},
	}

	ctx, logged := logCapturingContext(t)

	rr := &types.ReconciliationRequest{
		Instance:   dsc,
		Client:     fake.NewClientBuilder().WithScheme(runtime.NewScheme()).Build(),
		Conditions: conditionstest.NewManager(dsc, status.ConditionTypeComponentsReady),
	}

	err := provisionComponentsWith(ctx, rr, newRegistry(handlers[0], handlers[1]))

	g.Expect(err).To(HaveOccurred())
	g.Expect(err.Error()).To(And(
		ContainSubstring("agg-newcr-fail"),
		ContainSubstring("agg-addresources-fail"),
	))
	g.Expect(*logged).To(ContainElement(ContainSubstring(`"component"="agg-newcr-fail"`)))
	g.Expect(*logged).To(ContainElement(ContainSubstring(`"component"="agg-addresources-fail"`)))
}

func TestCleanupDisabledComponentsLogsDeleteFailure(t *testing.T) {
	g := NewWithT(t)
	dsc := newDSC()

	const name = "delete-fail"

	compReg := newRegistry(&mockHandler{name: name, enabled: false})
	provReg := provision.NewRegistry()
	provReg.Add(name, provision.KindComponent, dag.RL(10))

	cli := fake.NewClientBuilder().
		WithInterceptorFuncs(interceptor.Funcs{
			List: func(_ context.Context, _ client.WithWatch, _ client.ObjectList, _ ...client.ListOption) error {
				return errors.New("list failed")
			},
		}).
		Build()

	ctx, logged := logCapturingContext(t)
	rr := &types.ReconciliationRequest{Instance: dsc, Client: cli}

	err := cleanupDisabledComponentsWith(ctx, rr, compReg, provReg)

	g.Expect(err).To(HaveOccurred())
	g.Expect(*logged).To(ContainElement(And(
		ContainSubstring(`"msg"="failed to delete component CR"`),
		ContainSubstring(`"component"="`+name+`"`),
	)))
}

func TestCleanupDisabledModuleCRsLogsDeleteFailure(t *testing.T) {
	g := NewWithT(t)
	dsc := newDSC()

	const name = "module-delete-fail"
	mod := &mockModuleHandler{deleteErr: errors.New("delete module cr failed")}
	mod.Config = modules.ModuleConfig{
		Name:   name,
		CRName: "default",
		GVK:    schema.GroupVersionKind{Group: "test.io", Version: "v1", Kind: "MockModule"},
	}

	modReg := &modules.Registry{}
	modReg.Add(mod)
	provReg := provision.NewRegistry()
	provReg.Add(name, provision.KindModule, dag.RL(20))

	cli, err := fakeclient.New()
	g.Expect(err).ShouldNot(HaveOccurred())

	ctx, logged := logCapturingContext(t)

	rr := &types.ReconciliationRequest{Instance: dsc, Client: cli}

	err = cleanupDisabledModuleCRsWith(ctx, rr, modReg, provReg)

	g.Expect(err).To(HaveOccurred())
	g.Expect(*logged).To(ContainElement(And(
		ContainSubstring(`"msg"="DeleteModuleCR failed"`),
		ContainSubstring(`"module"="`+name+`"`),
	)))
}

// clusterPolicyCRD returns the NVIDIA GPU Operator ClusterPolicy CRD.
// served controls whether v1 is served. established sets the Established
// condition. terminating sets the Terminating condition.
func clusterPolicyCRD(served, established, terminating bool) *apiextensionsv1.CustomResourceDefinition {
	crd := &apiextensionsv1.CustomResourceDefinition{
		ObjectMeta: metav1.ObjectMeta{
			Name: gvk.GPUOperatorClusterPolicyCRDName,
		},
		Spec: apiextensionsv1.CustomResourceDefinitionSpec{
			Group: "nvidia.com",
			Versions: []apiextensionsv1.CustomResourceDefinitionVersion{{
				Name:    gvk.GPUOperatorClusterPolicy.Version,
				Served:  served,
				Storage: true,
			}},
		},
	}
	if established {
		crd.Status.Conditions = append(crd.Status.Conditions, apiextensionsv1.CustomResourceDefinitionCondition{
			Type:   apiextensionsv1.Established,
			Status: apiextensionsv1.ConditionTrue,
		})
	}
	if terminating {
		crd.Status.Conditions = append(crd.Status.Conditions, apiextensionsv1.CustomResourceDefinitionCondition{
			Type:   apiextensionsv1.Terminating,
			Status: apiextensionsv1.ConditionTrue,
		})
	}
	return crd
}

func TestCheckGPUOperatorPrerequisite(t *testing.T) {
	discoveryErr := errors.New("discovery failed")

	for _, tc := range []struct {
		name         string
		crdPresent   bool
		served       bool
		established  bool
		terminating  bool
		getErr       error
		wantStatus   metav1.ConditionStatus
		wantReason   string
		wantMessage  string
		wantSeverity common.ConditionSeverity
	}{
		{
			name:        "ClusterPolicy CRD present reports prerequisite available",
			crdPresent:  true,
			served:      true,
			established: true,
			wantStatus:  metav1.ConditionTrue,
			wantReason:  status.GPUOperatorPrerequisiteMetReason,
			wantMessage: status.GPUOperatorPrerequisiteMetMessage,
		},
		{
			name:         "ClusterPolicy CRD absent reports prerequisite missing",
			wantStatus:   metav1.ConditionFalse,
			wantReason:   status.GPUOperatorPrerequisiteMissingReason,
			wantMessage:  status.GPUOperatorPrerequisiteMissingMessage,
			wantSeverity: common.ConditionSeverityInfo,
		},
		{
			name:         "ClusterPolicy CRD not serving v1 reports prerequisite not usable",
			crdPresent:   true,
			established:  true,
			wantStatus:   metav1.ConditionFalse,
			wantReason:   status.GPUOperatorPrerequisiteNotUsableReason,
			wantMessage:  status.GPUOperatorPrerequisiteNotServingMessage,
			wantSeverity: common.ConditionSeverityInfo,
		},
		{
			name:         "served ClusterPolicy CRD that is not established reports prerequisite not usable",
			crdPresent:   true,
			served:       true,
			wantStatus:   metav1.ConditionFalse,
			wantReason:   status.GPUOperatorPrerequisiteNotUsableReason,
			wantMessage:  status.GPUOperatorPrerequisiteNotEstablishedMessage,
			wantSeverity: common.ConditionSeverityInfo,
		},
		{
			name:         "terminating ClusterPolicy CRD reports prerequisite not usable",
			crdPresent:   true,
			served:       true,
			established:  true,
			terminating:  true,
			wantStatus:   metav1.ConditionFalse,
			wantReason:   status.GPUOperatorPrerequisiteNotUsableReason,
			wantMessage:  status.GPUOperatorPrerequisiteTerminatingMessage,
			wantSeverity: common.ConditionSeverityInfo,
		},
		{
			name:         "CRD read error reports prerequisite unknown and requeues",
			crdPresent:   true,
			served:       true,
			established:  true,
			getErr:       discoveryErr,
			wantStatus:   metav1.ConditionUnknown,
			wantReason:   status.GPUOperatorPrerequisiteUnknownReason,
			wantMessage:  status.GPUOperatorPrerequisiteUnknownMessage + ": " + discoveryErr.Error(),
			wantSeverity: common.ConditionSeverityInfo,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := NewWithT(t)

			dsc := newDSC()

			opts := []fakeclient.ClientOpts{}
			if tc.crdPresent {
				opts = append(opts, fakeclient.WithObjects(clusterPolicyCRD(tc.served, tc.established, tc.terminating)))
			}
			if tc.getErr != nil {
				opts = append(opts, fakeclient.WithInterceptorFuncs(interceptor.Funcs{
					Get: func(ctx context.Context, cli client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
						if obj.GetObjectKind().GroupVersionKind() == gvk.CustomResourceDefinition {
							return tc.getErr
						}
						return cli.Get(ctx, key, obj, opts...)
					},
				}))
			}

			cli, err := fakeclient.New(opts...)
			g.Expect(err).ShouldNot(HaveOccurred())

			rr := &types.ReconciliationRequest{
				Client:   cli,
				Instance: dsc,
				Conditions: conditionstest.NewManager(
					dsc,
					status.ConditionTypeReady,
					status.ConditionTypeProvisioningSucceeded,
					status.ConditionTypeComponentsReady,
					status.ConditionTypeModulesReady,
				),
			}
			rr.Conditions.MarkTrue(status.ConditionTypeProvisioningSucceeded)
			rr.Conditions.MarkTrue(status.ConditionTypeComponentsReady)
			rr.Conditions.MarkTrue(status.ConditionTypeModulesReady)

			err = checkGPUOperatorPrerequisite(t.Context(), rr)
			if tc.wantStatus == metav1.ConditionUnknown {
				var requeue odherrors.RequeueAfterError
				g.Expect(errors.As(err, &requeue)).To(BeTrue())
				g.Expect(requeue.After).To(Equal(30 * time.Second))
			} else {
				g.Expect(err).NotTo(HaveOccurred())
			}

			cond := rr.Conditions.GetCondition(status.ConditionGPUOperatorPrerequisiteAvailable)
			g.Expect(cond).NotTo(BeNil())
			g.Expect(cond.Status).To(Equal(tc.wantStatus))
			g.Expect(cond.Reason).To(Equal(tc.wantReason))
			g.Expect(cond.Message).To(Equal(tc.wantMessage))
			g.Expect(cond.Severity).To(Equal(tc.wantSeverity))

			ready := rr.Conditions.GetCondition(status.ConditionTypeReady)
			g.Expect(ready).NotTo(BeNil())
			g.Expect(ready.Status).To(Equal(metav1.ConditionTrue))
		})
	}
}
