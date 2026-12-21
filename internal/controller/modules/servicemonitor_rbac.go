package modules

import (
	"fmt"

	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/types"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/resources"
)

// COOAuthorizationGroup is the virtual API group used by COO admission.
const COOAuthorizationGroup = "authorization.observability.openshift.io"

// AppendCOOServiceMonitorRBAC adds a namespaced Role and RoleBinding to the
// rendered resources so PlatformModule applies and tracks them with the operator.
func AppendCOOServiceMonitorRBAC(rr *types.ReconciliationRequest, name, namespace string, subject rbacv1.Subject, rules []rbacv1.PolicyRule) error {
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
