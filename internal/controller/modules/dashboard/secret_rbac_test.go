package dashboard_test

import (
	"testing"
	"time"

	operatorv1 "github.com/openshift/api/operator/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	k8serr "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	dscApi "github.com/opendatahub-io/opendatahub-operator/v2/api/datasciencecluster/v3"
	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/modules/dashboard"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster"

	. "github.com/onsi/gomega"
)

const targetSecretGrantName = "dashboard-operator-target-secrets"

func TestSyncOperatorSecretGrants(t *testing.T) {
	g := NewWithT(t)
	ctx := t.Context()
	t.Setenv("OPERATOR_NAMESPACE", "platform-operator")
	dscCtx := newDSCCtxWithNamespaces(operatorv1.Managed, operatorv1.Managed, "notebooks", operatorv1.Managed, "registry")
	dscCtx.DSC.Name = "default-dsc"
	dscCtx.DSC.UID = "dsc-uid"
	cfg := newModuleCRConfigWithRelease(cluster.SelfManagedRhoai)
	cfg.ApplicationsNamespace = "dashboard-apps"
	cli := newSecretGrantClient(t, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "notebooks"}},
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "kube-system"}},
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "platform-operator"}})

	sync := func(expectedRetry ...time.Duration) *unstructured.Unstructured {
		t.Helper()
		cr, err := dashboard.NewHandler().BuildModuleCR(ctx, nil, dscCtx, cfg)
		g.Expect(err).ShouldNot(HaveOccurred())
		retryAfter, err := dashboard.SyncOperatorSecretGrants(ctx, cli, dscCtx.DSC, cfg.ApplicationsNamespace, cr)
		g.Expect(err).ShouldNot(HaveOccurred())
		if len(expectedRetry) != 0 {
			g.Expect(retryAfter).Should(Equal(expectedRetry[0]))
		}
		return cr
	}
	key := func(namespace string) client.ObjectKey {
		return client.ObjectKey{Namespace: namespace, Name: targetSecretGrantName}
	}
	role := &rbacv1.Role{}
	binding := &rbacv1.RoleBinding{}
	assertGrant := func(namespace string, verbs ...string) {
		t.Helper()
		g.Expect(cli.Get(ctx, key(namespace), role)).Should(Succeed())
		g.Expect(role.Rules).Should(Equal([]rbacv1.PolicyRule{{
			APIGroups: []string{""}, Resources: []string{"secrets"}, Verbs: verbs,
		}}))
		g.Expect(metav1.IsControlledBy(role, dscCtx.DSC)).Should(BeTrue())
		g.Expect(cli.Get(ctx, key(namespace), binding)).Should(Succeed())
		g.Expect(binding.RoleRef).Should(Equal(rbacv1.RoleRef{
			APIGroup: rbacv1.GroupName, Kind: "Role", Name: key(namespace).Name,
		}))
		g.Expect(binding.Subjects).Should(Equal([]rbacv1.Subject{{
			Kind: rbacv1.ServiceAccountKind, Name: "dashboard-operator", Namespace: "dashboard-apps",
		}}))
		g.Expect(metav1.IsControlledBy(binding, dscCtx.DSC)).Should(BeTrue())
	}
	assertRevoked := func(namespace string) {
		t.Helper()
		g.Expect(k8serr.IsNotFound(cli.Get(ctx, key(namespace), &rbacv1.Role{}))).Should(BeTrue())
		g.Expect(k8serr.IsNotFound(cli.Get(ctx, key(namespace), &rbacv1.RoleBinding{}))).Should(BeTrue())
	}

	cr := sync(time.Minute)
	g.Expect(cr.Object["spec"]).Should(HaveKeyWithValue("notebooksNamespace", "notebooks"))
	g.Expect(cr.Object["spec"]).ShouldNot(HaveKey("modelRegistryNamespace"))
	assertGrant("notebooks", "create", "get", "update")
	assertRevoked("registry")
	namespace := &corev1.Namespace{}
	g.Expect(cli.Get(ctx, client.ObjectKey{Name: "notebooks"}, namespace)).Should(Succeed())
	g.Expect(namespace.Labels).Should(BeEmpty())
	g.Expect(namespace.Annotations).Should(BeEmpty())

	role.Rules = nil
	g.Expect(cli.Update(ctx, role)).Should(Succeed())
	binding.RoleRef.Name = "drifted-role"
	g.Expect(cli.Update(ctx, binding)).Should(Succeed())
	sync()
	assertGrant("notebooks", "create", "get", "update")

	binding.Labels = nil
	g.Expect(cli.Update(ctx, binding)).Should(Succeed())
	g.Expect(cli.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "registry"}})).Should(Succeed())
	dscCtx.DSC.Spec.Components.Workbenches.ManagementState = operatorv1.Removed
	cr = sync(15 * time.Minute)
	g.Expect(cr.Object["spec"]).ShouldNot(HaveKey("notebooksNamespace"))
	g.Expect(cr.Object["spec"]).Should(HaveKeyWithValue("modelRegistryNamespace", "registry"))
	assertRevoked("notebooks")
	assertGrant("registry", "create", "delete", "get", "list", "patch")

	dscCtx.DSC.Spec.Components.Workbenches.ManagementState = operatorv1.Managed
	dscCtx.DSC.Spec.Components.Workbenches.WorkbenchNamespace = "kube-system"
	dscCtx.DSC.Spec.Components.AIHub.InstancesNamespace = "platform-operator"
	cr = sync()
	g.Expect(cr.Object["spec"]).ShouldNot(HaveKey("notebooksNamespace"))
	g.Expect(cr.Object["spec"]).ShouldNot(HaveKey("modelRegistryNamespace"))
	assertRevoked("registry")
	assertRevoked("kube-system")
	assertRevoked("platform-operator")

	dscCtx.DSC.Spec.Components.Workbenches.WorkbenchNamespace = cfg.ApplicationsNamespace
	cr = sync()
	g.Expect(cr.Object["spec"]).Should(HaveKeyWithValue("notebooksNamespace", cfg.ApplicationsNamespace))
	assertRevoked(cfg.ApplicationsNamespace)

	dscCtx.DSC.Spec.Components.Workbenches.WorkbenchNamespace = "registry"
	dscCtx.DSC.Spec.Components.AIHub.InstancesNamespace = "registry"
	cr = sync()
	g.Expect(cr.Object["spec"]).Should(HaveKeyWithValue("notebooksNamespace", "registry"))
	g.Expect(cr.Object["spec"]).Should(HaveKeyWithValue("modelRegistryNamespace", "registry"))
	g.Expect(cli.Get(ctx, key("registry"), role)).Should(Succeed())
	g.Expect(role.Rules).Should(ConsistOf(
		rbacv1.PolicyRule{APIGroups: []string{""}, Resources: []string{"secrets"}, Verbs: []string{"create", "get", "update"}},
		rbacv1.PolicyRule{APIGroups: []string{""}, Resources: []string{"secrets"}, Verbs: []string{"create", "delete", "get", "list", "patch"}},
	))

	dscCtx.DSC.Spec.Components.Dashboard.Standard.ManagementState = operatorv1.Removed
	cr = sync()
	g.Expect(cr.Object["spec"]).ShouldNot(HaveKey("notebooksNamespace"))
	g.Expect(cr.Object["spec"]).ShouldNot(HaveKey("modelRegistryNamespace"))
	assertRevoked("registry")
}

func TestSyncOperatorSecretGrantsPreservesForeignRole(t *testing.T) {
	g := NewWithT(t)
	ctx := t.Context()
	dscCtx := newDSCCtxWithNamespaces(operatorv1.Managed, operatorv1.Managed, "notebooks", operatorv1.Managed, "registry")
	dscCtx.DSC.Name = "default-dsc"
	dscCtx.DSC.UID = "dsc-uid"
	role := &rbacv1.Role{ObjectMeta: metav1.ObjectMeta{Name: targetSecretGrantName, Namespace: "notebooks"}}
	cli := newSecretGrantClient(t, role,
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "notebooks"}},
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "registry"}},
	)
	cfg := newModuleCRConfigWithRelease(cluster.SelfManagedRhoai)
	cr, err := dashboard.NewHandler().BuildModuleCR(ctx, nil, dscCtx, cfg)
	g.Expect(err).ShouldNot(HaveOccurred())

	retryAfter, err := dashboard.SyncOperatorSecretGrants(ctx, cli, dscCtx.DSC, "dashboard-apps", cr)
	g.Expect(retryAfter).Should(Equal(time.Minute))
	g.Expect(cr.Object["spec"]).ShouldNot(HaveKey("notebooksNamespace"))
	g.Expect(cr.Object["spec"]).Should(HaveKeyWithValue("modelRegistryNamespace", "registry"))
	g.Expect(cli.Get(ctx, client.ObjectKey{Namespace: "registry", Name: targetSecretGrantName}, &rbacv1.RoleBinding{})).Should(Succeed())
	g.Expect(err).Should(MatchError(ContainSubstring("not owned by this DataScienceCluster")))
	key := client.ObjectKeyFromObject(role)
	g.Expect(cli.Get(ctx, key, role)).Should(Succeed())
	g.Expect(role.OwnerReferences).Should(BeEmpty())
	g.Expect(k8serr.IsNotFound(cli.Get(ctx, key, &rbacv1.RoleBinding{}))).Should(BeTrue())
}

func newSecretGrantClient(t *testing.T, objects ...client.Object) client.Client {
	t.Helper()
	scheme := runtime.NewScheme()
	g := NewWithT(t)
	g.Expect(clientgoscheme.AddToScheme(scheme)).Should(Succeed())
	g.Expect(dscApi.AddToScheme(scheme)).Should(Succeed())
	nameIndex := func(obj client.Object) []string { return []string{obj.GetName()} }
	return fake.NewClientBuilder().WithScheme(scheme).WithObjects(objects...).
		WithIndex(&rbacv1.Role{}, "metadata.name", nameIndex).
		WithIndex(&rbacv1.RoleBinding{}, "metadata.name", nameIndex).Build()
}
