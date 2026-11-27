package main

import (
	"context"
	"log"
	"os"

	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/providerserver"
)

const providerAddress = "registry.terraform.io/nurazon59/pipecatcloud"

func main() {
	if len(os.Args) > 1 && os.Args[1] == "api" {
		if err := runAPICommand(context.Background(), os.Args[2:], os.Stdin, os.Stdout, os.Stderr); err != nil {
			log.Fatal(err)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "cloud" {
		cmd, err := cloudCLICommand(context.Background(), os.Args[2:], false)
		if err == nil {
			cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
			err = cmd.Run()
		}
		if err != nil {
			log.Fatal(err)
		}
		return
	}
	err := providerserver.Serve(context.Background(), func() provider.Provider {
		return &cloudProvider{}
	}, providerserver.ServeOpts{Address: providerAddress})
	if err != nil {
		log.Fatal(err)
	}
}
