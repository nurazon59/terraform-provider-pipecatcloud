package main

import (
	"context"
	"os"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/action"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/resource"
)

type cloudProvider struct{}

type cloudClients struct {
	readAgent agentReader
	api       *apiClient
}

func (p *cloudProvider) Metadata(_ context.Context, _ provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = "pipecatcloud"
}

func (p *cloudProvider) Schema(context.Context, provider.SchemaRequest, *provider.SchemaResponse) {}

func (p *cloudProvider) Configure(_ context.Context, _ provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	var clients cloudClients
	if key := strings.TrimSpace(os.Getenv("PCC_API_KEY")); key != "" {
		clients.api = newAPIClient(key)
		clients.readAgent = clients.api.readAgent
	} else if command := os.Getenv("PCC_CLI_PATH"); command != "" {
		clients.readAgent = cliClient{command: command}.readAgent
	}
	resp.ResourceData = clients
}

func (p *cloudProvider) Resources(context.Context) []func() resource.Resource {
	return []func() resource.Resource{
		func() resource.Resource { return &agentResource{} },
		func() resource.Resource { return &secretSetResource{openSource: newGCPSecretReader} },
	}
}

func (p *cloudProvider) DataSources(context.Context) []func() datasource.DataSource {
	return nil
}

func (p *cloudProvider) Actions(context.Context) []func() action.Action {
	return []func() action.Action{
		func() action.Action { return &cloudAPICall{} },
		func() action.Action { return &cloudCLICall{} },
	}
}
