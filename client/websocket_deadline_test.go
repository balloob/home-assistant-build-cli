package client

import (
	"context"
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// A peer that never answers must end in the caller's deadline, even when the
// dialer's own copy of that deadline fires a moment before ctx.Err() is set.
// Under load the race showed up in 5 to 109 of 200 connects before the fix.
func TestConnectContextDeadlineIsATimeout(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			t.Cleanup(func() { _ = conn.Close() })
		}
	}()

	var wrong atomic.Int32
	var wg sync.WaitGroup
	for range 200 {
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
		t.Fatalf("%d of 200 connects did not report the deadline", n)
	}
}
