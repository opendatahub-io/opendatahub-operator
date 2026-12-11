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

package secretgenerator_test

import (
	"testing"

	oauthv1 "github.com/openshift/api/oauth/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/services/secretgenerator"
	annotation "github.com/opendatahub-io/opendatahub-operator/v2/pkg/metadata/annotations"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/metadata/labels"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/utils/test/fakeclient"

	. "github.com/onsi/gomega"
)

const (
	testAppNameSpace = "redhat-ods-applications"
	testTypeRandom   = "random"
	testLabeledName  = "consoles-guard"
	testLegacyClient = "legacy-client"
	testLegacySecret = "legacy-controller-minted-value"
	testEmptyName    = "empty-credential-client"
)

func annotatedAppSecret(name string) *corev1.Secret {
	return &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: testAppNameSpace,
			Annotations: map[string]string{
				annotation.SecretNameAnnotation: name,
				annotation.SecretTypeAnnotation: testTypeRandom,
			},
		},
	}
}

func generatedAppSecret(name, value string) *corev1.Secret {
	return &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name + "-generated",
			Namespace: testAppNameSpace,
			OwnerReferences: []metav1.OwnerReference{{
				APIVersion: "v1",
				Kind:       "Secret",
				Name:       name,
				UID:        "",
			}},
		},
		Data: map[string][]byte{name: []byte(value)},
	}
}

// TestRelabelLegacyOAuthClients verifies the startup migration adoption rules:
// a client is claimed only when it carries no part-of marking and its credential
// matches the value persisted in the generated Secret. Name-only matches, other
// owners' markings and credential mismatches are all skipped.
func TestRelabelLegacyOAuthClients(t *testing.T) {
	g := NewWithT(t)

	ctx := t.Context()
	appNS := &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{
			Name:   testAppNameSpace,
			Labels: map[string]string{labels.CustomizedAppNamespace: labels.True},
		},
	}
	legacyAnnotated := annotatedAppSecret(testLegacyClient)
	legacyGenerated := generatedAppSecret(testLegacyClient, testLegacySecret)
	legacyClient := &oauthv1.OAuthClient{
		ObjectMeta: metav1.ObjectMeta{Name: testLegacyClient},
		Secret:     testLegacySecret,
	}
	// planted annotated Secret colliding with a client the operator never minted,
	// its generated value cannot match the foreign client credential
	plantedAnnotated := annotatedAppSecret(testLabeledName)
	plantedGenerated := generatedAppSecret(testLabeledName, "attacker-generated-value")
	foreignClient := &oauthv1.OAuthClient{
		ObjectMeta: metav1.ObjectMeta{Name: testLabeledName},
		Secret:     "foreign-console-credential",
	}
	// empty-credential collision: both the generated Secret and the OAuthClient have
	// empty values, the provenance check must not accept this as evidence
	emptyAnnotated := annotatedAppSecret(testEmptyName)
	emptyGenerated := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:            testEmptyName + "-generated",
			Namespace:       testAppNameSpace,
			OwnerReferences: []metav1.OwnerReference{{APIVersion: "v1", Kind: "Secret", Name: testEmptyName}},
		},
	}
	emptyClient := &oauthv1.OAuthClient{
		ObjectMeta: metav1.ObjectMeta{Name: testEmptyName},
		Secret:     "",
	}
	clientOwnedElsewhere := &oauthv1.OAuthClient{
		ObjectMeta: metav1.ObjectMeta{
			Name:   "other-owner-client",
			Labels: map[string]string{labels.PlatformPartOf: "some-other-component"},
		},
		Secret: testLegacySecret,
	}
	ownedAnnotated := annotatedAppSecret("other-owner-client")
	ownedGenerated := generatedAppSecret("other-owner-client", testLegacySecret)

	cli, err := fakeclient.New(fakeclient.WithObjects(
		appNS,
		legacyAnnotated, legacyGenerated, legacyClient,
		plantedAnnotated, plantedGenerated, foreignClient,
		emptyAnnotated, emptyGenerated, emptyClient,
		ownedAnnotated, ownedGenerated, clientOwnedElsewhere,
	))
	g.Expect(err).ShouldNot(HaveOccurred())

	g.Expect(secretgenerator.RelabelLegacyOAuthClients(ctx, cli)).Should(Succeed())

	fetched := &oauthv1.OAuthClient{}

	// legitimate legacy pair: credential matches, adopted
	g.Expect(cli.Get(ctx, client.ObjectKey{Name: testLegacyClient}, fetched)).Should(Succeed())
	g.Expect(fetched.Labels).Should(HaveKeyWithValue(labels.PlatformPartOf, secretgenerator.ServiceName))

	// name collision without credential match: not adopted
	g.Expect(cli.Get(ctx, client.ObjectKey{Name: testLabeledName}, fetched)).Should(Succeed())
	g.Expect(fetched.Labels).ShouldNot(HaveKey(labels.PlatformPartOf))

	// empty-credential collision: not adopted
	g.Expect(cli.Get(ctx, client.ObjectKey{Name: testEmptyName}, fetched)).Should(Succeed())
	g.Expect(fetched.Labels).ShouldNot(HaveKey(labels.PlatformPartOf))

	// a client marked by another owner keeps its marking
	g.Expect(cli.Get(ctx, client.ObjectKey{Name: "other-owner-client"}, fetched)).Should(Succeed())
	g.Expect(fetched.Labels).Should(HaveKeyWithValue(labels.PlatformPartOf, "some-other-component"))
}

// TestPlantedSecretDoesNotEnableOAuthClientDeletion runs the full takeover
// sequence the migration must not allow: a planted annotated Secret colliding
// with a foreign client, the migration, and the delete path. The foreign client
// must survive both.
func TestPlantedSecretDoesNotEnableOAuthClientDeletion(t *testing.T) {
	g := NewWithT(t)

	ctx := t.Context()
	appNS := &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{
			Name:   testAppNameSpace,
			Labels: map[string]string{labels.CustomizedAppNamespace: labels.True},
		},
	}
	plantedAnnotated := annotatedAppSecret(testLabeledName)
	plantedGenerated := generatedAppSecret(testLabeledName, "attacker-generated-value")
	foreignClient := &oauthv1.OAuthClient{
		ObjectMeta: metav1.ObjectMeta{Name: testLabeledName},
		Secret:     "foreign-console-credential",
	}

	cli, err := fakeclient.New(fakeclient.WithObjects(
		appNS, plantedAnnotated, plantedGenerated, foreignClient,
	))
	g.Expect(err).ShouldNot(HaveOccurred())

	// planted annotated Secret colliding with a foreign client the operator never minted,
	// the Secret is deleted before the reconcile so the delete path actually fires
	g.Expect(secretgenerator.RelabelLegacyOAuthClients(ctx, cli)).Should(Succeed())
	g.Expect(cli.Delete(ctx, plantedAnnotated)).Should(Succeed())

	reconciler := &secretgenerator.SecretGeneratorReconciler{Client: cli}
	_, err = reconciler.Reconcile(ctx, ctrl.Request{
		NamespacedName: types.NamespacedName{Name: testLabeledName, Namespace: testAppNameSpace},
	})
	g.Expect(err).ShouldNot(HaveOccurred())

	fetched := &oauthv1.OAuthClient{}
	g.Expect(cli.Get(ctx, client.ObjectKey{Name: testLabeledName}, fetched)).Should(Succeed())
	g.Expect(fetched.Secret).Should(Equal("foreign-console-credential"))
	g.Expect(fetched.Labels).ShouldNot(HaveKey(labels.PlatformPartOf))
}
