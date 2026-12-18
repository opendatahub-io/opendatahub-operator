package upgradeauth

import (
	serviceApi "github.com/opendatahub-io/opendatahub-operator/v2/api/services/v1alpha1"
	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/services/gateway"
)

// Platform-auth stack resource names, aliased from the operator's exported
// constants so the upgrade suite and the reconciler share a single source of
// truth. The kube-auth-proxy Deployment's container is named after the proxy
// itself (see the operator's kube-auth-proxy deployment templates), so
// gateway.KubeAuthProxyName pins both the Deployment and the container name.
const (
	// UpgradeAuthNamespace hosts the platform default-auth stack.
	UpgradeAuthNamespace = gateway.GatewayNamespace
	// UpgradeGatewayConfigName is the GatewayConfig singleton's name.
	UpgradeGatewayConfigName = serviceApi.GatewayConfigName
	// UpgradeDefaultGatewayName is the default Gateway's name.
	UpgradeDefaultGatewayName = gateway.DefaultGatewayName
	// UpgradeOAuthClientName is the platform OAuthClient's name.
	UpgradeOAuthClientName = gateway.AuthClientID
	// UpgradeCredentialsSecretName is the kube-auth-proxy credentials Secret's name.
	UpgradeCredentialsSecretName = gateway.KubeAuthProxySecretsName
	// UpgradeAuthProxyName is the kube-auth-proxy Deployment (and container) name.
	UpgradeAuthProxyName = gateway.KubeAuthProxyName
)

// UpgradeCredentialsSecretKeys are the credentials Secret's expected keys.
var UpgradeCredentialsSecretKeys = []string{
	gateway.EnvClientID,
	gateway.EnvClientSecret,
	gateway.EnvCookieSecret,
}
