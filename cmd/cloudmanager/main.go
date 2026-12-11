package main

import (
	"github.com/opendatahub-io/opendatahub-operator/v2/cmd/cloudmanager/app"
	"github.com/opendatahub-io/opendatahub-operator/v2/cmd/cloudmanager/aws"
	"github.com/opendatahub-io/opendatahub-operator/v2/cmd/cloudmanager/azure"
	"github.com/opendatahub-io/opendatahub-operator/v2/cmd/cloudmanager/coreweave"
	"github.com/opendatahub-io/opendatahub-operator/v2/cmd/cloudmanager/gcloud"
)

func main() {
	app.AddCommand(azure.NewCmd())
	app.AddCommand(coreweave.NewCmd())
	app.AddCommand(aws.NewCmd())
	app.AddCommand(gcloud.NewCmd())
	app.Execute()
}
