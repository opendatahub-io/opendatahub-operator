package dashboard_test

import (
	"context"
	"errors"
	"testing"
	"time"

	operatorv1 "github.com/openshift/api/operator/v1"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	k8serr "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	"github.com/opendatahub-io/opendatahub-operator/v2/api/common"
	dscApi "github.com/opendatahub-io/opendatahub-operator/v2/api/datasciencecluster/v3"
	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/modules"
	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/modules/dashboard"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster/gvk"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/utils/test/fakeclient"

	. "github.com/onsi/gomega"
)

func TestDashboardSecretChartValuesMatchDSCProjection(t *testing.T) {
	tests := []struct {
		name                          string
		release                       common.Platform
		workbenches, registry         string
		missing, terminating          string
		wantWorkbenches, wantRegistry string
		wantPending                   []string
	}{
		{name: "configured", release: cluster.SelfManagedRhoai, workbenches: "teams-workbenches", registry: "teams-models",
			wantWorkbenches: "teams-workbenches", wantRegistry: "teams-models"},
		{name: "default RHOAI workbenches", release: cluster.SelfManagedRhoai, registry: "teams-models",
			wantWorkbenches: cluster.DefaultNotebooksNamespaceRHOAI, wantRegistry: "teams-models"},
		{name: "protected targets", release: cluster.OpenDataHub, workbenches: "kube-system", registry: "openshift-monitoring"},
		{name: "workbenches namespace not created yet", release: cluster.SelfManagedRhoai, registry: "teams-models",
			missing: cluster.DefaultNotebooksNamespaceRHOAI, wantRegistry: "teams-models",
			wantPending: []string{`notebooksNamespace: namespace "rhods-notebooks" does not exist`}},
		{name: "model registry namespace terminating", release: cluster.SelfManagedRhoai, workbenches: "teams-workbenches",
			registry: "teams-models", terminating: "teams-models", wantWorkbenches: "teams-workbenches",
			wantPending: []string{`modelRegistryNamespace: namespace "teams-models" is terminating`}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := NewWithT(t)
			dsc := newDSCCtxWithNamespaces(operatorv1.Managed, operatorv1.Managed, tt.workbenches, operatorv1.Managed, tt.registry)
			dsc.DSC.Name = "default-dsc"
			objects := make([]client.Object, 0, 4)
			objects = append(objects, dsc.DSC)
			for _, name := range []string{cluster.DefaultNotebooksNamespaceRHOAI, "teams-workbenches", "teams-models"} {
				ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: name}}
				switch name {
				case tt.missing:
					continue
				case tt.terminating:
					ns.Finalizers = []string{"test.opendatahub.io/hold"}
					ns.DeletionTimestamp = &metav1.Time{Time: time.Now()}
				}
				objects = append(objects, ns)
			}
			cli := secretGrantClient(t, objects...)
			release := common.Release{Name: tt.release}
			h := dashboard.NewHandler()
			platform := &modules.PlatformContext{Release: release}
			g.Expect(platform.ResolveModuleOperatorValues(t.Context(), cli, h)).To(Succeed())
			g.Expect(platform.PendingOperatorValues).To(Equal(tt.wantPending))
			manifests := h.GetOperatorManifests(platform)
			vals, err := manifests.HelmCharts[0].Values(t.Context())
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(vals).To(HaveKeyWithValue("notebooksNamespace", tt.wantWorkbenches))
			g.Expect(vals).To(HaveKeyWithValue("modelRegistryNamespace", tt.wantRegistry))
			// The CR omits a pending namespace; the DSC namespace watch adds it later.
			cr, err := h.BuildModuleCR(t.Context(), cli, dsc, &modules.ModuleCRConfig{Release: release})
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(cr).NotTo(BeNil())
			for field, want := range map[string]string{"notebooksNamespace": tt.wantWorkbenches, "modelRegistryNamespace": tt.wantRegistry} {
				actual, _, err := unstructured.NestedString(cr.Object, "spec", field)
				g.Expect(err).NotTo(HaveOccurred())
				g.Expect(actual).To(Equal(want))
			}
		})
	}
}

func TestDashboardSecretTargetReadErrorFailsClosed(t *testing.T) {
	g := NewWithT(t)
	dsc := newDSCCtxWithNamespaces(operatorv1.Managed, operatorv1.Managed, "teams-workbenches", operatorv1.Removed, "")
	dsc.DSC.Name = "default-dsc"
	readErr := errors.New("namespaces are forbidden")
	cli, err := fakeclient.New(fakeclient.WithObjects(dsc.DSC), fakeclient.WithInterceptorFuncs(interceptor.Funcs{
		Get: func(ctx context.Context, cli client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
			if _, ok := obj.(*corev1.Namespace); ok {
				return readErr
			}
			return cli.Get(ctx, key, obj, opts...)
		},
	}))
	g.Expect(err).NotTo(HaveOccurred())
	h := dashboard.NewHandler()
	release := common.Release{Name: cluster.OpenDataHub}
	platform := &modules.PlatformContext{Release: release}
	g.Expect(platform.ResolveModuleOperatorValues(t.Context(), cli, h)).To(MatchError(readErr))
	_, err = h.BuildModuleCR(t.Context(), cli, dsc, &modules.ModuleCRConfig{Release: release})
	g.Expect(err).To(MatchError(readErr))
}

func TestDashboardXKSChartWithoutDSC(t *testing.T) {
	g := NewWithT(t)
	h := dashboard.NewHandler()
	platform := &modules.PlatformContext{Release: common.Release{Name: cluster.XKS}}

	// XKS has no DSC API, and its Dashboard CR is managed externally.
	g.Expect(platform.ResolveModuleOperatorValues(t.Context(), nil, h)).To(Succeed())
	g.Expect(platform.OperatorValues).To(BeEmpty())
	manifest := h.GetOperatorManifests(platform)
	vals, err := manifest.HelmCharts[0].Values(t.Context())
	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(vals).To(HaveKeyWithValue("xks", map[string]any{"enabled": true}))
	g.Expect(vals).To(HaveKeyWithValue("notebooksNamespace", BeEmpty()))
	g.Expect(vals).To(HaveKeyWithValue("modelRegistryNamespace", BeEmpty()))
}

func TestDashboardSecretGrantStage(t *testing.T) {
	tests := []struct {
		name, behavior, wantError string
		calls                     int
	}{
		{"verified grants", "success", "", 1},
		{"XKS stages only its applications grant", "xks", "", 1},
		{"changed targets stop rollout", "changed target", "missing the Role and RoleBinding", 0},
		{"apply failure stops rollout", "fail apply", "binding apply forbidden", 1},
		{"missing live binding stops rollout", "omit binding", "verifying Dashboard operator Secret grant RoleBinding", 1},
		{"wrong live binding stops rollout", "wrong binding", "does not match the chart", 1},
		{"target namespace removed after rendering", "missing namespace", "reading target namespace", 0},
		{"expected chart binding missing", "missing manifest", "missing the Role and RoleBinding", 0},
		{"legacy chart retains broad permission", "legacy", "", 0},
		{"stale Dashboard CR stops rollout", "stale CR", `spec.notebooksNamespace to change from "old-notebooks" to "private-notebooks"`, 1},
		{"converged Dashboard CR", "converged CR", "", 1},
		{"XKS ignores the externally managed Dashboard CR", "xks with CR", "", 1},
		{"Dashboard CRD not installed yet", "no CRD", "", 1},
		{"Dashboard CR read forbidden", "forbidden CR", "reading Dashboard CR", 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := NewWithT(t)
			ctx := t.Context()
			const apps = "redhat-ods-applications"
			const target = "private-notebooks"
			objects := []client.Object{&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: apps}}}
			if tt.behavior != "missing namespace" {
				objects = append(objects, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: target}})
			}
			h := dashboard.NewHandler()
			switch tt.behavior {
			case "stale CR", "converged CR", "xks with CR":
				notebooks := target
				if tt.behavior == "stale CR" {
					notebooks = "old-notebooks"
				}
				cr := &unstructured.Unstructured{Object: map[string]any{"spec": map[string]any{"notebooksNamespace": notebooks}}}
				cr.SetGroupVersionKind(h.GetGVK())
				cr.SetName(h.Config.CRName)
				objects = append(objects, cr)
			}
			cli := secretGrantClient(t, objects...)
			renderTarget, wantGrantCount := target, 4
			operatorValues := map[string]string{"notebooksNamespace": target}
			switch tt.behavior {
			case "xks", "xks with CR":
				renderTarget, wantGrantCount = "", 2
				operatorValues = nil
			case "changed target":
				operatorValues["notebooksNamespace"] = "new-target"
			}
			rendered := secretGrantChart(t, apps, renderTarget, tt.behavior)
			var reader client.Reader = cli
			switch tt.behavior {
			case "no CRD", "forbidden CR":
				// The chart installs the Dashboard CRD, so on a first install
				// staging runs before the kind exists.
				readErr := error(&meta.NoKindMatchError{GroupKind: h.GetGVK().GroupKind()})
				if tt.behavior == "forbidden CR" {
					readErr = k8serr.NewForbidden(schema.GroupResource{Group: h.GetGVK().Group, Resource: "dashboards"}, h.Config.CRName, errors.New("denied"))
				}
				watcher, ok := cli.(client.WithWatch)
				g.Expect(ok).To(BeTrue())
				reader = interceptor.NewClient(watcher, interceptor.Funcs{
					Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
						if obj.GetObjectKind().GroupVersionKind() == h.GetGVK() {
							return readErr
						}
						return c.Get(ctx, key, obj, opts...)
					},
				})
			}
			calls := 0
			err := h.StageOperatorResources(ctx, reader, operatorValues, rendered,
				func(grants []unstructured.Unstructured) error {
					calls++
					g.Expect(grants).To(HaveLen(wantGrantCount))
					for i := range grants {
						obj := &grants[i]
						g.Expect(obj.GetKind()).To(BeElementOf("Role", "RoleBinding"))
						if obj.GetKind() == "RoleBinding" && obj.GetNamespace() == target {
							switch tt.behavior {
							case "fail apply":
								return errors.New("binding apply forbidden")
							case "omit binding":
								continue
							case "wrong binding":
								obj = obj.DeepCopy()
								g.Expect(unstructured.SetNestedSlice(obj.Object, []any{}, "subjects")).To(Succeed())
							}
						}
						g.Expect(cli.Create(ctx, obj.DeepCopy())).To(Succeed())
					}
					return nil
				})
			g.Expect(calls).To(Equal(tt.calls))
			if tt.wantError != "" {
				g.Expect(err).To(MatchError(ContainSubstring(tt.wantError)))
			} else {
				g.Expect(err).NotTo(HaveOccurred())
			}
		})
	}
}

func secretGrantClient(t *testing.T, objects ...client.Object) client.Client {
	t.Helper()
	g := NewWithT(t)
	scheme := runtime.NewScheme()
	for _, register := range []func(*runtime.Scheme) error{dscApi.AddToScheme, appsv1.AddToScheme, corev1.AddToScheme, rbacv1.AddToScheme} {
		g.Expect(register(scheme)).To(Succeed())
	}
	return fake.NewClientBuilder().WithScheme(scheme).WithObjects(objects...).Build()
}

func secretGrantChart(t *testing.T, apps, target, behavior string) []unstructured.Unstructured {
	t.Helper()
	g := NewWithT(t)
	convert := func(object client.Object, kind string) unstructured.Unstructured {
		value, err := runtime.DefaultUnstructuredConverter.ToUnstructured(object)
		g.Expect(err).NotTo(HaveOccurred())
		u := unstructured.Unstructured{Object: value}
		if kind == "Deployment" {
			u.SetGroupVersionKind(gvk.Deployment)
		} else {
			u.SetGroupVersionKind(rbacv1.SchemeGroupVersion.WithKind(kind))
		}
		return u
	}
	role := &rbacv1.ClusterRole{ObjectMeta: metav1.ObjectMeta{Name: "dashboard-operator-role"}}
	if behavior == "legacy" {
		role.Rules = []rbacv1.PolicyRule{{APIGroups: []string{""}, Resources: []string{"secrets"}, Verbs: []string{"get", "list"}}}
		return []unstructured.Unstructured{convert(role, "ClusterRole")}
	}
	operator := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: "dashboard-operator", Namespace: apps},
		Spec:       appsv1.DeploymentSpec{Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{ServiceAccountName: "dashboard-operator"}}},
	}
	if behavior == "xks" || behavior == "xks with CR" {
		operator.Namespace = "platform-operator"
		operator.Spec.Template.Spec.Containers = []corev1.Container{{Env: []corev1.EnvVar{{Name: "APPLICATIONS_NAMESPACE", Value: apps}}}}
	}
	rendered := []unstructured.Unstructured{convert(role, "ClusterRole"), convert(operator, "Deployment")}
	for _, target := range []struct{ scope, namespace string }{{"applications", apps}, {"notebooks", target}} {
		if target.namespace == "" {
			continue
		}
		name := "dashboard-operator-" + target.scope + "-secret-role"
		meta := metav1.ObjectMeta{
			Name: name, Namespace: target.namespace, Labels: map[string]string{"dashboard.opendatahub.io/secret-rbac-scope": target.scope},
		}
		rendered = append(rendered, convert(&rbacv1.Role{
			ObjectMeta: meta,
			Rules:      []rbacv1.PolicyRule{{APIGroups: []string{""}, Resources: []string{"secrets"}, Verbs: []string{"get"}}},
		}, "Role"))
		if behavior == "missing manifest" && target.scope == "notebooks" {
			continue
		}
		meta.Name += "binding"
		rendered = append(rendered, convert(&rbacv1.RoleBinding{
			ObjectMeta: meta,
			RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "Role", Name: name},
			Subjects:   []rbacv1.Subject{{Kind: rbacv1.ServiceAccountKind, Name: "dashboard-operator", Namespace: operator.Namespace}},
		}, "RoleBinding"))
	}
	return rendered
}
