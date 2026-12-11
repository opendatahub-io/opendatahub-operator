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

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/services/secretgenerator"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/metadata/labels"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/utils/test/fakeclient"

	. "github.com/onsi/gomega"
)

// TestResolveApplicationNamespace covers the resolver branches that the
// external reconcile tests cannot reach because the function is unexported
// and the platform release is not mockable in the external test package.
// With an empty cluster release in tests, the resolver takes the community
// ODH path, returning "opendatahub" when no namespace is labeled.
func TestResolveApplicationNamespace(t *testing.T) {
	ctx := t.Context()

	labeledNS := func(name string) *corev1.Namespace {
		return &corev1.Namespace{
			ObjectMeta: metav1.ObjectMeta{
				Name:   name,
				Labels: map[string]string{labels.CustomizedAppNamespace: labels.True},
			},
		}
	}

	t.Run("one labeled namespace returns that namespace", func(t *testing.T) {
		g := NewWithT(t)
		cli, err := fakeclient.New(fakeclient.WithObjects(labeledNS("custom-app-ns")))
		g.Expect(err).ShouldNot(HaveOccurred())

		ns, err := secretgenerator.ResolveApplicationNamespace(ctx, cli)
		g.Expect(err).ShouldNot(HaveOccurred())
		g.Expect(ns).Should(Equal("custom-app-ns"))
	})

	t.Run("zero labeled namespaces returns the community default", func(t *testing.T) {
		g := NewWithT(t)
		cli, err := fakeclient.New()
		g.Expect(err).ShouldNot(HaveOccurred())

		ns, err := secretgenerator.ResolveApplicationNamespace(ctx, cli)
		g.Expect(err).ShouldNot(HaveOccurred())
		g.Expect(ns).Should(Equal("opendatahub"))
	})

	t.Run("two labeled namespaces returns empty string, the gate fails closed", func(t *testing.T) {
		g := NewWithT(t)
		cli, err := fakeclient.New(fakeclient.WithObjects(
			labeledNS("ns-a"), labeledNS("ns-b"),
		))
		g.Expect(err).ShouldNot(HaveOccurred())

		ns, err := secretgenerator.ResolveApplicationNamespace(ctx, cli)
		g.Expect(err).ShouldNot(HaveOccurred())
		g.Expect(ns).Should(Equal(""))
	})
}
