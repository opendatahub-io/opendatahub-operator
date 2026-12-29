package precondition

import (
	"context"

	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/monitor"
	odhtypes "github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/types"
)

// CertificateConfig is an alias for [monitor.CertificateConfig].
type CertificateConfig = monitor.CertificateConfig

// MonitorCertificate creates a PreCondition backed by [monitor.CheckCertificateReadiness].
func MonitorCertificate(config CertificateConfig, opts ...Option) PreCondition {
	return newPreCondition(func(ctx context.Context, rr *odhtypes.ReconciliationRequest) (CheckResult, error) {
		return monitor.CheckCertificateReadiness(ctx, rr.Client, config)
	}, opts...)
}
