package client

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// A peer that never answers must end in the caller's deadline, even when the
// dialer's own copy of that deadline fires a moment before ctx.Err() is set.
// Before the fix, 5 to 109 of 200 such connects came back as connection errors.
func TestConnectContextDeadlineIsATimeout(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		var conns []net.Conn
		defer func() {
			for _, conn := range conns {
				_ = conn.Close()
			}
		}()
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			conns = append(conns, conn)
		}
	}()

	// More parallel connects exhaust ephemeral ports on Windows.
	const connects = 50
	var wrong atomic.Int32
	var wg sync.WaitGroup
	for range connects {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
			defer cancel()
			if err := NewWebSocketClient("http://"+listener.Addr().String(), "token").ConnectContext(ctx); !errors.Is(err, context.DeadlineExceeded) {
				wrong.Add(1)
			}
		}()
	}
	wg.Wait()
	if n := wrong.Load(); n > 0 {
		t.Fatalf("%d of %d connects did not report the deadline", n, connects)
	}
}

// A server that upgrades but never sends auth_required runs out the client's
// own timeout, which is a timeout too, not a connection error.
func TestConnectClientTimeoutIsATimeout(t *testing.T) {
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		<-release
	}))
	t.Cleanup(server.Close)
	ws := NewWebSocketClient(server.URL, "token")
	ws.Timeout = 100 * time.Millisecond
	var apiErr *APIError
	if err := ws.Connect(); !errors.As(err, &apiErr) || apiErr.Code != ErrCodeTimeout {
		t.Fatalf("error = %#v, want a timeout", err)
	}
}

// A peer that accepts TCP but never answers the upgrade runs out the
// client's own timeout during the handshake: a timeout, not a connection error.
func TestConnectHandshakeTimeoutIsATimeout(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		conn, err := listener.Accept()
		if err == nil {
			t.Cleanup(func() { _ = conn.Close() })
		}
	}()
	ws := NewWebSocketClient("http://"+listener.Addr().String(), "token")
	ws.Timeout = 100 * time.Millisecond
	var apiErr *APIError
	if err := ws.Connect(); !errors.As(err, &apiErr) || apiErr.Code != ErrCodeTimeout {
		t.Fatalf("error = %#v, want a timeout", err)
	}
}

func TestWSResponseErrorNormalizesTimeout(t *testing.T) {
	err := wsResponseError(&WSMessage{Error: &WSError{Code: "timeout", Message: "Timed out"}})
	if err.Code != ErrCodeTimeout || err.Category != "timeout" || !err.Retryable {
		t.Fatalf("error = %#v, want a retryable timeout", err)
	}
}
