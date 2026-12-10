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
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster/gvk"
	odherrors "github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/actions/errors"
)

const (
	operatorSecretScopeLabel = "dashboard.opendatahub.io/secret-rbac-scope"
	secretGrantDriftInterval = 15 * time.Minute
)

type dashboardSecretTargets struct {
	notebooks, modelRegistry string
}

func dashboardSecretTargetsFromDSC(dscCtx *modules.DSCContext, cfg *modules.ModuleCRConfig) dashboardSecretTargets {
	if dscCtx == nil || dscCtx.DSC == nil || dscCtx.DSC.Spec.Components.Dashboard.Standard.ManagementState != operatorv1.Managed {
		return dashboardSecretTargets{}
	}
	operatorNamespace := os.Getenv("OPERATOR_NAMESPACE")
	eligible := func(namespace string) string {
		if namespace == operatorNamespace || namespace == "default" || namespace == "openshift" ||
			strings.HasPrefix(namespace, "kube-") || strings.HasPrefix(namespace, "openshift-") {
			return ""
		}
		return namespace
	}
	return dashboardSecretTargets{
		notebooks:     eligible(resolveNotebooksNamespace(dscCtx, cfg)),
		modelRegistry: eligible(resolveAIHubNamespace(dscCtx)),
	}
}

func readDashboardSecretTargets(ctx context.Context, reader client.Reader, release common.Release) (dashboardSecretTargets, error) {
	if release.Name != cluster.OpenDataHub && release.Name != cluster.SelfManagedRhoai {
		return dashboardSecretTargets{}, nil
	}
	dsc, err := cluster.GetDSC(ctx, reader)
	if k8serr.IsNotFound(err) {
		return dashboardSecretTargets{}, nil
	}
	if err != nil {
		return dashboardSecretTargets{}, fmt.Errorf("resolving DSC targets for Dashboard operator Secret RBAC: %w", err)
	}
	return dashboardSecretTargetsFromDSC(&modules.DSCContext{DSC: dsc}, &modules.ModuleCRConfig{Release: release}), nil
}

func (h *handler) StageOperatorResources(
	ctx context.Context,
	cli client.Client,
	release common.Release,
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
	targets, err := readDashboardSecretTargets(ctx, cli, release)
	if err != nil {
		return err
	}
	subject := rbacv1.Subject{
		Kind: rbacv1.ServiceAccountKind, Name: operator.Spec.Template.Spec.ServiceAccountName, Namespace: operator.Namespace,
	}
	desiredGrants := make([]unstructured.Unstructured, 0, len(grants))
	for _, target := range []struct{ scope, namespace string }{
		{"applications", dashboardApplicationsNamespace(operator)},
		{"notebooks", targets.notebooks},
		{"model-registry", targets.modelRegistry},
	} {
		role := grants["Role/"+target.scope]
		binding := grants["RoleBinding/"+target.scope]
		if target.namespace == "" {
			if role != nil || binding != nil {
				return fmt.Errorf("rendered Dashboard operator Secret grant for %s no longer matches the DSC", target.scope)
			}
			continue
		}
		if err := validateRenderedSecretGrant(ctx, cli, role, binding, target.namespace, subject); err != nil {
			return fmt.Errorf("staging Dashboard operator Secret grant for %s: %w", target.scope, err)
		}
		desiredGrants = append(desiredGrants, *role.DeepCopy(), *binding.DeepCopy())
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
	// Target namespaces can be outside the manager cache. Periodically check
	// for drift and retry immediately on errors before deploying the chart.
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
