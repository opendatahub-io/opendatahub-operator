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
	routev1 "github.com/openshift/api/route/v1"
	corev1 "k8s.io/api/core/v1"
	k8serr "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"

	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/services/secretgenerator"
	annotation "github.com/opendatahub-io/opendatahub-operator/v2/pkg/metadata/annotations"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/metadata/labels"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/utils/test/fakeclient"

	. "github.com/onsi/gomega"
)

const (
	applicationsNamespace = "redhat-ods-applications"
	collideClientName     = "collide-client"
)

func appNamespace() *corev1.Namespace {
	return &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{
			Name:   applicationsNamespace,
			Labels: map[string]string{labels.CustomizedAppNamespace: labels.True},
		},
	}
}

func annotatedSecret(name, namespace string) *corev1.Secret {
	return &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: namespace,
			Annotations: map[string]string{
				annotation.SecretNameAnnotation: name,
				annotation.SecretTypeAnnotation: "oauth",
			},
		},
	}
}

// TestReconcileIgnoresSecretsOutsideApplicationsNamespace ensures the controller
// does not act on annotated Secrets outside the operator's applications namespace.
// Acting on any namespace would let a namespace-scoped user steer cluster-scoped
// OAuthClients through a plain annotated Secret.
func TestReconcileIgnoresSecretsOutsideApplicationsNamespace(t *testing.T) {
	g := NewWithT(t)

	ctx := t.Context()
	cli, err := fakeclient.New(fakeclient.WithObjects(
		appNamespace(),
		annotatedSecret("console", "tenant-ns"),
	))
	g.Expect(err).ShouldNot(HaveOccurred())

	reconciler := &secretgenerator.SecretGeneratorReconciler{Client: cli, ApplicationNamespace: applicationsNamespace}

	_, err = reconciler.Reconcile(ctx, ctrl.Request{
		NamespacedName: types.NamespacedName{Name: "console", Namespace: "tenant-ns"},
	})
	g.Expect(err).ShouldNot(HaveOccurred())

	generated := &corev1.Secret{}
	err = cli.Get(ctx, types.NamespacedName{Name: "console-generated", Namespace: "tenant-ns"}, generated)
	g.Expect(k8serr.IsNotFound(err)).Should(BeTrue())

	// No labeled application namespace at all: the controller's cached
	// namespace (resolved at startup, empty release = community ODH default)
	// is "opendatahub". The gate consumes this cached value.
	cli, err = fakeclient.New(fakeclient.WithObjects(annotatedSecret("console", "opendatahub")))
	g.Expect(err).ShouldNot(HaveOccurred())

	reconciler = &secretgenerator.SecretGeneratorReconciler{Client: cli, ApplicationNamespace: "opendatahub"}

	_, err = reconciler.Reconcile(ctx, ctrl.Request{
		NamespacedName: types.NamespacedName{Name: "console", Namespace: "opendatahub"},
	})
	g.Expect(err).ShouldNot(HaveOccurred())

	g.Expect(cli.Get(ctx, types.NamespacedName{Name: "console-generated", Namespace: "opendatahub"}, &corev1.Secret{})).Should(Succeed())
}

// TestReconcileGeneratesSecretInApplicationsNamespace ensures the original flow
// still works for the operator's own namespace.
func TestReconcileGeneratesSecretInApplicationsNamespace(t *testing.T) {
	g := NewWithT(t)
	ctx := t.Context()
	cli, err := fakeclient.New(fakeclient.WithObjects(appNamespace(), annotatedSecret("dashboard-oauth-client", applicationsNamespace)))
	g.Expect(err).ShouldNot(HaveOccurred())

	reconciler := &secretgenerator.SecretGeneratorReconciler{Client: cli, ApplicationNamespace: applicationsNamespace}

	_, err = reconciler.Reconcile(ctx, ctrl.Request{
		NamespacedName: types.NamespacedName{Name: "dashboard-oauth-client", Namespace: applicationsNamespace},
	})
	g.Expect(err).ShouldNot(HaveOccurred())

	generated := &corev1.Secret{}
	g.Expect(cli.Get(ctx, types.NamespacedName{Name: "dashboard-oauth-client-generated", Namespace: applicationsNamespace}, generated)).Should(Succeed())
}

// TestReconcileCreatesOwnedOAuthClientFromRoute ensures an OAuthClient created for
// an oauth-client-route Secret is labeled as owned by the operator.
func TestReconcileCreatesOwnedOAuthClientFromRoute(t *testing.T) {
	g := NewWithT(t)
	ctx := t.Context()
	secret := annotatedSecret("dashboard-oauth-client", applicationsNamespace)
	secret.Annotations[annotation.SecretOauthClientAnnotation] = "dashboard-route"
	route := &routev1.Route{
		ObjectMeta: metav1.ObjectMeta{Name: "dashboard-route", Namespace: applicationsNamespace},
		Spec:       routev1.RouteSpec{Host: "dashboard.example.com"},
	}

	cli, err := fakeclient.New(fakeclient.WithObjects(appNamespace(), secret, route))
	g.Expect(err).ShouldNot(HaveOccurred())

	reconciler := &secretgenerator.SecretGeneratorReconciler{Client: cli, ApplicationNamespace: applicationsNamespace}

	_, err = reconciler.Reconcile(ctx, ctrl.Request{
		NamespacedName: types.NamespacedName{Name: "dashboard-oauth-client", Namespace: applicationsNamespace},
	})
	g.Expect(err).ShouldNot(HaveOccurred())

	oauthClient := &oauthv1.OAuthClient{}
	g.Expect(cli.Get(ctx, types.NamespacedName{Name: "dashboard-oauth-client"}, oauthClient)).Should(Succeed())
	g.Expect(oauthClient.Labels).Should(HaveKeyWithValue(labels.PlatformPartOf, secretgenerator.ServiceName))
	g.Expect(oauthClient.RedirectURIs).Should(ConsistOf("https://dashboard.example.com"))
}

// TestReconcileDeletesOnlyOwnedOAuthClients ensures a deleted annotated Secret can
// only remove OAuthClients the operator created, never unrelated cluster
// OAuth integrations that happen to share the name.
func TestReconcileDeletesOnlyOwnedOAuthClients(t *testing.T) {
	g := NewWithT(t)
	ctx := t.Context()
	foreign := &oauthv1.OAuthClient{ObjectMeta: metav1.ObjectMeta{Name: "console"}}
	owned := &oauthv1.OAuthClient{
		ObjectMeta: metav1.ObjectMeta{
			Name:   "dashboard-oauth-client",
			Labels: map[string]string{labels.PlatformPartOf: secretgenerator.ServiceName},
		},
	}

	// No annotated Secrets exist, both reconciles take the deleted-Secret path.
	cli, err := fakeclient.New(fakeclient.WithObjects(appNamespace(), foreign, owned))
	g.Expect(err).ShouldNot(HaveOccurred())

	reconciler := &secretgenerator.SecretGeneratorReconciler{Client: cli, ApplicationNamespace: applicationsNamespace}

	_, err = reconciler.Reconcile(ctx, ctrl.Request{
		NamespacedName: types.NamespacedName{Name: "console", Namespace: applicationsNamespace},
	})
	g.Expect(err).ShouldNot(HaveOccurred())
	g.Expect(cli.Get(ctx, types.NamespacedName{Name: "console"}, &oauthv1.OAuthClient{})).Should(Succeed())

	_, err = reconciler.Reconcile(ctx, ctrl.Request{
		NamespacedName: types.NamespacedName{Name: "dashboard-oauth-client", Namespace: applicationsNamespace},
	})
	g.Expect(err).ShouldNot(HaveOccurred())
	err = cli.Get(ctx, types.NamespacedName{Name: "dashboard-oauth-client"}, &oauthv1.OAuthClient{})
	g.Expect(k8serr.IsNotFound(err)).Should(BeTrue())
}

// TestReconcileSkipsUnlabeledOAuthClientCollision ensures a name collision with
// an OAuthClient the operator did not create is not adopted: the generated
// secret is still produced, but the foreign client keeps its secret and
// redirect untouched and acquires no label.
func TestReconcileSkipsUnlabeledOAuthClientCollision(t *testing.T) {
	g := NewWithT(t)

	ctx := t.Context()
	secret := annotatedSecret(collideClientName, applicationsNamespace)
	secret.Annotations[annotation.SecretOauthClientAnnotation] = "verify-route"
	routeCopy := routev1.Route{
		ObjectMeta: metav1.ObjectMeta{Name: "verify-route", Namespace: applicationsNamespace},
		Spec:       routev1.RouteSpec{Host: "verify.example.com"},
	}
	foreign := &oauthv1.OAuthClient{
		ObjectMeta:   metav1.ObjectMeta{Name: collideClientName},
		Secret:       "foreign-original-secret",
		GrantMethod:  oauthv1.GrantHandlerDeny,
		RedirectURIs: []string{"https://foreign.example.com"},
	}

	cli, err := fakeclient.New(fakeclient.WithObjects(appNamespace(), secret, &routeCopy, foreign))
	g.Expect(err).ShouldNot(HaveOccurred())

	reconciler := &secretgenerator.SecretGeneratorReconciler{Client: cli, ApplicationNamespace: applicationsNamespace}

	_, err = reconciler.Reconcile(ctx, ctrl.Request{
		NamespacedName: types.NamespacedName{Name: collideClientName, Namespace: applicationsNamespace},
	})
	g.Expect(err).ShouldNot(HaveOccurred())

	generated := &corev1.Secret{}
	g.Expect(cli.Get(ctx, types.NamespacedName{Name: "collide-client-generated", Namespace: applicationsNamespace}, generated)).Should(Succeed())

	survivor := &oauthv1.OAuthClient{}
	g.Expect(cli.Get(ctx, types.NamespacedName{Name: collideClientName}, survivor)).Should(Succeed())
	g.Expect(survivor.Secret).Should(Equal("foreign-original-secret"))
	g.Expect(survivor.GrantMethod).Should(Equal(oauthv1.GrantHandlerDeny))
	g.Expect(survivor.RedirectURIs).Should(ConsistOf("https://foreign.example.com"))
	g.Expect(survivor.Labels).ShouldNot(HaveKey(labels.PlatformPartOf))
}

// TestSyncOAuthClientRetriesFromPersistedCredential ensures that when the
// generated Secret already exists but the OAuthClient is missing or stale,
// the reconcile retries the OAuthClient setup using the persisted value.
func TestSyncOAuthClientRetriesFromPersistedCredential(t *testing.T) {
	g := NewWithT(t)

	ctx := t.Context()
	// annotated Secret with route
	secret := annotatedSecret("retry-client", applicationsNamespace)
	secret.Annotations[annotation.SecretOauthClientAnnotation] = "verify-route"
	route := routev1.Route{
		ObjectMeta: metav1.ObjectMeta{Name: "verify-route", Namespace: applicationsNamespace},
		Spec:       routev1.RouteSpec{Host: "retry.example.com"},
	}
	// generated Secret already exists with a persisted credential
	generated := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "retry-client-generated",
			Namespace: applicationsNamespace,
		},
		Data: map[string][]byte{"retry-client": []byte("persisted-credential")},
	}

	cli, err := fakeclient.New(fakeclient.WithObjects(appNamespace(), secret, &route, generated))
	g.Expect(err).ShouldNot(HaveOccurred())

	reconciler := &secretgenerator.SecretGeneratorReconciler{
		Client:               cli,
		ApplicationNamespace: applicationsNamespace,
	}

	// the OAuthClient does not exist yet, the sync should create it
	_, err = reconciler.Reconcile(ctx, ctrl.Request{
		NamespacedName: types.NamespacedName{Name: "retry-client", Namespace: applicationsNamespace},
	})
	g.Expect(err).ShouldNot(HaveOccurred())

	created := &oauthv1.OAuthClient{}
	g.Expect(cli.Get(ctx, types.NamespacedName{Name: "retry-client"}, created)).Should(Succeed())
	g.Expect(created.Secret).Should(Equal("persisted-credential"))
	g.Expect(created.RedirectURIs).Should(ConsistOf("https://retry.example.com"))
	g.Expect(created.Labels).Should(HaveKeyWithValue(labels.PlatformPartOf, secretgenerator.ServiceName))
}

// TestReconcileFailsClosedWithEmptyNamespace ensures that when the cached
// application namespace is empty (resolution failure at startup), the
// controller processes nothing rather than falling through to a permissive
// default.
func TestReconcileFailsClosedWithEmptyNamespace(t *testing.T) {
	g := NewWithT(t)

	ctx := t.Context()
	cli, err := fakeclient.New(fakeclient.WithObjects(
		annotatedSecret("anything", applicationsNamespace),
	))
	g.Expect(err).ShouldNot(HaveOccurred())

	reconciler := &secretgenerator.SecretGeneratorReconciler{
		Client:               cli,
		ApplicationNamespace: "", // startup resolution failed
	}

	_, err = reconciler.Reconcile(ctx, ctrl.Request{
		NamespacedName: types.NamespacedName{Name: "anything", Namespace: applicationsNamespace},
	})
	g.Expect(err).ShouldNot(HaveOccurred())

	// nothing should have been created
	err = cli.Get(ctx, types.NamespacedName{Name: "anything-generated", Namespace: applicationsNamespace}, &corev1.Secret{})
	g.Expect(k8serr.IsNotFound(err)).Should(BeTrue())
}
