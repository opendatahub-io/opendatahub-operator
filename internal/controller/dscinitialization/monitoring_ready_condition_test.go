//nolint:testpackage // Exercises the package-private GetMonitoringReadyCondition directly.
package dscinitialization

import (
	"context"
	"errors"
	"testing"

	operatorv1 "github.com/openshift/api/operator/v1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	dsciv2 "github.com/opendatahub-io/opendatahub-operator/v2/api/dscinitialization/v2"
	serviceApi "github.com/opendatahub-io/opendatahub-operator/v2/api/services/v1alpha1"
	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/status"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster/gvk"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/utils/test/fakeclient"

	. "github.com/onsi/gomega"
)

func dsciWithMonitoring(state operatorv1.ManagementState) *dsciv2.DSCInitialization {
	dsci := &dsciv2.DSCInitialization{}
	dsci.Spec.Monitoring.ManagementState = state
	return dsci
}

func establishedCertManagerCRD(name string) *apiextensionsv1.CustomResourceDefinition {
	return &apiextensionsv1.CustomResourceDefinition{
		ObjectMeta: metav1.ObjectMeta{Name: name},
		Spec: apiextensionsv1.CustomResourceDefinitionSpec{
			Group:    "cert-manager.io",
			Versions: []apiextensionsv1.CustomResourceDefinitionVersion{{Name: "v1", Served: true}},
		},
		Status: apiextensionsv1.CustomResourceDefinitionStatus{
			Conditions: []apiextensionsv1.CustomResourceDefinitionCondition{{
				Type:   apiextensionsv1.Established,
				Status: apiextensionsv1.ConditionTrue,
			}},
		},
	}
}

func certManagerCRDs() []client.Object {
	return []client.Object{
		establishedCertManagerCRD(gvk.CertManagerIssuerCRDName),
		establishedCertManagerCRD(gvk.CertManagerCertificateCRDName),
	}
}

func monitoringCR(conditions ...map[string]any) *unstructured.Unstructured {
	u := &unstructured.Unstructured{}
	u.SetGroupVersionKind(gvk.Monitoring)
	u.SetName(serviceApi.MonitoringInstanceName)
	if len(conditions) > 0 {
		raw := make([]any, 0, len(conditions))
		for _, c := range conditions {
			raw = append(raw, c)
		}
		_ = unstructured.SetNestedSlice(u.Object, raw, "status", "conditions")
	}
	return u
}

func cond(condType, condStatus string) map[string]any {
	return map[string]any{
		"type":    condType,
		"status":  condStatus,
		"reason":  "TestReason",
		"message": "test message",
	}
}

func findCond(conds []DSCInitializationCondition, condType string) *DSCInitializationCondition {
	for i := range conds {
		if conds[i].Type == condType {
			return &conds[i]
		}
	}
	return nil
}

// TestGetMonitoringReadyCondition_CertManagerMissing verifies the clean-cluster
// scenario: monitoring is enabled via the DSCI spec but cert-manager is not
// installed (so neither the Monitoring CRD nor its CR exist). MonitoringReady is
// reported False/DependenciesNotReady rather than the misleading "not enabled".
func TestGetMonitoringReadyCondition_CertManagerMissing(t *testing.T) {
	g := NewWithT(t)

	// No Monitoring CR, no cert-manager CRDs; monitoring Managed in the spec.
	cli, err := fakeclient.New()
	g.Expect(err).NotTo(HaveOccurred())

	r := &DSCInitializationReconciler{Client: cli}
	conds, err := r.GetMonitoringReadyCondition(t.Context(), dsciWithMonitoring(operatorv1.Managed))
	g.Expect(err).NotTo(HaveOccurred())

	ready := findCond(conds, status.ConditionMonitoringReady)
	g.Expect(ready).NotTo(BeNil())
	g.Expect(ready.ReadyStatus).To(Equal(metav1.ConditionFalse))
	g.Expect(ready.ReadyReason).To(Equal(status.DependenciesNotReadyReason))
	g.Expect(ready.ReadyMessage).To(ContainSubstring("not installed"))
	g.Expect(ready.ReadyMessage).To(ContainSubstring("CRD not found"))
}

// TestGetMonitoringReadyCondition_CertManagerNotEstablished verifies a CRD that
// exists but is not yet Established is reported as not ready, without the
// install-the-operator guidance used for a confirmed absence.
func TestGetMonitoringReadyCondition_CertManagerNotEstablished(t *testing.T) {
	g := NewWithT(t)

	issuer := establishedCertManagerCRD(gvk.CertManagerIssuerCRDName)
	issuer.Status.Conditions = nil
	certificate := establishedCertManagerCRD(gvk.CertManagerCertificateCRDName)
	certificate.Status.Conditions = nil
	cli, err := fakeclient.New(fakeclient.WithObjects(issuer, certificate))
	g.Expect(err).NotTo(HaveOccurred())

	r := &DSCInitializationReconciler{Client: cli}
	conds, err := r.GetMonitoringReadyCondition(t.Context(), dsciWithMonitoring(operatorv1.Managed))
	g.Expect(err).NotTo(HaveOccurred())

	ready := findCond(conds, status.ConditionMonitoringReady)
	g.Expect(ready).NotTo(BeNil())
	g.Expect(ready.ReadyStatus).To(Equal(metav1.ConditionUnknown))
	g.Expect(ready.ReadyReason).To(Equal(status.DependenciesNotReadyReason))
	g.Expect(ready.ReadyMessage).To(ContainSubstring("not ready"))
	g.Expect(ready.ReadyMessage).To(ContainSubstring("not established"))
	g.Expect(ready.ReadyMessage).NotTo(ContainSubstring("not installed"))
}

// TestGetMonitoringReadyCondition_CertManagerVersionUnserved verifies CRDs that
// do not serve the required version get upgrade guidance instead of the
// install-the-operator message.
func TestGetMonitoringReadyCondition_CertManagerVersionUnserved(t *testing.T) {
	g := NewWithT(t)

	issuer := establishedCertManagerCRD(gvk.CertManagerIssuerCRDName)
	issuer.Spec.Versions[0].Served = false
	certificate := establishedCertManagerCRD(gvk.CertManagerCertificateCRDName)
	certificate.Spec.Versions[0].Served = false
	cli, err := fakeclient.New(fakeclient.WithObjects(issuer, certificate))
	g.Expect(err).NotTo(HaveOccurred())

	r := &DSCInitializationReconciler{Client: cli}
	conds, err := r.GetMonitoringReadyCondition(t.Context(), dsciWithMonitoring(operatorv1.Managed))
	g.Expect(err).NotTo(HaveOccurred())

	ready := findCond(conds, status.ConditionMonitoringReady)
	g.Expect(ready).NotTo(BeNil())
	g.Expect(ready.ReadyStatus).To(Equal(metav1.ConditionFalse))
	g.Expect(ready.ReadyReason).To(Equal(status.DependenciesNotReadyReason))
	g.Expect(ready.ReadyMessage).To(ContainSubstring("does not serve version"))
	g.Expect(ready.ReadyMessage).To(ContainSubstring("Upgrade cert-manager"))
	g.Expect(ready.ReadyMessage).NotTo(ContainSubstring("not installed"))
}

// TestGetMonitoringReadyCondition_CertManagerPresentNoConditions verifies that
// with cert-manager installed but the operator not yet reporting any conditions,
// the existing "initializing" (Unknown) behavior is preserved.
func TestGetMonitoringReadyCondition_CertManagerPresentNoConditions(t *testing.T) {
	g := NewWithT(t)

	objs := append([]client.Object{monitoringCR()}, certManagerCRDs()...)
	cli, err := fakeclient.New(fakeclient.WithObjects(objs...))
	g.Expect(err).NotTo(HaveOccurred())

	r := &DSCInitializationReconciler{Client: cli}
	conds, err := r.GetMonitoringReadyCondition(t.Context(), dsciWithMonitoring(operatorv1.Managed))
	g.Expect(err).NotTo(HaveOccurred())

	g.Expect(conds).To(HaveLen(1))
	g.Expect(conds[0].Type).To(Equal(status.ConditionMonitoringReady))
	g.Expect(conds[0].ReadyStatus).To(Equal(metav1.ConditionUnknown))
}

// TestGetMonitoringReadyCondition_MirrorsConditionsOperatorReporting verifies
// that once the operator is reporting (cert-manager present, Monitoring CR has
// recognized conditions), the whitelisted conditions are mirrored and
// MonitoringReady is True — a False among the granular conditions does not gate
// MonitoringReady (it signals the operator is up; detail is mirrored separately).
func TestGetMonitoringReadyCondition_MirrorsConditionsOperatorReporting(t *testing.T) {
	g := NewWithT(t)

	monitoring := monitoringCR(
		cond(status.ConditionMonitoringStackAvailable, string(metav1.ConditionTrue)),
		cond(status.ConditionThanosQuerierAvailable, string(metav1.ConditionFalse)),
	)
	objs := append([]client.Object{monitoring}, certManagerCRDs()...)
	cli, err := fakeclient.New(fakeclient.WithObjects(objs...))
	g.Expect(err).NotTo(HaveOccurred())

	r := &DSCInitializationReconciler{Client: cli}
	conds, err := r.GetMonitoringReadyCondition(t.Context(), dsciWithMonitoring(operatorv1.Managed))
	g.Expect(err).NotTo(HaveOccurred())

	g.Expect(conds).To(ContainElement(SatisfyAll(
		HaveField("Type", status.ConditionThanosQuerierAvailable),
		HaveField("ReadyStatus", metav1.ConditionFalse),
	)))
	ready := findCond(conds, status.ConditionMonitoringReady)
	g.Expect(ready).NotTo(BeNil())
	g.Expect(ready.ReadyStatus).To(Equal(metav1.ConditionTrue))
	g.Expect(ready.ReadyReason).To(Equal(status.ReadyReason))
}

// TestGetMonitoringReadyCondition_AllReady verifies the healthy path still
// produces MonitoringReady=True when the operator reports its conditions True.
func TestGetMonitoringReadyCondition_AllReady(t *testing.T) {
	g := NewWithT(t)

	monitoring := monitoringCR(
		cond(status.ConditionTypeReady, string(metav1.ConditionTrue)),
		cond(status.ConditionMonitoringStackAvailable, string(metav1.ConditionTrue)),
	)
	objs := append([]client.Object{monitoring}, certManagerCRDs()...)
	cli, err := fakeclient.New(fakeclient.WithObjects(objs...))
	g.Expect(err).NotTo(HaveOccurred())

	r := &DSCInitializationReconciler{Client: cli}
	conds, err := r.GetMonitoringReadyCondition(t.Context(), dsciWithMonitoring(operatorv1.Managed))
	g.Expect(err).NotTo(HaveOccurred())

	ready := findCond(conds, status.ConditionMonitoringReady)
	g.Expect(ready).NotTo(BeNil())
	g.Expect(ready.ReadyStatus).To(Equal(metav1.ConditionTrue))
	g.Expect(ready.ReadyReason).To(Equal(status.ReadyReason))
}

// TestGetMonitoringReadyCondition_MonitoringDisabled verifies that when
// monitoring is Removed in the DSCI spec, the cert-manager check is skipped
// (cert-manager is not required) and MonitoringReady=False/Removed is reported.
func TestGetMonitoringReadyCondition_MonitoringDisabled(t *testing.T) {
	g := NewWithT(t)

	// No Monitoring CR, no cert-manager CRDs; monitoring Removed in the spec.
	cli, err := fakeclient.New()
	g.Expect(err).NotTo(HaveOccurred())

	r := &DSCInitializationReconciler{Client: cli}
	conds, err := r.GetMonitoringReadyCondition(t.Context(), dsciWithMonitoring(operatorv1.Removed))
	g.Expect(err).NotTo(HaveOccurred())

	g.Expect(conds).To(HaveLen(1))
	g.Expect(conds[0].Type).To(Equal(status.ConditionMonitoringReady))
	g.Expect(conds[0].ReadyStatus).To(Equal(metav1.ConditionFalse))
	g.Expect(conds[0].ReadyReason).To(Equal(status.RemovedReason))
}

// TestGetMonitoringReadyCondition_CertManagerCheckError verifies a CRD read
// failure is returned so Reconcile requeues, instead of being stored as
// MonitoringReady=Unknown.
func TestGetMonitoringReadyCondition_CertManagerCheckError(t *testing.T) {
	g := NewWithT(t)

	cli, err := fakeclient.New(fakeclient.WithInterceptorFuncs(interceptor.Funcs{
		Get: func(context.Context, client.WithWatch, client.ObjectKey, client.Object, ...client.GetOption) error {
			return errors.New("apiserver timeout")
		},
	}))
	g.Expect(err).NotTo(HaveOccurred())

	r := &DSCInitializationReconciler{Client: cli}
	_, gotErr := r.GetMonitoringReadyCondition(t.Context(), dsciWithMonitoring(operatorv1.Managed))
	g.Expect(gotErr).To(MatchError(ContainSubstring("checking cert-manager prerequisite")))
}
