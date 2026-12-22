package gcloud

import (
	"github.com/spf13/cobra"

	ccmv1alpha1 "github.com/opendatahub-io/opendatahub-operator/v2/api/cloudmanager/gcloud/v1alpha1"
	"github.com/opendatahub-io/opendatahub-operator/v2/cmd/cloudmanager/app"
	gcloudctrl "github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/cloudmanager/gcloud"
)

// NewCmd returns the cobra command for the Google cloud manager.
func NewCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "gcloud",
		Short: "Run the gcloud cloud manager",
		Long:  "Start the cloud manager operator for Google Kubernetes Engine (GKE) clusters.",
		RunE: func(cmd *cobra.Command, _ []string) error {
			return app.Run(cmd, app.Provider{
				Name:             "gcloud",
				AddToScheme:      ccmv1alpha1.AddToScheme,
				LeaderElectionID: "gcloud.cloudmanager.opendatahub.io",
				NewReconciler:    gcloudctrl.NewReconciler,
			})
		},
	}

	return cmd
}
