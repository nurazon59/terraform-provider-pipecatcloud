package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestAgentCreateUpdateDelete(t *testing.T) {
	const name = "test-agent"
	const build = "123e4567-e89b-12d3-a456-426614174000"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Header.Get("Authorization") != "Bearer test-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch req.Method + " " + req.URL.Path {
		case "POST /v1/agents":
			var body struct {
				ServiceName string `json:"serviceName"`
				BuildID     string `json:"buildId"`
				AutoScaling struct {
					MinAgents *int `json:"minAgents"`
				} `json:"autoScaling"`
			}
			if err := json.NewDecoder(req.Body).Decode(&body); err != nil ||
				body.ServiceName != name || body.BuildID != build ||
				body.AutoScaling.MinAgents == nil || *body.AutoScaling.MinAgents != 0 {
				t.Error("create must select a cloud build and preserve explicit zero scaling")
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			fmt.Fprint(w, `{"desiredDeploymentId":"deployment-test"}`)
		case "POST /v1/agents/" + name:
			var body map[string]json.RawMessage
			if err := json.NewDecoder(req.Body).Decode(&body); err != nil ||
				string(body["secretSet"]) != "null" || string(body["forceRedeploy"]) != "true" ||
				body["buildId"] != nil || body["image"] != nil {
				t.Error("update must detach the Secret Set, force redeploy, and preserve the current image")
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			fmt.Fprint(w, `{"desiredDeploymentId":"deployment-test"}`)
		case "GET /v1/agents/" + name:
			fmt.Fprintf(w, `{
				"name":%q, "ready":true, "region":"us-west",
				"desiredDeploymentId":"deployment-test", "reconciledDeploymentId":"deployment-test",
				"autoScaling":{"minReplicas":0},
				"deployment":{"buildId":%q,"manifest":{"spec":{"envFromSecretNames":[]}}}
			}`, name, build)
		case "DELETE /v1/agents/" + name:
			w.WriteHeader(http.StatusNotFound)
		default:
			t.Errorf("unexpected request %s %s", req.Method, req.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer server.Close()

	ctx := context.Background()
	api := newAPIClient("test-key")
	api.baseURL = server.URL + "/v1"
	r := &agentResource{readAgent: api.readAgent, api: api}
	cfg := agentState{
		Name:       types.StringValue(name),
		BuildID:    types.StringValue(build),
		MinAgents:  types.Int64Value(0),
		SecretSets: types.SetNull(types.StringType),
	}
	created, diags := r.deploy(ctx, cfg, cfg, true, false)
	if diags.HasError() {
		t.Fatal(diags)
	}
	if created.BuildID.ValueString() != build || created.DeploymentID.ValueString() != "deployment-test" {
		t.Fatal("the Agent state did not reflect the ready cloud deployment")
	}
	cfg.BuildID = types.StringNull()
	cfg.SecretSets, diags = types.SetValueFrom(ctx, types.StringType, []string{})
	if diags.HasError() {
		t.Fatal(diags)
	}
	updated, diags := r.deploy(ctx, cfg, cfg, false, true)
	if diags.HasError() {
		t.Fatal(diags)
	}
	if !updated.SecretSets.Equal(cfg.SecretSets) {
		t.Fatal("the removed Secret Set is still in the Agent state")
	}
	var schema resource.SchemaResponse
	r.Schema(ctx, resource.SchemaRequest{}, &schema)
	state := tfsdk.State{Schema: schema.Schema}
	if diags := state.Set(ctx, &updated); diags.HasError() {
		t.Fatal(diags)
	}
	var deleted resource.DeleteResponse
	r.Delete(ctx, resource.DeleteRequest{State: state}, &deleted)
	if deleted.Diagnostics.HasError() {
		t.Fatal(deleted.Diagnostics)
	}
}
