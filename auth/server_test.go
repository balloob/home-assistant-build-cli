package auth

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/home-assistant/hab/client"
)

func TestWaitForCallbackTimesOut(t *testing.T) {
	_, err := (&OAuthCallbackServer{}).WaitForCallback(time.Millisecond)
	var apiErr *client.APIError
	if !errors.As(err, &apiErr) || apiErr.Code != client.ErrCodeTimeout || !strings.Contains(apiErr.Message, "1ms") || !strings.Contains(apiErr.SuggestedFix, "hab auth login") {
		t.Fatalf("error = %#v, want a timeout that says how to log in again", err)
	}
}
