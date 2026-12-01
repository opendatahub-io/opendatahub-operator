package dashboard

import (
	"context"
	"errors"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	k8serr "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/modules"
)

const (
	dashboardOperatorServiceAccount = "dashboard-operator"
	operatorSecretGrantLabel        = "dashboard.opendatahub.io/platform-secret-rbac"
	operatorSecretGrantName         = "dashboard-operator-target-secrets"
)

type secretTarget struct {
	field     string
	namespace string
	verbs     []string
}

func consentedSecretTargets(ctx context.Context, cli client.Client, dscCtx *modules.DSCContext, cfg *modules.ModuleCRConfig) ([]secretTarget, error) {
	names := NamespacedRBACTargets(dscCtx, cfg)
	if len(names) == 0 {
		return nil, nil
	}
	targets := []secretTarget{
		{field: "notebooksNamespace", namespace: names[0], verbs: []string{"create", "get", "update"}},
		{field: "modelRegistryNamespace", namespace: names[1], verbs: []string{"create", "delete", "get", "list", "patch"}},
	}
	var consented []secretTarget
	for _, target := range targets {
		if isProtectedNamespace(target.namespace) {
			continue
		}
		if cli == nil {
			return nil, errors.New("client is required to read dashboard target consent")
		}
		namespace := &corev1.Namespace{}
		if err := cli.Get(ctx, client.ObjectKey{Name: target.namespace}, namespace); err != nil {
			if k8serr.IsNotFound(err) {
				continue
			}
			return nil, fmt.Errorf("reading dashboard target namespace %s: %w", target.namespace, err)
		}
		if namespace.DeletionTimestamp.IsZero() && namespace.Labels[namespacedRBACOptInLabel] == "true" {
			consented = append(consented, target)
		}
	}
	return consented, nil
}

// SyncOperatorSecretGrants provisions the platform-managed target grants before
// the DSC controller projects the target namespaces into the Dashboard CR.
func SyncOperatorSecretGrants(ctx context.Context, cli client.Client, dscCtx *modules.DSCContext, cfg *modules.ModuleCRConfig) error {
	if dscCtx == nil || dscCtx.DSC == nil || cfg == nil || cfg.ApplicationsNamespace == "" || cli == nil {
		return errors.New("client, DataScienceCluster and applications namespace are required to reconcile dashboard Secret grants")
	}
	targets, err := consentedSecretTargets(ctx, cli, dscCtx, cfg)
	if err != nil {
		return err
	}
	desired := map[string][]rbacv1.PolicyRule{}
	for _, target := range targets {
		// The chart already grants the operator these verbs in the applications namespace.
		if target.namespace == cfg.ApplicationsNamespace {
			continue
		}
		desired[target.namespace] = append(desired[target.namespace], rbacv1.PolicyRule{
			APIGroups: []string{""}, Resources: []string{"secrets"}, Verbs: target.verbs,
		})
	}
	owner := dscCtx.DSC
	var bindings rbacv1.RoleBindingList
	var roles rbacv1.RoleList
	selector := client.MatchingLabels{operatorSecretGrantLabel: "true"}
	if err := cli.List(ctx, &bindings, selector); err != nil {
		return fmt.Errorf("listing dashboard Secret RoleBindings: %w", err)
	}
	if err := cli.List(ctx, &roles, selector); err != nil {
		return fmt.Errorf("listing dashboard Secret Roles: %w", err)
	}
	for i := range bindings.Items {
		binding := &bindings.Items[i]
		if binding.Name == operatorSecretGrantName && desired[binding.Namespace] == nil && metav1.IsControlledBy(binding, owner) {
			if err := deleteSecretGrant(ctx, cli, binding); err != nil {
				return err
			}
		}
	}
	for i := range roles.Items {
		role := &roles.Items[i]
		if role.Name == operatorSecretGrantName && desired[role.Namespace] == nil && metav1.IsControlledBy(role, owner) {
			if err := deleteSecretGrant(ctx, cli, role); err != nil {
				return err
			}
		}
	}
	for namespace, rules := range desired {
		role := &rbacv1.Role{ObjectMeta: metav1.ObjectMeta{Name: operatorSecretGrantName, Namespace: namespace}}
		if err := reconcileSecretGrant(ctx, cli, owner, role, func() {
			role.Rules = rules
		}); err != nil {
			return err
		}
		binding := &rbacv1.RoleBinding{ObjectMeta: metav1.ObjectMeta{Name: operatorSecretGrantName, Namespace: namespace}}
		if err := reconcileSecretGrant(ctx, cli, owner, binding, func() {
			binding.RoleRef = rbacv1.RoleRef{APIGroup: rbacv1.GroupName, Kind: "Role", Name: role.Name}
			binding.Subjects = []rbacv1.Subject{{
				Kind: rbacv1.ServiceAccountKind, Name: dashboardOperatorServiceAccount, Namespace: cfg.ApplicationsNamespace,
			}}
		}); err != nil {
			return err
		}
	}
	return nil
}

func deleteSecretGrant(ctx context.Context, cli client.Client, obj client.Object) error {
	uid := obj.GetUID()
	if err := client.IgnoreNotFound(cli.Delete(ctx, obj, client.Preconditions{UID: &uid})); err != nil {
		return fmt.Errorf("revoking dashboard Secret grant %s: %w", client.ObjectKeyFromObject(obj), err)
	}
	return nil
}

func reconcileSecretGrant(ctx context.Context, cli client.Client, owner, obj client.Object, mutate func()) error {
	_, err := controllerutil.CreateOrUpdate(ctx, cli, obj, func() error {
		if obj.GetResourceVersion() != "" && !metav1.IsControlledBy(obj, owner) {
			return errors.New("existing object is not owned by this DataScienceCluster")
		}
		if err := controllerutil.SetControllerReference(owner, obj, cli.Scheme()); err != nil {
			return err
		}
		labels := obj.GetLabels()
		if labels == nil {
			labels = map[string]string{}
		}
		labels[operatorSecretGrantLabel] = "true"
		obj.SetLabels(labels)
		mutate()
		return nil
	})
	if err != nil {
		return fmt.Errorf("reconciling dashboard Secret grant %s: %w", client.ObjectKeyFromObject(obj), err)
	}
	return nil
}
