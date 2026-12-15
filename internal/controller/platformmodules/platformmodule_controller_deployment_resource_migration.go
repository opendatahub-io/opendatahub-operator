package platformmodules

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/opendatahub-io/odh-platform-utilities/framework/controller/actions/deploy"
	"github.com/opendatahub-io/odh-platform-utilities/framework/resources"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/modules"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/metadata/annotations"
)

// previousDefaultResourcesEvaluatedAnnotation records, as a sorted,
// comma-separated list of fingerprints, which of a module's
// PreviousDefaultResources have already been evaluated for this Deployment.
// Each entry is evaluated at most once. After that, a live value equal to the
// old default is treated as a deliberate user choice and preserved. Storing
// per-entry fingerprints (instead of a single boolean) keeps the migration
// working for defaults appended in later releases.
const previousDefaultResourcesEvaluatedAnnotation = "platform.opendatahub.io/previous-default-resources-evaluated"

// previousDefaultResourcesTarget identifies the container whose live
// resources are compared against a module's previously shipped defaults.
type previousDefaultResourcesTarget struct {
	containerName string
	defaults      []corev1.ResourceRequirements
}

// newModuleDeploymentCustomizer returns a Deployment apply customizer that
// preserves the framework's user-tuning policy, except when the live primary
// container of a module operator Deployment still carries resources the
// module declared as previously shipped defaults (PreviousDefaultResources).
// An exact match on an entry that was not evaluated before proves the live
// value was never customized, so the rendered replacement is safe to apply
// during the upgrade. The entry is then marked as evaluated; later reconciles
// leave a value equal to that entry untouched.
func newModuleDeploymentCustomizer(reg *modules.Registry) deploy.CustomizerFn {
	return func(
		ctx context.Context,
		cli client.Client,
		action *deploy.Action,
		desired *unstructured.Unstructured,
		current *unstructured.Unstructured,
	) error {
		// Server-side apply removes fields owned by the operator that are
		// omitted from the next apply, so re-assert the evaluated set on every
		// apply to keep the one-shot guard from being dropped.
		if current != nil {
			if evaluated := current.GetAnnotations()[previousDefaultResourcesEvaluatedAnnotation]; evaluated != "" {
				resources.SetAnnotation(desired, previousDefaultResourcesEvaluatedAnnotation, evaluated)
			}
		}

		target, ok := previousDefaultResourcesFor(reg, desired.GetName())
		if !ok {
			return deploy.CustomizerFnApplyDeployments(ctx, cli, action, desired, current)
		}

		if current != nil && current.GetAnnotations()[annotations.ManagedByODHOperator] == "true" {
			return deploy.CustomizerFnApplyDeployments(ctx, cli, action, desired, current)
		}

		evaluated := previousDefaultResourcesEvaluated(current)
		pending, pendingFingerprints, err := pendingPreviousDefaults(target.defaults, evaluated)
		if err != nil {
			return fmt.Errorf("failed to evaluate previous default resources for Deployment %s/%s: %w",
				desired.GetNamespace(), desired.GetName(), err)
		}
		if len(pending) == 0 {
			return deploy.CustomizerFnApplyDeployments(ctx, cli, action, desired, current)
		}

		// A fresh Deployment has no live container to inspect; every entry is
		// evaluated against the rendered manifest.
		inspected := current == nil
		if current != nil {
			migratedCurrent, containerInspected, migrate, err := migrationCurrentDeployment(current, previousDefaultResourcesTarget{
				containerName: target.containerName,
				defaults:      pending,
			})
			if err != nil {
				return fmt.Errorf("failed to evaluate previous default resources for Deployment %s/%s: %w",
					current.GetNamespace(), current.GetName(), err)
			}
			inspected = containerInspected
			if migrate {
				logf.FromContext(ctx).Info("migrating previous default resources",
					"namespace", current.GetNamespace(),
					"deployment", current.GetName(),
					"container", target.containerName,
				)
				current = migratedCurrent
			}
		}

		// An entry is recorded as evaluated only when the live target container
		// was inspected. If the container or its resources are absent now, it
		// may appear later still carrying an old default, so the entry must stay
		// pending. Once evaluated, a value equal to the old default is a user
		// choice and is preserved.
		if inspected {
			for _, fingerprint := range pendingFingerprints {
				evaluated[fingerprint] = struct{}{}
			}
			resources.SetAnnotation(desired, previousDefaultResourcesEvaluatedAnnotation, joinFingerprints(evaluated))
		}

		return deploy.CustomizerFnApplyDeployments(ctx, cli, action, desired, current)
	}
}

// previousDefaultResourcesFor returns the previous-default target of the
// registered module whose operator Deployment has the given name.
func previousDefaultResourcesFor(reg *modules.Registry, deploymentName string) (previousDefaultResourcesTarget, bool) {
	var (
		target previousDefaultResourcesTarget
		found  bool
	)

	_ = reg.ForAll(func(h modules.ModuleHandler, _ bool) error {
		if found {
			return nil
		}
		p, ok := h.(modules.PreviousDefaultResourcesProvider)
		if !ok {
			return nil
		}
		defaults := p.GetPreviousDefaultResources()
		if len(defaults) == 0 || deploymentNameFor(h, modules.OperatorManifests{}) != deploymentName {
			return nil
		}
		target = previousDefaultResourcesTarget{containerName: containerNameFor(h), defaults: defaults}
		found = true
		return nil
	})

	return target, found
}

// previousDefaultResourcesEvaluated returns the fingerprints recorded on the
// live Deployment.
func previousDefaultResourcesEvaluated(current *unstructured.Unstructured) map[string]struct{} {
	result := make(map[string]struct{})
	if current == nil {
		return result
	}
	for fingerprint := range strings.SplitSeq(current.GetAnnotations()[previousDefaultResourcesEvaluatedAnnotation], ",") {
		if fingerprint != "" {
			result[fingerprint] = struct{}{}
		}
	}
	return result
}

// pendingPreviousDefaults returns the declared defaults that have not been
// evaluated for this Deployment yet, along with their fingerprints.
func pendingPreviousDefaults(
	defaults []corev1.ResourceRequirements,
	evaluated map[string]struct{},
) ([]corev1.ResourceRequirements, []string, error) {
	pending := make([]corev1.ResourceRequirements, 0, len(defaults))
	fingerprints := make([]string, 0, len(defaults))
	seen := make(map[string]struct{}, len(defaults))

	for _, candidate := range defaults {
		fingerprint, err := previousDefaultResourcesFingerprint(candidate)
		if err != nil {
			return nil, nil, err
		}
		if _, ok := evaluated[fingerprint]; ok {
			continue
		}
		if _, ok := seen[fingerprint]; ok {
			continue
		}
		seen[fingerprint] = struct{}{}
		pending = append(pending, candidate)
		fingerprints = append(fingerprints, fingerprint)
	}

	return pending, fingerprints, nil
}

// previousDefaultResourcesFingerprint returns a stable short identifier for a
// resource requirement. JSON encoding canonicalizes resource quantities and
// sorts map keys, so semantically equal values (for example 0.5 and 500m)
// produce the same fingerprint, matching equality.Semantic.DeepEqual.
func previousDefaultResourcesFingerprint(requirements corev1.ResourceRequirements) (string, error) {
	data, err := json.Marshal(requirements)
	if err != nil {
		return "", fmt.Errorf("failed to marshal resource requirements: %w", err)
	}

	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:8]), nil
}

func joinFingerprints(fingerprints map[string]struct{}) string {
	values := make([]string, 0, len(fingerprints))
	for fingerprint := range fingerprints {
		values = append(values, fingerprint)
	}
	sort.Strings(values)
	return strings.Join(values, ",")
}

// migrationCurrentDeployment inspects the live target container of current and
// returns a copy of current without that container when its resources exactly
// match one of the previous defaults. Dropping the container (rather than only
// its resources) makes the framework merge skip it, so the rendered resources
// are applied. inspected reports whether the live target container and its
// resources were actually read; migrated reports whether the returned copy
// dropped the container.
func migrationCurrentDeployment(
	current *unstructured.Unstructured,
	target previousDefaultResourcesTarget,
) (*unstructured.Unstructured, bool, bool, error) {
	containers, found, err := unstructured.NestedSlice(current.Object, "spec", "template", "spec", "containers")
	if err != nil || !found {
		return current, false, false, err
	}

	idx := findNamedContainer(containers, target.containerName)
	if idx < 0 {
		return current, false, false, nil
	}

	containerMap, ok := containers[idx].(map[string]any)
	if !ok {
		return current, false, false, nil
	}
	rawResources, ok := containerMap["resources"].(map[string]any)
	if !ok {
		return current, false, false, nil
	}

	var live corev1.ResourceRequirements
	if err := runtime.DefaultUnstructuredConverter.FromUnstructured(rawResources, &live); err != nil {
		return current, false, false, err
	}
	if !matchesAnyResources(live, target.defaults) {
		return current, true, false, nil
	}

	filtered := make([]any, 0, len(containers)-1)
	filtered = append(filtered, containers[:idx]...)
	filtered = append(filtered, containers[idx+1:]...)

	migratedCurrent := current.DeepCopy()
	if err := unstructured.SetNestedSlice(migratedCurrent.Object, filtered, "spec", "template", "spec", "containers"); err != nil {
		return current, true, false, err
	}

	return migratedCurrent, true, true, nil
}

func matchesAnyResources(live corev1.ResourceRequirements, candidates []corev1.ResourceRequirements) bool {
	for _, candidate := range candidates {
		if equality.Semantic.DeepEqual(live, candidate) {
			return true
		}
	}
	return false
}
