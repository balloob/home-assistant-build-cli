package client

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// ingressTestServer fakes Home Assistant: the Supervisor answers app info for
// apps (slug -> state; "store" for not installed, "no-ingress" for no ingress),
// and app serves the ingress URL of every app.
func ingressTestServer(t *testing.T, apps map[string]string, app http.Handler) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/api/websocket", func(w http.ResponseWriter, r *http.Request) {
		conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close()
		if err := testAuthenticate(conn); err != nil {
			t.Error(err)
			return
		}
		for {
			var request struct {
				ID       int    `json:"id"`
				Endpoint string `json:"endpoint"`
			}
			if err := conn.ReadJSON(&request); err != nil {
				return // client closed the connection
			}
			response := map[string]any{"id": request.ID, "type": "result", "success": true}
			slug := strings.TrimSuffix(strings.TrimPrefix(request.Endpoint, "/addons/"), "/info")
			switch state, known := apps[slug]; {
			case request.Endpoint == "/ingress/session":
				response["result"] = map[string]any{"session": "session-token"}
			case state == "store":
				response["result"] = map[string]any{"state": "unknown", "version": nil, "ingress_url": nil}
			case state == "no-ingress":
				response["result"] = map[string]any{"state": "started", "version": "1.0", "ingress_url": nil}
			case known:
				// As the Supervisor reports an app whose manifest sets ingress_entry.
				root := "/api/hassio_ingress/token-" + slug
				response["result"] = map[string]any{"state": state, "version": "1.0", "ingress_entry": root, "ingress_url": root + "/ingress.html"}
			default:
				response["success"] = false
				response["error"] = map[string]any{"code": "home_assistant_error", "message": "App does not exist"}
			}
			if err := conn.WriteJSON(response); err != nil {
				t.Error(err)
				return
			}
		}
	})
	if app != nil {
		mux.Handle("/api/hassio_ingress/token-demo/", http.StripPrefix("/api/hassio_ingress/token-demo", app))
	}
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server
}

func TestDiscoverAppIngress(t *testing.T) {
	server := ingressTestServer(t, map[string]string{"demo": "started", "stopped": "stopped", "store": "store", "headless": "no-ingress"}, nil)
	info, err := DiscoverAppIngress(server.URL, "ha-token", "demo")
	if err != nil || info.URL != server.URL+"/api/hassio_ingress/token-demo/" || info.Session != "session-token" {
		t.Fatalf("got %+v, %v", info, err)
	}
	for slug, want := range map[string]string{
		"stopped":  "app stopped is not running (state: stopped)",
		"store":    "app store is not installed",
		"headless": "app headless has no ingress",
		"unknown":  "App does not exist",
	} {
		if _, err := DiscoverAppIngress(server.URL, "ha-token", slug); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: error = %v, want %q", slug, err, want)
		}
	}
}

func TestDiscoverAppIngressKeepsAuthenticationErrors(t *testing.T) {
	server := contextTestServer(t, func(conn *websocket.Conn) error {
		if err := conn.WriteJSON(map[string]any{"type": "auth_required"}); err != nil {
			return err
		}
		var auth map[string]any
		if err := conn.ReadJSON(&auth); err != nil {
			return err
		}
		return conn.WriteJSON(map[string]any{"type": "auth_invalid", "message": "Invalid access token"})
	})
	_, err := DiscoverAppIngress(server.URL, "expired", "demo")
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Code != ErrCodeAuthenticationError {
		t.Fatalf("error = %#v, want an authentication error", err)
	}
}

func TestAppIngressRequest(t *testing.T) {
	server := ingressTestServer(t, map[string]string{"demo": "started"}, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/echo":
			// The Home Assistant token must never reach the app.
			if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "theme=dark; ingress_session=session-token" {
				t.Errorf("unexpected credentials: %v", r.Header)
			}
			body, _ := io.ReadAll(r.Body)
			w.Header().Set("X-Echo", r.Method+" "+r.URL.RawQuery+" "+r.Header.Get("X-Custom")+" "+string(body))
			w.WriteHeader(http.StatusAccepted)
		case "/redirect":
			http.Redirect(w, r, "/login", http.StatusFound)
		case "/huge":
			_, _ = w.Write(make([]byte, MaxAppResponseBytes+1))
		}
	}))
	ingress, err := DiscoverAppIngress(server.URL, "ha-token", "demo")
	if err != nil {
		t.Fatal(err)
	}

	header := http.Header{"X-Custom": {"1"}, "Cookie": {"theme=dark"}}
	resp, err := ingress.Request(http.MethodPost, "/echo?a=b", header, []byte(`{"x":1}`))
	if err != nil || resp.Status != http.StatusAccepted || resp.Header.Get("X-Echo") != `POST a=b 1 {"x":1}` {
		t.Fatalf("got %+v, %v", resp, err)
	}
	if resp, err := ingress.Request(http.MethodGet, "redirect", nil, nil); err != nil || resp.Status != http.StatusFound {
		t.Fatalf("redirect was followed: %+v, %v", resp, err)
	}
	if resp, err := ingress.Request(http.MethodGet, "/huge", nil, nil); err != nil || !resp.TooLarge || resp.Body != nil {
		t.Fatalf("oversized body was kept: %v", err)
	}
}

func TestAppIngressWebSocket(t *testing.T) {
	server := ingressTestServer(t, map[string]string{"demo": "started"}, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "ingress_session=session-token" {
			t.Errorf("unexpected credentials: %v", r.Header)
		}
		if r.URL.Path != "/ws" {
			http.NotFound(w, r)
			return
		}
		conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		_ = conn.WriteMessage(websocket.TextMessage, []byte("hello"))
		_ = conn.WriteMessage(websocket.BinaryMessage, []byte{0xff})
		for {
			kind, message, err := conn.ReadMessage()
			if err != nil {
				return
			}
			if string(message) == "big" {
				_ = conn.WriteMessage(websocket.TextMessage, make([]byte, MaxAppResponseBytes+1))
			}
			if string(message) == "bye" {
				_ = conn.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, "bye"))
				return
			}
			_ = conn.WriteMessage(kind, message)
		}
	}))
	ingress, err := DiscoverAppIngress(server.URL, "ha-token", "demo")
	if err != nil {
		t.Fatal(err)
	}

	text := func(values ...string) (send []AppWSMessage) {
		for _, value := range values {
			send = append(send, AppWSMessage{Data: []byte(value)})
		}
		return send
	}
	result, err := ingress.WebSocket("/ws", nil, text("one", "two"), 3, nil, time.Minute)
	if err != nil || result.StoppedBy != "count" || len(result.Messages) != 3 || !result.Messages[1].Binary || string(result.Messages[2].Data) != "one" {
		t.Fatalf("count: %+v, %v", result, err)
	}
	result, err = ingress.WebSocket("/ws", nil, nil, 0, nil, 200*time.Millisecond)
	if err != nil || result.StoppedBy != "listen_timeout" || len(result.Messages) != 2 {
		t.Fatalf("listen: %+v, %v", result, err)
	}
	// The echo keeps the frame type, and until stops at the first match.
	send := []AppWSMessage{{Binary: true, Data: []byte("bin")}, {Data: []byte("done-42")}, {Data: []byte("after")}}
	result, err = ingress.WebSocket("/ws", nil, send, 0, regexp.MustCompile(`done-\d+`), time.Minute)
	if err != nil || result.StoppedBy != "until" || len(result.Messages) != 4 || !result.Messages[2].Binary || result.Messages[3].Binary || string(result.Messages[3].Data) != "done-42" {
		t.Fatalf("until: %+v, %v", result, err)
	}
	result, err = ingress.WebSocket("/ws", nil, text("bye"), 0, nil, time.Minute)
	if err != nil || result.StoppedBy != "closed" || result.CloseCode != websocket.CloseNormalClosure || result.CloseReason != "bye" {
		t.Fatalf("close: %+v, %v", result, err)
	}
	result, err = ingress.WebSocket("/ws", nil, text("big"), 0, nil, time.Minute)
	if err != nil || result.StoppedBy != "too_large" {
		t.Fatalf("oversized message: %+v, %v", result, err)
	}
	if _, err := ingress.WebSocket("/missing", nil, nil, 0, nil, time.Second); err == nil || !strings.Contains(err.Error(), "HTTP 404") || strings.Contains(err.Error(), "token-demo") {
		t.Fatalf("refused upgrade: %v", err)
	}
}

func TestAppIngressTransportErrors(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/body" {
			w.WriteHeader(http.StatusOK)
			w.(http.Flusher).Flush()
		}
		<-r.Context().Done()
	}))
	t.Cleanup(server.Close)
	ingress := AppIngress{URL: server.URL + "/", Timeout: 100 * time.Millisecond}

	_, err := ingress.Request(http.MethodGet, "body", nil, nil)
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Code != ErrCodeTimeout {
		t.Fatalf("HTTP response body timeout: %v", err)
	}
	_, err = ingress.WebSocket("ws", nil, nil, 1, nil, time.Second)
	if !errors.As(err, &apiErr) || apiErr.Code != ErrCodeTimeout {
		t.Fatalf("WebSocket handshake timeout: %v", err)
	}

	server.Close()
	_, err = ingress.Request(http.MethodGet, "private-route?apikey=private-query", nil, nil)
	if !errors.As(err, &apiErr) || apiErr.Code != ErrCodeConnectionError || strings.Contains(err.Error(), "private-") {
		t.Fatalf("HTTP transport error: %v", err)
	}
}

func TestAppIngressWebSocketCollectionLimits(t *testing.T) {
	for _, tc := range []struct {
		name     string
		size     int
		retained int
	}{
		{"aggregate payload", MaxAppResponseBytes / 2, 2},
		{"empty messages", 0, maxAppWSMessages},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
				if err != nil {
					t.Error(err)
					return
				}
				defer conn.Close()
				data := make([]byte, tc.size)
				for i := 0; i <= tc.retained; i++ {
					if err := conn.WriteMessage(websocket.BinaryMessage, data); err != nil {
						t.Error(err)
						return
					}
				}
			}))
			t.Cleanup(server.Close)
			ingress := AppIngress{URL: server.URL + "/", Timeout: time.Second}
			result, err := ingress.WebSocket("/", nil, nil, 0, nil, time.Minute)
			if err != nil {
				t.Fatal(err)
			}
			if result.StoppedBy != "too_large" || len(result.Messages) != tc.retained {
				t.Fatalf("stopped by %s after %d messages", result.StoppedBy, len(result.Messages))
			}
		})
	}
}
