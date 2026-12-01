package cmd

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/home-assistant/hab/auth"
	"github.com/home-assistant/hab/client"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

func TestExecutableName(t *testing.T) {
	tests := []struct {
		name string
		arg0 string
		want string
	}{
		{name: "empty arg", arg0: "", want: "hab"},
		{name: "unix path", arg0: "/usr/local/bin/hab", want: "hab"},
		{name: "windows path", arg0: `C:\Program Files\hab\hab.exe`, want: "hab.exe"},
		{name: "bare name", arg0: "hab", want: "hab"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := executableName(tt.arg0); got != tt.want {
				t.Errorf("executableName(%q) = %q, want %q", tt.arg0, got, tt.want)
			}
		})
	}
}

func TestClassifyErrorIncludesDetails(t *testing.T) {
	err := &client.APIError{
		Code:              client.ErrCodeValidationError,
		Message:           "validation failed",
		Details:           map[string]any{"line": 12},
		Category:          "validation",
		SuggestedFix:      "Fix payload",
		SuggestedCommands: []string{"hab action docs light.turn_on --json"},
	}

	code, msg, details := classifyError(err)
	if code != client.ErrCodeValidationError {
		t.Fatalf("code = %q, want %q", code, client.ErrCodeValidationError)
	}
	if msg != "validation failed" {
		t.Fatalf("msg = %q, want validation failed", msg)
	}
	if details["line"] != 12 {
		t.Fatalf("details = %#v, want line 12", details)
	}
	if details["category"] != "validation" {
		t.Fatalf("details = %#v, want category validation", details)
	}
	if details["suggested_fix"] != "Fix payload" {
		t.Fatalf("details = %#v, want suggested_fix", details)
	}
}

func TestClassifyErrorUnreadableCredentials(t *testing.T) {
	err := fmt.Errorf("failed to load credentials: %w", &auth.UnreadableCredentialsError{URL: "https://ha.example.com"})

	code, msg, details := classifyError(err)
	if code != client.ErrCodeAuthRequired {
		t.Fatalf("code = %q, want %q", code, client.ErrCodeAuthRequired)
	}
	want := "hab auth login --url https://ha.example.com"
	if !strings.Contains(msg, want) {
		t.Fatalf("msg = %q, want it to include %q", msg, want)
	}
	commands, _ := details["suggested_commands"].([]string)
	if len(commands) != 1 || commands[0] != want {
		t.Fatalf("details = %#v, want suggested command %q", details, want)
	}
}

func TestClassifyErrorTimeout(t *testing.T) {
	code, msg, details := classifyError(context.DeadlineExceeded)
	if code != client.ErrCodeTimeout {
		t.Fatalf("code = %q, want %q", code, client.ErrCodeTimeout)
	}
	if msg == "" {
		t.Fatal("expected non-empty timeout message")
	}
	if details["retryable"] != true {
		t.Fatalf("details = %#v, want retryable true", details)
	}
}

func TestClassifyErrorTimeoutByType(t *testing.T) {
	for _, tc := range []struct {
		err     error
		timeout bool
	}{
		{fmt.Errorf("--timeout must be positive"), false},
		{fmt.Errorf("invalid timeout or diff-limit"), false},
		{fmt.Errorf("waiting: %w", context.DeadlineExceeded), true},
		{&url.Error{Op: "Get", URL: "http://ha", Err: &net.OpError{Op: "read", Err: os.ErrDeadlineExceeded}}, true},
		{&url.Error{Op: "Get", URL: "http://ha", Err: &net.OpError{Op: "dial", Err: errors.New("connection refused")}}, false},
	} {
		code, msg, _ := classifyError(tc.err)
		if (code == client.ErrCodeTimeout) != tc.timeout {
			t.Errorf("classifyError(%q) = %s, want timeout %v", tc.err, code, tc.timeout)
		}
		// A message that only mentions a timeout must reach the user unchanged,
		// and a real timeout must keep its cause.
		if !tc.timeout && strings.Contains(tc.err.Error(), "timeout") && msg != tc.err.Error() {
			t.Errorf("classifyError(%q) replaced the message with %q", tc.err, msg)
		}
		if tc.timeout && !strings.Contains(msg, tc.err.Error()) {
			t.Errorf("classifyError(%q) dropped the cause: %q", tc.err, msg)
		}
	}
}

func TestClassifyErrorFlagPrefix(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{
		{fmt.Errorf("--port is required"), client.ErrCodeInputError},
		{fmt.Errorf("--timeout must be positive"), client.ErrCodeInputError},
		{fmt.Errorf("failed to load dashboard"), client.ErrCodeUnknownError},
	} {
		if code, _, _ := classifyError(tc.err); code != tc.want {
			t.Errorf("classifyError(%q) = %s, want %s", tc.err, code, tc.want)
		}
	}
}

// Cobra's checks and a command's own flag checks are input errors; once a
// command has started, its other errors keep their codes.
func TestRunRootErrorCodes(t *testing.T) {
	for _, name := range []string{"HAB_URL", "HAB_TOKEN", "HAB_REFRESH_TOKEN", "SUPERVISOR_TOKEN"} {
		t.Setenv(name, "")
	}
	useLoginManager(t, auth.NewManager(t.TempDir()))
	for _, name := range []string{"text", "json"} {
		previous := viper.Get(name)
		t.Cleanup(func() { viper.Set(name, previous) })
	}
	previousTerminal := stdoutIsTerminalFunc
	stdoutIsTerminalFunc = func() bool { return false }
	t.Cleanup(func() { stdoutIsTerminalFunc = previousTerminal })
	// Executing adds cobra's default commands, which other tests don't expect.
	before := rootCmd.Commands()
	t.Cleanup(func() {
		for _, added := range rootCmd.Commands() {
			if !slices.Contains(before, added) {
				rootCmd.RemoveCommand(added)
			}
		}
		commandStarted = false
		rootCmd.SetArgs(nil)
	})
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"app", "list", "--bogus"}, client.ErrCodeInputError},
		{[]string{"app", "install"}, client.ErrCodeInputError},
		{[]string{"category", "list"}, client.ErrCodeInputError},
		{[]string{"entity", "update", "light.x"}, client.ErrCodeInputError},
		{[]string{"entity", "get"}, client.ErrCodeInputError},
		{[]string{"todo", "update", "todo.x", "item"}, client.ErrCodeInputError},
		{[]string{"app", "logs", "core_mosquitto"}, client.ErrCodeAuthRequired},
	} {
		commandStarted = false
		viper.Set("json", false)
		rootCmd.SetArgs(tc.args)
		if code, msg, _ := classifyError(runRoot()); code != tc.want {
			t.Errorf("%v: %s %q, want %s", tc.args, code, msg, tc.want)
		}
		// Non-interactive output defaults to JSON, even for errors from before the command started.
		if !viper.GetBool("json") {
			t.Errorf("%v: error not printed as JSON", tc.args)
		}
	}
}

func TestClassifyCancelledAPIError(t *testing.T) {
	err := client.NewCancelledError("delete area")
	code, msg, details := classifyError(err)
	if code != client.ErrCodeCancelled {
		t.Fatalf("code = %q, want %q", code, client.ErrCodeCancelled)
	}
	if msg == "" {
		t.Fatal("expected non-empty cancelled message")
	}
	if details["category"] != "cancellation" {
		t.Fatalf("details = %#v, want cancellation category", details)
	}
}

func TestClassifyConfirmationRequiredAPIError(t *testing.T) {
	err := client.NewConfirmationRequiredError("delete area", "Delete area kitchen?")
	code, _, details := classifyError(err)
	if code != client.ErrCodeConfirmationRequired {
		t.Fatalf("code = %q, want %q", code, client.ErrCodeConfirmationRequired)
	}
	if details["category"] != "confirmation" {
		t.Fatalf("details = %#v, want confirmation category", details)
	}
}

func TestDefaultOperationForCommand(t *testing.T) {
	leaf := &cobra.Command{Use: "list"}
	leaf.RunE = func(*cobra.Command, []string) error { return nil }
	if got := defaultOperationForCommand(leaf); got != "list" {
		t.Fatalf("defaultOperationForCommand = %q, want list", got)
	}

	meta := &cobra.Command{Use: "helper"}
	if got := defaultOperationForCommand(meta); got != "meta" {
		t.Fatalf("defaultOperationForCommand meta = %q, want meta", got)
	}
}

func TestDefaultResourceTypeForCommand(t *testing.T) {
	root := &cobra.Command{Use: "hab"}
	parent := &cobra.Command{Use: "entity"}
	child := &cobra.Command{Use: "list"}
	root.AddCommand(parent)
	parent.AddCommand(child)
	if got := defaultResourceTypeForCommand(child); got != "entity" {
		t.Fatalf("defaultResourceTypeForCommand = %q, want entity", got)
	}
}
