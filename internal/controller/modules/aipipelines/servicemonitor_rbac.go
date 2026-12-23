package aipipelines

import (
	"context"
	"errors"
	"fmt"

	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/modules"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster/gvk"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/types"
)

// CustomizeOperatorResources grants additional COO scopes only in the
// monitoring namespace. The monitor scrapes the operator in the applications
// namespace using the Prometheus workload's projected token.
func (h *handler) CustomizeOperatorResources(ctx context.Context, rr *types.ReconciliationRequest) error {
	injection := types.GetModuleEnvInjection(rr)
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
		if deployment.GroupVersionKind() != gvk.Deployment || deployment.GetName() != h.GetDeploymentName() {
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
				APIGroups: []string{modules.COOAuthorizationGroup},
				Resources: []string{"servicemonitors/crossnamespace", "servicemonitors/bearertokenfile"},
				Verbs:     []string{"create"},
			},
			{
				APIGroups:     []string{modules.COOAuthorizationGroup},
				Resources:     []string{"servicemonitors/crossnamespace", "servicemonitors/bearertokenfile"},
				ResourceNames: []string{monitorName},
				Verbs:         []string{"update"},
			},
			{
				APIGroups:     []string{modules.COOAuthorizationGroup},
				Resources:     []string{"servicemonitors/crossnamespace"},
				ResourceNames: []string{monitorName},
				Verbs:         []string{"delete"},
			},
		}
		return modules.AppendCOOServiceMonitorRBAC(rr, roleName, injection.MonitoringNamespace, subject, rules)
	}
	return nil
}
