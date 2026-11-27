package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os/exec"
	"time"
)

var errAgentNotFound = errors.New("agent not found")

type agentReader func(context.Context, string) (agentDetails, error)

type scaling struct {
	MinReplicas *int64 `json:"minReplicas"`
	MaxReplicas *int64 `json:"maxReplicas"`
}

type agentDetails struct {
	Name                   string  `json:"name"`
	Region                 *string `json:"region"`
	AgentProfile           *string `json:"agentProfile"`
	DesiredDeploymentID    *string `json:"desiredDeploymentId"`
	ReconciledDeploymentID *string `json:"reconciledDeploymentId"`
	Ready                  bool    `json:"ready"`
	CurrentRevision        struct {
		Phase string `json:"phase"`
	} `json:"currentRevision"`
	AutoScaling scaling `json:"autoScaling"`
	KrispViva   struct {
		AudioFilter *string `json:"audioFilter"`
	} `json:"krispViva"`
	Deployment struct {
		ID       *string `json:"id"`
		BuildID  *string `json:"buildId"`
		Manifest struct {
			Spec *struct {
				Architecture  string `json:"architecture"`
				DailyNodeType string `json:"dailyNodeType"`
				Resources     struct {
					CPU    *string `json:"cpu"`
					Memory *string `json:"memory"`
				} `json:"resources"`
				Image                     *string  `json:"image"`
				ImagePullSecretName       *string  `json:"imagePullSecretName"`
				EnvFromSecretNames        []string `json:"envFromSecretNames"`
				AutoScaling               scaling  `json:"autoScaling"`
				MaxSessionDurationSeconds *int64   `json:"maxSessionDurationSeconds"`
			} `json:"spec"`
		} `json:"manifest"`
	} `json:"deployment"`
}

type apiClient struct {
	baseURL string
	key     string
	http    *http.Client
}

func newAPIClient(key string) *apiClient {
	return &apiClient{
		baseURL: "https://api.pipecat.daily.co/v1",
		key:     key,
		http: &http.Client{
			Timeout: 30 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
}

func (c *apiClient) readAgent(ctx context.Context, name string) (agentDetails, error) {
	var agent agentDetails
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/agents/"+url.PathEscape(name), nil)
	if err != nil {
		return agent, err
	}
	req.Header.Set("Authorization", "Bearer "+c.key)
	req.Header.Set("Accept", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return agent, err
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusOK:
		err = json.NewDecoder(resp.Body).Decode(&agent)
		if err != nil {
			return agent, fmt.Errorf("could not decode Pipecat Cloud agent response: %w", err)
		}
		return agent, nil
	case http.StatusNotFound:
		return agent, errAgentNotFound
	default:
		return agent, fmt.Errorf("Pipecat Cloud returned HTTP %d", resp.StatusCode)
	}
}

type cliClient struct {
	command string
}

func (c cliClient) readAgent(ctx context.Context, name string) (agentDetails, error) {
	var agent agentDetails
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	output, err := exec.CommandContext(ctx, c.command, "cloud", "--output", "json", "agent", "status", "--", name).Output()
	if err != nil {
		return agent, fmt.Errorf("pipecat cloud agent status failed: %w; check the CLI path, active login, and organization", err)
	}
	if err := json.Unmarshal(output, &agent); err != nil {
		return agent, fmt.Errorf("could not decode Pipecat CLI agent response: %w", err)
	}
	return agent, nil
}
