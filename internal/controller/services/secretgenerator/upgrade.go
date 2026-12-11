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
	"fmt"

	oauthv1 "github.com/openshift/api/oauth/v1"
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
	applicationNamespace, err := resolveApplicationNamespace(ctx, cli)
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

	for i := range secretList.Items {
		if _, found := secretList.Items[i].GetAnnotations()[annotation.SecretNameAnnotation]; !found {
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

		// resourceVersion binds the patch to the provenance read above, a
		// client modified in between fails with a conflict instead of being claimed.
		patch := fmt.Appendf(nil, `{"metadata":{"resourceVersion":%q,"labels":{"%s":"%s"}}}`,
			oauthClient.ResourceVersion, labels.PlatformPartOf, ServiceName)

		if err := cli.Patch(ctx, oauthClient, client.RawPatch(types.MergePatchType, patch)); err != nil {
			return fmt.Errorf("failed to relabel OAuthClient %s: %w", oauthClient.Name, err)
		}

		log.Info("Relabeled legacy OAuthClient", "name", oauthClient.Name)
	}

	return nil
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
		if string(value) == oauthClient.Secret && oauthClient.Secret != "" {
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
