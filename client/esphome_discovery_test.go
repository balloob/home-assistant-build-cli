package client

import (
	"net/http"
	"strings"
	"testing"

	"github.com/gorilla/websocket"
)

func TestDiscoverESPHomeIngressPicksApp(t *testing.T) {
	tests := []struct {
		name    string
		apps    map[string]string // slug -> state; "store" means listed in the store but not installed
		app     string
		want    string // slug in the ingress URL
		wantErr string
	}{
		{name: "stable first", apps: map[string]string{"5c53de3b_esphome": "started", "5c53de3b_esphome-dev": "started"}, want: "5c53de3b_esphome"},
		{name: "skips stopped stable", apps: map[string]string{"5c53de3b_esphome": "stopped", "5c53de3b_esphome-dev": "started"}, want: "5c53de3b_esphome-dev"},
		{name: "only stopped", apps: map[string]string{"5c53de3b_esphome": "stopped"}, wantErr: "not running: 5c53de3b_esphome (state: stopped)"},
		{name: "explicit dev", apps: map[string]string{"5c53de3b_esphome": "started", "5c53de3b_esphome-dev": "started"}, app: "5c53de3b_esphome-dev", want: "5c53de3b_esphome-dev"},
		{name: "explicit stopped", apps: map[string]string{"5c53de3b_esphome": "started", "5c53de3b_esphome-dev": "stopped"}, app: "5c53de3b_esphome-dev", wantErr: "not running: 5c53de3b_esphome-dev"},
		{name: "skips store-only stable", apps: map[string]string{"5c53de3b_esphome": "store", "5c53de3b_esphome-dev": "started"}, want: "5c53de3b_esphome-dev"},
		{name: "explicit store-only", apps: map[string]string{"5c53de3b_esphome": "started", "5c53de3b_esphome-beta": "store"}, app: "5c53de3b_esphome-beta", wantErr: "ESPHome app 5c53de3b_esphome-beta is not available: it is not installed"},
		{name: "explicit unknown", apps: map[string]string{"5c53de3b_esphome": "started"}, app: "nope", wantErr: "ESPHome app nope is not available: App does not exist"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := contextTestServer(t, func(conn *websocket.Conn) error {
				if err := testAuthenticate(conn); err != nil {
					return err
				}
				for {
					var request struct {
						ID       int    `json:"id"`
						Endpoint string `json:"endpoint"`
					}
					if err := conn.ReadJSON(&request); err != nil {
						return nil // client closed the connection
					}
					response := map[string]any{"id": request.ID, "type": "result", "success": true}
					slug := strings.TrimSuffix(strings.TrimPrefix(request.Endpoint, "/addons/"), "/info")
					switch state, known := tt.apps[slug]; {
					case request.Endpoint == "/ingress/session":
						response["result"] = map[string]any{"session": "session-token"}
					case state == "store":
						response["result"] = map[string]any{"state": "unknown", "version": nil, "ingress_url": nil}
					case known:
						response["result"] = map[string]any{"state": state, "version": "2026.11.1", "ingress_url": "/api/hassio_ingress/" + slug}
					default:
						response["success"] = false
						response["error"] = map[string]any{"code": "home_assistant_error", "message": "App does not exist"}
					}
					if err := conn.WriteJSON(response); err != nil {
						return err
					}
				}
			})

			if tt.wantErr == "" {
				appClient, err := GetESPHomeClient("", "", tt.app, server.URL, "test")
				if err != nil || appClient.Token != "" || appClient.IngressSession != "session-token" {
					t.Fatalf("discovered app must use only the ingress session: %v", err)
				}
			}
			info, err := DiscoverESPHomeIngress(server.URL, "test", tt.app)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error = %v, want it to contain %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if info.URL != server.URL+"/api/hassio_ingress/"+tt.want+"/" || info.Session != "session-token" {
				t.Fatalf("got %+v, want app %s", info, tt.want)
			}
		})
	}
}

// The ingress session alone authenticates through ingress, which forwards
// Authorization to the app, so the Home Assistant token must not reach it.
func TestGetESPHomeClientKeepsHATokenFromApp(t *testing.T) {
	server := ingressTestServer(t, map[string]string{"demo": "started"}, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "ingress_session=session-token" {
			t.Errorf("unexpected credentials: %v", r.Header)
		}
		conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		_ = conn.WriteJSON(map[string]any{"server_version": "1.0", "requires_auth": false})
		var command map[string]any
		_ = conn.ReadJSON(&command)
		_ = conn.WriteJSON(map[string]any{"message_id": command["message_id"], "result": map[string]any{"pong": true}})
	}))
	c, err := GetESPHomeClient("", "", "demo", server.URL, "ha-token")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.call("ping", nil, nil); err != nil {
		t.Fatal(err)
	}
}
