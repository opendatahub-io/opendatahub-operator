package monitor_test

import (
	"context"
	"testing"

	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/monitor"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/utils/test/fakeclient"

	. "github.com/onsi/gomega"
)

func TestCheckCertificateReadiness_Validation(t *testing.T) {
	g := NewWithT(t)

	cli, err := fakeclient.New()
	g.Expect(err).NotTo(HaveOccurred())

	config := monitor.CertificateConfig{
		GVK:       schema.GroupVersionKind{Group: "cert-manager.io", Version: "v1", Kind: "Certificate"},
		Name:      "opendatahub-ca",
		Namespace: "cert-manager",
	}

	t.Run("empty GVK returns an error", func(t *testing.T) {
		g := NewWithT(t)
		emptyGVK := config
		emptyGVK.GVK = schema.GroupVersionKind{}
		_, err := monitor.CheckCertificateReadiness(context.Background(), cli, emptyGVK)
		g.Expect(err).To(HaveOccurred())
		g.Expect(err.Error()).To(ContainSubstring("GVK must not be empty"))
	})

	t.Run("empty name returns an error", func(t *testing.T) {
		g := NewWithT(t)
		emptyName := config
		emptyName.Name = ""
		_, err := monitor.CheckCertificateReadiness(context.Background(), cli, emptyName)
		g.Expect(err).To(HaveOccurred())
		g.Expect(err.Error()).To(ContainSubstring("Name must not be empty"))
	})

	t.Run("empty namespace returns an error", func(t *testing.T) {
		g := NewWithT(t)
		emptyNS := config
		emptyNS.Namespace = ""
		_, err := monitor.CheckCertificateReadiness(context.Background(), cli, emptyNS)
		g.Expect(err).To(HaveOccurred())
		g.Expect(err.Error()).To(ContainSubstring("Namespace must not be empty"))
	})
}
