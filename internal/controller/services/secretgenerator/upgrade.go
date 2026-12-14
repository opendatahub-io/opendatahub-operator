/*
Copyright 2026.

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

package secretgenerator

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"slices"

	oauthv1 "github.com/openshift/api/oauth/v1"
	routev1 "github.com/openshift/api/route/v1"
	corev1 "k8s.io/api/core/v1"
	k8serr "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	annotation "github.com/opendatahub-io/opendatahub-operator/v2/pkg/metadata/annotations"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/metadata/labels"
)

// RelabelLegacyOAuthClients stamps the ownership label on OAuthClients that
// were created before ownership tracking shipped and whose name still matches
// an annotated Secret in the applications namespace. Without it those clients
// are never removed again: the delete path refuses to touch OAuthClients
// without the label, so deleting their Secret or uninstalling the operator
// after an upgrade would orphan them. Idempotent, runs at controller setup.
func RelabelLegacyOAuthClients(ctx context.Context, cli client.Client) error {
	applicationNamespace, err := ResolveApplicationNamespace(ctx, cli)
	if err != nil {
		return err
	}

	if applicationNamespace == "" {
		return nil
	}

	secretList := &corev1.SecretList{}
	if err := cli.List(ctx, secretList, client.InNamespace(applicationNamespace)); err != nil {
		return fmt.Errorf("failed to list secrets in the applications namespace: %w", err)
	}

	log := logf.FromContext(ctx).WithName("SecretGenerator")
	var errs []error

	for i := range secretList.Items {
		if _, found := secretList.Items[i].GetAnnotations()[annotation.SecretNameAnnotation]; !found {
			continue
		}

		// The controller only creates an OAuthClient when the annotated Secret
		// carries the oauth-client-route annotation. Without it, any same-named
		// client was not created by the controller and must not be claimed.
		if secretList.Items[i].GetAnnotations()[annotation.SecretOauthClientAnnotation] == "" {
			continue
		}

		oauthClient := &oauthv1.OAuthClient{}
		if err := cli.Get(ctx, client.ObjectKey{Name: secretList.Items[i].Name}, oauthClient); err != nil {
			if k8serr.IsNotFound(err) {
				continue
			}

			return fmt.Errorf("failed to get OAuthClient %s: %w", secretList.Items[i].Name, err)
		}

		if oauthClient.Labels[labels.PlatformPartOf] == ServiceName {
			continue
		}

		// the migration is provenance-limited: an adoption requires the OAuthClient
		// credential to match a non-empty value in the generated Secret, and the
		// generated Secret's controller reference must point at the annotated Secret.
		// A namespace writer who does not know a foreign client's cluster-scoped
		// credential cannot forge this pair. A writer who does know it already has a
		// strictly stronger capability than anything the migration adds, so the
		// residual is accepted rather than further laminated.
		// Never claim a client another component marked as its own.
		if owner, found := oauthClient.Labels[labels.PlatformPartOf]; found && owner != "" {
			continue
		}

		// Provenance: a name match alone is not adoption evidence, a planted
		// annotated Secret must not make this migration claim a foreign OAuthClient.
		// Adopt only when the client credential matches the value the controller
		// persisted in the generated Secret. Mimicking it requires the client secret.
		generated := &corev1.Secret{}
		if err := cli.Get(ctx, client.ObjectKey{
			Namespace: applicationNamespace,
			Name:      secretList.Items[i].Name + "-generated",
		}, generated); err != nil {
			if k8serr.IsNotFound(err) {
				continue
			}

			return fmt.Errorf("failed to get generated secret for %s: %w", secretList.Items[i].Name, err)
		}

		if !generatedSecretMatches(oauthClient, generated, secretList.Items[i].Name) {
			continue
		}

		// Redirect URI verification: the controller sets the OAuthClient's
		// redirect from a route in the applications namespace. A namespace
		// Secret writer can forge the credential and the owner reference,
		// but cannot change a foreign client's cluster-scoped redirect URIs.
		//
		// The provenance ceiling is accepted: forging the full adoption chain
		// requires (1) edit in the applications namespace, (2) knowledge of
		// the foreign client's cluster-scoped credential, and (3) the ability
		// to set route spec.host to match that client's redirect URIs. Any
		// attacker who satisfies all three already has a strictly stronger
		// capability than anything this migration grants. Further lamination
		// would not close this without an admin-driven migration, which would
		// break the upgrade path for the legitimate legacy clients this
		// exists to fix.
		match, lookupErr := redirectURIsMatch(ctx, cli, oauthClient, secretList.Items[i], applicationNamespace)
		if lookupErr != nil {
			// Propagate to the startup retry loop: a transient route lookup
			// failure should retry the whole migration, not silently skip
			return lookupErr
		}

		if !match {
			continue
		}

		// resourceVersion binds the patch to the provenance read above, a
		// client modified in between fails with a conflict instead of being claimed.
		patch := fmt.Appendf(nil, `{"metadata":{"resourceVersion":%q,"labels":{"%s":"%s"}}}`,
			oauthClient.ResourceVersion, labels.PlatformPartOf, ServiceName)

		if err := cli.Patch(ctx, oauthClient, client.RawPatch(types.MergePatchType, patch)); err != nil {
			log.Error(err, "failed to relabel OAuthClient, continuing with remaining clients", "name", oauthClient.Name)
			errs = append(errs, fmt.Errorf("failed to relabel OAuthClient %s: %w", oauthClient.Name, err))

			continue
		}

		log.Info("Relabeled legacy OAuthClient", "name", oauthClient.Name)
	}

	return errors.Join(errs...)
}

// generatedSecretMatches reports whether the OAuthClient credential equals a
// value stored in the generated Secret, which only the controller could have
// written. The controller reference must also point at the annotated Secret
// this migration is processing, confirming the generated Secret belongs to
// that Secret and not to an unrelated workload.
func generatedSecretMatches(oauthClient *oauthv1.OAuthClient, generated *corev1.Secret, annotatedName string) bool {
	if !hasOwnerReference(generated, annotatedName) {
		return false
	}

	for _, value := range generated.Data {
		if subtle.ConstantTimeCompare(value, []byte(oauthClient.Secret)) == 1 && oauthClient.Secret != "" {
			return true
		}
	}

	return false
}

func hasOwnerReference(secret *corev1.Secret, annotatedName string) bool {
	for _, ref := range secret.OwnerReferences {
		if ref.Kind == "Secret" && ref.Name == annotatedName {
			return true
		}
	}

	return false
}

// redirectURIsMatch verifies that the OAuthClient's redirect URIs are
// consistent with what the controller would derive from the route named in
// the annotated Secret. This is unforgable by a namespace Secret writer:
// they can create routes, but they cannot change a foreign OAuthClient's
// cluster-scoped redirect URIs (set by whoever created that client).
func redirectURIsMatch(ctx context.Context, cli client.Client, oauthClient *oauthv1.OAuthClient, annotatedSecret corev1.Secret, namespace string) (bool, error) {
	routeName := annotatedSecret.GetAnnotations()[annotation.SecretOauthClientAnnotation]
	if routeName == "" {
		// No route annotation: the controller never set a redirect for this
		// client, there is nothing to verify against. The credential check
		// is the only gate.
		return true, nil
	}

	route := &routev1.Route{}
	if err := cli.Get(ctx, client.ObjectKey{Name: routeName, Namespace: namespace}, route); err != nil {
		if k8serr.IsNotFound(err) {
			// Route genuinely does not exist: the controller could not
			// have set a redirect from it, this is a provenance mismatch
			return false, nil
		}

		// Transient error: propagate so the startup retry loop re-runs
		// the migration rather than silently skipping this client
		return false, fmt.Errorf("failed to get route %s: %w", routeName, err)
	}

	expectedURI := "https://" + route.Spec.Host

	return slices.Contains(oauthClient.RedirectURIs, expectedURI), nil
}
