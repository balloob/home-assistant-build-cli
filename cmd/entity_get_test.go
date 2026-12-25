package cmd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gorilla/websocket"
	"github.com/home-assistant/hab/auth"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

func TestEntityGetCameraCapabilities(t *testing.T) {
	var capabilityRequests atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("/api/states/", func(w http.ResponseWriter, r *http.Request) {
		entityID := strings.TrimPrefix(r.URL.Path, "/api/states/")
		if entityID == "camera.disabled" || entityID == "camera.missing" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"entity_id": entityID, "state": "idle"})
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
			result, failure := any(map[string]any{}), ""
			switch message["type"] {
			case "config/entity_registry/get":
				if message["entity_id"] == "camera.yaml" || message["entity_id"] == "camera.missing" {
					failure = "Entity not found"
				}
			case "camera/capabilities":
				capabilityRequests.Add(1)
				result = map[string]any{"frontend_stream_types": []string{"hls", "web_rtc"}, "two_way_audio": false}
				switch message["entity_id"] {
				case "camera.off":
					failure = "Camera is off"
				case "camera.disabled", "camera.missing":
					failure = "Camera not found"
				}
			}
			response := map[string]any{"id": message["id"], "type": "result", "success": true, "result": result}
			if failure != "" {
				response = map[string]any{"id": message["id"], "type": "result", "success": false, "error": map[string]any{"code": "home_assistant_error", "message": failure}}
			}
			_ = conn.WriteJSON(response)
		}
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	t.Setenv("HAB_URL", server.URL)
	t.Setenv("HAB_TOKEN", "test-token")
	previous := getAuthManager()
	cachedAuthMgr = auth.NewManager(t.TempDir())
	t.Cleanup(func() { cachedAuthMgr = previous })
	t.Cleanup(resetExecutionMetadata)

	run := func(t *testing.T, entityID string, text bool) (string, error) {
		t.Helper()
		resetExecutionMetadata()
		capabilityRequests.Store(0)
		return executeAppTest(t, &cobra.Command{Use: "get", RunE: func(cmd *cobra.Command, args []string) error {
			viper.Set("text", text)
			return runEntityGet(cmd, args)
		}}, entityID)
	}

	t.Run("text output lists the stream types", func(t *testing.T) {
		out, err := run(t, "camera.porch", true)
		if err != nil || !strings.Contains(out, "frontend_stream_types: hls, web_rtc") {
			t.Fatalf("%s, %v", out, err)
		}
	})
	t.Run("a missing camera notes nothing", func(t *testing.T) {
		out, err := run(t, "camera.missing", false)
		if ctx := getExecutionEnvelopeContext(); err == nil || len(ctx.Warnings) != 0 || len(ctx.MissingSections) != 0 {
			t.Fatalf("%s, %v, %v, %v", out, err, ctx.Warnings, ctx.MissingSections)
		}
	})

	for _, tc := range []struct {
		entityID, warning string
		capabilities      bool
		missing           []string
	}{
		{"camera.porch", "", true, []string{}},
		{"camera.off", "Camera is off", false, []string{"capabilities"}},
		{"camera.disabled", "Camera not found", false, []string{"capabilities"}},
		{"camera.yaml", "", true, []string{"registry", "device", "related"}},
		{"light.porch", "", false, []string{}},
	} {
		t.Run(tc.entityID, func(t *testing.T) {
			out, err := run(t, tc.entityID, false)
			if err != nil {
				t.Fatal(err)
			}
			var envelope struct {
				Data            map[string]any
				Warnings        []string
				MissingSections []string `json:"missing_sections"`
			}
			if err := json.Unmarshal([]byte(out), &envelope); err != nil {
				t.Fatal(err)
			}
			capabilities, found := envelope.Data["capabilities"].(map[string]any)
			if found != tc.capabilities || (found && len(capabilities["frontend_stream_types"].([]any)) != 2) {
				t.Fatalf("capabilities: %s", out)
			}
			if !slices.Equal(envelope.MissingSections, tc.missing) || !strings.Contains(strings.Join(envelope.Warnings, "\n"), tc.warning) {
				t.Fatalf("missing sections or warnings: %s", out)
			}
			if isCamera := strings.HasPrefix(tc.entityID, "camera."); (capabilityRequests.Load() == 1) != isCamera {
				t.Fatalf("%d capability requests", capabilityRequests.Load())
			}
		})
	}
}
