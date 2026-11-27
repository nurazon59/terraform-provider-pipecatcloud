package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var agentNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,52}[a-z0-9]$`)

func (r *agentResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() || !req.Config.Raw.IsFullyKnown() {
		return
	}
	var config, plan, prior agentState
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	create := req.State.Raw.IsNull()
	if !create {
		resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
		create = !plan.Name.Equal(prior.Name) || (!plan.Region.IsUnknown() && !plan.Region.Equal(prior.Region))
	}
	if resp.Diagnostics.HasError() {
		return
	}
	if _, err := agentPayload(ctx, config, plan, create, false); err != nil {
		resp.Diagnostics.AddError("Invalid Agent deployment configuration", err.Error())
	}
}

func (r *agentResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan, config agentState
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	next, diags := r.deploy(ctx, config, plan, true, false)
	resp.Diagnostics.Append(diags...)
	if !resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(resp.State.Set(ctx, &next)...)
	}
}

func (r *agentResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, config, prior agentState
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	if resp.Diagnostics.HasError() {
		return
	}
	force := !plan.RolloutRevision.IsNull() && !plan.RolloutRevision.Equal(prior.RolloutRevision)
	next, diags := r.deploy(ctx, config, plan, false, force)
	resp.Diagnostics.Append(diags...)
	if !resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(resp.State.Set(ctx, &next)...)
	}
}

func (r *agentResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state agentState
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if r.api == nil {
		resp.Diagnostics.AddError("Pipecat Cloud API key required", "Set PCC_API_KEY to delete an Agent.")
		return
	}
	err := r.api.requestJSON(ctx, http.MethodDelete, "/agents/"+url.PathEscape(state.Name.ValueString()), nil, nil)
	if err != nil && !errors.Is(err, apiStatusError{http.StatusNotFound, http.MethodDelete}) {
		resp.Diagnostics.AddError("Could not delete Pipecat Cloud Agent", err.Error())
	}
}

func (r *agentResource) deploy(ctx context.Context, config, plan agentState, create, force bool) (agentState, diag.Diagnostics) {
	var diags diag.Diagnostics
	if r.api == nil {
		diags.AddError("Pipecat Cloud API key required", "Set PCC_API_KEY to create or update an Agent.")
		return plan, diags
	}
	payload, err := agentPayload(ctx, config, plan, create, force)
	if err != nil {
		diags.AddError("Invalid Agent deployment configuration", err.Error())
		return plan, diags
	}
	name := plan.Name.ValueString()
	target := "/agents"
	if !create {
		target += "/" + url.PathEscape(name)
	}
	var response agentDetails
	if err := r.api.requestJSON(ctx, http.MethodPost, target, payload, &response); err != nil {
		diags.AddError("Could not deploy Pipecat Cloud Agent", err.Error())
		return plan, diags
	}
	deploymentID := agentDeploymentID(response)
	if deploymentID == "" {
		diags.AddError("Pipecat Cloud returned no deployment ID", "Inspect the target Agent before retrying the deployment.")
		return plan, diags
	}
	result, err := r.api.waitForAgent(ctx, name, deploymentID)
	if err != nil {
		diags.AddError("Pipecat Cloud Agent deployment did not finish", err.Error())
		return plan, diags
	}
	return readAgentState(ctx, plan, result)
}

func agentPayload(ctx context.Context, config, plan agentState, create, force bool) (map[string]any, error) {
	name := plan.Name.ValueString()
	if !agentNamePattern.MatchString(name) {
		return nil, errors.New("use an Agent name of 2 to 54 characters containing only lowercase letters, digits and interior hyphens")
	}
	payload := map[string]any{}
	image, build := config.Image.ValueString(), config.BuildID.ValueString()
	if (image != "" && build != "") || (create && image == "" && build == "") {
		return nil, errors.New("provide exactly one image or build_id when creating an Agent, and at most one when updating it")
	}
	if image != "" {
		payload["image"] = image
	}
	if build != "" {
		payload["buildId"] = build
	}
	if create {
		payload["serviceName"] = name
		if value := config.Region.ValueString(); value != "" {
			payload["region"] = value
		}
	}
	if value := config.Architecture.ValueString(); value != "" {
		if value != "arm64" && value != "amd64" {
			return nil, errors.New("architecture must be arm64 or amd64")
		}
		payload["architecture"] = value
	}
	if !config.SecretSets.IsNull() {
		var names []string
		if diags := config.SecretSets.ElementsAs(ctx, &names, false); diags.HasError() || len(names) > 1 {
			return nil, errors.New("Pipecat Cloud accepts zero or one Secret Set per deployment")
		}
		payload["secretSet"] = nil
		if len(names) == 1 {
			if names[0] == "" {
				return nil, errors.New("Secret Set name cannot be empty")
			}
			payload["secretSet"] = names[0]
		}
	}
	if !config.ImagePullSecretSet.IsNull() {
		payload["imagePullSecretSet"] = nullableRequestString(config.ImagePullSecretSet)
	}
	if !config.KrispAudioFilter.IsNull() {
		switch config.KrispAudioFilter.ValueString() {
		case "", "tel", "pro":
			payload["krispViva"] = map[string]any{"audioFilter": nullableRequestString(config.KrispAudioFilter)}
		default:
			return nil, errors.New("krisp_audio_filter must be tel, pro, or an empty string to disable it")
		}
	}
	scale := map[string]int64{}
	for key, value := range map[string]types.Int64{"minAgents": config.MinAgents, "maxAgents": config.MaxAgents} {
		if !value.IsNull() {
			if value.ValueInt64() < 0 {
				return nil, errors.New("scaling limits cannot be negative")
			}
			scale[key] = value.ValueInt64()
		}
	}
	if len(scale) > 0 {
		if !plan.MinAgents.IsUnknown() && !plan.MaxAgents.IsUnknown() && !plan.MaxAgents.IsNull() && plan.MinAgents.ValueInt64() > plan.MaxAgents.ValueInt64() {
			return nil, errors.New("min_agents cannot exceed max_agents")
		}
		payload["autoScaling"] = scale
	}
	if !config.MaxSessionDurationSeconds.IsNull() {
		seconds := config.MaxSessionDurationSeconds.ValueInt64()
		if seconds < 60 || seconds > 14400 {
			return nil, errors.New("max_session_duration_seconds must be between 60 and 14400")
		}
		payload["maxSessionDuration"] = seconds
	}
	profile, cpu, memory := config.Profile.ValueString(), config.CPU.ValueString(), config.Memory.ValueString()
	if cpu != "" || memory != "" {
		if cpu == "" || memory == "" || profile != "" {
			return nil, errors.New("configure both cpu and memory for explicit resources without a profile")
		}
		payload["resources"] = map[string]string{"cpu": cpu, "memory": memory}
	}
	if profile != "" {
		payload["agentProfile"] = profile
	}
	if force {
		payload["forceRedeploy"] = true
	}
	return payload, nil
}

func nullableRequestString(value types.String) any {
	if value.ValueString() == "" {
		return nil
	}
	return value.ValueString()
}

func agentDeploymentID(agent agentDetails) string {
	if agent.DesiredDeploymentID != nil {
		return *agent.DesiredDeploymentID
	}
	if agent.Deployment.ID != nil {
		return *agent.Deployment.ID
	}
	return ""
}

func (c *apiClient) waitForAgent(ctx context.Context, name, deploymentID string) (agentDetails, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	for {
		agent, err := c.readAgent(ctx, name)
		if err != nil && !errors.Is(err, errAgentNotFound) {
			return agent, err
		}
		if agentDeploymentID(agent) == deploymentID {
			if agent.CurrentRevision.Phase == "Failed" {
				return agent, fmt.Errorf("deployment %s failed", deploymentID)
			}
			if agent.Ready && (agent.ReconciledDeploymentID == nil || *agent.ReconciledDeploymentID == deploymentID) {
				return agent, nil
			}
		}
		select {
		case <-ctx.Done():
			return agent, fmt.Errorf("timed out waiting for deployment %s", deploymentID)
		case <-ticker.C:
		}
	}
}
