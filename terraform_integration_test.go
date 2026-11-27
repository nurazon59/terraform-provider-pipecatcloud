package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-framework/resource"
)

const probeToken = "mock-only-auth-token"
const probeEndpointVariable = "PIPECATCLOUD_TEST_ENDPOINT"

type probeProvider struct {
	cloudProvider
	endpoint string
}

func (p *probeProvider) Configure(_ context.Context, _ provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	api := newAPIClient(probeToken)
	api.baseURL = p.endpoint + "/v1"
	resp.ResourceData = cloudClients{api: api, readAgent: api.readAgent}
}

func (p *probeProvider) Resources(context.Context) []func() resource.Resource {
	return []func() resource.Resource{
		func() resource.Resource { return &agentResource{} },
		func() resource.Resource {
			return &secretSetResource{
				openSource: func(context.Context) (*gcpSecretReader, error) {
					return &gcpSecretReader{baseURL: p.endpoint + "/gcp/", http: http.DefaultClient}, nil
				},
			}
		},
	}
}

func TestMain(m *testing.M) {
	if endpoint := os.Getenv(probeEndpointVariable); endpoint != "" {
		if err := providerserver.Serve(context.Background(), func() provider.Provider {
			return &probeProvider{endpoint: endpoint}
		}, providerserver.ServeOpts{Address: providerAddress}); err != nil {
			log.Fatal(err)
		}
		return
	}
	os.Exit(m.Run())
}

func TestTerraformLifecycle(t *testing.T) {
	if os.Getenv("PIPECATCLOUD_TERRAFORM_TEST") != "1" {
		t.Skip("set PIPECATCLOUD_TERRAFORM_TEST=1 to run Terraform integration tests")
	}
	const agentName = "offline-agent"
	const setName = "offline-secret-set"
	var mu sync.Mutex
	var secret string
	var agent map[string]any
	var revision int
	var writes []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		path := req.URL.Path
		if strings.HasPrefix(path, "/gcp/") {
			version := strings.TrimSuffix(filepath.Base(path), ":access")
			if version != "1" && version != "2" {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			payload := []byte("fixture-secret-version-" + version)
			fmt.Fprintf(w, `{"payload":{"data":%q,"dataCrc32c":"%d"}}`, base64.StdEncoding.EncodeToString(payload), crc32.Checksum(payload, crc32.MakeTable(crc32.Castagnoli)))
			return
		}
		if req.Header.Get("Authorization") != "Bearer "+probeToken {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if req.Method != http.MethodGet {
			writes = append(writes, req.Method+" "+path)
		}
		switch req.Method + " " + path {
		case "GET /v1/secrets/" + setName:
			if secret == "" {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			fmt.Fprint(w, `{"region":"us-west","status":"ready","source":"managed","secrets":[{"fieldName":"TOKEN"}]}`)
		case "PUT /v1/secrets/" + setName:
			var body struct {
				Secrets []secretValue `json:"secrets"`
			}
			if err := json.NewDecoder(req.Body).Decode(&body); err != nil || len(body.Secrets) != 1 || body.Secrets[0].Key != "TOKEN" {
				t.Error("unexpected Secret Set request")
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			secret = body.Secrets[0].Value
			w.WriteHeader(http.StatusAccepted)
		case "DELETE /v1/secrets/" + setName:
			if agent != nil {
				t.Error("Secret Set deletion preceded Agent deletion")
			}
			secret = ""
			w.WriteHeader(http.StatusOK)
		case "POST /v1/agents", "POST /v1/agents/" + agentName:
			var body map[string]any
			if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
				t.Error(err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			version := "1"
			if agent != nil {
				version = "2"
				if body["forceRedeploy"] != true {
					t.Error("secret version did not trigger a redeploy")
				}
			}
			if secret != "fixture-secret-version-"+version || body["secretSet"] != setName {
				t.Error("Agent rollout got the wrong Secret Set content")
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			revision++
			deployment := fmt.Sprintf("probe-deployment-%d", revision)
			scale := body["autoScaling"].(map[string]any)
			agent = map[string]any{
				"name": agentName, "agentProfile": "agent-1x", "region": "us-west", "ready": true,
				"desiredDeploymentId": deployment, "reconciledDeploymentId": deployment,
				"autoScaling": map[string]any{"minReplicas": scale["minAgents"], "maxReplicas": scale["maxAgents"]},
				"deployment": map[string]any{"manifest": map[string]any{"spec": map[string]any{
					"image": body["image"], "dailyNodeType": "arm", "envFromSecretNames": []string{setName},
				}}},
			}
			fmt.Fprintf(w, `{"desiredDeploymentId":%q}`, deployment)
		case "GET /v1/agents/" + agentName:
			if agent == nil {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			json.NewEncoder(w).Encode(agent)
		case "DELETE /v1/agents/" + agentName:
			agent = nil
			w.WriteHeader(http.StatusOK)
		default:
			t.Errorf("unexpected request %s %s", req.Method, path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	dir := t.TempDir()
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	mirror := filepath.Join(dir, "mirror")
	packageDir := filepath.Join(mirror, filepath.FromSlash(providerAddress), "0.1.0", runtime.GOOS+"_"+runtime.GOARCH)
	if err := os.MkdirAll(packageDir, 0755); err != nil {
		t.Fatal(err)
	}
	providerName := "terraform-provider-pipecatcloud_v0.1.0"
	if runtime.GOOS == "windows" {
		providerName += ".exe"
	}
	binaryBytes, err := os.ReadFile(binary)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(packageDir, providerName), binaryBytes, 0755); err != nil {
		t.Fatal(err)
	}
	rc := filepath.Join(dir, "terraform.rc")
	rcContent := fmt.Sprintf(`provider_installation {
  filesystem_mirror {
    path = %q
    include = [%q]
  }
}`, filepath.ToSlash(mirror), providerAddress)
	if err := os.WriteFile(rc, []byte(rcContent), 0600); err != nil {
		t.Fatal(err)
	}
	writeConfig := func(version, max int) {
		t.Helper()
		secretSource := `source_versions = { TOKEN = "projects/test-project/secrets/token/versions/1" }`
		if version == 2 {
			secretSource = `environment_variables = { TOKEN = "PIPECATCLOUD_TEST_SOURCE" }`
		}
		config := fmt.Sprintf(`terraform {
  required_providers {
    pipecatcloud = { source = %q, version = "0.1.0" }
  }
}
resource "pipecatcloud_secret_set" "test" {
  name = %q
  region = "us-west"
  %s
  revision = %q
}
resource "pipecatcloud_agent" "test" {
  name = %q
  region = "us-west"
  image = "registry.example/team/agent:offline"
  min_agents = 0
  max_agents = %d
  secret_sets = [pipecatcloud_secret_set.test.name]
  rollout_revision = pipecatcloud_secret_set.test.revision
}
`, providerAddress, setName, secretSource, fmt.Sprint(version), agentName, max)
		if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(config), 0600); err != nil {
			t.Fatal(err)
		}
	}
	tf := func(root string, args ...string) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, "terraform", args...)
		cmd.Dir = root
		cmd.Env = append(os.Environ(), probeEndpointVariable+"="+server.URL, "TF_CLI_CONFIG_FILE="+rc,
			"TF_VAR_agent_name="+agentName, "PIPECATCLOUD_TEST_SOURCE=fixture-secret-version-2")
		output, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("terraform %v failed: %v\n%s", args, err, output)
		}
		if strings.Contains(string(output), "fixture-secret-version-") || strings.Contains(string(output), probeToken) {
			t.Fatal("secret in Terraform output")
		}
		return string(output)
	}
	for version := 1; version <= 2; version++ {
		writeConfig(version, version)
		if version == 1 {
			tf(dir, "init", "-backend=false", "-input=false", "-no-color")
		}
		tf(dir, "plan", "-input=false", "-no-color", "-out=apply.tfplan")
		tf(dir, "show", "-json", "apply.tfplan")
		tf(dir, "apply", "-input=false", "-no-color", "apply.tfplan")
		tf(dir, "show", "-json")
		raw, err := os.ReadFile(filepath.Join(dir, "terraform.tfstate"))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), "fixture-secret-version-") || strings.Contains(string(raw), probeToken) {
			t.Fatal("secret in raw state")
		}
		if output := tf(dir, "plan", "-input=false", "-no-color", "-detailed-exitcode"); !strings.Contains(output, "No changes.") {
			t.Fatal(output)
		}
	}
	importDir := t.TempDir()
	example, err := os.ReadFile("examples/import-agent/main.tf")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(importDir, "main.tf"), example, 0600); err != nil {
		t.Fatal(err)
	}
	tf(importDir, "init", "-backend=false", "-input=false", "-no-color")
	tf(importDir, "import", "-input=false", "-no-color", "pipecatcloud_agent.existing", agentName)
	tf(importDir, "state", "show", "pipecatcloud_agent.existing")
	if output := tf(importDir, "plan", "-input=false", "-no-color", "-detailed-exitcode"); !strings.Contains(output, "No changes.") {
		t.Fatal(output)
	}
	tf(dir, "destroy", "-input=false", "-auto-approve", "-no-color")
	mu.Lock()
	defer mu.Unlock()
	if agent != nil || secret != "" || revision != 2 || len(writes) != 6 {
		t.Fatalf("unexpected lifecycle: %v", writes)
	}
}
