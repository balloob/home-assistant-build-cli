package client

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync/atomic"
	"testing"
	"time"
)

func TestMCPListToolsIsRetriedOnGatewayErrors(t *testing.T) {
	shortRetryWaits(t, time.Millisecond)
	count := &atomic.Int32{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if count.Add(1) == 1 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"tools":[{"name":"demo__read"}]}}`))
	}))
	defer server.Close()

	tools, err := (&MCPClient{BaseURL: server.URL}).ListTools(context.Background())
	if err != nil || len(tools) != 1 || count.Load() != 2 {
		t.Fatalf("%v: %d tools after %d requests", err, len(tools), count.Load())
	}
}

func TestMCPDoesNotFollowRedirects(t *testing.T) {
	count := &atomic.Int32{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		http.Redirect(w, r, "/elsewhere", http.StatusTemporaryRedirect)
	}))
	defer server.Close()

	_, err := (&MCPClient{BaseURL: server.URL}).CallTool(context.Background(), "demo__set", nil)
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusTemporaryRedirect || count.Load() != 1 {
		t.Fatalf("%v after %d requests", err, count.Load())
	}
}

// The values are the specification's own examples.
func TestMCPHeaderValue(t *testing.T) {
	for value, want := range map[string]string{
		"demo__read":         "demo__read",
		" padded ":           "=?base64?IHBhZGRlZCA=?=",
		"line1\nline2":       "=?base64?bGluZTEKbGluZTI=?=",
		"=?base64?literal?=": "=?base64?PT9iYXNlNjQ/bGl0ZXJhbD89?=",
	} {
		if got := mcpHeaderValue(value); got != want {
			t.Errorf("%q: %s", value, got)
		}
	}
}

func TestMCPResultData(t *testing.T) {
	for text, want := range map[string]any{
		`{"id":9007199254740993}`:  map[string]any{"id": json.Number("9007199254740993")},
		`0}`:                       `0}`,
		`Error calling tool: nope`: `Error calling tool: nope`,
	} {
		result := MCPResult{Content: []map[string]any{{"type": "text", "text": text}}}
		if got := result.Data(); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %#v", text, got)
		}
	}
}
