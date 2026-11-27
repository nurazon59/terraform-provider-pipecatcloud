package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"slices"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/action"
	"github.com/hashicorp/terraform-plugin-framework/action/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var cloudCLIGroups = []string{
	"agent", "auth", "build", "deploy", "docker", "github",
	"organizations", "project", "regions", "secrets", "spend-limit",
}

func cloudCLICommand(ctx context.Context, args []string, actionMode bool) (*exec.Cmd, error) {
	if len(args) == 0 {
		return nil, errors.New("specify a Pipecat Cloud CLI command, or use cloud --help")
	}
	if !slices.Contains(cloudCLIGroups, args[0]) && !(len(args) == 1 && args[0] == "--help") {
		return nil, errors.New("unknown Pipecat Cloud CLI command group")
	}
	if actionMode && args[0] == "auth" {
		return nil, errors.New("authentication commands require a terminal; use the cloud subcommand")
	}
	executable := os.Getenv("PCC_CLI_PATH")
	if executable == "" {
		executable = "pipecat"
	}
	prefix := []string{"cloud"}
	if actionMode {
		prefix = append(prefix, "--output", "json")
	}
	return exec.CommandContext(ctx, executable, append(prefix, args...)...), nil
}

type cloudCLICall struct{}

type cloudCLICallConfig struct {
	Command                      types.List   `tfsdk:"command"`
	ArgumentsEnvironmentVariable types.String `tfsdk:"arguments_environment_variable"`
}

func (a *cloudCLICall) Metadata(_ context.Context, req action.MetadataRequest, resp *action.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_cli_call"
}

func (a *cloudCLICall) Schema(_ context.Context, _ action.SchemaRequest, resp *action.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Runs a noninteractive command through the official authenticated Pipecat Cloud CLI.",
		Attributes: map[string]schema.Attribute{
			"command":                        schema.ListAttribute{Required: true, ElementType: types.StringType},
			"arguments_environment_variable": schema.StringAttribute{Optional: true},
		},
	}
}

func (a *cloudCLICall) Invoke(ctx context.Context, req action.InvokeRequest, resp *action.InvokeResponse) {
	var config cloudCLICallConfig
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var command []string
	resp.Diagnostics.Append(config.Command.ElementsAs(ctx, &command, false)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if len(command) == 0 {
		resp.Diagnostics.AddError("Missing Pipecat Cloud CLI command", "Specify the command group and subcommands to call.")
		return
	}
	if variable := config.ArgumentsEnvironmentVariable.ValueString(); variable != "" {
		raw, exists := os.LookupEnv(variable)
		var args []string
		if !exists || json.Unmarshal([]byte(raw), &args) != nil {
			resp.Diagnostics.AddError("Invalid Pipecat Cloud CLI arguments", "Supply the arguments as a JSON array of strings in the named environment variable.")
			return
		}
		command = append(command, args...)
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	cmd, err := cloudCLICommand(ctx, command, true)
	if err != nil {
		resp.Diagnostics.AddError("Invalid Pipecat Cloud CLI command", err.Error())
		return
	}
	if err := cmd.Run(); err != nil {
		resp.Diagnostics.AddError("Pipecat Cloud CLI command failed", "Check the CLI version, active login, organization, and noninteractive options. Use the cloud subcommand for commands that require interaction or return a value.")
		return
	}
	resp.SendProgress(action.InvokeProgressEvent{Message: "Pipecat Cloud CLI command completed."})
}
