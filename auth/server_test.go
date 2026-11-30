package auth

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestWaitForCallbackTimesOut(t *testing.T) {
	if _, err := (&OAuthCallbackServer{}).WaitForCallback(time.Millisecond); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("error = %v, want a deadline error", err)
	}
}
