package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"net/http"
	"regexp"
	"strconv"
	"time"
	"unicode/utf8"

	"golang.org/x/oauth2/google"
)

var secretVersionPattern = regexp.MustCompile(`^projects/([a-z][a-z0-9-]*|[0-9]+)/secrets/[a-zA-Z0-9_-]+/versions/[1-9][0-9]*$`)

type gcpSecretReader struct {
	baseURL string
	http    *http.Client
}

func newGCPSecretReader(ctx context.Context) (*gcpSecretReader, error) {
	client, err := google.DefaultClient(ctx, "https://www.googleapis.com/auth/cloud-platform")
	if err != nil {
		return nil, errors.New("Google Application Default Credentials are unavailable")
	}
	client.Timeout = 30 * time.Second
	client.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return &gcpSecretReader{baseURL: "https://secretmanager.googleapis.com/v1/", http: client}, nil
}

func (c *gcpSecretReader) access(ctx context.Context, version string) (string, error) {
	if !secretVersionPattern.MatchString(version) {
		return "", errors.New("expected a Google Secret Manager resource with an explicit numeric version")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+version+":access", nil)
	if err != nil {
		return "", errors.New("could not construct the Google Secret Manager request")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return "", errors.New("Google Secret Manager request failed; check ADC and connectivity")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("Google Secret Manager returned HTTP %d", resp.StatusCode)
	}
	var result struct {
		Payload struct {
			Data       []byte `json:"data"`
			DataCRC32C string `json:"dataCrc32c"`
		} `json:"payload"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return "", errors.New("invalid Google Secret Manager response")
	}
	data := result.Payload.Data
	checksum, err := strconv.ParseUint(result.Payload.DataCRC32C, 10, 32)
	if err != nil || uint32(checksum) != crc32.Checksum(data, crc32.MakeTable(crc32.Castagnoli)) {
		return "", errors.New("Google Secret Manager payload checksum could not be verified")
	}
	return environmentValue(data)
}

func environmentValue(data []byte) (string, error) {
	if len(data) == 0 || !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return "", errors.New("Pipecat Cloud requires a nonempty UTF-8 environment value without NUL bytes")
	}
	return string(data), nil
}
