package aipipelines_test

import (
	"testing"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/modules/aipipelines"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/types"

	. "github.com/onsi/gomega"
)

func TestCustomizeOperatorResources(t *testing.T) {
	for _, tc := range []struct {
		name                string
		deployment          string
		monitoringNamespace string
		namespaceExists     bool
		wantRBAC            bool
	}{
		{"custom namespaces", aipipelines.ControllerDeploymentName, "custom-monitoring", true, true},
		{"monitoring not configured", aipipelines.ControllerDeploymentName, "", false, false},
		{"monitoring namespace missing", aipipelines.ControllerDeploymentName, "custom-monitoring", false, false},
		{"unrelated deployment", "other-operator", "custom-monitoring", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := NewWithT(t)
			deployment := unstructured.Unstructured{Object: map[string]any{
				"apiVersion": "apps/v1",
				"kind":       "Deployment",
				"metadata":   map[string]any{"name": tc.deployment, "namespace": "custom-apps"},
				"spec": map[string]any{"template": map[string]any{
					"spec": map[string]any{"serviceAccountName": "custom-pipelines-operator"},
				}},
			}}
			builder := fake.NewClientBuilder()
			if tc.namespaceExists {
				builder.WithObjects(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: tc.monitoringNamespace}})
			}
			rr := &types.ReconciliationRequest{
				Client:    builder.Build(),
				Resources: []unstructured.Unstructured{deployment},
			}
			types.SetModuleEnvInjection(rr, &types.ModuleEnvInjection{MonitoringNamespace: tc.monitoringNamespace})

			g.Expect(aipipelines.NewHandler().CustomizeOperatorResources(t.Context(), rr)).To(Succeed())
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
