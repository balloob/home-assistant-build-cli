package cmd

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gorilla/websocket"
	"github.com/home-assistant/hab/auth"
)

func TestDeviceListFloorAreaRegistryError(t *testing.T) {
	// Answers the device registry with a device in an area, and fails the area registry.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close()
		var message map[string]any
		if conn.WriteJSON(map[string]any{"type": "auth_required"}) != nil || conn.ReadJSON(&message) != nil || conn.WriteJSON(map[string]any{"type": "auth_ok"}) != nil {
			return
		}
		for {
			message = nil
			if conn.ReadJSON(&message) != nil {
				return
			}
			response := map[string]any{"id": message["id"], "type": "result", "success": true,
				"result": []any{map[string]any{"id": "dev1", "area_id": "kitchen"}}}
			if message["type"] == "config/area_registry/list" {
				response = map[string]any{"id": message["id"], "type": "result", "success": false,
					"error": map[string]any{"code": "unknown_error", "message": "area registry down"}}
			}
			if conn.WriteJSON(response) != nil {
				return
			}
		}
	}))
	t.Cleanup(server.Close)
	t.Setenv("HAB_URL", server.URL)
	t.Setenv("HAB_TOKEN", "token")
	previous := getAuthManager()
	cachedAuthMgr = auth.NewManager(t.TempDir())
	t.Cleanup(func() { cachedAuthMgr = previous })

	out, err := executeAppTest(t, managementTestCommand(t, "device list"), "--floor", "ground")
	if err == nil || err.Error() != "area registry down" {
		t.Fatalf("err = %v, output = %s", err, out)
	}
}
