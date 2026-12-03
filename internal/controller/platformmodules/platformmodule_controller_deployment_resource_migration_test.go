//nolint:testpackage // Exercises package-private deployment migration wiring directly.
package platformmodules

import (
	"context"
	"sort"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"

	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/modules"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/actions/deploy"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/metadata/annotations"

	. "github.com/onsi/gomega"
)

const (
	migrationDeploymentName = "migrating-module-controller"
	migrationSidecarName    = "kube-rbac-proxy"
)

func previousDefaultResources(limitMemory string) corev1.ResourceRequirements {
	return corev1.ResourceRequirements{
		Limits: corev1.ResourceList{
			corev1.ResourceCPU:    resource.MustParse("500m"),
			corev1.ResourceMemory: resource.MustParse(limitMemory),
		},
		Requests: corev1.ResourceList{
			corev1.ResourceCPU:    resource.MustParse("100m"),
			corev1.ResourceMemory: resource.MustParse("128Mi"),
		},
	}
}

func evaluatedAnnotation(defaults ...corev1.ResourceRequirements) string {
	fingerprints := make([]string, 0, len(defaults))
	for _, candidate := range defaults {
		fingerprint, err := previousDefaultResourcesFingerprint(candidate)
		if err != nil {
			panic(err)
		}
		fingerprints = append(fingerprints, fingerprint)
	}
	sort.Strings(fingerprints)
	return strings.Join(fingerprints, ",")
}

func TestPreviousDefaultResourcesFingerprintIsStable(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	// Hardcoded on purpose: the fingerprint is persisted on live Deployments, so
	// an encoding or hash change must fail here instead of silently making
	// already evaluated entries look pending again.
	fingerprint, err := previousDefaultResourcesFingerprint(previousDefaultResources("512Mi"))
	g.Expect(err).ShouldNot(HaveOccurred())
	g.Expect(fingerprint).Should(Equal("b174a8d7718c2557"))
}

func TestModuleDeploymentCustomizerMigratesOnlyPreviousDefaults(t *testing.T) {
	withCleanRegistries(t)

	tests := map[string]struct {
		deploymentName    string
		containerName     string
		liveCPULimit      string
		liveLimitMemory   string
		liveRequestMemory string
		wantLimitMemory   string
		wantRequestMemory string
		wantEvaluated     bool
	}{
		"previous default advances to rendered default": {
			deploymentName:    migrationDeploymentName,
			liveCPULimit:      "500m",
			liveLimitMemory:   "512Mi",
			liveRequestMemory: "128Mi",
			wantLimitMemory:   "3Gi",
			wantRequestMemory: "2Gi",
			wantEvaluated:     true,
		},
		"semantically equal quantities match the previous default": {
			deploymentName:    migrationDeploymentName,
			liveCPULimit:      "0.5",
			liveLimitMemory:   "512Mi",
			liveRequestMemory: "128Mi",
			wantLimitMemory:   "3Gi",
			wantRequestMemory: "2Gi",
			wantEvaluated:     true,
		},
		"custom value is preserved": {
			deploymentName:    migrationDeploymentName,
			liveCPULimit:      "500m",
			liveLimitMemory:   "1Gi",
			liveRequestMemory: "128Mi",
			wantLimitMemory:   "1Gi",
			wantRequestMemory: "128Mi",
			wantEvaluated:     true,
		},
		"module with custom container name migrates that container": {
			deploymentName:    "custom-container-controller",
			containerName:     "operator",
			liveCPULimit:      "500m",
			liveLimitMemory:   "512Mi",
			liveRequestMemory: "128Mi",
			wantLimitMemory:   "3Gi",
			wantRequestMemory: "2Gi",
			wantEvaluated:     true,
		},
		"deployment of a module without previous defaults keeps the same value": {
			deploymentName:    "another-module-controller",
			liveCPULimit:      "500m",
			liveLimitMemory:   "512Mi",
			liveRequestMemory: "128Mi",
			wantLimitMemory:   "512Mi",
			wantRequestMemory: "128Mi",
		},
	}

	previousDefault := previousDefaultResources("512Mi")
	reg := modules.DefaultRegistry()
	reg.Add(&stubModuleHandler{BaseHandler: modules.BaseHandler{Config: modules.ModuleConfig{
		Name:                     "migrating-module",
		DeploymentName:           migrationDeploymentName,
		PreviousDefaultResources: []corev1.ResourceRequirements{previousDefault},
	}}})
	reg.Add(&stubModuleHandler{BaseHandler: modules.BaseHandler{Config: modules.ModuleConfig{
		Name:                     "custom-container-module",
		DeploymentName:           "custom-container-controller",
		ContainerName:            "operator",
		PreviousDefaultResources: []corev1.ResourceRequirements{previousDefault},
	}}})
	reg.Add(&stubModuleHandler{BaseHandler: modules.BaseHandler{Config: modules.ModuleConfig{
		Name:           "another-module",
		DeploymentName: "another-module-controller",
	}}})
	customizer := newModuleDeploymentCustomizer(reg)

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			g := NewWithT(t)

			containerName := tc.containerName
			if containerName == "" {
				containerName = defaultContainerName
			}

			live := deploymentWithResources(tc.deploymentName, containerName, tc.liveCPULimit, tc.liveLimitMemory, tc.liveRequestMemory, "64Mi")
			desired := deploymentWithResources(tc.deploymentName, containerName, "500m", "3Gi", "2Gi", "32Mi")

			err := customizer(context.Background(), nil, &deploy.Action{}, &desired, &live)
			g.Expect(err).ShouldNot(HaveOccurred())
			g.Expect(containerMemory(&desired, containerName, "limits")).Should(Equal(tc.wantLimitMemory))
			g.Expect(containerMemory(&desired, containerName, "requests")).Should(Equal(tc.wantRequestMemory))
			// Sidecar tuning is never touched by the migration.
			g.Expect(containerMemory(&desired, migrationSidecarName, "limits")).Should(Equal("64Mi"))
			if tc.wantEvaluated {
				g.Expect(desired.GetAnnotations()).Should(HaveKeyWithValue(
					previousDefaultResourcesEvaluatedAnnotation,
					evaluatedAnnotation(previousDefault),
				))
			} else {
				g.Expect(desired.GetAnnotations()).ShouldNot(HaveKey(previousDefaultResourcesEvaluatedAnnotation))
			}
		})
	}
}

func TestModuleDeploymentCustomizerPreservesOldDefaultAfterEvaluation(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	oldDefault := previousDefaultResources("512Mi")
	reg := &modules.Registry{}
	reg.Add(&stubModuleHandler{BaseHandler: modules.BaseHandler{Config: modules.ModuleConfig{
		Name:                     "migrating-module",
		DeploymentName:           migrationDeploymentName,
		PreviousDefaultResources: []corev1.ResourceRequirements{oldDefault},
	}}})
	customizer := newModuleDeploymentCustomizer(reg)

	// The entry was already evaluated and the user then set the exact previous
	// default. It must be preserved, not migrated again.
	live := deploymentWithResources(migrationDeploymentName, defaultContainerName, "500m", "512Mi", "128Mi", "64Mi")
	live.SetAnnotations(map[string]string{
		previousDefaultResourcesEvaluatedAnnotation: evaluatedAnnotation(oldDefault),
	})
	desired := deploymentWithResources(migrationDeploymentName, defaultContainerName, "500m", "3Gi", "2Gi", "32Mi")

	err := customizer(context.Background(), nil, &deploy.Action{}, &desired, &live)
	g.Expect(err).ShouldNot(HaveOccurred())
	g.Expect(containerMemory(&desired, defaultContainerName, "limits")).Should(Equal("512Mi"))
	g.Expect(containerMemory(&desired, defaultContainerName, "requests")).Should(Equal("128Mi"))
	// The evaluated set must be re-applied, otherwise server-side apply would drop it.
	g.Expect(desired.GetAnnotations()).Should(HaveKeyWithValue(
		previousDefaultResourcesEvaluatedAnnotation,
		evaluatedAnnotation(oldDefault),
	))
}

func TestModuleDeploymentCustomizerMigratesUnevaluatedPreviousDefault(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	oldDefault := previousDefaultResources("512Mi")
	previousDefault := previousDefaultResources("1Gi")
	reg := &modules.Registry{}
	reg.Add(&stubModuleHandler{BaseHandler: modules.BaseHandler{Config: modules.ModuleConfig{
		Name:                     "migrating-module",
		DeploymentName:           migrationDeploymentName,
		PreviousDefaultResources: []corev1.ResourceRequirements{oldDefault, previousDefault},
	}}})
	customizer := newModuleDeploymentCustomizer(reg)

	// The oldest default was evaluated during an earlier upgrade; the live
	// Deployment now carries the next previous default, which must still be
	// migrated because a default added in a later release is not evaluated yet.
	live := deploymentWithResources(migrationDeploymentName, defaultContainerName, "500m", "1Gi", "128Mi", "64Mi")
	live.SetAnnotations(map[string]string{
		previousDefaultResourcesEvaluatedAnnotation: evaluatedAnnotation(oldDefault),
	})
	desired := deploymentWithResources(migrationDeploymentName, defaultContainerName, "500m", "3Gi", "2Gi", "32Mi")

	err := customizer(context.Background(), nil, &deploy.Action{}, &desired, &live)
	g.Expect(err).ShouldNot(HaveOccurred())
	g.Expect(containerMemory(&desired, defaultContainerName, "limits")).Should(Equal("3Gi"))
	g.Expect(containerMemory(&desired, defaultContainerName, "requests")).Should(Equal("2Gi"))
	g.Expect(desired.GetAnnotations()).Should(HaveKeyWithValue(
		previousDefaultResourcesEvaluatedAnnotation,
		evaluatedAnnotation(oldDefault, previousDefault),
	))
}

func TestModuleDeploymentCustomizerKeepsEntriesPendingWhenContainerAbsent(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	oldDefault := previousDefaultResources("512Mi")
	reg := &modules.Registry{}
	reg.Add(&stubModuleHandler{BaseHandler: modules.BaseHandler{Config: modules.ModuleConfig{
		Name:                     "migrating-module",
		DeploymentName:           migrationDeploymentName,
		PreviousDefaultResources: []corev1.ResourceRequirements{oldDefault},
	}}})
	customizer := newModuleDeploymentCustomizer(reg)

	// The live Deployment does not have the target container yet, so nothing
	// was inspected and the entry must stay pending.
	live := deploymentWithResources(migrationDeploymentName, "other-container", "500m", "512Mi", "128Mi", "64Mi")
	desired := deploymentWithResources(migrationDeploymentName, defaultContainerName, "500m", "3Gi", "2Gi", "32Mi")

	err := customizer(context.Background(), nil, &deploy.Action{}, &desired, &live)
	g.Expect(err).ShouldNot(HaveOccurred())
	g.Expect(desired.GetAnnotations()).ShouldNot(HaveKey(previousDefaultResourcesEvaluatedAnnotation))

	// The container later appears carrying the old default and must still be
	// migrated because its entry was never evaluated.
	live = deploymentWithResources(migrationDeploymentName, defaultContainerName, "500m", "512Mi", "128Mi", "64Mi")
	desired = deploymentWithResources(migrationDeploymentName, defaultContainerName, "500m", "3Gi", "2Gi", "32Mi")

	err = customizer(context.Background(), nil, &deploy.Action{}, &desired, &live)
	g.Expect(err).ShouldNot(HaveOccurred())
	g.Expect(containerMemory(&desired, defaultContainerName, "limits")).Should(Equal("3Gi"))
	g.Expect(containerMemory(&desired, defaultContainerName, "requests")).Should(Equal("2Gi"))
	g.Expect(desired.GetAnnotations()).Should(HaveKeyWithValue(
		previousDefaultResourcesEvaluatedAnnotation,
		evaluatedAnnotation(oldDefault),
	))
}

func TestModuleDeploymentCustomizerSkipsOperatorManagedDeployment(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	oldDefault := previousDefaultResources("512Mi")
	reg := &modules.Registry{}
	reg.Add(&stubModuleHandler{BaseHandler: modules.BaseHandler{Config: modules.ModuleConfig{
		Name:                     "migrating-module",
		DeploymentName:           migrationDeploymentName,
		PreviousDefaultResources: []corev1.ResourceRequirements{oldDefault},
	}}})
	customizer := newModuleDeploymentCustomizer(reg)

	live := deploymentWithResources(migrationDeploymentName, defaultContainerName, "500m", "512Mi", "128Mi", "64Mi")
	live.SetAnnotations(map[string]string{annotations.ManagedByODHOperator: "true"})
	desired := deploymentWithResources(migrationDeploymentName, defaultContainerName, "500m", "3Gi", "2Gi", "32Mi")

	err := customizer(context.Background(), nil, &deploy.Action{}, &desired, &live)
	g.Expect(err).ShouldNot(HaveOccurred())
	g.Expect(containerMemory(&desired, defaultContainerName, "limits")).Should(Equal("512Mi"))
	g.Expect(containerMemory(&desired, defaultContainerName, "requests")).Should(Equal("128Mi"))
	g.Expect(desired.GetAnnotations()).ShouldNot(HaveKey(previousDefaultResourcesEvaluatedAnnotation))
}

func TestModuleDeploymentCustomizerMarksFreshDeployment(t *testing.T) {
	t.Parallel()
	g := NewWithT(t)

	oldDefault := previousDefaultResources("512Mi")
	reg := &modules.Registry{}
	reg.Add(&stubModuleHandler{BaseHandler: modules.BaseHandler{Config: modules.ModuleConfig{
		Name:                     "migrating-module",
		DeploymentName:           migrationDeploymentName,
		PreviousDefaultResources: []corev1.ResourceRequirements{oldDefault},
	}}})
	customizer := newModuleDeploymentCustomizer(reg)

	desired := deploymentWithResources(migrationDeploymentName, defaultContainerName, "500m", "3Gi", "2Gi", "32Mi")

	err := customizer(context.Background(), nil, &deploy.Action{}, &desired, nil)
	g.Expect(err).ShouldNot(HaveOccurred())
	g.Expect(desired.GetAnnotations()).Should(HaveKeyWithValue(
		previousDefaultResourcesEvaluatedAnnotation,
		evaluatedAnnotation(oldDefault),
	))
	g.Expect(containerMemory(&desired, defaultContainerName, "limits")).Should(Equal("3Gi"))
	g.Expect(containerMemory(&desired, defaultContainerName, "requests")).Should(Equal("2Gi"))
}

func deploymentWithResources(name, containerName, cpuLimit, limitMemory, requestMemory, sidecarLimitMemory string) unstructured.Unstructured {
	obj, err := runtime.DefaultUnstructuredConverter.ToUnstructured(&appsv1.Deployment{
		Spec: appsv1.DeploymentSpec{
			Template: corev1.PodTemplateSpec{
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{
						{
							Name: migrationSidecarName,
							Resources: corev1.ResourceRequirements{
								Limits: corev1.ResourceList{
									corev1.ResourceMemory: resource.MustParse(sidecarLimitMemory),
								},
							},
						},
						{
							Name: containerName,
							Resources: corev1.ResourceRequirements{
								Limits: corev1.ResourceList{
									corev1.ResourceCPU:    resource.MustParse(cpuLimit),
									corev1.ResourceMemory: resource.MustParse(limitMemory),
								},
								Requests: corev1.ResourceList{
									corev1.ResourceCPU:    resource.MustParse("100m"),
									corev1.ResourceMemory: resource.MustParse(requestMemory),
								},
							},
						},
					},
				},
			},
		},
	})
	if err != nil {
		panic(err)
	}

	deployment := unstructured.Unstructured{Object: obj}
	deployment.SetName(name)
	deployment.SetNamespace("redhat-ods-applications")
	return deployment
}

func containerMemory(deployment *unstructured.Unstructured, containerName, resourceType string) string {
	containers, found, err := unstructured.NestedSlice(deployment.Object, "spec", "template", "spec", "containers")
	if err != nil || !found {
		return ""
	}
	idx := findNamedContainer(containers, containerName)
	if idx < 0 {
		return ""
	}
	container, ok := containers[idx].(map[string]any)
	if !ok {
		return ""
	}
	resources, ok := container["resources"].(map[string]any)
	if !ok {
		return ""
	}
	resourceList, ok := resources[resourceType].(map[string]any)
	if !ok {
		return ""
	}
	memory, _ := resourceList["memory"].(string)
	return memory
}
