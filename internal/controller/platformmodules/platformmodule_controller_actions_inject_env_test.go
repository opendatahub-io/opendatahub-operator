//nolint:testpackage
package platformmodules

import (
	"context"
	"testing"

	"github.com/go-logr/logr/funcr"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	"github.com/opendatahub-io/opendatahub-operator/v2/api/common"
	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/modules"
	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/modules/workbenches"
	odhtype "github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/types"

	. "github.com/onsi/gomega"
)

func makeDeployment(name string, existingEnv ...map[string]any) unstructured.Unstructured {
	containers := []any{
		map[string]any{
			"name":  "manager",
			"image": "registry.example.com/module:latest",
		},
	}

	if len(existingEnv) > 0 {
		envSlice := make([]any, 0, len(existingEnv))
		for _, e := range existingEnv {
			envSlice = append(envSlice, e)
		}

		c, ok := containers[0].(map[string]any)
		if ok {
			c["env"] = envSlice
		}
	}

	return unstructured.Unstructured{
		Object: map[string]any{
			"apiVersion": "apps/v1",
			"kind":       "Deployment",
			"metadata": map[string]any{
				"name":      name,
				"namespace": "opendatahub",
			},
			"spec": map[string]any{
				"template": map[string]any{
					"spec": map[string]any{
						"containers": containers,
					},
				},
			},
		},
	}
}

func makeConfigMap(name string) unstructured.Unstructured {
	return unstructured.Unstructured{
		Object: map[string]any{
			"apiVersion": "v1",
			"kind":       "ConfigMap",
			"metadata": map[string]any{
				"name":      name,
				"namespace": "opendatahub",
			},
		},
	}
}

func getContainerEnvByName(obj *unstructured.Unstructured, containerName string) []any {
	containers, _, _ := unstructured.NestedSlice(obj.Object, "spec", "template", "spec", "containers")
	for _, c := range containers {
		if cm, ok := c.(map[string]any); ok {
			if name, _ := cm["name"].(string); name == containerName {
				env, _ := cm["env"].([]any)
				return env
			}
		}
	}

	return nil
}

func getContainerImage(obj *unstructured.Unstructured, containerName string) string {
	containers, _, _ := unstructured.NestedSlice(obj.Object, "spec", "template", "spec", "containers")
	for _, c := range containers {
		if cm, ok := c.(map[string]any); ok {
			if name, _ := cm["name"].(string); name == containerName {
				img, _ := cm["image"].(string)
				return img
			}
		}
	}

	return ""
}

func getInitContainerImage(obj *unstructured.Unstructured, containerName string) string {
	initContainers, _, _ := unstructured.NestedSlice(obj.Object, "spec", "template", "spec", "initContainers")
	for _, c := range initContainers {
		if cm, ok := c.(map[string]any); ok {
			if name, _ := cm["name"].(string); name == containerName {
				img, _ := cm["image"].(string)
				return img
			}
		}
	}

	return ""
}

func makeDeploymentWithInitContainers(name string, initContainerNames ...string) unstructured.Unstructured {
	initContainers := make([]any, 0, len(initContainerNames))
	for _, n := range initContainerNames {
		initContainers = append(initContainers, map[string]any{
			"name":  n,
			"image": "registry.example.com/module:latest",
		})
	}

	return unstructured.Unstructured{
		Object: map[string]any{
			"apiVersion": "apps/v1",
			"kind":       "Deployment",
			"metadata": map[string]any{
				"name":      name,
				"namespace": "opendatahub",
			},
			"spec": map[string]any{
				"template": map[string]any{
					"spec": map[string]any{
						"initContainers": initContainers,
						"containers": []any{
							map[string]any{
								"name":  "manager",
								"image": "registry.example.com/module:latest",
							},
						},
					},
				},
			},
		},
	}
}

func makeDeploymentNoContainers(name, namespace string) unstructured.Unstructured {
	return unstructured.Unstructured{
		Object: map[string]any{
			"apiVersion": "apps/v1",
			"kind":       "Deployment",
			"metadata": map[string]any{
				"name":      name,
				"namespace": namespace,
			},
			"spec": map[string]any{
				"template": map[string]any{
					"spec": map[string]any{
						"containers": []any{},
					},
				},
			},
		},
	}
}

func getContainerEnv(obj *unstructured.Unstructured) []any {
	return getContainerEnvByName(obj, "manager")
}

func envNames(env []any) []string {
	names := make([]string, 0, len(env))
	for _, e := range env {
		if em, ok := e.(map[string]any); ok {
			if name, ok := em["name"].(string); ok {
				names = append(names, name)
			}
		}
	}

	return names
}

func envValue(env []any, name string) string {
	for _, e := range env {
		if em, ok := e.(map[string]any); ok {
			if n, _ := em["name"].(string); n == name {
				v, _ := em["value"].(string)
				return v
			}
		}
	}

	return ""
}

func TestInjectModuleEnvNoop(t *testing.T) {
	g := NewWithT(t)

	dep := makeDeployment("my-operator")
	rr := &odhtype.ReconciliationRequest{
		Resources: []unstructured.Unstructured{dep},
	}

	err := injectModuleEnv(context.Background(), rr)
	g.Expect(err).ShouldNot(HaveOccurred())

	env := getContainerEnv(&rr.Resources[0])
	g.Expect(env).Should(BeNil())
}

func TestInjectModuleEnvRelatedImages(t *testing.T) {
	g := NewWithT(t)

	t.Setenv("RELATED_IMAGE_TRAINER", "registry.example.com/trainer@sha256:abc")
	t.Setenv("RELATED_IMAGE_PROXY", "registry.example.com/proxy@sha256:def")

	dep := makeDeployment("trainer-operator")
	cm := makeConfigMap("trainer-config")

	rr := &odhtype.ReconciliationRequest{
		Resources: []unstructured.Unstructured{dep, cm},
	}
	odhtype.SetModuleEnvInjection(rr, &odhtype.ModuleEnvInjection{
		PerModuleImages: []odhtype.ModuleImages{{
			DeploymentName: "trainer-operator",
			Images: []string{
				"RELATED_IMAGE_TRAINER",
				"RELATED_IMAGE_PROXY",
				"RELATED_IMAGE_MISSING",
			},
		}},
		ApplicationsNamespace: "opendatahub",
	})

	err := injectModuleEnv(context.Background(), rr)
	g.Expect(err).ShouldNot(HaveOccurred())

	env := getContainerEnv(&rr.Resources[0])
	g.Expect(envNames(env)).Should(ConsistOf(
		"RELATED_IMAGE_TRAINER",
		"RELATED_IMAGE_PROXY",
		applicationsNamespaceEnv,
	))
	g.Expect(envValue(env, "RELATED_IMAGE_TRAINER")).Should(Equal("registry.example.com/trainer@sha256:abc"))
	g.Expect(envValue(env, "RELATED_IMAGE_PROXY")).Should(Equal("registry.example.com/proxy@sha256:def"))
	g.Expect(envValue(env, applicationsNamespaceEnv)).Should(Equal("opendatahub"))

	cmObj := rr.Resources[1]
	g.Expect(cmObj.GetKind()).Should(Equal("ConfigMap"))
}

func TestInjectWorkbenchesUniversalCUDAImage(t *testing.T) {
	g := NewWithT(t)
	const key = "RELATED_IMAGE_ODH_WORKBENCH_JUPYTER_UNIVERSAL_CUDA_PY312_IMAGE"
	const image = "registry.example.com/universal-cuda@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	t.Setenv(key, image)

	rr := &odhtype.ReconciliationRequest{
		Resources: []unstructured.Unstructured{makeDeployment(workbenches.ControllerDeploymentName)},
	}
	images := moduleImagesFor(workbenches.NewHandler(), modules.OperatorManifests{})
	odhtype.SetModuleEnvInjection(rr, &odhtype.ModuleEnvInjection{PerModuleImages: []odhtype.ModuleImages{images}})

	g.Expect(injectModuleEnv(t.Context(), rr)).To(Succeed())
	g.Expect(envValue(getContainerEnv(&rr.Resources[0]), key)).To(Equal(image))
}

func TestInjectModuleEnvOverridesExistingVars(t *testing.T) {
	g := NewWithT(t)

	t.Setenv("RELATED_IMAGE_TRAINER", "registry.example.com/trainer@sha256:new")

	dep := makeDeployment("trainer-operator", map[string]any{
		"name":  "RELATED_IMAGE_TRAINER",
		"value": "registry.example.com/trainer@sha256:original",
	})

	rr := &odhtype.ReconciliationRequest{
		Resources: []unstructured.Unstructured{dep},
	}
	odhtype.SetModuleEnvInjection(rr, &odhtype.ModuleEnvInjection{
		PerModuleImages: []odhtype.ModuleImages{{
			DeploymentName: "trainer-operator",
			Images:         []string{"RELATED_IMAGE_TRAINER"},
		}},
		ApplicationsNamespace: "opendatahub",
	})

	err := injectModuleEnv(context.Background(), rr)
	g.Expect(err).ShouldNot(HaveOccurred())

	env := getContainerEnv(&rr.Resources[0])
	g.Expect(envValue(env, "RELATED_IMAGE_TRAINER")).Should(Equal("registry.example.com/trainer@sha256:new"))
	g.Expect(envNames(env)).Should(ContainElement(applicationsNamespaceEnv))
}

func TestInjectModuleEnvReplacesValueFrom(t *testing.T) {
	g := NewWithT(t)

	dep := makeDeployment("ogx-operator",
		map[string]any{
			"name": "ODH_MODULE_OPERATOR_NAMESPACE",
			"valueFrom": map[string]any{
				"fieldRef": map[string]any{"fieldPath": "metadata.namespace"},
			},
		},
		map[string]any{
			"name": applicationsNamespaceEnv,
			"valueFrom": map[string]any{
				"fieldRef": map[string]any{"fieldPath": "metadata.namespace"},
			},
		},
	)

	rr := &odhtype.ReconciliationRequest{
		Resources: []unstructured.Unstructured{dep},
	}
	odhtype.SetModuleEnvInjection(rr, &odhtype.ModuleEnvInjection{
		PerModuleImages: []odhtype.ModuleImages{{
			DeploymentName: "ogx-operator",
		}},
		ApplicationsNamespace: "opendatahub",
	})

	err := injectModuleEnv(context.Background(), rr)
	g.Expect(err).ShouldNot(HaveOccurred())

	env := getContainerEnv(&rr.Resources[0])

	// APPLICATIONS_NAMESPACE should have value set and valueFrom removed
	for _, e := range env {
		em, ok := e.(map[string]any)
		if !ok {
			continue
		}
		if em["name"] == applicationsNamespaceEnv {
			g.Expect(em["value"]).Should(Equal("opendatahub"))
			g.Expect(em).ShouldNot(HaveKey("valueFrom"))
		}
	}

	// ODH_MODULE_OPERATOR_NAMESPACE should be untouched (not injected by the action)
	for _, e := range env {
		em, ok := e.(map[string]any)
		if !ok {
			continue
		}
		if em["name"] == "ODH_MODULE_OPERATOR_NAMESPACE" {
			g.Expect(em).Should(HaveKey("valueFrom"))
			g.Expect(em).ShouldNot(HaveKey("value"))
		}
	}
}

func TestInjectModuleEnvScopesPerModule(t *testing.T) {
	g := NewWithT(t)

	t.Setenv("RELATED_IMAGE_A", "registry.example.com/a@sha256:111")
	t.Setenv("RELATED_IMAGE_B", "registry.example.com/b@sha256:222")

	depA := makeDeployment("module-a")
	depB := makeDeployment("module-b")

	rr := &odhtype.ReconciliationRequest{
		Resources: []unstructured.Unstructured{depA, depB},
	}
	odhtype.SetModuleEnvInjection(rr, &odhtype.ModuleEnvInjection{
		PerModuleImages: []odhtype.ModuleImages{
			{DeploymentName: "module-a", Images: []string{"RELATED_IMAGE_A"}},
			{DeploymentName: "module-b", Images: []string{"RELATED_IMAGE_B"}},
		},
	})

	err := injectModuleEnv(context.Background(), rr)
	g.Expect(err).ShouldNot(HaveOccurred())

	envA := getContainerEnv(&rr.Resources[0])
	g.Expect(envNames(envA)).Should(ConsistOf("RELATED_IMAGE_A"))

	envB := getContainerEnv(&rr.Resources[1])
	g.Expect(envNames(envB)).Should(ConsistOf("RELATED_IMAGE_B"))
}

func makeMultiContainerDeployment(name string) unstructured.Unstructured {
	return unstructured.Unstructured{
		Object: map[string]any{
			"apiVersion": "apps/v1",
			"kind":       "Deployment",
			"metadata": map[string]any{
				"name":      name,
				"namespace": "opendatahub",
			},
			"spec": map[string]any{
				"template": map[string]any{
					"spec": map[string]any{
						"containers": []any{
							map[string]any{
								"name":  "sidecar",
								"image": "registry.example.com/sidecar:latest",
							},
							map[string]any{
								"name":  "manager",
								"image": "registry.example.com/module:latest",
							},
						},
					},
				},
			},
		},
	}
}

func TestInjectModuleEnvTargetsManagerContainer(t *testing.T) {
	g := NewWithT(t)

	t.Setenv("RELATED_IMAGE_TRAINER", "registry.example.com/trainer@sha256:abc")

	dep := makeMultiContainerDeployment("trainer-operator")

	rr := &odhtype.ReconciliationRequest{
		Resources: []unstructured.Unstructured{dep},
	}
	odhtype.SetModuleEnvInjection(rr, &odhtype.ModuleEnvInjection{
		PerModuleImages: []odhtype.ModuleImages{{
			DeploymentName: "trainer-operator",
			Images:         []string{"RELATED_IMAGE_TRAINER"},
		}},
		ApplicationsNamespace: "opendatahub",
	})

	err := injectModuleEnv(context.Background(), rr)
	g.Expect(err).ShouldNot(HaveOccurred())

	managerEnv := getContainerEnvByName(&rr.Resources[0], "manager")
	g.Expect(envNames(managerEnv)).Should(ConsistOf(
		"RELATED_IMAGE_TRAINER",
		applicationsNamespaceEnv,
	))

	sidecarEnv := getContainerEnvByName(&rr.Resources[0], "sidecar")
	g.Expect(sidecarEnv).Should(BeNil())

	g.Expect(getContainerImage(&rr.Resources[0], "sidecar")).
		Should(Equal("registry.example.com/sidecar:latest"))
}

func TestInjectModuleEnvEmptyApplicationNamespace(t *testing.T) {
	g := NewWithT(t)

	dep := makeDeployment("my-operator")

	rr := &odhtype.ReconciliationRequest{
		Resources: []unstructured.Unstructured{dep},
	}
	odhtype.SetModuleEnvInjection(rr, &odhtype.ModuleEnvInjection{
		ApplicationsNamespace: "",
	})

	err := injectModuleEnv(context.Background(), rr)
	g.Expect(err).ShouldNot(HaveOccurred())

	env := getContainerEnv(&rr.Resources[0])
	g.Expect(env).Should(BeNil())
}

func TestInjectModuleEnvMonitoringNamespace(t *testing.T) {
	g := NewWithT(t)

	dep := makeDeployment("my-operator")

	rr := &odhtype.ReconciliationRequest{
		Resources: []unstructured.Unstructured{dep},
	}
	odhtype.SetModuleEnvInjection(rr, &odhtype.ModuleEnvInjection{
		PerModuleImages: []odhtype.ModuleImages{{
			DeploymentName: "my-operator",
		}},
		ApplicationsNamespace: "opendatahub",
		MonitoringNamespace:   "odh-monitoring",
	})

	err := injectModuleEnv(context.Background(), rr)
	g.Expect(err).ShouldNot(HaveOccurred())

	env := getContainerEnv(&rr.Resources[0])
	g.Expect(envNames(env)).Should(ConsistOf(
		applicationsNamespaceEnv,
		monitoringNamespaceEnv,
	))
	g.Expect(envValue(env, monitoringNamespaceEnv)).Should(Equal("odh-monitoring"))
}

func TestInjectModuleEnvEmptyMonitoringNamespace(t *testing.T) {
	g := NewWithT(t)

	dep := makeDeployment("my-operator")

	rr := &odhtype.ReconciliationRequest{
		Resources: []unstructured.Unstructured{dep},
	}
	odhtype.SetModuleEnvInjection(rr, &odhtype.ModuleEnvInjection{
		PerModuleImages: []odhtype.ModuleImages{{
			DeploymentName: "my-operator",
		}},
		ApplicationsNamespace: "opendatahub",
		MonitoringNamespace:   "",
	})

	err := injectModuleEnv(context.Background(), rr)
	g.Expect(err).ShouldNot(HaveOccurred())

	env := getContainerEnv(&rr.Resources[0])
	g.Expect(envNames(env)).Should(ConsistOf(applicationsNamespaceEnv))
	g.Expect(envNames(env)).ShouldNot(ContainElement(monitoringNamespaceEnv))
}

func TestInjectModuleEnvPlatformType(t *testing.T) {
	g := NewWithT(t)

	dep := makeDeployment("my-operator")

	rr := &odhtype.ReconciliationRequest{
		Resources: []unstructured.Unstructured{dep},
	}
	odhtype.SetModuleEnvInjection(rr, &odhtype.ModuleEnvInjection{
		PerModuleImages: []odhtype.ModuleImages{{
			DeploymentName: "my-operator",
		}},
		ApplicationsNamespace: "opendatahub",
		PlatformType:          common.Platform("XKS"),
	})

	err := injectModuleEnv(context.Background(), rr)
	g.Expect(err).ShouldNot(HaveOccurred())

	env := getContainerEnv(&rr.Resources[0])
	g.Expect(envNames(env)).Should(ContainElement(platformTypeEnv))
	g.Expect(envValue(env, platformTypeEnv)).Should(Equal("XKS"))
}

func TestInjectModuleEnvEmptyPlatformType(t *testing.T) {
	g := NewWithT(t)

	dep := makeDeployment("my-operator")

	rr := &odhtype.ReconciliationRequest{
		Resources: []unstructured.Unstructured{dep},
	}
	odhtype.SetModuleEnvInjection(rr, &odhtype.ModuleEnvInjection{
		PerModuleImages: []odhtype.ModuleImages{{
			DeploymentName: "my-operator",
		}},
		ApplicationsNamespace: "opendatahub",
		PlatformType:          "",
	})

	err := injectModuleEnv(context.Background(), rr)
	g.Expect(err).ShouldNot(HaveOccurred())

	env := getContainerEnv(&rr.Resources[0])
	g.Expect(envNames(env)).Should(ConsistOf(applicationsNamespaceEnv))
	g.Expect(envNames(env)).ShouldNot(ContainElement(platformTypeEnv))
}

func TestInjectControllerImage(t *testing.T) {
	g := NewWithT(t)

	t.Setenv("RELATED_IMAGE_MODULE_CONTROLLER", "registry.example.com/module-ctrl@sha256:abc123")

	dep := makeDeployment("module-operator")

	rr := &odhtype.ReconciliationRequest{
		Resources: []unstructured.Unstructured{dep},
	}
	odhtype.SetModuleEnvInjection(rr, &odhtype.ModuleEnvInjection{
		PerModuleImages: []odhtype.ModuleImages{{
			DeploymentName:  "module-operator",
			ControllerImage: "RELATED_IMAGE_MODULE_CONTROLLER",
		}},
	})

	err := injectModuleEnv(context.Background(), rr)
	g.Expect(err).ShouldNot(HaveOccurred())

	img := getContainerImage(&rr.Resources[0], "manager")
	g.Expect(img).Should(Equal("registry.example.com/module-ctrl@sha256:abc123"))
}

func TestInjectControllerImageNotSet(t *testing.T) {
	g := NewWithT(t)

	dep := makeDeployment("module-operator")

	rr := &odhtype.ReconciliationRequest{
		Resources: []unstructured.Unstructured{dep},
	}
	odhtype.SetModuleEnvInjection(rr, &odhtype.ModuleEnvInjection{
		PerModuleImages: []odhtype.ModuleImages{{
			DeploymentName:  "module-operator",
			ControllerImage: "RELATED_IMAGE_NOT_SET",
		}},
	})

	err := injectModuleEnv(context.Background(), rr)
	g.Expect(err).ShouldNot(HaveOccurred())

	img := getContainerImage(&rr.Resources[0], "manager")
	g.Expect(img).Should(Equal("registry.example.com/module:latest"))
}

func TestInjectControllerImageWithRelatedImages(t *testing.T) {
	g := NewWithT(t)

	t.Setenv("RELATED_IMAGE_MODULE_CONTROLLER", "registry.example.com/module-ctrl@sha256:abc123")
	t.Setenv("RELATED_IMAGE_SIDECAR", "registry.example.com/sidecar@sha256:def456")

	dep := makeDeployment("module-operator")

	rr := &odhtype.ReconciliationRequest{
		Resources: []unstructured.Unstructured{dep},
	}
	odhtype.SetModuleEnvInjection(rr, &odhtype.ModuleEnvInjection{
		PerModuleImages: []odhtype.ModuleImages{{
			DeploymentName:  "module-operator",
			ControllerImage: "RELATED_IMAGE_MODULE_CONTROLLER",
			Images:          []string{"RELATED_IMAGE_SIDECAR"},
		}},
	})

	err := injectModuleEnv(context.Background(), rr)
	g.Expect(err).ShouldNot(HaveOccurred())

	img := getContainerImage(&rr.Resources[0], "manager")
	g.Expect(img).Should(Equal("registry.example.com/module-ctrl@sha256:abc123"))

	env := getContainerEnv(&rr.Resources[0])
	g.Expect(envValue(env, "RELATED_IMAGE_SIDECAR")).Should(Equal("registry.example.com/sidecar@sha256:def456"))
}

func TestInjectInitContainerImage(t *testing.T) {
	g := NewWithT(t)

	t.Setenv("RELATED_IMAGE_MODULE_CONTROLLER", "registry.example.com/module-ctrl@sha256:abc123")

	dep := makeDeploymentWithInitContainers("ai-gateway-operator", "setup")

	rr := &odhtype.ReconciliationRequest{
		Resources: []unstructured.Unstructured{dep},
	}
	odhtype.SetModuleEnvInjection(rr, &odhtype.ModuleEnvInjection{
		PerModuleImages: []odhtype.ModuleImages{{
			DeploymentName:    "ai-gateway-operator",
			ControllerImage:   "RELATED_IMAGE_MODULE_CONTROLLER",
			InitContainerName: "setup",
		}},
	})

	err := injectModuleEnv(context.Background(), rr)
	g.Expect(err).ShouldNot(HaveOccurred())

	g.Expect(getContainerImage(&rr.Resources[0], "manager")).
		Should(Equal("registry.example.com/module-ctrl@sha256:abc123"))
	g.Expect(getInitContainerImage(&rr.Resources[0], "setup")).
		Should(Equal("registry.example.com/module-ctrl@sha256:abc123"))
}

func TestInjectInitContainerImageNotSet(t *testing.T) {
	g := NewWithT(t)

	dep := makeDeploymentWithInitContainers("module-operator", "copy-manifests")

	rr := &odhtype.ReconciliationRequest{
		Resources: []unstructured.Unstructured{dep},
	}
	odhtype.SetModuleEnvInjection(rr, &odhtype.ModuleEnvInjection{
		PerModuleImages: []odhtype.ModuleImages{{
			DeploymentName:    "module-operator",
			ControllerImage:   "RELATED_IMAGE_NOT_SET",
			InitContainerName: "copy-manifests",
		}},
	})

	err := injectModuleEnv(context.Background(), rr)
	g.Expect(err).ShouldNot(HaveOccurred())

	g.Expect(getContainerImage(&rr.Resources[0], "manager")).
		Should(Equal("registry.example.com/module:latest"))
	g.Expect(getInitContainerImage(&rr.Resources[0], "copy-manifests")).
		Should(Equal("registry.example.com/module:latest"))
}

func TestInjectInitContainerNotFound(t *testing.T) {
	g := NewWithT(t)

	t.Setenv("RELATED_IMAGE_MODULE_CONTROLLER", "registry.example.com/module-ctrl@sha256:abc123")

	dep := makeDeploymentWithInitContainers("module-operator", "copy-manifests")

	rr := &odhtype.ReconciliationRequest{
		Resources: []unstructured.Unstructured{dep},
	}
	odhtype.SetModuleEnvInjection(rr, &odhtype.ModuleEnvInjection{
		PerModuleImages: []odhtype.ModuleImages{{
			DeploymentName:    "module-operator",
			ControllerImage:   "RELATED_IMAGE_MODULE_CONTROLLER",
			InitContainerName: "nonexistent",
		}},
	})

	err := injectModuleEnv(context.Background(), rr)
	g.Expect(err).Should(HaveOccurred())
	g.Expect(err.Error()).Should(ContainSubstring(`init container "nonexistent" not found`))
}

func TestInjectModuleEnvErrorLogFields(t *testing.T) {
	g := NewWithT(t)

	var logOutput string

	logger := funcr.New(func(prefix, args string) {
		logOutput += prefix + " " + args
	}, funcr.Options{})

	dep := makeDeploymentNoContainers("module-operator", "opendatahub")

	rr := &odhtype.ReconciliationRequest{
		Resources: []unstructured.Unstructured{dep},
	}

	odhtype.SetModuleEnvInjection(rr, &odhtype.ModuleEnvInjection{
		PerModuleImages: []odhtype.ModuleImages{{
			DeploymentName: "module-operator",
		}},
	})

	err := injectModuleEnv(logf.IntoContext(context.Background(), logger), rr)

	g.Expect(err).Should(HaveOccurred())
	g.Expect(logOutput).Should(ContainSubstring(`"deployment"="module-operator"`))
	g.Expect(logOutput).Should(ContainSubstring(`"deploymentNamespace"="opendatahub"`))
	g.Expect(logOutput).ShouldNot(ContainSubstring(`"name"=`))
	g.Expect(logOutput).ShouldNot(ContainSubstring(`"namespace"=`))
}

func TestInjectEmptyInitContainerName(t *testing.T) {
	g := NewWithT(t)

	t.Setenv("RELATED_IMAGE_MODULE_CONTROLLER", "registry.example.com/module-ctrl@sha256:abc123")

	dep := makeDeploymentWithInitContainers("module-operator", "copy-manifests")

	rr := &odhtype.ReconciliationRequest{
		Resources: []unstructured.Unstructured{dep},
	}
	odhtype.SetModuleEnvInjection(rr, &odhtype.ModuleEnvInjection{
		PerModuleImages: []odhtype.ModuleImages{{
			DeploymentName:  "module-operator",
			ControllerImage: "RELATED_IMAGE_MODULE_CONTROLLER",
		}},
	})

	err := injectModuleEnv(context.Background(), rr)
	g.Expect(err).ShouldNot(HaveOccurred())

	g.Expect(getContainerImage(&rr.Resources[0], "manager")).
		Should(Equal("registry.example.com/module-ctrl@sha256:abc123"))
	g.Expect(getInitContainerImage(&rr.Resources[0], "copy-manifests")).
		Should(Equal("registry.example.com/module:latest"))
}

func TestInjectExtraEnv(t *testing.T) {
	g := NewWithT(t)

	dep := makeDeployment("module-operator")

	rr := &odhtype.ReconciliationRequest{
		Resources: []unstructured.Unstructured{dep},
	}
	odhtype.SetModuleEnvInjection(rr, &odhtype.ModuleEnvInjection{
		PerModuleImages: []odhtype.ModuleImages{{
			DeploymentName: "module-operator",
			ExtraEnv: map[string]string{
				"ENABLE_MLFLOW_OPERATOR_MODULE_CONTROLLER": "true",
			},
		}},
	})

	err := injectModuleEnv(context.Background(), rr)
	g.Expect(err).ShouldNot(HaveOccurred())

	env := getContainerEnv(&rr.Resources[0])
	g.Expect(envValue(env, "ENABLE_MLFLOW_OPERATOR_MODULE_CONTROLLER")).Should(Equal("true"))
}
