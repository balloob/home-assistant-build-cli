package client

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/gorilla/websocket"
	log "github.com/sirupsen/logrus"
)

// MaxAppResponseBytes limits HTTP bodies and the combined WebSocket payload.
const MaxAppResponseBytes = 10 << 20

// Even empty messages take up space in the collected result.
const maxAppWSMessages = 4096

// AppIngress is the ingress address of a running app and a session that
// authenticates requests through it. Never print the session.
type AppIngress struct {
	URL     string // ends with "/"
	Session string
	Timeout time.Duration // for an HTTP answer or a WebSocket handshake
}

func ingressURL(base, path string) string { return strings.TrimRight(base+path, "/") + "/" }

// AppResponse is an app's answer to an HTTP request through ingress.
type AppResponse struct {
	Status   int
	Header   http.Header
	Body     []byte // nil when TooLarge
	TooLarge bool   // the body was larger than MaxAppResponseBytes
}

// AppWSMessage is one WebSocket message, sent or received.
type AppWSMessage struct {
	Binary bool
	Data   []byte
}

// AppWSResult is what an app sent before hab stopped listening.
type AppWSResult struct {
	Messages    []AppWSMessage
	StoppedBy   string // "count", "until", "listen_timeout", "too_large" or "closed"
	CloseCode   int    // set when the app closed the connection with a close frame
	CloseReason string
}

// appInfo is the part of the Supervisor's app info that ingress needs.
type appInfo struct {
	installed   bool
	state       string
	ingressPath string
}

func (a appInfo) running() bool { return a.state == "started" || a.state == "" }

func getAppInfo(ws *WebSocketClient, slug string) (appInfo, error) {
	result, err := ws.SendCommand("supervisor/api", map[string]any{
		"endpoint": fmt.Sprintf("/addons/%s/info", slug),
		"method":   "get",
	})
	if err != nil {
		return appInfo{}, err
	}
	data, ok := result.(map[string]any)
	if !ok {
		return appInfo{}, errUnexpectedResponse
	}
	// The Supervisor also answers for store apps that are not installed, with no version.
	version, _ := data["version"].(string)
	state, _ := data["state"].(string)
	// ingress_entry is the app's root; ingress_url appends the page its web UI opens on.
	path, _ := data["ingress_entry"].(string)
	if path == "" {
		path, _ = data["ingress_url"].(string)
	}
	return appInfo{installed: version != "", state: state, ingressPath: path}, nil
}

// createIngressSession opens a Supervisor ingress session, which
// authenticates requests through the ingress URL of any app.
func createIngressSession(ws *WebSocketClient) (string, error) {
	result, err := ws.SendCommand("supervisor/api", map[string]any{
		"endpoint": "/ingress/session",
		"method":   "post",
	})
	if err != nil {
		return "", &APIError{Code: ErrCodeConnectionError, Message: fmt.Sprintf("failed to create ingress session: %s", err)}
	}
	data, _ := result.(map[string]any)
	session, _ := data["session"].(string)
	if session == "" {
		return "", &APIError{Code: ErrCodeAPIError, Message: "the Supervisor returned no ingress session"}
	}
	log.Debug("Created ingress session successfully")
	return session, nil
}

// DiscoverAppIngress finds the ingress URL of a running app and opens an
// ingress session for it. baseURL is the HA instance URL, token its access token.
func DiscoverAppIngress(baseURL, token, slug string) (*AppIngress, error) {
	base := strings.TrimRight(baseURL, "/")
	// The REST /api/hassio/ proxy often rejects long-lived tokens,
	// but the WebSocket supervisor/api command works reliably.
	ws := NewWebSocketClient(base, token)
	if err := ws.Connect(); err != nil {
		return nil, err
	}
	defer ws.Close()

	app, err := getAppInfo(ws, slug)
	switch {
	case err != nil:
		return nil, err
	case !app.installed:
		return nil, &APIError{Code: ErrCodeNotFound, Message: fmt.Sprintf("app %s is not installed", slug)}
	case !app.running():
		return nil, &APIError{Code: ErrCodeAPIError, Message: fmt.Sprintf("app %s is not running (state: %s); start it with 'hab app start %s'", slug, app.state, slug)}
	case app.ingressPath == "":
		return nil, &APIError{Code: ErrCodeAPIError, Message: fmt.Sprintf("app %s has no ingress, so hab cannot reach its API", slug)}
	}
	session, err := createIngressSession(ws)
	if err != nil {
		return nil, err
	}
	return &AppIngress{URL: ingressURL(base, app.ingressPath), Session: session, Timeout: DefaultTimeout}, nil
}

// Ingress forwards every request header to the app, including Authorization,
// so only the ingress session authenticates these requests: the Home
// Assistant token never reaches the app.
func (a *AppIngress) header(header http.Header) http.Header {
	h := header.Clone()
	if h == nil {
		h = http.Header{}
	}
	cookie := "ingress_session=" + a.Session
	if existing := h.Get("Cookie"); existing != "" {
		cookie = existing + "; " + cookie
	}
	h.Set("Cookie", cookie)
	return h
}

// Request sends one HTTP request to the app. path is relative to the app's
// root, such as "/api/stats", and may carry a query string. Redirects are not
// followed, so the caller sees them.
func (a *AppIngress) Request(method, path string, header http.Header, body []byte) (*AppResponse, error) {
	req, err := http.NewRequest(method, a.URL+strings.TrimPrefix(path, "/"), bytes.NewReader(body))
	if err != nil {
		return nil, &APIError{Code: ErrCodeInputError, Message: "invalid app request"}
	}
	req.Header = a.header(header)
	httpClient := &http.Client{
		Timeout:       a.Timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, a.requestError(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, MaxAppResponseBytes+1))
	if err != nil {
		return nil, a.requestError(err)
	}
	if len(data) > MaxAppResponseBytes {
		return &AppResponse{Status: resp.StatusCode, Header: resp.Header, TooLarge: true}, nil
	}
	return &AppResponse{Status: resp.StatusCode, Header: resp.Header, Body: data}, nil
}

// Transport errors can contain the ingress URL and user-supplied query credentials.
func (a *AppIngress) requestError(err error) *APIError {
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return &APIError{Code: ErrCodeTimeout, Message: fmt.Sprintf("the app did not answer within %s", a.Timeout)}
	}
	return &APIError{Code: ErrCodeConnectionError, Message: "connection to the app failed"}
}

// A lost connection after a send leaves the app's state unknown.
func (a *AppIngress) interruptedSend(err error, message string) *APIError {
	return &APIError{
		Code:         a.requestError(err).Code,
		Message:      message,
		Category:     "unknown_outcome",
		Details:      map[string]any{"retryable": false},
		SuggestedFix: "Read the affected resource before retrying.",
	}
}

// WebSocket connects to a WebSocket of the app, sends each message in order,
// then collects what the app sends until it has count messages (0 for no
// limit), a message matches until (nil for no pattern), listen elapses, or the
// app closes the connection.
func (a *AppIngress) WebSocket(path string, header http.Header, send []AppWSMessage, count int, until *regexp.Regexp, listen time.Duration) (*AppWSResult, error) {
	wsURL := a.URL + strings.TrimPrefix(path, "/")
	if rest, ok := strings.CutPrefix(wsURL, "http"); ok {
		wsURL = "ws" + rest // http→ws, https→wss
	}
	dialer := websocket.Dialer{HandshakeTimeout: a.Timeout}
	conn, resp, err := dialer.Dial(wsURL, a.header(header))
	if err != nil {
		if resp != nil {
			// gorilla keeps up to 1 KiB of the refusal's body.
			body, _ := io.ReadAll(resp.Body)
			return nil, &APIError{
				Code:       ErrCodeAPIError,
				Message:    fmt.Sprintf("the app refused the WebSocket connection with HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body))),
				StatusCode: resp.StatusCode,
			}
		}
		return nil, a.requestError(err)
	}
	defer conn.Close()
	conn.SetReadLimit(MaxAppResponseBytes)

	if err := conn.SetWriteDeadline(time.Now().Add(a.Timeout)); err != nil {
		return nil, a.requestError(err)
	}

	for i, message := range send {
		kind := websocket.TextMessage
		if message.Binary {
			kind = websocket.BinaryMessage
		}
		if err := conn.WriteMessage(kind, message.Data); err != nil {
			failure := a.interruptedSend(err, fmt.Sprintf("Could not finish sending message %d of %d. Check the app's state before retrying.", i+1, len(send)))
			failure.Details["cause"] = err.Error()
			return nil, failure
		}
	}

	result := &AppWSResult{StoppedBy: "count"}
	remaining := MaxAppResponseBytes
	_ = conn.SetReadDeadline(time.Now().Add(listen))
	for count == 0 || len(result.Messages) < count {
		kind, data, err := conn.ReadMessage()
		if err != nil {
			var netErr net.Error
			var closeErr *websocket.CloseError
			switch {
			case errors.As(err, &netErr) && netErr.Timeout():
				result.StoppedBy = "listen_timeout"
			case errors.Is(err, websocket.ErrReadLimit):
				result.StoppedBy = "too_large"
			case errors.As(err, &closeErr) && (closeErr.Code == websocket.CloseNormalClosure || closeErr.Code == websocket.CloseNoStatusReceived):
				result.StoppedBy, result.CloseCode, result.CloseReason = "closed", closeErr.Code, closeErr.Text
			default:
				if len(send) > 0 {
					return nil, a.interruptedSend(err, "The connection to the app ended after sending. Check the app's state before retrying.")
				}
				return nil, a.requestError(err)
			}
			return result, nil
		}
		if len(data) > remaining || len(result.Messages) == maxAppWSMessages {
			result.StoppedBy = "too_large"
			return result, nil
		}
		remaining -= len(data)
		result.Messages = append(result.Messages, AppWSMessage{Binary: kind == websocket.BinaryMessage, Data: data})
		// shortcut: each message is matched alone, so a match split across two
		// messages is missed; match a sliding window if that becomes a problem.
		if until != nil && until.Match(data) {
			result.StoppedBy = "until"
			break
		}
	}
	_ = conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""), time.Now().Add(time.Second))
	return result, nil
}
