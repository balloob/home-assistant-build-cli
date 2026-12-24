package cmd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/gorilla/websocket"
	"github.com/home-assistant/hab/auth"
	"github.com/spf13/cobra"
)

func TestCollectActionsReturnsStableSortedOrder(t *testing.T) {
	services := []interface{}{
		map[string]interface{}{
			"domain": "light",
			"services": map[string]interface{}{
				"turn_on":  map[string]interface{}{"name": "Turn on"},
				"turn_off": map[string]interface{}{"name": "Turn off"},
			},
		},
		map[string]interface{}{
			"domain": "climate",
			"services": map[string]interface{}{
				"set_temperature": map[string]interface{}{"name": "Set temperature"},
			},
		},
	}

	result := collectActions(services, "", nil)
	if len(result) != 3 {
		t.Fatalf("len(result) = %d, want 3", len(result))
	}

	got := []string{
		result[0]["action"].(string),
		result[1]["action"].(string),
		result[2]["action"].(string),
	}
	want := []string{"climate.set_temperature", "light.turn_off", "light.turn_on"}

	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("action[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestActionListForEntity(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/services", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"domain":"light","services":{"turn_on":{},"turn_off":{}}},{"domain":"homeassistant","services":{"toggle":{}}}]`))
	})
	mux.HandleFunc("/api/states/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "light.missing") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"state":"on"}`))
	})
	mux.HandleFunc("/api/websocket", func(w http.ResponseWriter, r *http.Request) {
		conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close()
		_ = conn.WriteJSON(map[string]any{"type": "auth_required"})
		var message map[string]any
		_ = conn.ReadJSON(&message)
		_ = conn.WriteJSON(map[string]any{"type": "auth_ok"})
		for conn.ReadJSON(&message) == nil {
			result := []string{}
			if target, _ := json.Marshal(message["target"]); message["type"] == "get_services_for_target" && string(target) == `{"entity_id":["light.porch"]}` {
				result = []string{"light.turn_on", "homeassistant.toggle"}
			}
			_ = conn.WriteJSON(map[string]any{"id": message["id"], "type": "result", "success": true, "result": result})
		}
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	t.Setenv("HAB_URL", server.URL)
	t.Setenv("HAB_TOKEN", "test-token")
	previous := getAuthManager()
	cachedAuthMgr = auth.NewManager(t.TempDir())
	t.Cleanup(func() { cachedAuthMgr = previous })
	t.Cleanup(func() { actionListEntity = "" })
	t.Cleanup(resetExecutionMetadata)

	for _, tc := range []struct {
		entityID, domain string
		actions          []string
		warned           bool
	}{
		{"light.porch", "", []string{"homeassistant.toggle", "light.turn_on"}, false},
		{"light.porch", "light", []string{"light.turn_on"}, false},
		{"light.restored", "", []string{}, true},
	} {
		resetExecutionMetadata()
		actionListEntity = tc.entityID
		args := []string{}
		if tc.domain != "" {
			args = append(args, tc.domain)
		}
		out, err := executeAppTest(t, &cobra.Command{Use: "list", RunE: runActionList}, args...)
		if err != nil {
			t.Fatal(err)
		}
		var envelope struct {
			Data []struct {
				Action string
			}
			Warnings []string
		}
		if err := json.Unmarshal([]byte(out), &envelope); err != nil {
			t.Fatal(err)
		}
		actions := []string{}
		for _, a := range envelope.Data {
			actions = append(actions, a.Action)
		}
		if !slices.Equal(actions, tc.actions) || (len(envelope.Warnings) > 0) != tc.warned {
			t.Errorf("%s %q: %s", tc.entityID, tc.domain, out)
		}
	}

	actionListEntity = "light.missing"
	_, err := executeAppTest(t, &cobra.Command{Use: "list", RunE: runActionList})
	if code, _, _ := classifyError(err); code != "NOT_FOUND" {
		t.Fatalf("missing entity: %v", err)
	}
}
