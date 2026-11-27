package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"time"
)

var errSecretSetNotFound = errors.New("Pipecat Cloud Secret Set not found")

type secretSetDetails struct {
	Region  string `json:"region"`
	Status  string `json:"status"`
	Source  string `json:"source"`
	Secrets []struct {
		FieldName string `json:"fieldName"`
	} `json:"secrets"`
}

type secretValue struct {
	Key   string `json:"secretKey"`
	Value string `json:"secretValue"`
}

func (c *apiClient) readSecretSet(ctx context.Context, name string) (secretSetDetails, error) {
	var set secretSetDetails
	err := c.secretSetRequest(ctx, http.MethodGet, url.PathEscape(name), nil, &set)
	return set, err
}

func (c *apiClient) putSecretSet(ctx context.Context, name, region string, values []secretValue) error {
	request := struct {
		Region  string        `json:"region"`
		Secrets []secretValue `json:"secrets"`
	}{Region: region, Secrets: values}
	return c.secretSetRequest(ctx, http.MethodPut, url.PathEscape(name), request, nil)
}

func (c *apiClient) deleteSecretSetKey(ctx context.Context, name, key string) error {
	err := c.secretSetRequest(ctx, http.MethodDelete, url.PathEscape(name)+"/"+url.PathEscape(key), nil, nil)
	if errors.Is(err, errSecretSetNotFound) {
		return nil
	}
	return err
}

func (c *apiClient) secretSetRequest(ctx context.Context, method, target string, input, output any) error {
	err := c.requestJSON(ctx, method, "/secrets/"+target, input, output)
	if errors.Is(err, apiStatusError{http.StatusNotFound, method}) {
		return errSecretSetNotFound
	}
	return err
}

type apiStatusError struct {
	code   int
	method string
}

func (e apiStatusError) Error() string {
	return fmt.Sprintf("Pipecat Cloud returned HTTP %d for %s", e.code, e.method)
}

func (c *apiClient) requestJSON(ctx context.Context, method, target string, input, output any) error {
	var body []byte
	if input != nil {
		var err error
		body, err = json.Marshal(input)
		if err != nil {
			return errors.New("could not encode payload for Pipecat Cloud")
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+target, bytes.NewReader(body))
	if err != nil {
		return errors.New("could not construct Pipecat Cloud request")
	}
	if input != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.key)
	resp, err := c.http.Do(req)
	if err != nil {
		return errors.New("Pipecat Cloud request failed; check connectivity")
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return apiStatusError{resp.StatusCode, method}
	}
	if output != nil && json.NewDecoder(resp.Body).Decode(output) != nil {
		return errors.New("invalid Pipecat Cloud JSON response")
	}
	return nil
}

func (c *apiClient) waitForSecretSet(ctx context.Context, name string, requiredKeys []string, removedKey string) (secretSetDetails, error) {
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		set, err := c.readSecretSet(ctx, name)
		switch {
		case errors.Is(err, errSecretSetNotFound):
		case err != nil:
			return set, err
		case set.Status == "ready":
			keys := set.keys()
			if !slices.Contains(keys, removedKey) && !slices.ContainsFunc(requiredKeys, func(key string) bool {
				return !slices.Contains(keys, key)
			}) {
				return set, nil
			}
		case set.Status != "pending" && set.Status != "unknown":
			return set, errors.New("Pipecat Cloud Secret Set did not provision successfully")
		}
		select {
		case <-ctx.Done():
			return set, errors.New("timed out waiting for the Pipecat Cloud Secret Set")
		case <-ticker.C:
		}
	}
}
