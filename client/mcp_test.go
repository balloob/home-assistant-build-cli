package client

import (
	"context"
	"encoding/json"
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
