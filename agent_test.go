package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

func TestImportReadsCloudBuildAgent(t *testing.T) {
	const name = "test-agent"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/v1/agents/"+name || r.Header.Get("Authorization") != "Bearer test-key" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		fmt.Fprint(w, `{
			"name": "test-agent",
			"region": "us-west",
			"agentProfile": "agent-1x",
			"autoScaling": {"minReplicas": 0},
			"krispViva": {"audioFilter": "pro"},
			"desiredDeploymentId": "desired-deployment",
			"deployment": {
				"id": "previous-deployment",
				"buildId": "cloud-build",
				"manifest": {"spec": {
					"autoScaling": {"minReplicas": 1, "maxReplicas": 30},
					"envFromSecretNames": ["test-secret-set"]
				}}
			}
		}`)
	}))
	defer server.Close()

	ctx := context.Background()
	client := newAPIClient("test-key")
	client.baseURL = server.URL + "/v1"
	agent := &agentResource{readAgent: client.readAgent}
	var schema resource.SchemaResponse
	agent.Schema(ctx, resource.SchemaRequest{}, &schema)
	imported := resource.ImportStateResponse{State: tfsdk.State{
		Schema: schema.Schema,
		Raw:    tftypes.NewValue(schema.Schema.Type().TerraformType(ctx), nil),
	}}
	agent.ImportState(ctx, resource.ImportStateRequest{ID: name}, &imported)
	if imported.Diagnostics.HasError() {
		t.Fatalf("import failed: %v", imported.Diagnostics)
	}
	refreshed := resource.ReadResponse{State: imported.State}
	agent.Read(ctx, resource.ReadRequest{State: imported.State}, &refreshed)
	if refreshed.Diagnostics.HasError() {
		t.Fatalf("refresh failed: %v", refreshed.Diagnostics)
	}

	var state agentState
	if diags := refreshed.State.Get(ctx, &state); diags.HasError() {
		t.Fatalf("read state: %v", diags)
	}
	if !state.MinAgents.Equal(types.Int64Value(0)) || !state.MaxAgents.Equal(types.Int64Value(30)) {
		t.Errorf("scaling values: min=%s max=%s", state.MinAgents, state.MaxAgents)
	}
	if !state.Image.IsNull() || state.BuildID.ValueString() != "cloud-build" || state.DeploymentID.ValueString() != "desired-deployment" {
		t.Errorf("deployment values: image=%s build=%s deployment=%s", state.Image, state.BuildID, state.DeploymentID)
	}
	if elems := state.SecretSets.Elements(); len(elems) != 1 || !elems[0].Equal(types.StringValue("test-secret-set")) {
		t.Errorf("secret sets: %s", state.SecretSets)
	}
}
