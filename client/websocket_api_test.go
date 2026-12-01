package client

import (
	"reflect"
	"strings"
	"testing"

	"github.com/gorilla/websocket"
)

func TestAggregateHealthEventsFailedUpdate(t *testing.T) {
	eventCh := make(chan map[string]interface{}, 3)
	data := map[string]interface{}{}
	doneCh := make(chan struct{})

	// Event shapes match components/system_health/__init__.py in core.
	eventCh <- map[string]interface{}{
		"type": "initial",
		"data": map[string]interface{}{
			"cloud": map[string]interface{}{
				"info": map[string]interface{}{
					"can_reach_cloud": map[string]interface{}{"type": "pending"},
				},
			},
		},
	}
	eventCh <- map[string]interface{}{
		"type":    "update",
		"domain":  "cloud",
		"key":     "can_reach_cloud",
		"success": false,
		"error":   map[string]interface{}{"type": "failed", "error": "unknown"},
	}
	eventCh <- map[string]interface{}{"type": "finish"}

	aggregateHealthEvents(eventCh, data, doneCh)

	info := data["cloud"].(map[string]interface{})["info"].(map[string]interface{})
	got, ok := info["can_reach_cloud"].(map[string]interface{})
	if !ok {
		t.Fatalf("can_reach_cloud = %#v, want error map", info["can_reach_cloud"])
	}
	if got["error"] != true || got["value"] != "unknown" {
		t.Errorf("can_reach_cloud = %#v, want error=true value=unknown", got)
	}
}

func TestEntityRegistryAutomaticEntityID(t *testing.T) {
	rejected := map[string]any{"code": "invalid_format", "message": "not a valid option at 'overrides'"}
	for _, tc := range []struct {
		name      string
		overrides map[string]any
		reply     map[string]any
		want      string
		hint      bool
	}{
		{"stored values", nil, map[string]any{"success": true, "result": map[string]any{"switch.old": "switch.new"}}, "switch.new", false},
		{"with overrides", map[string]any{"name": ""}, map[string]any{"success": true, "result": map[string]any{"switch.old": "switch.device"}}, "switch.device", false},
		{"overrides rejected", map[string]any{"name": ""}, map[string]any{"success": false, "error": rejected}, "", true},
		{"other failure", map[string]any{"name": ""}, map[string]any{"success": false, "error": map[string]any{"code": "unknown_error", "message": "boom"}}, "", false},
		{"no overrides sent", nil, map[string]any{"success": false, "error": rejected}, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var request map[string]any
			server := contextTestServer(t, func(conn *websocket.Conn) error {
				if err := testAuthenticate(conn); err != nil {
					return err
				}
				if err := conn.ReadJSON(&request); err != nil {
					return err
				}
				tc.reply["id"], tc.reply["type"] = request["id"], "result"
				return conn.WriteJSON(tc.reply)
			})
			ws := NewWebSocketClient(server.URL, "test")
			if err := ws.Connect(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := ws.Close(); err != nil {
					t.Errorf("close WebSocket: %v", err)
				}
			})
			got, err := ws.EntityRegistryAutomaticEntityID("switch.old", tc.overrides)
			if got != tc.want || (err == nil) != (tc.want != "") || (err != nil && strings.Contains(err.Error(), "2026.12") != tc.hint) {
				t.Fatalf("got %q, err %v", got, err)
			}
			want := map[string]any{"id": request["id"], "type": "config/entity_registry/get_automatic_entity_ids", "entity_ids": []any{"switch.old"}}
			if tc.overrides != nil {
				want["overrides"] = map[string]any{"switch.old": tc.overrides}
			}
			if !reflect.DeepEqual(request, want) {
				t.Fatalf("request = %#v", request)
			}
		})
	}
}
