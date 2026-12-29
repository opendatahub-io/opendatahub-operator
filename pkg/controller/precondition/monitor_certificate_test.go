//nolint:testpackage
package precondition

import (
	"testing"

	"github.com/opendatahub-io/opendatahub-operator/v2/api/common"
	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/status"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster/gvk"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/monitor"

	. "github.com/onsi/gomega"
)

func TestMonitorCertificate_Defaults(t *testing.T) {
	g := NewWithT(t)

	pc := MonitorCertificate(monitor.CertificateConfig{
		GVK:  gvk.CertManagerCertificate,
		Name: "opendatahub-ca",
	})

	g.Expect(pc.check).NotTo(BeNil())
	g.Expect(pc.conditionType).To(Equal(status.ConditionDependenciesAvailable))
	g.Expect(pc.severity).To(Equal(common.ConditionSeverityError))
	g.Expect(pc.stopReconciliation).To(BeFalse())
}
