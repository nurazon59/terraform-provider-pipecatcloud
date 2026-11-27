package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
)

type apiOperation struct {
	method string
	path   string
}

var apiOperations = map[string]apiOperation{
	"agent_list":                 {http.MethodGet, "/agents"},
	"agent_get":                  {http.MethodGet, "/agents/{agent}"},
	"agent_create":               {http.MethodPost, "/agents"},
	"agent_update":               {http.MethodPost, "/agents/{agent}"},
	"agent_delete":               {http.MethodDelete, "/agents/{agent}"},
	"agent_logs":                 {http.MethodGet, "/agents/{agent}/logs"},
	"environment_link":           {http.MethodPut, "/agents/{agent}/parent"},
	"environment_unlink":         {http.MethodDelete, "/agents/{agent}/parent"},
	"project_previews_update":    {http.MethodPut, "/agents/{agent}/previews"},
	"project_watch_paths_update": {http.MethodPut, "/agents/{agent}/watch-paths"},
	"session_list":               {http.MethodGet, "/agents/{agent}/sessions"},
	"session_get":                {http.MethodGet, "/agents/{agent}/sessions/{session}"},
	"session_start":              {http.MethodPost, "/public/{agent}/start"},
	"session_stop":               {http.MethodDelete, "/agents/{agent}/sessions/{session}"},
	"session_proxy_get":          {http.MethodGet, "/public/{agent}/sessions/{session}/{path...}"},
	"session_proxy_post":         {http.MethodPost, "/public/{agent}/sessions/{session}/{path...}"},
	"session_proxy_put":          {http.MethodPut, "/public/{agent}/sessions/{session}/{path...}"},
	"session_proxy_patch":        {http.MethodPatch, "/public/{agent}/sessions/{session}/{path...}"},
	"session_proxy_delete":       {http.MethodDelete, "/public/{agent}/sessions/{session}/{path...}"},
	"session_proxy_options":      {http.MethodOptions, "/public/{agent}/sessions/{session}/{path...}"},
	"session_proxy_head":         {http.MethodHead, "/public/{agent}/sessions/{session}/{path...}"},
	"secret_set_list":            {http.MethodGet, "/secrets"},
	"secret_set_get":             {http.MethodGet, "/secrets/{set}"},
	"secret_set_put":             {http.MethodPut, "/secrets/{set}"},
	"secret_set_delete":          {http.MethodDelete, "/secrets/{set}"},
	"secret_key_delete":          {http.MethodDelete, "/secrets/{set}/{key}"},
	"build_upload_url":           {http.MethodPost, "/builds/upload-url"},
	"build_create":               {http.MethodPost, "/builds"},
	"build_list":                 {http.MethodGet, "/builds"},
	"build_get":                  {http.MethodGet, "/builds/{build}"},
	"build_logs":                 {http.MethodGet, "/builds/{build}/logs"},
	"region_list":                {http.MethodGet, "/regions"},
	"organization_get":           {http.MethodGet, "/properties"},
	"organization_update":        {http.MethodPatch, "/properties"},
}

func (op apiOperation) target(parameters map[string]string, query map[string]string) (string, error) {
	segments := strings.Split(op.path, "/")
	used := 0
	for i, segment := range segments {
		parameter, found := strings.CutPrefix(segment, "{")
		if !found {
			continue
		}
		parameter = strings.TrimSuffix(parameter, "}")
		name, rest := strings.CutSuffix(parameter, "...")
		value, exists := parameters[name]
		if !exists || value == "" {
			return "", fmt.Errorf("required path parameter %q is missing", name)
		}
		parts := []string{value}
		if rest {
			parts = strings.Split(strings.TrimPrefix(value, "/"), "/")
		}
		for j, part := range parts {
			if (part == "" && (j == 0 || j != len(parts)-1)) ||
				part == "." || part == ".." || strings.ContainsAny(part, "/\\%\x00\r\n") {
				return "", fmt.Errorf("invalid path parameter %q", name)
			}
			parts[j] = url.PathEscape(part)
		}
		segments[i] = strings.Join(parts, "/")
		used++
	}
	if used != len(parameters) {
		return "", errors.New("unexpected path parameter")
	}
	path := strings.Join(segments, "/")
	if len(query) > 0 {
		values := url.Values{}
		for key, value := range query {
			values.Set(key, value)
		}
		path += "?" + values.Encode()
	}
	return path, nil
}

func (op apiOperation) client() (*apiClient, error) {
	variable := "PCC_API_KEY"
	if strings.HasPrefix(op.path, "/public/") {
		variable = "PCC_PUBLIC_API_KEY"
	}
	key := strings.TrimSpace(os.Getenv(variable))
	if key == "" {
		return nil, fmt.Errorf("set %s for this API operation", variable)
	}
	return newAPIClient(key), nil
}

func (c *apiClient) runOperation(ctx context.Context, op apiOperation, target string, body io.Reader, contentType string, headers map[string]string, out io.Writer) error {
	req, err := http.NewRequestWithContext(ctx, op.method, c.baseURL+target, body)
	if err != nil {
		return errors.New("could not construct Pipecat Cloud request")
	}
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	req.Header.Set("Authorization", "Bearer "+c.key)
	if body != nil {
		if contentType == "" {
			contentType = "application/json"
		}
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return errors.New("Pipecat Cloud request failed; check connectivity")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return apiStatusError{resp.StatusCode, op.method}
	}
	_, err = io.Copy(out, resp.Body)
	return err
}

func requestHeaders(variable string) (map[string]string, error) {
	if variable == "" {
		return nil, nil
	}
	raw, ok := os.LookupEnv(variable)
	if !ok {
		return nil, errors.New("the request headers environment variable is missing")
	}
	var headers map[string]string
	if err := json.Unmarshal([]byte(raw), &headers); err != nil {
		return nil, errors.New("the request headers must be a JSON object of strings")
	}
	for name := range headers {
		switch strings.ToLower(name) {
		case "host", "authorization", "content-length", "transfer-encoding":
			return nil, errors.New("the request headers cannot override connection or authentication headers")
		}
	}
	return headers, nil
}

type requestValues map[string]string

func (p requestValues) String() string {
	return ""
}

func (p requestValues) Set(arg string) error {
	name, value, ok := strings.Cut(arg, "=")
	if !ok || name == "" {
		return errors.New("expected name=value")
	}
	if _, duplicate := p[name]; duplicate {
		return fmt.Errorf("parameter %q was already specified", name)
	}
	p[name] = value
	return nil
}

func runAPICommand(ctx context.Context, args []string, in io.Reader, out, stderr io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: api list | api OPERATION [--path name=value] [--query name=value] [--body] [--content-type type] [--headers-env variable]")
	}
	if args[0] == "list" && len(args) == 1 {
		for _, name := range slices.Sorted(maps.Keys(apiOperations)) {
			op := apiOperations[name]
			if _, err := fmt.Fprintf(out, "%-30s %s %s\n", name, op.method, op.path); err != nil {
				return err
			}
		}
		return nil
	}
	op, found := apiOperations[args[0]]
	if !found {
		return errors.New("unknown API operation; use api list")
	}
	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	flags.SetOutput(stderr)
	path, query := requestValues{}, requestValues{}
	flags.Var(path, "path", "Path parameter as name=value, repeatable")
	flags.Var(query, "query", "Query parameter as name=value, repeatable")
	bodyFromStdin := flags.Bool("body", false, "Read the request body from stdin")
	contentType := flags.String("content-type", "", "Content type of the request body")
	headersVariable := flags.String("headers-env", "", "Name of the environment variable with a JSON object of headers")
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("unexpected positional argument")
	}
	target, err := op.target(path, query)
	if err != nil {
		return err
	}
	client, err := op.client()
	if err != nil {
		return err
	}
	var body io.Reader
	if *bodyFromStdin {
		body = in
	}
	headers, err := requestHeaders(*headersVariable)
	if err != nil {
		return err
	}
	return client.runOperation(ctx, op, target, body, *contentType, headers, out)
}
