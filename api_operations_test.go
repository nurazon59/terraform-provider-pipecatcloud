package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSessionProxyOperation(t *testing.T) {
	t.Setenv("PCC_PUBLIC_API_KEY", "test-public-key")
	t.Setenv("PCC_API_KEY", "test-private-key")
	op := apiOperations["session_proxy_post"]
	target, err := op.target(
		map[string]string{"agent": "test-agent", "session": "test-session", "path": "tools/query/"},
		map[string]string{"q": "a&b"},
	)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := op.target(map[string]string{"agent": "test-agent", "session": "test-session", "path": "../start"}, nil); err == nil {
		t.Fatal("relative traversal must not change the operation target")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		body, err := io.ReadAll(req.Body)
		if err != nil || string(body) != "test input" ||
			req.Method != http.MethodPost || req.URL.Path != "/v1/public/test-agent/sessions/test-session/tools/query/" ||
			req.URL.Query().Get("q") != "a&b" || req.Header.Get("Authorization") != "Bearer test-public-key" ||
			req.Header.Get("Content-Type") != "text/plain" || req.Header.Get("X-Mode") != "test" {
			t.Error("request did not match the documented public API route")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusUnprocessableEntity)
		fmt.Fprint(w, "echoed sensitive input")
	}))
	defer server.Close()
	client, err := op.client()
	if err != nil {
		t.Fatal(err)
	}
	client.baseURL = server.URL + "/v1"
	var out bytes.Buffer
	err = client.runOperation(context.Background(), op, target, strings.NewReader("test input"), "text/plain", map[string]string{"X-Mode": "test"}, &out)
	if !errors.Is(err, apiStatusError{http.StatusUnprocessableEntity, http.MethodPost}) || out.Len() != 0 {
		t.Fatal("HTTP error body must not be exposed")
	}
}
