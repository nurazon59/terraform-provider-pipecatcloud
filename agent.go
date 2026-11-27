package main

import (
	"context"
	"errors"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var (
	_ resource.Resource                = (*agentResource)(nil)
	_ resource.ResourceWithConfigure   = (*agentResource)(nil)
	_ resource.ResourceWithImportState = (*agentResource)(nil)
)

type agentResource struct {
	readAgent agentReader
	api       *apiClient
}

type agentState struct {
	Name                      types.String `tfsdk:"name"`
	Region                    types.String `tfsdk:"region"`
	Profile                   types.String `tfsdk:"profile"`
	MinAgents                 types.Int64  `tfsdk:"min_agents"`
	MaxAgents                 types.Int64  `tfsdk:"max_agents"`
	KrispAudioFilter          types.String `tfsdk:"krisp_audio_filter"`
	SecretSets                types.Set    `tfsdk:"secret_sets"`
	ImagePullSecretSet        types.String `tfsdk:"image_pull_secret_set"`
	MaxSessionDurationSeconds types.Int64  `tfsdk:"max_session_duration_seconds"`
	Image                     types.String `tfsdk:"image"`
	BuildID                   types.String `tfsdk:"build_id"`
	DeploymentID              types.String `tfsdk:"deployment_id"`
	Architecture              types.String `tfsdk:"architecture"`
	CPU                       types.String `tfsdk:"cpu"`
	Memory                    types.String `tfsdk:"memory"`
	RolloutRevision           types.String `tfsdk:"rollout_revision"`
}

func (r *agentResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_agent"
}

func (r *agentResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	observedString := schema.StringAttribute{
		Optional:      true,
		Computed:      true,
		PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
	}
	observedInt := schema.Int64Attribute{
		Optional:      true,
		Computed:      true,
		PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
	}
	region := observedString
	region.PlanModifiers = []planmodifier.String{
		stringplanmodifier.UseStateForUnknown(),
		stringplanmodifier.RequiresReplace(),
	}
	changedWithDeployment := schema.StringAttribute{Optional: true, Computed: true}

	resp.Schema = schema.Schema{
		Description: "A Pipecat Cloud agent and its desired deployment.",
		Attributes: map[string]schema.Attribute{
			"name": schema.StringAttribute{
				Required:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"region":             region,
			"profile":            observedString,
			"min_agents":         observedInt,
			"max_agents":         observedInt,
			"krisp_audio_filter": observedString,
			"secret_sets": schema.SetAttribute{
				ElementType:   types.StringType,
				Optional:      true,
				Computed:      true,
				PlanModifiers: []planmodifier.Set{setplanmodifier.UseStateForUnknown()},
			},
			"image_pull_secret_set":        observedString,
			"max_session_duration_seconds": observedInt,
			"image":                        changedWithDeployment,
			"build_id":                     changedWithDeployment,
			"deployment_id":                schema.StringAttribute{Computed: true},
			"architecture":                 changedWithDeployment,
			"cpu":                          changedWithDeployment,
			"memory":                       changedWithDeployment,
			"rollout_revision":             schema.StringAttribute{Optional: true},
		},
	}
}

func (r *agentResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	clients, ok := req.ProviderData.(cloudClients)
	if !ok {
		resp.Diagnostics.AddError("Unexpected provider configuration", "The Pipecat Cloud agent reader could not be configured.")
		return
	}
	r.readAgent = clients.readAgent
	r.api = clients.api
}

func (r *agentResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if strings.TrimSpace(req.ID) == "" {
		resp.Diagnostics.AddError("Missing agent name", "Use the Pipecat Cloud agent name as the import ID.")
		return
	}
	resource.ImportStatePassthroughID(ctx, path.Root("name"), req, resp)
}

func (r *agentResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state agentState
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if r.readAgent == nil {
		resp.Diagnostics.AddError("Pipecat Cloud authentication is required", "Set PCC_API_KEY or set PCC_CLI_PATH to a Pipecat CLI executable with an active login.")
		return
	}
	name := state.Name.ValueString()
	agent, err := r.readAgent(ctx, name)
	if errors.Is(err, errAgentNotFound) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Could not read Pipecat Cloud agent", err.Error())
		return
	}
	next, diags := readAgentState(ctx, state, agent)
	resp.Diagnostics.Append(diags...)
	if !resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(resp.State.Set(ctx, &next)...)
	}
}

func readAgentState(ctx context.Context, state agentState, agent agentDetails) (agentState, diag.Diagnostics) {
	var diags diag.Diagnostics
	if agent.Name != state.Name.ValueString() {
		diags.AddError("Unexpected Pipecat Cloud agent response", "The response did not identify the requested agent.")
		return state, diags
	}
	state.Region = types.StringPointerValue(agent.Region)
	state.Profile = types.StringPointerValue(agent.AgentProfile)
	state.KrispAudioFilter = nullableAgentSetting(state.KrispAudioFilter, agent.KrispViva.AudioFilter)
	state.BuildID = types.StringPointerValue(agent.Deployment.BuildID)
	state.DeploymentID = types.StringPointerValue(agent.DesiredDeploymentID)
	if state.DeploymentID.IsNull() {
		state.DeploymentID = types.StringPointerValue(agent.Deployment.ID)
	}
	state.SecretSets = types.SetNull(types.StringType)
	imagePullSecret := state.ImagePullSecretSet
	state.ImagePullSecretSet = nullableAgentSetting(imagePullSecret, nil)
	state.MaxSessionDurationSeconds = types.Int64Null()
	state.Image = types.StringNull()
	state.Architecture = types.StringNull()
	state.CPU = types.StringNull()
	state.Memory = types.StringNull()
	scale := agent.AutoScaling
	if spec := agent.Deployment.Manifest.Spec; spec != nil {
		secretSets := spec.EnvFromSecretNames
		if secretSets == nil {
			secretSets = []string{}
		}
		sets, conversionDiags := types.SetValueFrom(ctx, types.StringType, secretSets)
		diags.Append(conversionDiags...)
		state.SecretSets = sets
		state.ImagePullSecretSet = nullableAgentSetting(imagePullSecret, spec.ImagePullSecretName)
		state.MaxSessionDurationSeconds = types.Int64PointerValue(spec.MaxSessionDurationSeconds)
		state.Image = types.StringPointerValue(spec.Image)
		switch {
		case spec.Architecture != "":
			state.Architecture = types.StringValue(spec.Architecture)
		case spec.DailyNodeType == "arm":
			state.Architecture = types.StringValue("arm64")
		case spec.DailyNodeType == "amd":
			state.Architecture = types.StringValue("amd64")
		}
		state.CPU = types.StringPointerValue(spec.Resources.CPU)
		state.Memory = types.StringPointerValue(spec.Resources.Memory)
		if scale.MinReplicas == nil {
			scale.MinReplicas = spec.AutoScaling.MinReplicas
		}
		if scale.MaxReplicas == nil {
			scale.MaxReplicas = spec.AutoScaling.MaxReplicas
		}
	}
	state.MinAgents = types.Int64PointerValue(scale.MinReplicas)
	state.MaxAgents = types.Int64PointerValue(scale.MaxReplicas)
	return state, diags
}

func nullableAgentSetting(prior types.String, current *string) types.String {
	if current == nil && prior.Equal(types.StringValue("")) {
		return prior
	}
	return types.StringPointerValue(current)
}
