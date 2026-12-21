package monitoring

import (
	"context"
	"errors"
	"fmt"
	"strings"

	authenticationv1 "k8s.io/api/authentication/v1"
	rbacv1 "k8s.io/api/rbac/v1"

	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/modules"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster/gvk"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/types"
)

// CustomizeOperatorResources gives the platform operator access to the
// file-based authentication scope only in the namespace of the metrics
// ServiceMonitor it applies from the observability chart.
func (h *handler) CustomizeOperatorResources(ctx context.Context, rr *types.ReconciliationRequest) error {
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
				APIGroups: []string{modules.COOAuthorizationGroup},
				Resources: []string{"servicemonitors/bearertokenfile"},
				Verbs:     []string{"create"},
			},
			{
				APIGroups:     []string{modules.COOAuthorizationGroup},
				Resources:     []string{"servicemonitors/bearertokenfile"},
				ResourceNames: []string{monitorName},
				Verbs:         []string{"update"},
			},
		}
		return modules.AppendCOOServiceMonitorRBAC(rr, "odh-platform-coo-metrics-writer", monitor.GetNamespace(), subject, rules)
	}

	return nil
}
