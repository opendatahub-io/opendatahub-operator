package monitor

import (
	"context"
	"errors"
	"fmt"

	k8serr "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	ctrlLog "sigs.k8s.io/controller-runtime/pkg/log"
)

// certificateReadyCondition is the condition type a Certificate reports once
// the component that manages it has processed the resource. For cert-manager
// it is the documented readiness condition of the Certificate API.
const certificateReadyCondition = "Ready"

// CertificateConfig identifies the Certificate whose Ready condition reports
// whether the component managing it is operational.
type CertificateConfig struct {
	// GVK identifies the Certificate resource.
	GVK schema.GroupVersionKind

	// Name is the Certificate's name.
	Name string

	// Namespace is the Certificate's namespace.
	Namespace string
}

// CheckCertificateReadiness evaluates the Ready condition reported on the
// Certificate identified by [CertificateConfig].
//
// The check only trusts a condition written for the Certificate's current
// generation. It compares the condition's observedGeneration with the
// object's generation. A different integer means the condition is stale. A
// value that is not an integer means it is malformed. An absent or zero
// field counts as current, because some writers do not track generations.
// cert-manager always writes the field.
//
//   - True: the Certificate reports Ready=True for the current generation.
//   - False: the Certificate reports Ready=False for the current generation.
//     The result carries cert-manager's own reason and message.
//   - Unknown: the Certificate is not applied yet, its API is not served, it
//     has no usable Ready condition, or its generation evidence is stale or
//     malformed. Everything but malformed evidence is normal on a fresh
//     install or while cert-manager catches up to a spec change.
//
// Missing information must never be reported as healthy, so the check never
// returns True without a trusted Ready=True condition.
func CheckCertificateReadiness(ctx context.Context, cli client.Client, config CertificateConfig) (CheckResult, error) {
	if config.GVK == (schema.GroupVersionKind{}) {
		return CheckResult{}, errors.New("CheckCertificateReadiness: GVK must not be empty")
	}
	if config.Name == "" {
		return CheckResult{}, errors.New("CheckCertificateReadiness: Name must not be empty")
	}
	if config.Namespace == "" {
		return CheckResult{}, errors.New("CheckCertificateReadiness: Namespace must not be empty")
	}

	cert := &unstructured.Unstructured{}
	cert.SetGroupVersionKind(config.GVK)

	id := certificateIdentifier(config)

	if err := cli.Get(ctx, types.NamespacedName{Name: config.Name, Namespace: config.Namespace}, cert); err != nil {
		switch {
		case k8serr.IsNotFound(err):
			return Indeterminate("%s: not applied yet", id), nil
		case meta.IsNoMatchError(err):
			return Indeterminate("%s: API not yet available in discovery", id), nil
		default:
			return CheckResult{}, fmt.Errorf("%s: failed to get Certificate: %w", id, err)
		}
	}

	conditions, err := readConditions(ctx, cert, config.GVK)
	if err != nil {
		// A status block that cannot be parsed is missing information, not proof
		// of failure. Report it as indeterminate so the caller requeues rather
		// than declaring the dependency broken.
		return Indeterminate("%s: failed to parse status conditions: %s", id, err.Error()), nil
	}

	cond, found := conditions[certificateReadyCondition]
	switch {
	case !found:
		return Indeterminate("%s: no %s condition reported yet", id, certificateReadyCondition), nil
	case cond.observedGenerationMalformed:
		return Indeterminate("%s: malformed %s condition (observedGeneration is not an integer)", id, certificateReadyCondition), nil
	case cond.observedGeneration != 0 && cond.observedGeneration != cert.GetGeneration():
		return Indeterminate("%s: stale %s condition (observed generation %d, current generation %d)",
			id, certificateReadyCondition, cond.observedGeneration, cert.GetGeneration()), nil
	case cond.status != string(metav1.ConditionTrue) && cond.status != string(metav1.ConditionFalse):
		return Indeterminate("%s", formatConditionDetail(id, certificateReadyCondition, cond)), nil
	case cond.status == string(metav1.ConditionFalse):
		return Failed("%s", formatConditionDetail(id, certificateReadyCondition, cond)), nil
	}

	l := ctrlLog.FromContext(ctx)
	l.V(1).Info("Certificate readiness check passed", "gvk", config.GVK.String(), "certificate", id)

	return Passed(), nil
}

// certificateIdentifier names the Certificate in status messages.
func certificateIdentifier(config CertificateConfig) string {
	return fmt.Sprintf("%s %s/%s", config.GVK.Kind, config.Namespace, config.Name)
}
