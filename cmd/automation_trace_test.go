package cmd

import (
	"net/http"
	"strings"
	"testing"

	"github.com/gorilla/websocket"
	"github.com/home-assistant/hab/client"
)

// A bare trace/list reply of [] means "never ran" for an automation and "no
// such automation" for anything else. 1.7.2 returned [] for both.
func TestAutomationTraceUnknownIDIsAnError(t *testing.T) {
	fakeHA(t, func(conn *websocket.Conn, msg map[string]any) {
		if msg["type"] == "get_states" {
			wsResult(conn, msg, []any{map[string]any{"entity_id": "automation.real_one", "state": "on", "attributes": map[string]any{"id": "1699999999"}}})
			return
		}
		wsResult(conn, msg, []any{}) // no traces recorded
	}, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/states/automation.real_one" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"entity_id":"automation.real_one","state":"on","attributes":{"id":"1699999999"}}`))
			return
		}
		http.NotFound(w, r)
	})

	// An automation with no recorded runs: an empty list, and success, by
	// entity ID and by config ID.
	for _, id := range []string{"automation.real_one", "1699999999"} {
		out, err := executeRoot(t, "automation", "trace", id, "--json")
		if err != nil {
			t.Fatalf("%s: an automation without traces must succeed: %v", id, err)
		}
		if items, ok := jsonOutput(t, out)["data"].([]any); !ok || len(items) != 0 {
			t.Fatalf("%s: data = %v, want an empty list", id, items)
		}
	}

	// An id that is not an automation: NOT_FOUND, naming the id, not [].
	_, err := executeRoot(t, "automation", "trace", "automation.apt753_does_not_exist", "--json")
	if err == nil {
		t.Fatal("an unknown automation must be an error, not an empty list")
	}
	code, message, _ := classifyError(err)
	if code != client.ErrCodeNotFound || !strings.Contains(message, "automation.apt753_does_not_exist") {
		t.Fatalf("code=%s message=%q, want NOT_FOUND naming the id", code, message)
	}
}
