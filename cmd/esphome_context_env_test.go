package cmd

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gorilla/websocket"
	"github.com/home-assistant/hab/auth"
	"github.com/home-assistant/hab/client"
	"github.com/home-assistant/hab/config"
)

func TestESPHomeEnvOverridesRejectedForNamedContext(t *testing.T) {
	for _, name := range []string{"HAB_URL", "HAB_TOKEN", "HAB_REFRESH_TOKEN", config.ContextEnv, "HAB_ESPHOME_URL", "HAB_ESPHOME_TOKEN", "HA_ACCESS_TOKEN", "HAB_ESPHOME_APP"} {
		t.Setenv(name, "")
	}
	root := t.TempDir()
	for _, dir := range []string{config.GetContextDir(root, config.DefaultContext), config.GetContextDir(root, "brother")} {
		if err := auth.SaveCredentials(&auth.Credentials{URL: "http://instance", AccessToken: "token"}, dir); err != nil {
			t.Fatal(err)
		}
	}

	for _, env := range []string{"HAB_ESPHOME_URL", "HAB_ESPHOME_TOKEN", "HA_ACCESS_TOKEN"} {
		t.Run(env, func(t *testing.T) {
			t.Setenv("HAB_ESPHOME_URL", "http://other-esphome")
			t.Setenv(env, "set")
			if env != "HAB_ESPHOME_URL" {
				t.Setenv("HAB_ESPHOME_URL", "")
			}

			useLoginManager(t, auth.NewContextManager(root, "brother"))
			if _, err := getESPHomeClient(); err == nil || !strings.Contains(err.Error(), "conflicting ESPHome settings") {
				t.Fatalf("named context: err = %v", err)
			}
		})
	}

	// The default context keeps the existing overrides.
	t.Setenv("HAB_ESPHOME_URL", "http://other-esphome")
	useLoginManager(t, auth.NewContextManager(root, ""))
	if _, err := getESPHomeClient(); err != nil {
		t.Fatalf("default context: %v", err)
	}

	// An app slug only applies to discovery, so it can't be combined with a fixed URL.
	t.Setenv("HAB_ESPHOME_APP", "5c53de3b_esphome-dev")
	if _, err := getESPHomeClient(); err == nil || !strings.Contains(err.Error(), "conflicting ESPHome settings") {
		t.Fatalf("app with URL: err = %v", err)
	}
}

// A fixed HAB_ESPHOME_URL skips discovery, and the Device Builder accepts only
// its own session tokens, so a Home Assistant token must never be sent there.
// With a session the URL is an ingress URL, which forwards Authorization to the app.
func TestESPHomeURLGetsOnlyItsOwnToken(t *testing.T) {
	for _, tc := range []struct {
		env  map[string]string
		want string
	}{
		{nil, ""},
		{map[string]string{"HA_ACCESS_TOKEN": "ha-llat"}, ""},
		{map[string]string{"HAB_ESPHOME_TOKEN": "builder-token"}, "builder-token"},
		{map[string]string{"HAB_ESPHOME_TOKEN": "ha-llat", "HAB_ESPHOME_SESSION": "session"}, ""},
	} {
		t.Run(fmt.Sprint(tc.env), func(t *testing.T) {
			useESPHomeTestCredentials(t, "http://instance")
			t.Setenv("HAB_ESPHOME_URL", "http://esphome:6052")
			for name, value := range tc.env {
				t.Setenv(name, value)
			}
			api, err := getESPHomeClient()
			if err != nil {
				t.Fatal(err)
			}
			if got := api.(*client.ESPHomeClient).Token; got != tc.want {
				t.Errorf("token = %q, want %q", got, tc.want)
			}
			if source := getExecutionMetadata()["resolved_inputs"].(map[string]any)["esphome_token_source"]; (source == "none") != (tc.want == "") {
				t.Errorf("token source = %v, but token = %q", source, tc.want)
			}
		})
	}
}

// HAB_ESPHOME_TOKEN, then HA_ACCESS_TOKEN, replace the Home Assistant token for discovery.
func TestESPHomeDiscoveryTokenOverrides(t *testing.T) {
	for _, tc := range []struct {
		env  map[string]string
		want string
	}{
		{nil, "ha-token"},
		{map[string]string{"HA_ACCESS_TOKEN": "access"}, "access"},
		{map[string]string{"HAB_ESPHOME_TOKEN": "esphome"}, "esphome"},
		{map[string]string{"HAB_ESPHOME_TOKEN": "esphome", "HA_ACCESS_TOKEN": "access"}, "esphome"},
	} {
		t.Run(fmt.Sprint(tc.env), func(t *testing.T) {
			tokens := make(chan any, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
				if err != nil {
					return
				}
				defer conn.Close()
				_ = conn.WriteJSON(map[string]any{"type": "auth_required"})
				var auth map[string]any
				_ = conn.ReadJSON(&auth)
				tokens <- auth["access_token"]
				_ = conn.WriteJSON(map[string]any{"type": "auth_invalid", "message": "stop here"})
			}))
			t.Cleanup(server.Close)
			useESPHomeTestCredentials(t, server.URL)
			for name, value := range tc.env {
				t.Setenv(name, value)
			}
			if _, err := getESPHomeClient(); err == nil {
				t.Fatal("expected discovery to stop at authentication")
			}
			// The server records the token before refusing it.
			select {
			case got := <-tokens:
				if got != tc.want {
					t.Errorf("discovery token = %v, want %q", got, tc.want)
				}
			default:
				t.Fatal("discovery never authenticated")
			}
		})
	}
}

func useESPHomeTestCredentials(t *testing.T, url string) {
	t.Helper()
	for _, name := range []string{"HAB_URL", "HAB_TOKEN", "HAB_REFRESH_TOKEN", config.ContextEnv, "HAB_ESPHOME_URL", "HAB_ESPHOME_SESSION", "HAB_ESPHOME_TOKEN", "HA_ACCESS_TOKEN", "HAB_ESPHOME_APP", "SUPERVISOR_TOKEN"} {
		t.Setenv(name, "")
	}
	root := t.TempDir()
	if err := auth.SaveCredentials(&auth.Credentials{URL: url, AccessToken: "ha-token"}, config.GetContextDir(root, config.DefaultContext)); err != nil {
		t.Fatal(err)
	}
	useLoginManager(t, auth.NewContextManager(root, ""))
}
