package upgradeauth

import (
	"context"
	"fmt"
	"slices"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	gwapiv1 "sigs.k8s.io/gateway-api/apis/v1"

	serviceApi "github.com/opendatahub-io/opendatahub-operator/v2/api/services/v1alpha1"
)

// GatewayConfigReady reports whether the GatewayConfig's aggregate Ready
// condition is True ("Ready" is the top-level condition type; the
// service-specific GatewayConfigReady condition is folded into it) AND
// observes the GatewayConfig's current generation: a condition left over
// from an older generation — a spec edit the reconciler has not processed
// yet — must not read as ready, mirroring the operator's own ingress
// status logic.
func GatewayConfigReady(config *serviceApi.GatewayConfig) bool {
	for _, condition := range config.GetConditions() {
		if condition.Type == "Ready" {
			return condition.Status == metav1.ConditionTrue &&
				condition.ObservedGeneration == config.Generation
		}
	}
	return false
}

// GatewayAcceptedAndProgrammed reports whether the Gateway reports both
// Gateway API v1 readiness conditions True. Gateway API has no literal Ready
// condition; Accepted plus Programmed is the ready state the suite's other
// Gateway specs assert.
func GatewayAcceptedAndProgrammed(defaultGateway *gwapiv1.Gateway) bool {
	accepted, programmed := false, false
	for _, condition := range defaultGateway.Status.Conditions {
		if condition.ObservedGeneration != defaultGateway.Generation {
			// Stale conditions from an older generation must not read as ready.
			continue
		}
		switch condition.Type {
		case string(gwapiv1.GatewayConditionAccepted):
			accepted = condition.Status == metav1.ConditionTrue
		case string(gwapiv1.GatewayConditionProgrammed):
			programmed = condition.Status == metav1.ConditionTrue
		}
	}
	return accepted && programmed
}

// DeploymentAvailable reports whether the Deployment's Available condition is True.
func DeploymentAvailable(deployment *appsv1.Deployment) bool {
	for _, condition := range deployment.Status.Conditions {
		if condition.Type == appsv1.DeploymentAvailable {
			return condition.Status == corev1.ConditionTrue
		}
	}
	return false
}

// DeploymentRolledOut reports whether the Deployment's current generation
// has fully rolled out: the status observes the generation, every desired
// replica runs the updated template, all desired replicas are available,
// and no replicas beyond the desired count remain. The last condition is
// what rejects a stalled surge rollout: updated and available counts can
// both sit at the desired value while a surplus old pod — the pre-upgrade
// proxy — is still the one serving and the updated pod never becomes ready.
// AvailableReplicas never exceeds total Replicas, so together the available
// and total checks pin the serving pods at exactly the desired, updated
// count, the same convergence kubectl rollout status waits for.
func DeploymentRolledOut(deployment *appsv1.Deployment) bool {
	desired := int32(1)
	if deployment.Spec.Replicas != nil {
		desired = *deployment.Spec.Replicas
	}
	if desired <= 0 {
		// A zero-scaled Deployment reports Available at minimum
		// availability zero: no proxy is serving.
		return false
	}
	return deployment.Status.ObservedGeneration == deployment.Generation &&
		deployment.Status.UpdatedReplicas == desired &&
		deployment.Status.AvailableReplicas == desired &&
		deployment.Status.Replicas == desired
}

// AuthProxyContainer returns the kube-auth-proxy container of the Deployment,
// or nil when absent. The container is named after the proxy itself; see the
// UpgradeAuthProxyName comment.
func AuthProxyContainer(deployment *appsv1.Deployment) *corev1.Container {
	for index := range deployment.Spec.Template.Spec.Containers {
		if deployment.Spec.Template.Spec.Containers[index].Name == UpgradeAuthProxyName {
			return &deployment.Spec.Template.Spec.Containers[index]
		}
	}
	return nil
}

// AuthProviderIsOIDC reads the kube-auth-proxy provider mode from the
// Deployment's container args, distinguishing a failed read from a
// successful one. Skip decisions must retry on error: a transient read
// failure on a BYOIDC cluster must not read as integrated-OAuth and send
// the probe down the wrong path.
func AuthProviderIsOIDC(ctx context.Context, c client.Client) (bool, error) {
	deployment := &appsv1.Deployment{}
	if err := c.Get(ctx, types.NamespacedName{Name: UpgradeAuthProxyName, Namespace: UpgradeAuthNamespace}, deployment); err != nil {
		return false, fmt.Errorf("get Deployment %s/%s: %w", UpgradeAuthNamespace, UpgradeAuthProxyName, err)
	}
	container := AuthProxyContainer(deployment)
	if container == nil {
		return false, fmt.Errorf("deployment %s/%s has no %s container", UpgradeAuthNamespace, UpgradeAuthProxyName, UpgradeAuthProxyName)
	}
	return slices.Contains(container.Args, "--provider=oidc"), nil
}

// AuthProviderMode renders the kube-auth-proxy provider mode as the stable
// string captured in the baseline's authprovider.mode entry, so the
// PostUpgrade phase can compare the captured mode against the live one and
// detect a provider switch across the upgrade.
func AuthProviderMode(usesOIDC bool) string {
	if usesOIDC {
		return AuthProviderModeOIDC
	}
	return AuthProviderModeOpenShift
}

// ImageRepository returns the repository component of an image reference,
// stripping any digest (everything after "@") and any tag (a colon after
// the last slash, so registry ports such as registry:5000/repo keep their
// port). A real upgrade legitimately advances the image digest or tag, so
// the PostUpgrade image comparison is repository-to-repository; the
// baseline's full kubeauthproxy.image reference (digest or tag included) is
// parsed on both sides.
func ImageRepository(image string) string {
	repository, _, _ := strings.Cut(image, "@")
	if colonIndex := strings.LastIndex(repository, ":"); colonIndex > strings.LastIndex(repository, "/") {
		repository = repository[:colonIndex]
	}
	return repository
}
