package client

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func shortRetryWaits(t *testing.T, wait time.Duration) {
	t.Helper()
	previous := gatewayRetryWaits
	gatewayRetryWaits = []time.Duration{wait, wait, wait}
	t.Cleanup(func() { gatewayRetryWaits = previous })
}

// sequenceServer answers request n with statuses[n], repeating the last one,
// and counts the requests it receives.
func sequenceServer(t *testing.T, statuses ...int) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	count := &atomic.Int32{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := int(count.Add(1)) - 1
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(statuses[min(n, len(statuses)-1)])
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(server.Close)
	return server, count
}

// dropServer reads each request, then closes the connection without answering,
// with a TCP reset if reset is true.
func dropServer(t *testing.T, reset bool) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	count := &atomic.Int32{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		conn, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		if reset {
			_ = conn.(*net.TCPConn).SetLinger(0)
		}
		_ = conn.Close()
	}))
	t.Cleanup(server.Close)
	return server, count
}

func TestGetIsRetriedOnGatewayErrors(t *testing.T) {
	shortRetryWaits(t, time.Millisecond)
	for name, get := range map[string]func(*RestClient) error{
		"Get": func(c *RestClient) error { _, err := c.Get("config"); return err },
		"RequestContext": func(c *RestClient) error {
			_, err := c.RequestContext(context.Background(), http.MethodGet, "config", nil)
			return err
		},
		"DownloadFile": func(c *RestClient) error {
			_, err := c.DownloadFile(context.Background(), "backup/download/x", url.Values{}, filepath.Join(t.TempDir(), "file"))
			return err
		},
	} {
		server, count := sequenceServer(t, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout, http.StatusOK)
		if err := get(NewRestClient(server.URL, "test")); err != nil || count.Load() != 4 {
			t.Errorf("%s: err %v after %d requests, want success after 4", name, err, count.Load())
		}

		server, count = sequenceServer(t, http.StatusBadGateway)
		var apiErr *APIError
		if err := get(NewRestClient(server.URL, "test")); !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusBadGateway || count.Load() != 4 {
			t.Errorf("%s: err %v after %d requests, want a 502 after 4", name, err, count.Load())
		}

		server, count = sequenceServer(t, http.StatusInternalServerError)
		if err := get(NewRestClient(server.URL, "test")); err == nil || count.Load() != 1 {
			t.Errorf("%s: a 500 was sent %d times, want once", name, count.Load())
		}
	}
}

func TestGetRetryStopsWithContext(t *testing.T) {
	shortRetryWaits(t, time.Hour)
	server, count := sequenceServer(t, http.StatusBadGateway)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	_, err := NewRestClient(server.URL, "test").RequestContext(ctx, http.MethodGet, "config", nil)
	if !errors.Is(err, context.DeadlineExceeded) || count.Load() != 1 {
		t.Fatalf("got %v after %d requests", err, count.Load())
	}
}

func TestWritesAreSentOnce(t *testing.T) {
	shortRetryWaits(t, time.Millisecond)
	upload := filepath.Join(t.TempDir(), "backup.tar")
	if err := os.WriteFile(upload, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	writes := map[string]func(*RestClient) error{
		"POST":   func(c *RestClient) error { _, err := c.Post("services/light/toggle", map[string]any{}); return err },
		"PUT":    func(c *RestClient) error { _, err := c.Put("x", map[string]any{}); return err },
		"DELETE": func(c *RestClient) error { _, err := c.Delete("x"); return err },
		"RequestContext POST": func(c *RestClient) error {
			_, err := c.RequestContext(context.Background(), http.MethodPost, "x", nil)
			return err
		},
		"UploadFile": func(c *RestClient) error {
			_, err := c.UploadFile(context.Background(), "backup/upload", url.Values{}, upload, nil)
			return err
		},
	}
	for name, write := range writes {
		for _, status := range []int{http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout} {
			server, count := sequenceServer(t, status)
			if err := write(NewRestClient(server.URL, "test")); err == nil || count.Load() != 1 {
				t.Errorf("%s got %d: err %v after %d requests, want one", name, status, err, count.Load())
			}
		}
		for _, reset := range []bool{false, true} {
			server, count := dropServer(t, reset)
			if err := write(NewRestClient(server.URL, "test")); err == nil || count.Load() != 1 {
				t.Errorf("%s dropped (reset %v): err %v after %d requests, want one", name, reset, err, count.Load())
			}
		}
	}
}

func restartUnknown(err error) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.Category == "unknown_outcome" && apiErr.DetailsMap()["retryable"] == false
}

func TestRestart(t *testing.T) {
	for _, status := range []int{200, 502, 503, 504, 400, 401, 500} {
		server, count := sequenceServer(t, status)
		err := NewRestClient(server.URL, "test").Restart()
		if (err == nil) != (status == 200) || count.Load() != 1 || restartUnknown(err) != isGatewayStatus(status) {
			t.Errorf("status %d: err %v after %d requests", status, err, count.Load())
		}
	}
	for _, reset := range []bool{false, true} {
		server, count := dropServer(t, reset)
		if err := NewRestClient(server.URL, "test").Restart(); !restartUnknown(err) || count.Load() != 1 {
			t.Errorf("dropped (reset %v): err %v after %d requests", reset, err, count.Load())
		}
	}
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	if err := NewRestClient(closed.URL, "test").Restart(); err == nil {
		t.Error("a refused connection counted as a restart")
	}
}

// A connection that drops during the TLS handshake never carried the request.
func TestRestartDroppedDuringHandshake(t *testing.T) {
	for _, reset := range []bool{false, true} {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			for {
				conn, err := listener.Accept()
				if err != nil {
					return
				}
				_, _ = conn.Read(make([]byte, 1024)) // the ClientHello
				if reset {
					_ = conn.(*net.TCPConn).SetLinger(0)
				}
				_ = conn.Close()
			}
		}()
		err = NewRestClientWithOptions("https://"+listener.Addr().String(), "test", 5*time.Second, false).Restart()
		var apiErr *APIError
		if err == nil || errors.As(err, &apiErr) {
			t.Errorf("reset %v: got %v, want a plain failure", reset, err)
		}
		_ = listener.Close()
	}
}

// A reverse proxy speaks TLS and HTTP/2; a drop after the request still counts.
func TestRestartDroppedOverHTTP2(t *testing.T) {
	var proto atomic.Value
	var server *httptest.Server
	server = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proto.Store(r.Proto)
		server.CloseClientConnections()
	}))
	server.EnableHTTP2 = true
	server.StartTLS()
	defer server.Close()
	if err := NewRestClientWithOptions(server.URL, "test", 5*time.Second, false).Restart(); !restartUnknown(err) || proto.Load() != "HTTP/2.0" {
		t.Fatalf("over %v: %v", proto.Load(), err)
	}
}

// A restart request that times out may have restarted Home Assistant only if
// it was sent.
func TestRestartTimeout(t *testing.T) {
	release := make(chan struct{})
	var count atomic.Int32
	held := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		<-release
	}))
	defer held.Close()
	defer close(release)

	// Accepts connections and says nothing, so the TLS handshake never ends.
	silent, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = silent.Close() }()

	for _, test := range []struct {
		url  string
		sent bool
	}{
		{held.URL, true},
		{"https://" + silent.Addr().String(), false},
	} {
		err := NewRestClientWithOptions(test.url, "test", 300*time.Millisecond, true).Restart()
		var apiErr *APIError
		unknown := errors.As(err, &apiErr) && apiErr.Category == "unknown_outcome"
		if err == nil || unknown != test.sent {
			t.Errorf("sent %v: got %v", test.sent, err)
		}
		if unknown && (apiErr.Retryable || apiErr.Code != ErrCodeTimeout) {
			t.Errorf("retryable %v, code %s", apiErr.Retryable, apiErr.Code)
		}
	}
	if count.Load() != 1 {
		t.Errorf("%d requests, want one", count.Load())
	}
}

func TestWebSocketConnectRetriesOnlyGatewayErrors(t *testing.T) {
	shortRetryWaits(t, time.Millisecond)
	for _, test := range []struct {
		status, failures, wantRequests int
		connects                       bool
	}{
		{http.StatusBadGateway, 2, 3, true},
		{http.StatusServiceUnavailable, 99, 4, false},
		{http.StatusInternalServerError, 99, 1, false},
	} {
		var count atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if int(count.Add(1)) <= test.failures {
				w.WriteHeader(test.status)
				return
			}
			conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
			if err != nil {
				t.Error(err)
				return
			}
			defer func() { _ = conn.Close() }()
			if err := testAuthenticate(conn); err != nil {
				t.Error(err)
			}
		}))
		client := NewWebSocketClient(server.URL, "test")
		err := client.Connect()
		if (err == nil) != test.connects || int(count.Load()) != test.wantRequests {
			t.Errorf("status %d: err %v after %d requests", test.status, err, count.Load())
		}
		if err == nil {
			// The server closes after authentication.
			select {
			case <-client.Disconnected():
			case <-time.After(5 * time.Second):
				t.Error("a closed connection was not reported")
			}
			_ = client.Close()
		}
		server.Close()
	}
}
