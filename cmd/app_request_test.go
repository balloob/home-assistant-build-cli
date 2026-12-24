package cmd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/home-assistant/hab/auth"
	"github.com/home-assistant/hab/client"
)

// appIngressTestServer fakes Home Assistant with one running app, "demo",
// whose ingress is served by app.
func appIngressTestServer(t *testing.T, app http.HandlerFunc) {
	t.Helper()
	mux := http.NewServeMux()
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
			result := map[string]any{"state": "started", "version": "1.0", "ingress_entry": "/api/hassio_ingress/token", "ingress_url": "/api/hassio_ingress/token/index.html"}
			if message["endpoint"] == "/ingress/session" {
				result = map[string]any{"session": "session-token"}
			}
			_ = conn.WriteJSON(map[string]any{"id": message["id"], "type": "result", "success": true, "result": result})
		}
	})
	mux.Handle("/api/hassio_ingress/token/", http.StripPrefix("/api/hassio_ingress/token", app))
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	t.Setenv("HAB_URL", server.URL)
	t.Setenv("HAB_TOKEN", "app-test-token")
	previous := getAuthManager()
	cachedAuthMgr = auth.NewManager(t.TempDir())
	t.Cleanup(func() { cachedAuthMgr = previous })
}

func TestAppRequestHTTP(t *testing.T) {
	appIngressTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/stats":
			if r.Header.Get("Content-Type") != "application/json" || r.Header.Get("Authorization") != "Basic app" {
				t.Errorf("unexpected headers: %v", r.Header)
			}
			http.SetCookie(w, &http.Cookie{Name: "app_session", Value: "private-cookie"})
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":9007199254740993}`))
		case "/broken":
			// Drop the connection without an answer.
			conn, _, _ := w.(http.Hijacker).Hijack()
			_ = conn.Close()
		case "/slow":
			time.Sleep(time.Second)
		default:
			http.Error(w, "no such endpoint", http.StatusNotFound)
		}
	})

	out, err := executeAppTest(t, newAppRequestCommand(), "demo", "/api/stats", "-X", "post", "-d", `{"a":1}`, "-H", "Authorization: Basic app")
	if err != nil {
		t.Fatal(err)
	}
	var envelope struct {
		Data struct {
			Status  int
			Headers map[string]string
			Body    json.RawMessage
		}
	}
	if err := json.Unmarshal([]byte(out), &envelope); err != nil {
		t.Fatal(err)
	}
	if envelope.Data.Status != 200 || !strings.Contains(string(envelope.Data.Body), `"id": 9007199254740993`) || envelope.Data.Headers["Set-Cookie"] != "[REDACTED]" {
		t.Fatalf("unexpected output: %s", out)
	}
	if strings.Contains(out, "session-token") || strings.Contains(out, "/api/hassio_ingress/") {
		t.Fatal("ingress session or URL leaked into output")
	}

	_, err = executeAppTest(t, newAppRequestCommand(), "demo", "/missing")
	if code, message, details := classifyError(err); code != "API_ERROR" || !strings.Contains(message, "HTTP 404 Not Found: no such endpoint") || details["status_code"] != 404 {
		t.Fatalf("app error not reported: %s, %s, %v", code, message, details)
	}

	// A failed read can be retried; a failed write may have reached the app.
	_, err = executeAppTest(t, newAppRequestCommand(), "demo", "/broken")
	if _, _, details := classifyError(err); err == nil || details["category"] == "unknown_outcome" {
		t.Fatalf("failed GET: %v, %v", err, details)
	}
	_, err = executeAppTest(t, newAppRequestCommand(), "demo", "/broken", "-X", "PUT")
	if _, _, details := classifyError(err); details["category"] != "unknown_outcome" || details["retryable"] != false {
		t.Fatalf("failed PUT: %v, %v", err, details)
	}

	_, err = executeAppTest(t, newAppRequestCommand(), "demo", "/slow", "--timeout", "100ms")
	if code, message, details := classifyError(err); code != "TIMEOUT" || !strings.Contains(message, "100ms") || details["category"] == "unknown_outcome" {
		t.Fatalf("slow GET: %s, %s, %v", code, message, details)
	}
	_, err = executeAppTest(t, newAppRequestCommand(), "demo", "/slow", "-X", "POST", "--timeout", "100ms")
	if code, _, details := classifyError(err); code != "TIMEOUT" || details["category"] != "unknown_outcome" {
		t.Fatalf("slow POST: %s, %v", code, details)
	}
}

func TestAppRequestWebSocket(t *testing.T) {
	appIngressTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		if r.URL.Path == "/drop" {
			return
		}
		_, message, _ := conn.ReadMessage()
		_ = conn.WriteMessage(websocket.TextMessage, message)
		_ = conn.WriteMessage(websocket.TextMessage, []byte("plain"))
	})
	out, err := executeAppTest(t, newAppRequestCommand(), "demo", "/ws", "--websocket", "--send", `{"command":"ping"}`, "--count", "2")
	if err != nil {
		t.Fatal(err)
	}
	var envelope struct {
		Data struct {
			Messages  []any
			StoppedBy string `json:"stopped_by"`
		}
	}
	if err := json.Unmarshal([]byte(out), &envelope); err != nil {
		t.Fatal(err)
	}
	if envelope.Data.StoppedBy != "count" || len(envelope.Data.Messages) != 2 || envelope.Data.Messages[1] != "plain" {
		t.Fatalf("unexpected output: %s", out)
	}
	if message, ok := envelope.Data.Messages[0].(map[string]any); !ok || message["command"] != "ping" {
		t.Fatalf("JSON message not parsed: %s", out)
	}

	// The app closes the socket after two replies without a close frame.
	_, err = executeAppTest(t, newAppRequestCommand(), "demo", "/ws", "--websocket", "--send", "update", "--count", "3")
	if err == nil {
		t.Fatal("interrupted send reported success")
	}
	if code, _, details := classifyError(err); code != client.ErrCodeConnectionError || details["category"] != "unknown_outcome" || details["retryable"] != false {
		t.Fatalf("interrupted send: %v, %v", err, details)
	}

	_, err = executeAppTest(t, newAppRequestCommand(), "demo", "/drop", "--websocket")
	if err == nil {
		t.Fatal("interrupted listen reported success")
	}
	if code, _, details := classifyError(err); code != client.ErrCodeConnectionError || details["category"] == "unknown_outcome" {
		t.Fatalf("interrupted listen: %v, %v", err, details)
	}

	// gorilla refuses this header before dialing, so nothing reached the app.
	_, err = executeAppTest(t, newAppRequestCommand(), "demo", "/ws", "--websocket", "--send", "x", "-H", "Sec-WebSocket-Key: x")
	if _, _, details := classifyError(err); err == nil || details["category"] == "unknown_outcome" {
		t.Fatalf("failed dial reported as unknown outcome: %v, %v", err, details)
	}
}

func TestAppRequestWebSocketBinary(t *testing.T) {
	appIngressTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		// Echo three messages with their type, then send terminal-like frames.
		for range [3]int{} {
			kind, message, err := conn.ReadMessage()
			if err != nil {
				return
			}
			_ = conn.WriteMessage(kind, message)
		}
		for _, frame := range []string{"0 ", "0}", "0\xe2", `{"a":1}`, "0done", "0after"} {
			_ = conn.WriteMessage(websocket.BinaryMessage, []byte(frame))
		}
		_, _, _ = conn.ReadMessage()
	})
	run := func(args ...string) (string, []any) {
		t.Helper()
		out, err := executeAppTest(t, newAppRequestCommand(), append([]string{"demo", "/ws", "--websocket",
			"--send", "first", "--send-binary", "7365636f6e64", "--send", "third"}, args...)...)
		if err != nil {
			t.Fatal(err)
		}
		var envelope struct {
			Data struct {
				Messages  []any
				StoppedBy string `json:"stopped_by"`
			}
		}
		if err := json.Unmarshal([]byte(out), &envelope); err != nil {
			t.Fatal(err)
		}
		return envelope.Data.StoppedBy, envelope.Data.Messages
	}

	stoppedBy, messages := run("--binary-as-text", "--until", "done")
	want := []any{"first", "second", "third", "0 ", "0}", "0\uFFFD", map[string]any{"a": float64(1)}, "0done"}
	if stoppedBy != "until" || !reflect.DeepEqual(messages, want) {
		t.Fatalf("stopped by %s with %#v", stoppedBy, messages)
	}
	_, messages = run("--count", "2")
	if want := []any{"first", "[6 bytes of binary data not shown; use --binary-as-text]"}; !reflect.DeepEqual(messages, want) {
		t.Fatalf("default output: %#v", messages)
	}
}

func TestAppRequestGuardrailsDoNotConnect(t *testing.T) {
	_, connections := appTestServer(t, nil, nil)
	for _, args := range [][]string{
		{"demo", "http://example.com/x"},
		{"demo", "//example.com/x"},
		{"demo", "/a/../../api/states"},
		{"demo", "/a/%2e%2e/b"},
		{"../supervisor", "/"},
		{"demo"},
		{"demo", "/", "-X", "TRACE"},
		{"demo", "/", "-H", "Authorization"},
		{"demo", "/", "-H", "X-Bad\r\nInjected: 1"},
		{"demo", "/", "-X", "POST", "-H", "X-Bad: a\x01b"},
		{"demo", "/", "--send", "x"},
		{"demo", "/", "--listen", "1s"},
		{"demo", "/", "--send-binary", "00"},
		{"demo", "/", "--binary-as-text"},
		{"demo", "/", "--until", "x"},
		{"demo", "/", "--websocket", "--until", "("},
		{"demo", "/", "--websocket", "--send-binary", "0"},
		{"demo", "/", "--websocket", "-d", "{}"},
		{"demo", "/", "--websocket", "--count", "-1"},
		{"demo", "/", "--timeout", "0s"},
		{"demo", "/", "-X", "DELETE"}, // needs confirmation
	} {
		if _, err := executeAppTest(t, newAppRequestCommand(), args...); err == nil {
			t.Errorf("accepted %q", args)
		}
	}

	_, err := executeAppTest(t, newAppRequestCommand(), "demo", "/", "--timeout", "0s")
	if code, message, _ := classifyError(err); code != "INPUT_ERROR" || !strings.Contains(message, "--timeout must be positive") {
		t.Fatalf("invalid --timeout: %s, %s", code, message)
	}

	out, err := executeAppTest(t, newAppRequestCommand(), "demo", "/api/x", "-X", "POST", "-d", `{"password":"private-value","n":1}`, "-H", "Authorization: Bearer private-value", "--plan")
	if err != nil || strings.Contains(out, "private-value") || !strings.Contains(out, `"would_change": true`) || !strings.Contains(out, `"n": 1`) {
		t.Fatalf("unsafe POST plan: %s, %v", out, err)
	}
	out, err = executeAppTest(t, newAppRequestCommand(), "demo", "/api/x?apikey=private-value&n=1", "--plan")
	if err != nil || strings.Contains(out, "private-value") || !strings.Contains(out, "n=1") {
		t.Fatalf("query credential in plan: %s, %v", out, err)
	}
	out, err = executeAppTest(t, newAppRequestCommand(), "demo", "/api/x", "-X", "DELETE", "--dry-run")
	if err != nil || !strings.Contains(out, `"requires_confirmation": true`) {
		t.Fatalf("DELETE plan: %s, %v", out, err)
	}
	out, err = executeAppTest(t, newAppRequestCommand(), "demo", "/ws", "--websocket", "--send", "42[\"login\",\"private-value\"]", "--plan")
	if err != nil || strings.Contains(out, "private-value") {
		t.Fatalf("unsafe WebSocket plan: %s, %v", out, err)
	}
	// 31323334 is all digits, as hex and decoded, so it would show if read as JSON.
	out, err = executeAppTest(t, newAppRequestCommand(), "demo", "/ws", "--websocket", "--send-binary", "7b2261223a317d", "--send-binary", "31323334", "--plan")
	if err != nil || strings.Contains(out, "7b22") || strings.Contains(out, `"a"`) || strings.Contains(out, "1234") || !strings.Contains(out, `"would_change": true`) {
		t.Fatalf("binary payload in plan: %s, %v", out, err)
	}
	_, err = executeAppTest(t, newAppRequestCommand(), "demo", "/ws", "--websocket", "--send-binary", "private-value")
	if code, message, _ := classifyError(err); code != "INPUT_ERROR" || strings.Contains(message, "private-value") {
		t.Fatalf("invalid hex: %s, %s", code, message)
	}
	out, err = executeAppTest(t, newAppRequestCommand(), "demo", "/ws", "--websocket", "--plan")
	if err != nil || !strings.Contains(out, `"would_change": false`) {
		t.Fatalf("listen-only WebSocket plan: %s, %v", out, err)
	}
	if connections.Load() != 0 {
		t.Fatal("rejected input or a plan connected to Home Assistant")
	}
}

func TestDecodeAppBody(t *testing.T) {
	for _, tc := range []struct {
		data   string
		binary bool
		want   any
	}{
		{"", false, nil},
		{`{"a":1}`, false, map[string]any{"a": json.Number("1")}},
		{"OK", false, "OK"},
		{`{"a":1} trailing`, false, `{"a":1} trailing`},
		{"0}", false, "0}"},
		{"{}]", false, "{}]"},
		{"{\"a\":1}\n", false, map[string]any{"a": json.Number("1")}},
		{"\xff\xfe", false, "[2 bytes of binary data not shown]"},
		{"text", true, "[4 bytes of binary data not shown; use --binary-as-text]"},
	} {
		got := decodeAppBody([]byte(tc.data), tc.binary)
		if gotJSON, _ := json.Marshal(got); string(gotJSON) != func() string { b, _ := json.Marshal(tc.want); return string(b) }() {
			t.Errorf("decodeAppBody(%q) = %#v, want %#v", tc.data, got, tc.want)
		}
	}
}
