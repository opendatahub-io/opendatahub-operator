//nolint:testpackage // Exercises the internal platform reconciliation action.
package platformmodules

import (
	"context"
	"testing"

	authenticationv1 "k8s.io/api/authentication/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	componentApi "github.com/opendatahub-io/opendatahub-operator/v2/api/components/v1alpha1"
	configApi "github.com/opendatahub-io/opendatahub-operator/v2/api/config/v1alpha2"
	serviceApi "github.com/opendatahub-io/opendatahub-operator/v2/api/services/v1alpha1"
	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/modules/aipipelines"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster/gvk"
	odhtype "github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/types"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/resources"

	. "github.com/onsi/gomega"
)

func TestInjectOperatorMetricsRBAC(t *testing.T) {
	const (
		monitorName       = "odh-observability-metrics"
		monitorNamespace  = "custom-monitoring"
		operatorNamespace = "custom-operators"
		operatorAccount   = "custom-platform-operator"
	)
	for _, tc := range []struct {
		name        string
		monitor     string
		username    string
		wantReview  bool
		wantBinding bool
	}{
		{
			name: "platform service account", monitor: monitorName,
			username:   "system:serviceaccount:" + operatorNamespace + ":" + operatorAccount,
			wantReview: true, wantBinding: true,
		},
		{name: "external operator", monitor: monitorName, username: "cluster-admin", wantReview: true},
		{name: "unrelated monitor", monitor: "other-metrics"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := NewWithT(t)
			monitor := unstructured.Unstructured{}
			monitor.SetGroupVersionKind(gvk.ServiceMonitor)
			monitor.SetName(tc.monitor)
			monitor.SetNamespace(monitorNamespace)
			reviewed := false
			cli := fake.NewClientBuilder().WithInterceptorFuncs(interceptor.Funcs{
				Create: func(_ context.Context, _ client.WithWatch, obj client.Object, _ ...client.CreateOption) error {
					review, ok := obj.(*authenticationv1.SelfSubjectReview)
					g.Expect(ok).To(BeTrue())
					review.Status.UserInfo.Username = tc.username
					reviewed = true
					return nil
				},
			}).Build()
			rr := &odhtype.ReconciliationRequest{
				Client:    cli,
				Instance:  &configApi.PlatformModule{ObjectMeta: metav1.ObjectMeta{Name: serviceApi.MonitoringServiceName}},
				Resources: []unstructured.Unstructured{monitor},
			}

			g.Expect(injectOperatorMetricsRBAC(t.Context(), rr)).To(Succeed())
			g.Expect(reviewed).To(Equal(tc.wantReview))
			if !tc.wantBinding {
				g.Expect(rr.Resources).To(HaveLen(1))
				return
			}

			ordered, err := resources.SortByApplyOrder(t.Context(), rr.Resources)
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(ordered).To(HaveLen(3))
			g.Expect(ordered[0].GetKind()).To(Equal("Role"))
			g.Expect(ordered[1].GetKind()).To(Equal("RoleBinding"))
			g.Expect(ordered[2]).To(Equal(monitor))
			role, binding := &rbacv1.Role{}, &rbacv1.RoleBinding{}
			g.Expect(runtime.DefaultUnstructuredConverter.FromUnstructured(ordered[0].Object, role)).To(Succeed())
			g.Expect(runtime.DefaultUnstructuredConverter.FromUnstructured(ordered[1].Object, binding)).To(Succeed())
			g.Expect(role.Namespace).To(Equal(monitorNamespace))
			g.Expect(binding.Namespace).To(Equal(monitorNamespace))
			g.Expect(binding.RoleRef).To(Equal(rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "Role", Name: role.Name}))
			g.Expect(binding.Subjects).To(ConsistOf(rbacv1.Subject{
				Kind: rbacv1.ServiceAccountKind, Name: operatorAccount, Namespace: operatorNamespace,
			}))
			g.Expect(role.Rules).To(ConsistOf(
				rbacv1.PolicyRule{APIGroups: []string{cooAuthorizationGroup}, Resources: []string{"servicemonitors/bearertokenfile"}, Verbs: []string{"create"}},
				rbacv1.PolicyRule{
					APIGroups:     []string{cooAuthorizationGroup},
					Resources:     []string{"servicemonitors/bearertokenfile"},
					ResourceNames: []string{monitorName},
					Verbs:         []string{"update"},
				},
			))
		})
	}
}

func TestInjectPipelineServiceMonitorRBAC(t *testing.T) {
	for _, tc := range []struct {
		name                string
		module              string
		monitoringNamespace string
		namespaceExists     bool
		wantRBAC            bool
	}{
		{"custom namespaces", componentApi.AIPipelinesComponentName, "custom-monitoring", true, true},
		{"monitoring not configured", componentApi.AIPipelinesComponentName, "", false, false},
		{"monitoring namespace missing", componentApi.AIPipelinesComponentName, "custom-monitoring", false, false},
		{"unrelated module", componentApi.KserveComponentName, "custom-monitoring", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := NewWithT(t)
			deployment := unstructured.Unstructured{Object: map[string]any{
				"apiVersion": "apps/v1",
				"kind":       "Deployment",
				"metadata":   map[string]any{"name": aipipelines.ControllerDeploymentName, "namespace": "custom-apps"},
				"spec": map[string]any{"template": map[string]any{
					"spec": map[string]any{"serviceAccountName": "custom-pipelines-operator"},
				}},
			}}
			builder := fake.NewClientBuilder()
			if tc.namespaceExists {
				builder.WithObjects(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: tc.monitoringNamespace}})
			}
			rr := &odhtype.ReconciliationRequest{
				Client:    builder.Build(),
				Instance:  &configApi.PlatformModule{ObjectMeta: metav1.ObjectMeta{Name: tc.module}},
				Resources: []unstructured.Unstructured{deployment},
			}
			odhtype.SetModuleEnvInjection(rr, &odhtype.ModuleEnvInjection{MonitoringNamespace: tc.monitoringNamespace})

			g.Expect(injectPipelineServiceMonitorRBAC(t.Context(), rr)).To(Succeed())
			if !tc.wantRBAC {
				g.Expect(rr.Resources).To(HaveLen(1))
				return
			}

			g.Expect(rr.Resources).To(HaveLen(3))
			role, binding := &rbacv1.Role{}, &rbacv1.RoleBinding{}
			g.Expect(runtime.DefaultUnstructuredConverter.FromUnstructured(rr.Resources[1].Object, role)).To(Succeed())
			g.Expect(runtime.DefaultUnstructuredConverter.FromUnstructured(rr.Resources[2].Object, binding)).To(Succeed())
			g.Expect(role.Kind).To(Equal("Role"))
			g.Expect(binding.Kind).To(Equal("RoleBinding"))
			g.Expect(role.Namespace).To(Equal(tc.monitoringNamespace))
			g.Expect(binding.Namespace).To(Equal(tc.monitoringNamespace))
			g.Expect(binding.RoleRef).To(Equal(rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "Role", Name: role.Name}))
			g.Expect(binding.Subjects).To(ConsistOf(rbacv1.Subject{
				Kind: "ServiceAccount", Name: "custom-pipelines-operator", Namespace: "custom-apps",
			}))
			const group = "authorization.observability.openshift.io"
			const monitor = "data-science-pipelines-operator-rhoai-service-monitor"
			scopes := []string{"servicemonitors/crossnamespace", "servicemonitors/bearertokenfile"}
			g.Expect(role.Rules).To(ConsistOf(
				rbacv1.PolicyRule{APIGroups: []string{group}, Resources: scopes, Verbs: []string{"create"}},
				rbacv1.PolicyRule{APIGroups: []string{group}, Resources: scopes, ResourceNames: []string{monitor}, Verbs: []string{"update"}},
				rbacv1.PolicyRule{APIGroups: []string{group}, Resources: []string{"servicemonitors/crossnamespace"}, ResourceNames: []string{monitor}, Verbs: []string{"delete"}},
			))
		})
	}
}
