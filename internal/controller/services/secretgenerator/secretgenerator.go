package secretgenerator

import (
	"context"
	"fmt"
	"time"

	operatorv1 "github.com/openshift/api/operator/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	"github.com/opendatahub-io/opendatahub-operator/v2/api/common"
	dsciv1 "github.com/opendatahub-io/opendatahub-operator/v2/api/dscinitialization/v1"
	sr "github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/services/registry"
)

const (
	ServiceName = "secretgenerator"
)

//nolint:gochecknoinits
func init() {
	sr.Add(&serviceHandler{})
}

type serviceHandler struct {
}

func (h *serviceHandler) Init(_ common.Platform) error {
	return nil
}

func (h *serviceHandler) GetName() string {
	return ServiceName
}

func (h *serviceHandler) GetManagementState(_ common.Platform, _ *dsciv1.DSCInitialization) operatorv1.ManagementState {
	return operatorv1.Managed
}

func (h *serviceHandler) NewReconciler(ctx context.Context, mgr ctrl.Manager) error {
	// The manager cache is not started yet at this point, use an uncached
	// client for the one-shot startup migration.
	uncachedClient, err := client.New(mgr.GetConfig(), client.Options{Scheme: mgr.GetScheme()})
	if err != nil {
		return fmt.Errorf("could not create the %s setup client: %w", ServiceName, err)
	}

	// Resolve the application namespace once at controller setup, matching
	// when the manager cache resolves its Secret watch namespaces. Caching
	// it here ensures the controller gate never diverges from the informer.
	applicationNamespace, err := ResolveApplicationNamespace(ctx, uncachedClient)
	if err != nil {
		return fmt.Errorf("could not resolve the applications namespace: %w", err)
	}

	// OAuthClients created before ownership tracking shipped carry no label.
	// Stamp them at startup so the delete path can clean them up again.
	// Retry a few times before continuing: a permanent failure combined with
	// an annotated Secret deletion before the next restart would orphan that
	// client. Best effort: the operator still starts, the migration is
	// idempotent and re-runs on the next restart for any remaining Secrets.
	for migrationAttempt := range 3 {
		err = RelabelLegacyOAuthClients(ctx, uncachedClient)
		if err == nil {
			break
		}

		logf.FromContext(ctx).Error(err, "failed to relabel legacy OAuthClients")

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Duration(migrationAttempt+1) * 2 * time.Second):
		}
	}

	rec := &SecretGeneratorReconciler{
		Client:               mgr.GetClient(),
		ApplicationNamespace: applicationNamespace,
	}

	if err := rec.SetupWithManager(ctx, mgr); err != nil {
		return fmt.Errorf("could not create the %s controller: %w", ServiceName, err)
	}

	return nil
}
