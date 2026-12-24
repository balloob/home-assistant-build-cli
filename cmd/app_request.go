package cmd

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/home-assistant/hab/client"
	"github.com/home-assistant/hab/internal/redact"
	"github.com/home-assistant/hab/output"
	"github.com/spf13/cobra"
	"golang.org/x/net/http/httpguts"
)

type appRequestFlags struct {
	method, data, until     string
	headers                 []string
	send                    []appSend
	websocket, binaryAsText bool
	count                   int
	listen, timeout         time.Duration
	plan, dryRun, force     bool
}

type appSend struct {
	value  string
	binary bool // value is hex, sent as a binary message
}

// appSendValue backs --send and --send-binary with one list, so messages go out
// in command-line order. String is empty so payloads are never echoed.
type appSendValue struct {
	sends  *[]appSend
	binary bool
}

func (v appSendValue) Set(value string) error {
	*v.sends = append(*v.sends, appSend{value, v.binary})
	return nil
}
func (appSendValue) String() string { return "" }
func (appSendValue) Type() string   { return "stringArray" }

func newAppRequestCommand() *cobra.Command {
	f := &appRequestFlags{}
	cmd := &cobra.Command{
		Use:   "request <slug> <path>",
		Short: "Send a request to an app's API through ingress",
		Long: `Send an HTTP request, or open a WebSocket, to an app through Home Assistant
ingress, the way the app's web UI reaches it. Use it to inspect apps whose API
is only exposed through ingress.

The path is relative to the app's root and may include a query string. hab
opens an ingress session for the request and never prints it. The Home
Assistant token is not sent to the app.

HTTP prints the status, headers and body, with JSON bodies parsed. Redirects
are not followed. --timeout (default 30s) limits the wait for the answer; a
change that times out may still complete in the app. A status of 400 or more fails the command. --data that is
valid JSON is sent as application/json unless --header sets Content-Type.
DELETE asks for confirmation; pass --force to skip it.

--websocket sends each --send (text) and --send-binary (hex) message once
connected, in the order given, then prints what the app sends until --count
messages arrive, a message matches --until, --listen elapses, or the app closes
the connection. Binary messages are shown only with --binary-as-text, which
decodes them as UTF-8, replacing invalid bytes. --until matches each message on
its own, so it misses text split across two messages.

HTTP output omits bodies over 10 MiB. WebSocket output retains up to 10 MiB
of payload across at most 4096 messages. Text output shortens nested JSON; use --json to read a body in full.`,
		Example: `  hab app request ccab4aaf_frigate /api/stats
  hab app request a0d7b954_adguard /control/status
  hab app request a0d7b954_adguard /control/protection --method POST --data '{"enabled":false}' --plan
  hab app request 5c53de3b_esphome /ws --websocket --send '{"command":"ping","message_id":"1"}' --count 2

  # Run a command in a ttyd terminal. The terminal echoes what is typed, so
  # --until waits for text that only the output has. $'...' is bash syntax.
  hab app request a0d7b954_ssh /ws --websocket -H 'Sec-WebSocket-Protocol: tty' \
    --send '{"AuthToken":"","columns":160,"rows":40}' --send $'0echo done-$((40+2))\r' \
    --binary-as-text --until done-42`,
		Args: func(cmd *cobra.Command, args []string) error {
			if err := cobra.ExactArgs(2)(cmd, args); err != nil {
				return err
			}
			if err := appSlugArgs(cmd, args[:1]); err != nil {
				return err
			}
			return validateAppPath(args[1])
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			return runAppRequest(cmd, args[0], args[1], f)
		},
	}
	cmd.Flags().StringVarP(&f.method, "method", "X", http.MethodGet, "HTTP method: GET, HEAD, OPTIONS, POST, PUT, PATCH or DELETE")
	cmd.Flags().StringVarP(&f.data, "data", "d", "", "Request body")
	cmd.Flags().StringArrayVarP(&f.headers, "header", "H", nil, "Request header as 'Name: value' (repeatable)")
	cmd.Flags().BoolVar(&f.websocket, "websocket", false, "Open a WebSocket instead of sending an HTTP request")
	cmd.Flags().Var(appSendValue{sends: &f.send}, "send", "WebSocket text message to send once connected (repeatable, sent in order)")
	cmd.Flags().Var(appSendValue{sends: &f.send, binary: true}, "send-binary", "WebSocket binary message to send, in hex (repeatable, in order with --send)")
	cmd.Flags().BoolVar(&f.binaryAsText, "binary-as-text", false, "Show binary WebSocket messages as UTF-8 text")
	cmd.Flags().StringVar(&f.until, "until", "", "Stop after the first WebSocket message that matches this regular expression")
	cmd.Flags().IntVar(&f.count, "count", 0, "Stop after this many WebSocket messages (0: use the listen and response limits)")
	cmd.Flags().DurationVar(&f.listen, "listen", 5*time.Second, "How long to collect WebSocket messages")
	cmd.Flags().DurationVar(&f.timeout, "timeout", client.DefaultTimeout, "Maximum time to wait for the app's HTTP answer, WebSocket handshake, or WebSocket writes")
	cmd.Flags().BoolVarP(&f.force, "force", "f", false, "Skip the DELETE confirmation")
	cmd.MarkFlagsMutuallyExclusive("websocket", "method")
	cmd.MarkFlagsMutuallyExclusive("websocket", "data")
	registerMutationPlanFlags(cmd, &f.plan, &f.dryRun)
	annotateAppCommand(cmd, "write")
	return cmd
}

// validateAppPath keeps the request inside the app: ingress forwards it to
// the app, and a ".." segment could climb out of the app's ingress prefix.
func validateAppPath(path string) error {
	u, err := url.Parse(path)
	if err != nil || u.Scheme != "" || u.Host != "" || u.Opaque != "" {
		return fmt.Errorf("invalid path; give a path relative to the app, such as /api/stats")
	}
	if slices.Contains(strings.Split(u.Path, "/"), "..") {
		return fmt.Errorf("invalid path; '..' segments are not allowed")
	}
	return nil
}

func parseAppRequestHeaders(values []string) (http.Header, error) {
	header := http.Header{}
	for _, value := range values {
		name, content, ok := strings.Cut(value, ":")
		name, content = strings.TrimSpace(name), strings.TrimSpace(content)
		// Values are not echoed: they often carry credentials.
		if !ok || !httpguts.ValidHeaderFieldName(name) || !httpguts.ValidHeaderFieldValue(content) {
			return nil, fmt.Errorf("invalid --header; use 'Name: value'")
		}
		header.Add(name, content)
	}
	return header, nil
}

func runAppRequest(cmd *cobra.Command, slug, path string, f *appRequestFlags) error {
	method := strings.ToUpper(f.method)
	if !slices.Contains([]string{"GET", "HEAD", "OPTIONS", "POST", "PUT", "PATCH", "DELETE"}, method) {
		return fmt.Errorf("unsupported --method %q; use GET, HEAD, OPTIONS, POST, PUT, PATCH or DELETE", f.method)
	}
	if !f.websocket && slices.ContainsFunc([]string{"send", "send-binary", "binary-as-text", "until", "count", "listen"}, cmd.Flags().Changed) {
		return client.NewError(client.ErrCodeInputError, "--send, --send-binary, --binary-as-text, --until, --count and --listen need --websocket")
	}
	if f.count < 0 || f.listen <= 0 || f.timeout <= 0 {
		return client.NewError(client.ErrCodeInputError, "--count must not be negative, and --listen and --timeout must be positive")
	}
	header, err := parseAppRequestHeaders(f.headers)
	if err != nil {
		return err
	}
	sends := make([]client.AppWSMessage, len(f.send))
	for i, send := range f.send {
		sends[i] = client.AppWSMessage{Binary: send.binary, Data: []byte(send.value)}
		if send.binary {
			// The value is not echoed: it may carry credentials.
			if sends[i].Data, err = hex.DecodeString(send.value); err != nil {
				return client.NewError(client.ErrCodeInputError, "invalid --send-binary; give an even number of hex digits, such as 0d0a")
			}
		}
	}
	var until *regexp.Regexp
	if cmd.Flags().Changed("until") {
		if until, err = regexp.Compile(f.until); err != nil {
			return client.NewError(client.ErrCodeInputError, "invalid --until: "+err.Error())
		}
	}
	if f.data != "" && json.Valid([]byte(f.data)) && header.Get("Content-Type") == "" {
		header.Set("Content-Type", "application/json")
	}
	// Reads can be retried freely; anything else may change the app.
	changes := len(f.send) > 0 || (!f.websocket && !slices.Contains([]string{"GET", "HEAD", "OPTIONS"}, method))
	textMode := getTextMode()

	shownPath := planPath(path)
	if planRequested(f.plan, f.dryRun) {
		inputs := map[string]any{"headers": appHeaderMap(header)}
		steps := []string{fmt.Sprintf("Open an ingress session for app %s.", slug)}
		if f.websocket {
			shown := make([]any, len(f.send))
			for i, send := range f.send {
				shown[i] = redact.Hidden
				if !send.binary {
					shown[i] = planMessage(send.value)
				}
			}
			inputs["send"] = shown
			steps = append(steps, fmt.Sprintf("Open a WebSocket to %s, send %d message(s), and collect messages for up to %s.", shownPath, len(f.send), f.listen))
		} else {
			inputs["method"] = method
			if f.data != "" {
				inputs["data"] = planMessage(f.data)
			}
			steps = append(steps, fmt.Sprintf("Send %s %s to the app.", method, shownPath))
		}
		printMutationPlan(MutationPlan{
			WouldChange:          changes,
			Target:               map[string]any{"slug": slug, "path": shownPath},
			Inputs:               inputs,
			Steps:                steps,
			RequiresConfirmation: method == http.MethodDelete && !f.force,
		}, textMode, "app")
		return nil
	}
	if method == http.MethodDelete {
		if err := confirmAction(f.force, fmt.Sprintf("Send DELETE %s to app %s?", shownPath, slug), "app request"); err != nil {
			return err
		}
	}

	creds, err := getCredentials()
	if err != nil || creds == nil {
		return err
	}
	ingress, err := client.DiscoverAppIngress(creds.URL, creds.AccessToken, slug)
	if err != nil {
		return err
	}
	ingress.Timeout = f.timeout
	ctx := output.EnvelopeContext{Operation: "request", ResourceType: "app"}

	if f.websocket {
		// The client marks a failure after sending as an unknown outcome itself.
		result, err := ingress.WebSocket(path, header, sends, f.count, until, f.listen)
		if err != nil {
			return err
		}
		messages := make([]any, len(result.Messages))
		for i, message := range result.Messages {
			messages[i] = decodeAppMessage(message, f.binaryAsText)
		}
		data := map[string]any{"messages": messages, "stopped_by": result.StoppedBy}
		if result.CloseCode != 0 {
			data["close_code"] = result.CloseCode
		}
		if result.CloseReason != "" {
			data["close_reason"] = result.CloseReason
		}
		output.PrintOutputWithContext(data, textMode, "", ctx)
		return nil
	}

	response, err := ingress.Request(method, path, header, []byte(f.data))
	if err != nil && changes {
		return managementMutationError(err)
	} else if err != nil {
		return err
	}
	body := decodeAppBody(response.Body, false)
	if response.TooLarge {
		body = fmt.Sprintf("[body over %d MiB not shown]", client.MaxAppResponseBytes>>20)
	}
	data := map[string]any{"status": response.Status, "headers": appHeaderMap(response.Header), "body": body}
	if response.Status >= 400 {
		// Text mode prints only the message, so it carries the start of the body.
		detail, ok := body.(string)
		if !ok && body != nil {
			detail = string(bytes.TrimSpace(response.Body))
		}
		if len(detail) > 1000 {
			detail = strings.ToValidUTF8(detail[:1000], "") + "…"
		}
		message := fmt.Sprintf("app %s answered HTTP %d %s", slug, response.Status, http.StatusText(response.Status))
		if detail != "" {
			message += ": " + detail
		}
		return &client.APIError{Code: client.ErrCodeAPIError, Message: message, StatusCode: response.Status, Details: map[string]any{"response": data}}
	}
	output.PrintOutputWithContext(data, textMode, "", ctx)
	return nil
}

// appHeaderMap flattens headers for output and hides credentials such as
// Authorization or Set-Cookie.
func appHeaderMap(header http.Header) map[string]any {
	result := make(map[string]any, len(header))
	for name, values := range header {
		result[name] = strings.Join(values, ", ")
	}
	return redact.Map(result)
}

// decodeAppMessage renders one WebSocket message.
func decodeAppMessage(message client.AppWSMessage, binaryAsText bool) any {
	if !message.Binary || !binaryAsText {
		return decodeAppBody(message.Data, message.Binary)
	}
	text := bytes.ToValidUTF8(message.Data, []byte("\uFFFD"))
	switch value := decodeAppBody(text, false).(type) {
	case map[string]any, []any:
		return value
	}
	// Terminal output is not a JSON scalar: ttyd echoes a space as "0 ", which
	// would decode to the number 0.
	return string(text)
}

// decodeAppBody parses JSON, keeps other text as a string, and replaces
// binary data with a note. Only WebSocket messages are marked binary.
func decodeAppBody(data []byte, binary bool) any {
	if len(data) == 0 {
		return nil
	}
	if binary {
		return fmt.Sprintf("[%d bytes of binary data not shown; use --binary-as-text]", len(data))
	}
	if !utf8.Valid(data) {
		return fmt.Sprintf("[%d bytes of binary data not shown]", len(data))
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber() // keep large IDs exact
	var value any
	// Not decoder.More(), which is false before a stray "}" or "]" and would
	// drop it.
	if decoder.Decode(&value) == nil {
		if _, err := decoder.Token(); err == io.EOF {
			return value
		}
	}
	return string(data)
}

// planMessage shows JSON, whose credential fields the plan redacts; other
// text is hidden whole, since hab cannot tell which part of it is secret.
func planMessage(message string) any {
	var value any
	if json.Unmarshal([]byte(message), &value) != nil {
		return redact.Hidden
	}
	return value
}

// planPath hides query parameters that carry credentials, such as ?apikey=,
// wherever a plan or prompt shows the path.
func planPath(path string) string {
	base, query, ok := strings.Cut(path, "?")
	if !ok {
		return path
	}
	params := strings.Split(query, "&")
	for i, param := range params {
		name, _, _ := strings.Cut(param, "=")
		if key, err := url.QueryUnescape(name); err == nil && redact.Sensitive(key) {
			params[i] = name + "=" + redact.Hidden
		}
	}
	return base + "?" + strings.Join(params, "&")
}
