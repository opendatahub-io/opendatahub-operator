package monitoring_test

import (
	"context"
	"testing"

	authenticationv1 "k8s.io/api/authentication/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/modules/monitoring"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster/gvk"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/types"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/resources"

	. "github.com/onsi/gomega"
)

func TestCustomizeOperatorResources(t *testing.T) {
	const (
		group             = "authorization.observability.openshift.io"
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
			rr := &types.ReconciliationRequest{
				Client:    cli,
				Resources: []unstructured.Unstructured{monitor},
			}

			g.Expect(monitoring.NewHandler().CustomizeOperatorResources(t.Context(), rr)).To(Succeed())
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
				rbacv1.PolicyRule{APIGroups: []string{group}, Resources: []string{"servicemonitors/bearertokenfile"}, Verbs: []string{"create"}},
				rbacv1.PolicyRule{
					APIGroups:     []string{group},
					Resources:     []string{"servicemonitors/bearertokenfile"},
					ResourceNames: []string{monitorName},
					Verbs:         []string{"update"},
				},
			))
		})
	}
}
