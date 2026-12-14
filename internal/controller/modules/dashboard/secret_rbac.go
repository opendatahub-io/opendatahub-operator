package dashboard

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	operatorv1 "github.com/openshift/api/operator/v1"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	k8serr "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/opendatahub-io/opendatahub-operator/v2/api/common"
	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/modules"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster/gvk"
	odherrors "github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/actions/errors"
)

const (
	operatorSecretScopeLabel = "dashboard.opendatahub.io/secret-rbac-scope"
	secretGrantDriftInterval = 15 * time.Minute
	// pendingSecretTargetRequeue retries while a target namespace is missing or terminating.
	pendingSecretTargetRequeue = time.Minute
	notebooksNamespaceValue    = "notebooksNamespace"
	modelRegistryValue         = "modelRegistryNamespace"
)

type dashboardSecretTargets struct {
	notebooks, modelRegistry string
}

// dashboardSecretTargetsFromDSC returns the namespaces that receive scoped
// Secret grants and the configured namespaces it left out as ineligible.
//
// Platform decided on #4329 to rely on Kubernetes authorization for DSC
// writes: every principal that can write the DSC is trusted to choose these
// targets, because the operator then grants the Dashboard operator Secret
// access there. The protected-namespace checks below are eligibility rules,
// not an authorization boundary. If DSC write access is delegated more
// broadly, this model must be revisited with Platform.
func dashboardSecretTargetsFromDSC(dscCtx *modules.DSCContext, cfg *modules.ModuleCRConfig) (dashboardSecretTargets, []string) {
	if dscCtx == nil || dscCtx.DSC == nil || dscCtx.DSC.Spec.Components.Dashboard.Standard.ManagementState != operatorv1.Managed {
		return dashboardSecretTargets{}, nil
	}
	operatorNamespace := os.Getenv("OPERATOR_NAMESPACE")
	var ineligible []string
	eligible := func(namespace string) string {
		if namespace == operatorNamespace || namespace == "default" || namespace == "openshift" ||
			strings.HasPrefix(namespace, "kube-") || strings.HasPrefix(namespace, "openshift-") {
			ineligible = append(ineligible, namespace)
			return ""
		}
		return namespace
	}
	return dashboardSecretTargets{
		notebooks:     eligible(resolveNotebooksNamespace(dscCtx, cfg)),
		modelRegistry: eligible(resolveAIHubNamespace(dscCtx)),
	}, ineligible
}

// availableSecretTargets leaves out targets whose namespace does not exist or
// is terminating, and describes each one it left out. The chart then renders
// without that grant and the Dashboard CR omits the namespace, so the narrowed
// ClusterRole never ships ahead of a grant it depends on. Read errors other
// than NotFound are returned so callers fail closed.
func availableSecretTargets(
	ctx context.Context, reader client.Reader, targets dashboardSecretTargets,
) (dashboardSecretTargets, []string, error) {
	var pending []string
	check := func(value, namespace string) (string, error) {
		if namespace == "" {
			return "", nil
		}
		if reader == nil {
			return "", fmt.Errorf("checking target namespace %q: no client", namespace)
		}
		ns := &corev1.Namespace{}
		switch err := reader.Get(ctx, client.ObjectKey{Name: namespace}, ns); {
		case k8serr.IsNotFound(err):
			pending = append(pending, fmt.Sprintf("%s: namespace %q does not exist", value, namespace))
			return "", nil
		case err != nil:
			return "", fmt.Errorf("reading target namespace %q: %w", namespace, err)
		case !ns.DeletionTimestamp.IsZero():
			pending = append(pending, fmt.Sprintf("%s: namespace %q is terminating", value, namespace))
			return "", nil
		}
		return namespace, nil
	}
	var err error
	if targets.notebooks, err = check(notebooksNamespaceValue, targets.notebooks); err != nil {
		return dashboardSecretTargets{}, nil, err
	}
	if targets.modelRegistry, err = check(modelRegistryValue, targets.modelRegistry); err != nil {
		return dashboardSecretTargets{}, nil, err
	}
	return targets, pending, nil
}

func (h *handler) OperatorValuesFromDSC(
	ctx context.Context, reader client.Reader, dsc *modules.DSCContext, release common.Release,
) (map[string]string, []string, error) {
	targets, _ := dashboardSecretTargetsFromDSC(dsc, &modules.ModuleCRConfig{Release: release})
	targets, pending, err := availableSecretTargets(ctx, reader, targets)
	if err != nil {
		return nil, nil, err
	}
	return map[string]string{
		notebooksNamespaceValue: targets.notebooks,
		modelRegistryValue:      targets.modelRegistry,
	}, pending, nil
}

func (h *handler) StageOperatorResources(
	ctx context.Context,
	cli client.Client,
	operatorValues map[string]string,
	rendered []unstructured.Unstructured,
	apply func([]unstructured.Unstructured) error,
) error {
	// NewHandler clears the chart's namePrefix so the operator Deployment
	// and ClusterRole use the configured release name.
	deploymentName := h.Config.ReleaseName
	var clusterRole *unstructured.Unstructured
	operator := &appsv1.Deployment{}
	grants := make(map[string]*unstructured.Unstructured)
	for i := range rendered {
		obj := &rendered[i]
		switch obj.GroupVersionKind() {
		case gvk.ClusterRole:
			if obj.GetName() == deploymentName+"-role" {
				clusterRole = obj
			}
		case gvk.Deployment:
			if obj.GetName() == deploymentName {
				if err := runtime.DefaultUnstructuredConverter.FromUnstructured(obj.Object, operator); err != nil {
					return fmt.Errorf("decoding rendered Dashboard operator Deployment: %w", err)
				}
			}
		case gvk.Role, gvk.RoleBinding:
			if scope := obj.GetLabels()[operatorSecretScopeLabel]; scope != "" {
				key := obj.GetKind() + "/" + scope
				if _, exists := grants[key]; exists {
					return fmt.Errorf("duplicate rendered Dashboard operator Secret grant %s", key)
				}
				grants[key] = obj
			}
		}
	}
	if clusterRole == nil && operator.Name == "" && len(grants) == 0 {
		return nil
	}
	if len(grants) == 0 {
		legacy, err := dashboardChartKeepsClusterSecretAccess(clusterRole)
		if err != nil || legacy {
			// Earlier bundled charts retain the original permissions.
			return err
		}
	}
	if operator.Namespace == "" || operator.Spec.Template.Spec.ServiceAccountName == "" {
		return errors.New("rendered Dashboard operator Deployment has no service account identity")
	}
	subject := rbacv1.Subject{
		Kind: rbacv1.ServiceAccountKind, Name: operator.Spec.Template.Spec.ServiceAccountName, Namespace: operator.Namespace,
	}
	applicationsNamespace := dashboardApplicationsNamespace(operator)
	desiredGrants := make([]unstructured.Unstructured, 0, len(grants))
	uncached := false
	for _, target := range []struct{ scope, namespace string }{
		{"applications", applicationsNamespace},
		{"notebooks", operatorValues[notebooksNamespaceValue]},
		{"model-registry", operatorValues[modelRegistryValue]},
	} {
		role := grants["Role/"+target.scope]
		binding := grants["RoleBinding/"+target.scope]
		if target.namespace == "" {
			if role != nil || binding != nil {
				return fmt.Errorf("rendered Dashboard operator Secret grant for %s no longer matches the operator values", target.scope)
			}
			continue
		}
		if err := validateRenderedSecretGrant(ctx, cli, role, binding, target.namespace, subject); err != nil {
			return fmt.Errorf("staging Dashboard operator Secret grant for %s: %w", target.scope, err)
		}
		desiredGrants = append(desiredGrants, *role.DeepCopy(), *binding.DeepCopy())
		uncached = uncached || target.namespace != applicationsNamespace
	}
	if len(grants) != len(desiredGrants) {
		return errors.New("unexpected rendered Dashboard operator Secret grants")
	}
	if err := apply(desiredGrants); err != nil {
		return err
	}
	if err := verifyStagedSecretGrants(ctx, cli, desiredGrants); err != nil {
		return err
	}
	if !uncached {
		// The manager caches Roles and RoleBindings in the applications
		// namespace, so the PlatformModule watch already sees drift there.
		return nil
	}
	// Other target namespaces are outside the manager cache. Check them for
	// drift periodically; errors above retry with backoff before deploying.
	return odherrors.NewRequeueAfterError(secretGrantDriftInterval)
}

func dashboardChartKeepsClusterSecretAccess(resource *unstructured.Unstructured) (bool, error) {
	if resource == nil {
		return false, nil
	}
	var role rbacv1.ClusterRole
	if err := runtime.DefaultUnstructuredConverter.FromUnstructured(resource.Object, &role); err != nil {
		return false, fmt.Errorf("decoding rendered Dashboard operator ClusterRole: %w", err)
	}
	return slices.ContainsFunc(role.Rules, func(rule rbacv1.PolicyRule) bool {
		return (slices.Contains(rule.APIGroups, "") || slices.Contains(rule.APIGroups, "*")) &&
			(slices.Contains(rule.Resources, "secrets") || slices.Contains(rule.Resources, "*"))
	}), nil
}

func dashboardApplicationsNamespace(operator *appsv1.Deployment) string {
	for _, container := range operator.Spec.Template.Spec.Containers {
		for _, env := range container.Env {
			if env.Name == "APPLICATIONS_NAMESPACE" && env.Value != "" {
				return env.Value
			}
		}
	}
	return operator.Namespace
}

func validateRenderedSecretGrant(
	ctx context.Context, cli client.Reader, role, binding *unstructured.Unstructured, namespace string, subject rbacv1.Subject,
) error {
	if role == nil || binding == nil || role.GetNamespace() != namespace || binding.GetNamespace() != namespace {
		return fmt.Errorf("rendered chart is missing the Role and RoleBinding in namespace %q", namespace)
	}
	var typed rbacv1.RoleBinding
	if err := runtime.DefaultUnstructuredConverter.FromUnstructured(binding.Object, &typed); err != nil {
		return fmt.Errorf("decoding rendered RoleBinding: %w", err)
	}
	ref := rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "Role", Name: role.GetName()}
	if typed.RoleRef != ref || !slices.Equal(typed.Subjects, []rbacv1.Subject{subject}) {
		return fmt.Errorf("rendered RoleBinding %s/%s does not bind the intended Role to the operator", namespace, typed.Name)
	}
	ns := &corev1.Namespace{}
	if err := cli.Get(ctx, client.ObjectKey{Name: namespace}, ns); err != nil {
		return fmt.Errorf("reading target namespace %q: %w", namespace, err)
	}
	if !ns.DeletionTimestamp.IsZero() {
		return fmt.Errorf("target namespace %q is terminating", namespace)
	}
	return nil
}

func verifyStagedSecretGrants(ctx context.Context, cli client.Reader, grants []unstructured.Unstructured) error {
	for i := range grants {
		desired := &grants[i]
		actual := &unstructured.Unstructured{}
		actual.SetGroupVersionKind(desired.GroupVersionKind())
		key := client.ObjectKeyFromObject(desired)
		if err := cli.Get(ctx, key, actual); err != nil {
			return fmt.Errorf("verifying Dashboard operator Secret grant %s %s: %w", desired.GetKind(), key, err)
		}
		if !actual.GetDeletionTimestamp().IsZero() ||
			!equality.Semantic.DeepEqual(actual.Object["rules"], desired.Object["rules"]) ||
			!equality.Semantic.DeepEqual(actual.Object["roleRef"], desired.Object["roleRef"]) ||
			!equality.Semantic.DeepEqual(actual.Object["subjects"], desired.Object["subjects"]) {
			return fmt.Errorf("staged Dashboard operator Secret grant %s %s does not match the chart", desired.GetKind(), key)
		}
	}
	return nil
}
