package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/action"
	"github.com/hashicorp/terraform-plugin-framework/action/schema"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

type cloudAPICall struct{}

type cloudAPICallConfig struct {
	Operation                  types.String `tfsdk:"operation"`
	PathParameters             types.Map    `tfsdk:"path_parameters"`
	QueryParameters            types.Map    `tfsdk:"query_parameters"`
	BodyEnvironmentVariable    types.String `tfsdk:"body_environment_variable"`
	HeadersEnvironmentVariable types.String `tfsdk:"headers_environment_variable"`
	ContentType                types.String `tfsdk:"content_type"`
}

func (a *cloudAPICall) Metadata(_ context.Context, req action.MetadataRequest, resp *action.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_api_call"
}

func (a *cloudAPICall) Schema(_ context.Context, _ action.SchemaRequest, resp *action.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Explicitly invokes a documented Pipecat Cloud API operation. The response body is not persisted or printed.",
		Attributes: map[string]schema.Attribute{
			"operation":                    schema.StringAttribute{Required: true},
			"path_parameters":              schema.MapAttribute{Optional: true, ElementType: types.StringType},
			"query_parameters":             schema.MapAttribute{Optional: true, ElementType: types.StringType},
			"body_environment_variable":    schema.StringAttribute{Optional: true},
			"headers_environment_variable": schema.StringAttribute{Optional: true},
			"content_type":                 schema.StringAttribute{Optional: true},
		},
	}
}

func (a *cloudAPICall) ValidateConfig(ctx context.Context, req action.ValidateConfigRequest, resp *action.ValidateConfigResponse) {
	var config cloudAPICallConfig
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() || config.Operation.IsUnknown() {
		return
	}
	if _, exists := apiOperations[config.Operation.ValueString()]; !exists {
		resp.Diagnostics.AddError("Unknown Pipecat Cloud API operation", "Use the provider binary's api list command for supported operations.")
		return
	}
	if !config.PathParameters.IsUnknown() && !config.QueryParameters.IsUnknown() {
		for _, params := range []types.Map{config.PathParameters, config.QueryParameters} {
			for _, value := range params.Elements() {
				if value.IsUnknown() {
					return
				}
			}
		}
		_, _, diags := config.request(ctx)
		resp.Diagnostics.Append(diags...)
	}
}

func (a *cloudAPICall) Invoke(ctx context.Context, req action.InvokeRequest, resp *action.InvokeResponse) {
	var config cloudAPICallConfig
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	op, target, diags := config.request(ctx)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	client, err := op.client()
	if err != nil {
		resp.Diagnostics.AddError("Pipecat Cloud authentication is required", err.Error())
		return
	}
	var body io.Reader
	if variable := config.BodyEnvironmentVariable.ValueString(); variable != "" {
		value, present := os.LookupEnv(variable)
		if !present {
			resp.Diagnostics.AddError("Missing Pipecat Cloud request body", fmt.Sprintf("Environment variable %s is not set.", variable))
			return
		}
		body = strings.NewReader(value)
	}
	headers, err := requestHeaders(config.HeadersEnvironmentVariable.ValueString())
	if err == nil {
		err = client.runOperation(ctx, op, target, body, config.ContentType.ValueString(), headers, io.Discard)
	}
	if err != nil {
		resp.Diagnostics.AddError("Pipecat Cloud API operation failed", err.Error())
		return
	}
	resp.SendProgress(action.InvokeProgressEvent{Message: "Pipecat Cloud completed " + config.Operation.ValueString() + "."})
}

func (config cloudAPICallConfig) request(ctx context.Context) (apiOperation, string, diag.Diagnostics) {
	var diags diag.Diagnostics
	op, found := apiOperations[config.Operation.ValueString()]
	if !found {
		diags.AddError("Unknown Pipecat Cloud API operation", "Use the provider binary's api list command for supported operations.")
		return op, "", diags
	}
	var parameters, query map[string]string
	diags.Append(config.PathParameters.ElementsAs(ctx, &parameters, false)...)
	diags.Append(config.QueryParameters.ElementsAs(ctx, &query, false)...)
	if diags.HasError() {
		return op, "", diags
	}
	target, err := op.target(parameters, query)
	if err != nil {
		diags.AddError("Invalid Pipecat Cloud API parameters", err.Error())
	}
	return op, target, diags
}
