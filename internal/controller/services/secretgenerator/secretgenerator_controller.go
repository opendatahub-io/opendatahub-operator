/*
Copyright 2023.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

	http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

// Package secretgenerator contains generator logic of secret resources used in Open Data Hub operator
package secretgenerator

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	oauthv1 "github.com/openshift/api/oauth/v1"
	routev1 "github.com/openshift/api/route/v1"
	corev1 "k8s.io/api/core/v1"
	k8serr "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster"
	annotation "github.com/opendatahub-io/opendatahub-operator/v2/pkg/metadata/annotations"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/metadata/labels"
)

const (
	resourceRetryInterval = 2 * time.Second
)

// SecretGeneratorReconciler holds the controller configuration.
type SecretGeneratorReconciler struct {
	Client client.Client
	// ApplicationNamespace is resolved once at controller setup, matching
	// when the manager cache resolves its Secret watch namespaces. Caching
	// it ensures the gate can never diverge from the informer.
	ApplicationNamespace string
}

// SetupWithManager sets up the controller with the Manager.
func (r *SecretGeneratorReconciler) SetupWithManager(ctx context.Context, mgr ctrl.Manager) error {
	logf.FromContext(ctx).Info("Adding controller for Secret Generation.")

	// Watch only new secrets with the corresponding annotation
	predicates := predicate.Funcs{
		CreateFunc: func(e event.CreateEvent) bool {
			if _, found := e.Object.GetAnnotations()[annotation.SecretNameAnnotation]; found {
				return true
			}

			return false
		},
		GenericFunc: func(e event.GenericEvent) bool {
			return false
		},
		// this only watch for secret deletion if has with annotation
		// e.g. dashboard-oauth-client but not dashboard-oauth-client-generated
		DeleteFunc: func(e event.DeleteEvent) bool {
			if _, found := e.Object.GetAnnotations()[annotation.SecretNameAnnotation]; found {
				return true
			}

			return false
		},
		UpdateFunc: func(e event.UpdateEvent) bool {
			return false
		},
	}

	secretBuilder := ctrl.NewControllerManagedBy(mgr).Named("secret-generator-controller")
	err := secretBuilder.For(&corev1.Secret{}).
		Watches(
			&corev1.Secret{},
			handler.EnqueueRequestsFromMapFunc(
				func(_ context.Context, a client.Object) []reconcile.Request {
					namespacedName := types.NamespacedName{Name: a.GetName(), Namespace: a.GetNamespace()}
					return []reconcile.Request{{NamespacedName: namespacedName}}
				},
			), builder.WithPredicates(predicates)).
		WithEventFilter(predicates).
		Complete(r)

	return err
}

// ResolveApplicationNamespace mirrors the namespace resolution of the manager
// cache (getCommonCache in cmd/main.go), so the controller gate can never be
// wider or narrower than the Secret informer. On managed clusters the cache
// short-circuits without reading the application namespace label, the same
// applies here.
func ResolveApplicationNamespace(ctx context.Context, cli client.Reader) (string, error) {
	if cluster.GetRelease().Name == cluster.ManagedRhoai {
		return "redhat-ods-applications", nil
	}

	nsList := &corev1.NamespaceList{}
	if err := cli.List(ctx, nsList, client.MatchingLabels{
		labels.CustomizedAppNamespace: labels.True,
	}); err != nil {
		return "", fmt.Errorf("failed to list application namespaces: %w", err)
	}

	switch len(nsList.Items) {
	case 0:
		if cluster.GetRelease().Name == cluster.SelfManagedRhoai {
			return "redhat-ods-applications", nil
		}

		return "opendatahub", nil
	case 1:
		return nsList.Items[0].Name, nil
	default:
		// More than one labeled namespace never coexists with a running
		// manager, the cache setup errors out in that case.
		return "", nil
	}
}

// Reconcile will generate new secret with random data for the annotated secret
// based on the specified type and complexity. This will avoid possible race
// conditions when a deployment mounts the secret before it is reconciled.
func (r *SecretGeneratorReconciler) Reconcile(ctx context.Context, request ctrl.Request) (ctrl.Result, error) {
	log := logf.FromContext(ctx)

	// The application namespace is cached from startup, matching when the
	// manager cache resolves its Secret watch namespaces. Annotated Secrets
	// from any other namespace never trigger OAuthClient changes.
	if r.ApplicationNamespace == "" || request.Namespace != r.ApplicationNamespace {
		log.Info("Ignoring annotated Secret outside the applications namespace",
			"secret", request.Name, "namespace", request.Namespace,
			"applicationsNamespace", r.ApplicationNamespace)

		return ctrl.Result{}, nil
	}

	foundSecret := &corev1.Secret{}

	err := r.Client.Get(ctx, request.NamespacedName, foundSecret)
	if err != nil {
		if !k8serr.IsNotFound(err) {
			return ctrl.Result{}, err
		}

		// If Secret is deleted, delete OAuthClient if exists
		err = r.deleteOAuthClient(ctx, request.NamespacedName)
		if err != nil {
			return ctrl.Result{}, err
		}

		return ctrl.Result{}, nil
	}

	// Generate the secret if it does not previously exist
	generatedSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      foundSecret.Name + "-generated",
			Namespace: foundSecret.Namespace,
		},
	}

	err = r.Client.Get(ctx, client.ObjectKeyFromObject(generatedSecret), generatedSecret)
	if err != nil {
		if !k8serr.IsNotFound(err) {
			return ctrl.Result{}, err
		}

		// Generated Secret does not exist: create it and set up the OAuthClient
		err = r.generateSecret(ctx, foundSecret, generatedSecret)
		if err != nil {
			return ctrl.Result{}, err
		}

		return ctrl.Result{}, nil
	}

	// Generated Secret already exists: retry the OAuthClient sync from the
	// persisted credential. A previous reconcile may have created the Secret
	// but failed before completing the OAuthClient setup (transient route
	// lookup failure, version conflict, etc).
	err = r.syncOAuthClient(ctx, foundSecret, generatedSecret)
	if err != nil {
		return ctrl.Result{}, err
	}

	return ctrl.Result{}, nil
}

// syncOAuthClient retries the OAuthClient setup from the persisted credential
// when the generated Secret already exists. This handles the case where a
// previous reconcile created the Secret but failed before completing the
// OAuthClient setup (transient route lookup failure, version conflict).
// The persisted credential is reused, never regenerated.
func (r *SecretGeneratorReconciler) syncOAuthClient(ctx context.Context, foundSecret, generatedSecret *corev1.Secret) error {
	// Read the persisted credential by its known key (the name annotation value),
	// without calling NewSecretFrom which would generate a new random value
	// that the retry then discards.
	secretName := foundSecret.GetAnnotations()[annotation.SecretNameAnnotation]
	persistedValue := string(generatedSecret.Data[secretName])

	if persistedValue == "" {
		// No value stored, the Secret was likely created empty by someone else
		return nil
	}

	// If no route annotation, there is no OAuthClient to sync
	routeName := foundSecret.GetAnnotations()[annotation.SecretOauthClientAnnotation]
	if routeName == "" {
		return nil
	}

	// Resolve the route (same logic as the initial creation path)
	oauthClientRoute, err := r.getRoute(ctx, routeName, foundSecret.Namespace)
	if err != nil {
		return fmt.Errorf("failed to resolve route %s for OAuthClient retry: %w", routeName, err)
	}

	// Create or update the OAuthClient with the persisted credential
	return r.createOAuthClient(ctx, foundSecret.Name, persistedValue, oauthClientRoute.Spec.Host)
}

func (r *SecretGeneratorReconciler) generateSecret(ctx context.Context, foundSecret *corev1.Secret, generatedSecret *corev1.Secret) error {
	log := logf.FromContext(ctx).WithName("SecretGenerator")

	// Generate secret random value
	log.Info("Generating a random value for a secret in a namespace",
		"secret", generatedSecret.Name, "namespace", generatedSecret.Namespace)

	generatedSecret.Labels = foundSecret.Labels

	generatedSecret.OwnerReferences = []metav1.OwnerReference{
		*metav1.NewControllerRef(foundSecret, foundSecret.GroupVersionKind()),
	}

	secret, err := NewSecretFrom(foundSecret.GetAnnotations())
	if err != nil {
		log.Error(err, "error creating secret %s in %s", generatedSecret.Name, generatedSecret.Namespace)
		return err
	}

	generatedSecret.StringData = map[string]string{
		secret.Name: secret.Value,
	}

	err = r.Client.Create(ctx, generatedSecret)
	if err != nil {
		return err
	}

	log.Info("Done generating secret in namespace",
		"secret", generatedSecret.Name, "namespace", generatedSecret.Namespace)

	// check if annotation oauth-client-route exists
	if secret.OAuthClientRoute == "" {
		return nil
	}

	// Get OauthClient Route
	oauthClientRoute, err := r.getRoute(ctx, secret.OAuthClientRoute, foundSecret.Namespace)
	if err != nil {
		log.Error(err, "Unable to retrieve route from OAuthClient", "route-name", secret.OAuthClientRoute)
		return err
	}

	// Generate OAuthClient for the generated secret
	log.Info("Generating an OAuthClient CR for route", "route-name", oauthClientRoute.Name)
	err = r.createOAuthClient(ctx, foundSecret.Name, secret.Value, oauthClientRoute.Spec.Host)
	if err != nil {
		log.Error(err, "error creating oauth client resource. Recreate the Secret", "secret-name",
			foundSecret.Name)

		return err
	}

	return nil
}

// getRoute returns an OpenShift route object. It waits until the .spec.host value exists to avoid possible race conditions, fails otherwise.
func (r *SecretGeneratorReconciler) getRoute(ctx context.Context, name string, namespace string) (*routev1.Route, error) {
	route := &routev1.Route{}
	// Get spec.host from route
	backoff := wait.Backoff{
		Duration: resourceRetryInterval,
		Factor:   2.0,
		Steps:    5,
	}
	// 1 minute timeout
	err := wait.ExponentialBackoffWithContext(ctx, backoff, func(ctx context.Context) (bool, error) {
		err := r.Client.Get(ctx, client.ObjectKey{
			Name:      name,
			Namespace: namespace,
		}, route)
		if err != nil {
			return false, client.IgnoreNotFound(err)
		}
		if route.Spec.Host == "" {
			return false, nil
		}
		return true, nil
	})
	if err != nil {
		return nil, err
	}

	return route, err
}

func (r *SecretGeneratorReconciler) createOAuthClient(ctx context.Context, name string, secretName string, uri string) error {
	log := logf.FromContext(ctx)
	// Create OAuthClient resource
	oauthClient := &oauthv1.OAuthClient{
		TypeMeta: metav1.TypeMeta{
			Kind:       "OAuthClient",
			APIVersion: "oauth.openshift.io/v1",
		},
		ObjectMeta: metav1.ObjectMeta{
			Name: name,
			Labels: map[string]string{
				labels.PlatformPartOf: ServiceName,
			},
		},
		Secret:       secretName,
		RedirectURIs: []string{"https://" + uri},
		GrantMethod:  oauthv1.GrantHandlerAuto,
	}

	err := r.Client.Create(ctx, oauthClient)
	if err == nil {
		return nil
	}

	if !k8serr.IsAlreadyExists(err) {
		return err
	}

	// Only take over clients this operator owns. A name collision with an
	// unrelated OAuthClient is skipped, overwriting its secret or redirect
	// is exactly the primitive this change removes. Pre-ownership-tracking
	// clients acquire the label through RelabelLegacyOAuthClients at startup.
	existing := &oauthv1.OAuthClient{}

	if err := r.Client.Get(ctx, client.ObjectKey{Name: name}, existing); err != nil {
		return fmt.Errorf("failed to get existing OAuthClient %s: %w", name, err)
	}

	if existing.Labels[labels.PlatformPartOf] != ServiceName {
		log.Info("Skipping existing OAuthClient not created by the operator", "name", name)

		return nil
	}

	// Bind the apply to the object the ownership check read: a client that
	// changed in between fails with a conflict instead of being overwritten.
	oauthClient.ResourceVersion = existing.ResourceVersion
	oauthClient.UID = existing.UID

	log.Info("OAuth client resource already exists, patch it", "name", oauthClient.Name)

	data, err := json.Marshal(oauthClient)
	if err != nil {
		return fmt.Errorf("failed to marshal OAuthClient %s: %w", name, err)
	}

	if err = r.Client.Patch(ctx, oauthClient, client.RawPatch(types.ApplyPatchType, data),
		client.ForceOwnership, client.FieldOwner("rhods-operator")); err != nil {
		return fmt.Errorf("failed to patch existing OAuthClient CR: %w", err)
	}

	return nil
}

func (r *SecretGeneratorReconciler) deleteOAuthClient(ctx context.Context, secretNamespacedName types.NamespacedName) error {
	log := logf.FromContext(ctx)
	name := secretNamespacedName.Name

	// Never delete OAuthClients this operator did not create, so a Secret
	// cannot be used to remove unrelated cluster OAuth integrations.
	existing := &oauthv1.OAuthClient{}

	err := r.Client.Get(ctx, client.ObjectKey{Name: name}, existing)
	if err != nil {
		if k8serr.IsNotFound(err) {
			return nil
		}

		return fmt.Errorf("error getting OAuthClient %s: %w", name, err)
	}

	if existing.Labels[labels.PlatformPartOf] != ServiceName {
		log.Info("Refusing to delete OAuthClient not created by the operator", "name", name)

		return nil
	}

	uid := existing.UID
	rv := existing.ResourceVersion
	if err := r.Client.Delete(ctx, existing, &client.DeleteOptions{
		Preconditions: &metav1.Preconditions{UID: &uid, ResourceVersion: &rv},
	}); err != nil && !k8serr.IsNotFound(err) {
		return fmt.Errorf("error deleting OAuthClient %s: %w", name, err)
	}

	return nil
}
