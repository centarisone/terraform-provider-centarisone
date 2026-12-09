package main

import (
	"context"
	"log"

	"github.com/centarisone/terraform-provider-centarisone/internal/provider"
	"github.com/hashicorp/terraform-plugin-framework/providerserver"
)

var version = "dev"

func main() {
	err := providerserver.Serve(context.Background(), provider.New(version), providerserver.ServeOpts{
		Address: "registry.terraform.io/centarisone/centarisone",
	})
	if err != nil {
		log.Fatal(err)
	}
}
