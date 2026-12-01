//nolint:testpackage // The module's controller is private.
package dashboard

import (
	"testing"

	operatorv1 "github.com/openshift/api/operator/v1"
	corev1 "k8s.io/api/core/v1"
	k8serr "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/event"

	dscApi "github.com/opendatahub-io/opendatahub-operator/v2/api/datasciencecluster/v3"
	dsciv2 "github.com/opendatahub-io/opendatahub-operator/v2/api/dscinitialization/v2"

	. "github.com/onsi/gomega"
)

func TestNamespacedRBACController(t *testing.T) {
	g := NewWithT(t)
	t.Setenv(operatorNamespaceEnv, "custom-operator")

	scheme := runtime.NewScheme()
	g.Expect(corev1.AddToScheme(scheme)).Should(Succeed())
	g.Expect(dscApi.AddToScheme(scheme)).Should(Succeed())
	g.Expect(dsciv2.AddToScheme(scheme)).Should(Succeed())
	dsci := &dsciv2.DSCInitialization{ObjectMeta: metav1.ObjectMeta{Name: "default-dsci"}}
	dsci.Spec.Monitoring.Namespace = "dedicated-monitoring"

	dsc := &dscApi.DataScienceCluster{ObjectMeta: metav1.ObjectMeta{Name: "default-dsc"}}
	dsc.Spec.Components.Dashboard.Standard.ManagementState = operatorv1.Managed
	dsc.Spec.Components.Workbenches.ManagementState = operatorv1.Managed
	dsc.Spec.Components.Workbenches.WorkbenchNamespace = "notebooks"
	dsc.Spec.Components.AIHub.ManagementState = operatorv1.Managed
	dsc.Spec.Components.AIHub.InstancesNamespace = "custom-operator"

	protected := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "custom-operator"}}
	admin := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{
		Name: "admin", Labels: map[string]string{namespacedRBACOptInLabel: "true"},
	}}
	stale := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{
		Name: "stale", Annotations: map[string]string{namespacedRBACManagedAnnotation: namespacedRBACManagedValue},
	}}
	cli := fake.NewClientBuilder().WithScheme(scheme).WithObjects(dsc, dsci, admin, protected, stale).Build()
	r := &namespacedRBACReconciler{client: cli, reader: cli, enabled: true}
	req := ctrl.Request{NamespacedName: client.ObjectKeyFromObject(dsc)}

	_, err := r.Reconcile(t.Context(), req)
	g.Expect(err).ShouldNot(HaveOccurred())
	g.Expect(cli.Get(t.Context(), client.ObjectKeyFromObject(stale), stale)).Should(Succeed())
	g.Expect(stale.Annotations).ShouldNot(HaveKey(namespacedRBACManagedAnnotation))
	g.Expect(r.namespaceRequests(t.Context(), admin)).Should(BeEmpty())
	g.Expect(r.namespaceRequests(t.Context(), protected)).Should(BeEmpty())

	target := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "notebooks"}}
	g.Expect(cli.Create(t.Context(), target)).Should(Succeed())
	g.Expect(r.namespaceRequests(t.Context(), target)).Should(ConsistOf(req))
	_, err = r.Reconcile(t.Context(), req)
	g.Expect(err).ShouldNot(HaveOccurred())
	g.Expect(cli.Get(t.Context(), client.ObjectKeyFromObject(target), target)).Should(Succeed())
	g.Expect(target.Labels).Should(HaveKeyWithValue(namespacedRBACOptInLabel, "true"))
	g.Expect(target.Annotations).Should(HaveKeyWithValue(namespacedRBACManagedAnnotation, namespacedRBACManagedValue))

	delete(target.Labels, namespacedRBACOptInLabel)
	g.Expect(cli.Update(t.Context(), target)).Should(Succeed())
	_, err = r.Reconcile(t.Context(), req)
	g.Expect(err).ShouldNot(HaveOccurred())
	g.Expect(cli.Get(t.Context(), client.ObjectKeyFromObject(target), target)).Should(Succeed())
	g.Expect(target.Labels).ShouldNot(HaveKey(namespacedRBACOptInLabel))
	g.Expect(target.Annotations).Should(HaveKeyWithValue(namespacedRBACManagedAnnotation, namespacedRBACManagedValue))

	active := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{
		Name:        "active",
		Labels:      map[string]string{namespacedRBACOptInLabel: "true"},
		Annotations: map[string]string{namespacedRBACManagedAnnotation: namespacedRBACManagedValue},
	}}
	g.Expect(cli.Create(t.Context(), active)).Should(Succeed())

	g.Expect(cli.Get(t.Context(), req.NamespacedName, dsc)).Should(Succeed())
	g.Expect(controllerutil.ContainsFinalizer(dsc, namespacedRBACFinalizer)).Should(BeTrue())
	g.Expect(cli.Delete(t.Context(), dsc)).Should(Succeed())
	_, err = r.Reconcile(t.Context(), req)
	g.Expect(err).ShouldNot(HaveOccurred())
	g.Expect(k8serr.IsNotFound(cli.Get(t.Context(), req.NamespacedName, dsc))).Should(BeTrue())
	g.Expect(cli.Get(t.Context(), client.ObjectKeyFromObject(active), active)).Should(Succeed())
	g.Expect(active.Labels).ShouldNot(HaveKey(namespacedRBACOptInLabel))
	g.Expect(active.Annotations).ShouldNot(HaveKey(namespacedRBACManagedAnnotation))
	g.Expect(cli.Get(t.Context(), client.ObjectKeyFromObject(target), target)).Should(Succeed())
	g.Expect(target.Annotations).ShouldNot(HaveKey(namespacedRBACManagedAnnotation))
	g.Expect(cli.Get(t.Context(), client.ObjectKeyFromObject(admin), admin)).Should(Succeed())
	g.Expect(admin.Labels).Should(HaveKeyWithValue(namespacedRBACOptInLabel, "true"))
	g.Expect(cli.Get(t.Context(), client.ObjectKeyFromObject(protected), protected)).Should(Succeed())
	g.Expect(protected.Labels).ShouldNot(HaveKey(namespacedRBACOptInLabel))
}

func TestNamespaceMetadataChanged(t *testing.T) {
	g := NewWithT(t)
	p := namespaceMetadataChanged()
	namespace := &corev1.Namespace{}
	g.Expect(p.Create(event.CreateEvent{Object: namespace})).Should(BeTrue())

	updated := namespace.DeepCopy()
	updated.Labels = map[string]string{"unrelated": "true"}
	g.Expect(p.Update(event.UpdateEvent{ObjectOld: namespace, ObjectNew: updated})).Should(BeFalse())
	updated.Labels[namespacedRBACOptInLabel] = "true"
	g.Expect(p.Update(event.UpdateEvent{ObjectOld: namespace, ObjectNew: updated})).Should(BeTrue())
	delete(updated.Labels, namespacedRBACOptInLabel)
	updated.Annotations = map[string]string{namespacedRBACManagedAnnotation: namespacedRBACManagedValue}
	g.Expect(p.Update(event.UpdateEvent{ObjectOld: namespace, ObjectNew: updated})).Should(BeTrue())
	g.Expect(p.Delete(event.DeleteEvent{Object: updated})).Should(BeFalse())
}
