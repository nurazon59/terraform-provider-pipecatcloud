package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestSecretSetSync(t *testing.T) {
	const (
		name       = "example-agent-runtime"
		secretPath = "/pcc/secrets/" + name
		sourceRef  = "projects/example-project/secrets/runtime-config/versions/"
	)
	valuesByVersion := map[string]string{
		"1": "{\n  \"sample_token\": \"fixture-value-one\"\n}\n",
		"2": "{\n  \"sample_token\": \"fixture-value-two\"\n}\n",
	}
	var (
		mu       sync.Mutex
		requests []string
		keys     []string
		value    string
		pending  bool
	)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		requests = append(requests, req.Method+" "+req.URL.Path)
		switch {
		case req.Method == http.MethodGet && strings.HasPrefix(req.URL.Path, "/gcp/"+sourceRef):
			version := strings.TrimSuffix(strings.TrimPrefix(req.URL.Path, "/gcp/"+sourceRef), ":access")
			secret, ok := valuesByVersion[version]
			if !ok {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			data := []byte(secret)
			fmt.Fprintf(w, `{"payload":{"data":%q,"dataCrc32c":"%d"}}`, base64.StdEncoding.EncodeToString(data), crc32.Checksum(data, crc32.MakeTable(crc32.Castagnoli)))
		case req.Method == http.MethodGet && req.URL.Path == secretPath:
			if len(keys) == 0 {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			secrets := make([]map[string]string, 0, len(keys))
			for _, key := range keys {
				secrets = append(secrets, map[string]string{"fieldName": key})
			}
			status := "ready"
			if pending {
				status = "pending"
				pending = false
			}
			json.NewEncoder(w).Encode(map[string]any{"region": "us-west", "status": status, "source": "managed", "secrets": secrets})
		case req.Method == http.MethodPut && req.URL.Path == secretPath:
			var request struct {
				Region  string        `json:"region"`
				Secrets []secretValue `json:"secrets"`
			}
			if err := json.NewDecoder(req.Body).Decode(&request); err != nil ||
				request.Region != "us-west" || len(request.Secrets) != 1 || request.Secrets[0].Key != "RUNTIME_CONFIG" ||
				req.Header.Get("Authorization") != "Bearer fake-pcc-api-key" {
				t.Errorf("unexpected Pipecat PUT request")
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if !slices.Contains(keys, "RUNTIME_CONFIG") {
				keys = append(keys, "RUNTIME_CONFIG")
			}
			value = request.Secrets[0].Value
			pending = true
			w.WriteHeader(http.StatusAccepted)
		case req.Method == http.MethodDelete && req.URL.Path == secretPath+"/OLD_KEY":
			keys = slices.DeleteFunc(keys, func(key string) bool { return key == "OLD_KEY" })
			w.WriteHeader(http.StatusNoContent)
		case req.Method == http.MethodDelete && req.URL.Path == secretPath:
			keys = nil
			w.WriteHeader(http.StatusOK)
		default:
			t.Errorf("unexpected request: %s %s", req.Method, req.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer server.Close()

	ctx := context.Background()
	api := newAPIClient("fake-pcc-api-key")
	api.baseURL = server.URL + "/pcc"
	r := &secretSetResource{
		api: api,
		openSource: func(context.Context) (*gcpSecretReader, error) {
			return &gcpSecretReader{baseURL: server.URL + "/gcp/", http: server.Client()}, nil
		},
	}
	var schema resource.SchemaResponse
	r.Schema(ctx, resource.SchemaRequest{}, &schema)
	makePlan := func(version string) tfsdk.Plan {
		t.Helper()
		refs, diags := types.MapValueFrom(ctx, types.StringType, map[string]string{"RUNTIME_CONFIG": sourceRef + version})
		if diags.HasError() {
			t.Fatal(diags)
		}
		plan := tfsdk.Plan{Schema: schema.Schema}
		diags = plan.Set(ctx, &secretSetState{
			Name:                 types.StringValue(name),
			Region:               types.StringValue("us-west"),
			SourceVersions:       refs,
			EnvironmentVariables: types.MapNull(types.StringType),
			KeyNames:             types.SetUnknown(types.StringType),
			Status:               types.StringUnknown(),
		})
		if diags.HasError() {
			t.Fatal(diags)
		}
		modified := resource.ModifyPlanResponse{Plan: plan}
		r.ModifyPlan(ctx, resource.ModifyPlanRequest{Plan: plan}, &modified)
		if modified.Diagnostics.HasError() {
			t.Fatal(modified.Diagnostics)
		}
		return modified.Plan
	}
	verifyState := func(version string, state tfsdk.State) {
		t.Helper()
		if strings.Contains(state.Raw.String(), "fixture-value-") || strings.Contains(state.Raw.String(), "fake-pcc-api-key") {
			t.Fatal("state contains a secret value")
		}
		var stored secretSetState
		if diags := state.Get(ctx, &stored); diags.HasError() {
			t.Fatal(diags)
		}
		if !stored.SourceVersions.Elements()["RUNTIME_CONFIG"].Equal(types.StringValue(sourceRef+version)) ||
			!stored.Status.Equal(types.StringValue("ready")) {
			t.Fatal("state did not retain the version reference and ready status")
		}
	}
	created := resource.CreateResponse{State: tfsdk.State{Schema: schema.Schema}}
	r.Create(ctx, resource.CreateRequest{Plan: makePlan("1")}, &created)
	if created.Diagnostics.HasError() {
		t.Fatal(created.Diagnostics)
	}
	verifyState("1", created.State)
	mu.Lock()
	if value != valuesByVersion["1"] {
		t.Error("initial payload did not preserve the secret bytes")
	}
	keys = append(keys, "OLD_KEY")
	mu.Unlock()

	updated := resource.UpdateResponse{State: created.State}
	r.Update(ctx, resource.UpdateRequest{Plan: makePlan("2"), State: created.State}, &updated)
	if updated.Diagnostics.HasError() {
		t.Fatal(updated.Diagnostics)
	}
	verifyState("2", updated.State)
	mu.Lock()
	if value != valuesByVersion["2"] || !slices.Equal(keys, []string{"RUNTIME_CONFIG"}) {
		t.Error("rotation did not publish the new value and remove the obsolete key")
	}
	before := len(requests)
	mu.Unlock()

	failed := resource.UpdateResponse{State: updated.State}
	r.Update(ctx, resource.UpdateRequest{Plan: makePlan("3"), State: updated.State}, &failed)
	if !failed.Diagnostics.HasError() {
		t.Fatal("expected failure when GCP rejects access")
	}
	mu.Lock()
	wroteWithoutValue := !slices.Equal(requests[before:], []string{"GET " + secretPath, "GET /gcp/" + sourceRef + "3:access"})
	mu.Unlock()
	if wroteWithoutValue {
		t.Error("sync wrote to Pipecat even though the source value was unavailable")
	}
	var deleted resource.DeleteResponse
	r.Delete(ctx, resource.DeleteRequest{State: updated.State}, &deleted)
	if deleted.Diagnostics.HasError() {
		t.Fatal(deleted.Diagnostics)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(keys) != 0 {
		t.Fatal("the managed Secret Set was not deleted")
	}
}
