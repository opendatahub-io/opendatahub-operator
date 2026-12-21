package platformmodules

import (
	"context"
	"errors"
	"fmt"
	"strings"

	authenticationv1 "k8s.io/api/authentication/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	componentApi "github.com/opendatahub-io/opendatahub-operator/v2/api/components/v1alpha1"
	serviceApi "github.com/opendatahub-io/opendatahub-operator/v2/api/services/v1alpha1"
	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/modules/aipipelines"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster/gvk"
	odhtype "github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/types"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/resources"
)

const cooAuthorizationGroup = "authorization.observability.openshift.io"

// injectOperatorMetricsRBAC gives the platform operator access to the file-based
// authentication scope only in the namespace of the metrics ServiceMonitor it
// applies from the observability chart.
func injectOperatorMetricsRBAC(ctx context.Context, rr *odhtype.ReconciliationRequest) error {
	if rr.SkipDeploy || rr.Instance.GetName() != serviceApi.MonitoringServiceName {
		return nil
	}

	const monitorName = "odh-observability-metrics"
	for i := range rr.Resources {
		monitor := &rr.Resources[i]
		if monitor.GroupVersionKind() != gvk.ServiceMonitor || monitor.GetName() != monitorName {
			continue
		}
		if monitor.GetNamespace() == "" {
			return errors.New("observability metrics ServiceMonitor must specify its namespace")
		}

		review := &authenticationv1.SelfSubjectReview{}
		if err := rr.Client.Create(ctx, review); err != nil {
			return fmt.Errorf("resolving the platform operator identity for COO metrics RBAC: %w", err)
		}
		// Keep runs authenticated as a user under that user's existing
		// permissions instead of creating a persistent grant.
		account, isServiceAccount := strings.CutPrefix(review.Status.UserInfo.Username, "system:serviceaccount:")
		if !isServiceAccount {
			return nil
		}
		namespace, name, ok := strings.Cut(account, ":")
		if !ok || namespace == "" || name == "" || strings.Contains(name, ":") {
			return errors.New("platform operator identity does not identify a valid service account")
		}

		subject := rbacv1.Subject{Kind: rbacv1.ServiceAccountKind, Name: name, Namespace: namespace}
		rules := []rbacv1.PolicyRule{
			{
				APIGroups: []string{cooAuthorizationGroup},
				Resources: []string{"servicemonitors/bearertokenfile"},
				Verbs:     []string{"create"},
			},
			{
				APIGroups:     []string{cooAuthorizationGroup},
				Resources:     []string{"servicemonitors/bearertokenfile"},
				ResourceNames: []string{monitorName},
				Verbs:         []string{"update"},
			},
		}
		return appendServiceMonitorRBAC(rr, "odh-platform-coo-metrics-writer", monitor.GetNamespace(), subject, rules)
	}

	return nil
}

// injectPipelineServiceMonitorRBAC grants the additional COO scopes only in the
// monitoring namespace. The monitor scrapes the operator in the applications
// namespace using the Prometheus workload's projected token.
func injectPipelineServiceMonitorRBAC(ctx context.Context, rr *odhtype.ReconciliationRequest) error {
	if rr.SkipDeploy || rr.Instance.GetName() != componentApi.AIPipelinesComponentName {
		return nil
	}
	injection := odhtype.GetModuleEnvInjection(rr)
	if injection == nil || injection.MonitoringNamespace == "" {
		return nil
	}
	exists, err := cluster.NamespaceExists(ctx, rr.Client, injection.MonitoringNamespace)
	if err != nil {
		return fmt.Errorf("checking monitoring namespace for AI Pipelines COO RBAC: %w", err)
	}
	if !exists {
		return nil
	}

	const (
		roleName    = "data-science-pipelines-operator-coo-monitor-writer"
		monitorName = "data-science-pipelines-operator-rhoai-service-monitor"
	)

	for i := range rr.Resources {
		deployment := &rr.Resources[i]
		if !isDeployment(deployment) || deployment.GetName() != aipipelines.ControllerDeploymentName {
			continue
		}
		serviceAccount, _, err := unstructured.NestedString(deployment.Object, "spec", "template", "spec", "serviceAccountName")
		if err != nil {
			return fmt.Errorf("reading AI Pipelines operator service account: %w", err)
		}
		if serviceAccount == "" || deployment.GetNamespace() == "" {
			return errors.New("AI Pipelines operator deployment must specify its service account and namespace")
		}

		subject := rbacv1.Subject{Kind: rbacv1.ServiceAccountKind, Name: serviceAccount, Namespace: deployment.GetNamespace()}
		rules := []rbacv1.PolicyRule{
			{
				APIGroups: []string{cooAuthorizationGroup},
				Resources: []string{"servicemonitors/crossnamespace", "servicemonitors/bearertokenfile"},
				Verbs:     []string{"create"},
			},
			{
				APIGroups:     []string{cooAuthorizationGroup},
				Resources:     []string{"servicemonitors/crossnamespace", "servicemonitors/bearertokenfile"},
				ResourceNames: []string{monitorName},
				Verbs:         []string{"update"},
			},
			{
				APIGroups:     []string{cooAuthorizationGroup},
				Resources:     []string{"servicemonitors/crossnamespace"},
				ResourceNames: []string{monitorName},
				Verbs:         []string{"delete"},
			},
		}
		return appendServiceMonitorRBAC(rr, roleName, injection.MonitoringNamespace, subject, rules)
	}
	return nil
}

func appendServiceMonitorRBAC(rr *odhtype.ReconciliationRequest, name, namespace string, subject rbacv1.Subject, rules []rbacv1.PolicyRule) error {
	metadata := metav1.ObjectMeta{Name: name, Namespace: namespace}
	role := &rbacv1.Role{
		TypeMeta:   metav1.TypeMeta{APIVersion: rbacv1.SchemeGroupVersion.String(), Kind: "Role"},
		ObjectMeta: metadata,
		Rules:      rules,
	}
	binding := &rbacv1.RoleBinding{
		TypeMeta:   metav1.TypeMeta{APIVersion: rbacv1.SchemeGroupVersion.String(), Kind: "RoleBinding"},
		ObjectMeta: metadata,
		RoleRef:    rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "Role", Name: name},
		Subjects:   []rbacv1.Subject{subject},
	}
	roleObject, err := resources.ToUnstructured(role)
	if err != nil {
		return fmt.Errorf("converting COO Role %s: %w", name, err)
	}
	bindingObject, err := resources.ToUnstructured(binding)
	if err != nil {
		return fmt.Errorf("converting COO RoleBinding %s: %w", name, err)
	}
	rr.Resources = append(rr.Resources, *roleObject, *bindingObject)
	return nil
}
