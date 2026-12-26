package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-resty/resty/v2"
	log "github.com/sirupsen/logrus"
)

const (
	// DefaultTimeout is the default request timeout
	DefaultTimeout = 30 * time.Second
)

// RestClient is an HTTP client for the Home Assistant REST API.
// After initialization, concurrent Get/Post/Put/Delete calls are safe.
type RestClient struct {
	BaseURL   string
	Token     string
	Timeout   time.Duration
	VerifySSL bool
	client    *resty.Client
	clientMu  sync.Once
}

// NewRestClient creates a new REST client
func NewRestClient(baseURL, token string) *RestClient {
	return &RestClient{
		BaseURL:   baseURL,
		Token:     token,
		Timeout:   DefaultTimeout,
		VerifySSL: true,
	}
}

// NewRestClientWithOptions creates a REST client with custom options
func NewRestClientWithOptions(baseURL, token string, timeout time.Duration, verifySSL bool) *RestClient {
	return &RestClient{
		BaseURL:   baseURL,
		Token:     token,
		Timeout:   timeout,
		VerifySSL: verifySSL,
	}
}

func (c *RestClient) getClient() *resty.Client {
	c.clientMu.Do(func() {
		c.client = resty.New()
		c.client.SetTimeout(c.Timeout)
		c.client.SetBaseURL(c.BaseURL)
		c.client.SetHeader("Authorization", "Bearer "+c.Token)
		c.client.SetHeader("Content-Type", "application/json")
		c.client.SetHeader("Accept", "application/json")

		if cfg := tlsConfig(c.VerifySSL); cfg != nil {
			c.client.SetTLSClientConfig(cfg)
		}

		// Response logging
		c.client.OnAfterResponse(func(client *resty.Client, resp *resty.Response) error {
			log.WithFields(log.Fields{
				"status":     resp.StatusCode(),
				"time":       resp.Time(),
				"url":        resp.Request.URL,
				"method":     resp.Request.Method,
				"bodyLength": len(resp.Body()),
			}).Debug("REST response")
			return nil
		})
	})
	return c.client
}

// Get makes a GET request
func (c *RestClient) Get(endpoint string) (interface{}, error) {
	return c.request("GET", endpoint, nil)
}

// Post makes a POST request
func (c *RestClient) Post(endpoint string, body interface{}) (interface{}, error) {
	return c.request("POST", endpoint, body)
}

// Put makes a PUT request
func (c *RestClient) Put(endpoint string, body interface{}) (interface{}, error) {
	return c.request("PUT", endpoint, body)
}

// Delete makes a DELETE request
func (c *RestClient) Delete(endpoint string) (interface{}, error) {
	return c.request("DELETE", endpoint, nil)
}

func (c *RestClient) request(method, endpoint string, body interface{}) (interface{}, error) {
	url := fmt.Sprintf("/api/%s", endpoint)

	req := c.getClient().R()

	if body != nil {
		req.SetBody(body)
	}

	log.WithFields(log.Fields{
		"method": method,
		"url":    c.BaseURL + url,
	}).Debug("REST request")

	resp, err := c.execute(req, method, url)
	if err != nil {
		return nil, fmt.Errorf("request failed: %w", err)
	}

	return c.handleResponse(resp)
}

// execute sends req, retrying a GET while a proxy answers for a Home Assistant
// that is down. Other methods may change something, so they are sent once.
func (c *RestClient) execute(req *resty.Request, method, url string) (resp *resty.Response, err error) {
	err = retryGateway(req.Context(), func() (int, error) {
		resp, err = req.Execute(method, url)
		if err != nil || method != http.MethodGet {
			return 0, err
		}
		return resp.StatusCode(), nil
	})
	return resp, err
}

func (c *RestClient) handleResponse(resp *resty.Response) (interface{}, error) {
	if resp.StatusCode() == http.StatusNoContent {
		return nil, nil
	}

	// Check for errors
	if resp.StatusCode() >= 400 {
		return nil, c.handleError(resp)
	}

	// Check content type
	contentType := resp.Header().Get("Content-Type")
	if contentType == "" || !isJSONContentType(contentType) {
		// Return as string
		return string(resp.Body()), nil
	}

	// Parse JSON
	var result interface{}
	if err := json.Unmarshal(resp.Body(), &result); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}

	return result, nil
}

func (c *RestClient) handleError(resp *resty.Response) error {
	statusCode := resp.StatusCode()

	// Try to extract structured error message from JSON first,
	// falling back to the raw response body.
	var errResp struct {
		Message string `json:"message"`
		Errors  []any  `json:"errors"`
	}
	var body string
	if err := json.Unmarshal(resp.Body(), &errResp); err == nil && errResp.Message != "" {
		body = errResp.Message
	} else {
		body = string(resp.Body())
	}

	baseDetails := map[string]any{
		"status_code": statusCode,
		"transport":   "rest",
	}
	// The message names only the first validation error. The list has all
	// of them, each with its path in the posted config.
	if len(errResp.Errors) > 0 {
		baseDetails["errors"] = errResp.Errors
	}

	switch statusCode {
	case http.StatusUnauthorized:
		return &APIError{
			Code:              ErrCodeAuthenticationError,
			Message:           "Authentication failed: " + body,
			Details:           baseDetails,
			Category:          "authentication",
			Retryable:         false,
			LikelyCause:       "Access token is missing, expired, or invalid for this Home Assistant instance.",
			SuggestedFix:      "Run auth status and refresh or login again before retrying.",
			SuggestedCommands: []string{"hab auth status --json", "hab auth refresh --json", "hab auth login"},
			Transport:         "rest",
			StatusCode:        statusCode,
		}
	case http.StatusForbidden:
		return &APIError{
			Code:                ErrCodePermissionDenied,
			Message:             "Permission denied: " + body,
			Details:             baseDetails,
			Category:            "authorization",
			Retryable:           false,
			LikelyCause:         "Token is valid but does not have permission for this operation.",
			SuggestedFix:        "Use a token with the required privileges or run this command with an admin account.",
			PrerequisiteMissing: "required_permissions",
			Transport:           "rest",
			StatusCode:          statusCode,
		}
	case http.StatusNotFound:
		return &APIError{
			Code:         ErrCodeNotFound,
			Message:      "Resource not found: " + body,
			Details:      baseDetails,
			Category:     "not_found",
			Retryable:    false,
			LikelyCause:  "The target resource ID does not exist or is from a different Home Assistant instance.",
			SuggestedFix: "List resources first and retry with an ID from current discovery output.",
			Transport:    "rest",
			StatusCode:   statusCode,
		}
	case http.StatusBadRequest:
		return &APIError{
			Code:         ErrCodeValidationError,
			Message:      "Bad request: " + body,
			Details:      baseDetails,
			Category:     "validation",
			Retryable:    false,
			LikelyCause:  "Input payload or flags do not match the expected schema.",
			SuggestedFix: "Inspect command docs and action schema, then resend with valid fields.",
			Transport:    "rest",
			StatusCode:   statusCode,
		}
	default:
		retryable := statusCode == http.StatusTooManyRequests || statusCode >= http.StatusInternalServerError
		return &APIError{
			Code:         ErrCodeAPIError,
			Message:      fmt.Sprintf("API error (%d): %s", statusCode, body),
			Details:      baseDetails,
			Category:     "api",
			Retryable:    retryable,
			LikelyCause:  "Home Assistant API returned an unexpected error response.",
			SuggestedFix: "Retry if this was a transient backend error; otherwise inspect system health and logs.",
			Transport:    "rest",
			StatusCode:   statusCode,
		}
	}
}

func isJSONContentType(contentType string) bool {
	return strings.HasPrefix(contentType, "application/json")
}

// ---------------------------------------------------------------------------
// Typed response helpers – eliminate the repeated "call + type-assert +
// unexpected response type" boilerplate in every high-level method.
// ---------------------------------------------------------------------------

// getMap issues a GET and asserts the result is a map.
func (c *RestClient) getMap(endpoint string) (map[string]interface{}, error) {
	result, err := c.Get(endpoint)
	if err != nil {
		return nil, err
	}
	if m, ok := result.(map[string]interface{}); ok {
		return m, nil
	}
	return nil, errUnexpectedResponse
}

// getList issues a GET and asserts the result is a slice.
func (c *RestClient) getList(endpoint string) ([]interface{}, error) {
	result, err := c.Get(endpoint)
	if err != nil {
		return nil, err
	}
	if arr, ok := result.([]interface{}); ok {
		return arr, nil
	}
	return nil, errUnexpectedResponse
}

// postMap issues a POST and asserts the result is a map.
func (c *RestClient) postMap(endpoint string, body interface{}) (map[string]interface{}, error) {
	result, err := c.Post(endpoint, body)
	if err != nil {
		return nil, err
	}
	if m, ok := result.(map[string]interface{}); ok {
		return m, nil
	}
	return nil, errUnexpectedResponse
}

// High-level API methods

// GetConfig returns the Home Assistant configuration
func (c *RestClient) GetConfig() (map[string]interface{}, error) {
	return c.getMap("config")
}

// GetStates returns all entity states
func (c *RestClient) GetStates() ([]interface{}, error) {
	return c.getList("states")
}

// GetState returns the state of a specific entity
func (c *RestClient) GetState(entityID string) (map[string]interface{}, error) {
	return c.getMap("states/" + entityID)
}

// GetServices returns all available services
func (c *RestClient) GetServices() ([]interface{}, error) {
	return c.getList("services")
}

// CallService calls a service
func (c *RestClient) CallService(domain, service string, data map[string]interface{}) (interface{}, error) {
	endpoint := fmt.Sprintf("services/%s/%s", domain, service)
	return c.Post(endpoint, data)
}

// CallServiceWithResponse calls a service and requests its response data.
// Home Assistant reads return_response from the query string, not the body.
func (c *RestClient) CallServiceWithResponse(domain, service string, data map[string]interface{}) (interface{}, error) {
	endpoint := fmt.Sprintf("services/%s/%s?return_response", domain, service)
	return c.Post(endpoint, data)
}

// CheckConfig validates the Home Assistant configuration
func (c *RestClient) CheckConfig() (map[string]interface{}, error) {
	return c.postMap("config/core/check_config", nil)
}

// Home Assistant can stop before it answers. The caller must verify an
// unconfirmed restart before reporting success.
func (c *RestClient) Restart() error {
	var sent atomic.Bool
	ctx := httptrace.WithClientTrace(context.Background(), &httptrace.ClientTrace{
		WroteRequest: func(info httptrace.WroteRequestInfo) { sent.Store(info.Err == nil) },
	})
	_, err := c.RequestContext(ctx, http.MethodPost, "services/homeassistant/restart", nil)
	if err == nil {
		return nil
	}
	var apiErr *APIError
	var netErr net.Error
	switch {
	case errors.As(err, &apiErr) && isGatewayStatus(apiErr.StatusCode):
		unconfirmed := RestartUnconfirmed(apiErr.Code, fmt.Sprintf("Gateway returned HTTP %d. Home Assistant may still restart.", apiErr.StatusCode))
		unconfirmed.StatusCode = apiErr.StatusCode
		return unconfirmed
	case sent.Load() && droppedRestartResponse(err):
		return RestartUnconfirmed(ErrCodeConnectionError, "The connection closed before Home Assistant confirmed the restart.")
	case sent.Load() && errors.As(err, &netErr) && netErr.Timeout():
		return RestartUnconfirmed(ErrCodeTimeout, "The restart request was sent, but Home Assistant did not answer in time. It may still restart.")
	}
	return err
}

// RestartUnconfirmed reports a restart that was requested but not seen to
// happen. It is not retryable: a retry could restart Home Assistant twice.
func RestartUnconfirmed(code, message string) *APIError {
	return &APIError{
		Code:              code,
		Message:           message,
		Category:          "unknown_outcome",
		Details:           map[string]any{"retryable": false},
		SuggestedFix:      "Do not restart again. Check 'hab system health --json' until it answers, then the Home Assistant logs.",
		SuggestedCommands: []string{"hab system health --json", "hab system logs"},
	}
}

func droppedRestartResponse(err error) bool {
	var opErr *net.OpError
	if errors.As(err, &opErr) {
		return opErr.Op == "read" && !opErr.Timeout()
	}
	return errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)
}

// GetErrorLog returns the HA system error log.
// HA 2025.10+ (with supervisor) uses /api/hassio/core/logs/latest.
// Older installs use the now-removed /api/error_log endpoint.
// We try the new supervisor endpoint first and fall back to the legacy one.
func (c *RestClient) GetErrorLog() (string, error) {
	// Try supervisor endpoint (HA 2025.10+)
	result, err := c.Get("hassio/core/logs/latest")
	if err == nil {
		if s, ok := result.(string); ok {
			return s, nil
		}
		return fmt.Sprintf("%v", result), nil
	}

	// Fall back to legacy endpoint (pre-2024.4)
	result, err = c.Get("error_log")
	if err != nil {
		return "", err
	}
	if s, ok := result.(string); ok {
		return s, nil
	}
	return fmt.Sprintf("%v", result), nil
}

// GetHistory returns the state history for an entity
func (c *RestClient) GetHistory(entityID string, startTime, endTime string) ([]interface{}, error) {
	endpoint := "history/period"
	if startTime != "" {
		endpoint = "history/period/" + startTime
	}

	// Build query params
	q := url.Values{}
	if entityID != "" {
		q.Set("filter_entity_id", entityID)
	}
	if endTime != "" {
		q.Set("end_time", endTime)
	}
	if encoded := q.Encode(); encoded != "" {
		endpoint += "?" + encoded
	}

	return c.getList(endpoint)
}

// GetLogbook returns logbook entries, optionally filtered by entity and time range
func (c *RestClient) GetLogbook(entityID string, startTime, endTime string) ([]interface{}, error) {
	endpoint := "logbook"
	if startTime != "" {
		endpoint = "logbook/" + startTime
	}

	q := url.Values{}
	if entityID != "" {
		q.Set("entity", entityID)
	}
	if endTime != "" {
		q.Set("end_time", endTime)
	}
	if encoded := q.Encode(); encoded != "" {
		endpoint += "?" + encoded
	}

	return c.getList(endpoint)
}

// RenderTemplate renders a Jinja2 template using the Home Assistant template engine
func (c *RestClient) RenderTemplate(template string) (string, error) {
	body := map[string]interface{}{"template": template}
	result, err := c.Post("template", body)
	if err != nil {
		return "", err
	}
	if s, ok := result.(string); ok {
		return s, nil
	}
	return fmt.Sprintf("%v", result), nil
}

// Config Flow methods

// ConfigFlowCreate starts a new config flow for an integration
func (c *RestClient) ConfigFlowCreate(handler string) (map[string]interface{}, error) {
	body := map[string]interface{}{
		"handler": handler,
	}
	return c.postMap("config/config_entries/flow", body)
}

// ConfigFlowStep submits data to a config flow step
func (c *RestClient) ConfigFlowStep(flowID string, data map[string]interface{}) (map[string]interface{}, error) {
	return c.postMap("config/config_entries/flow/"+flowID, data)
}

// ConfigEntryOptionsFlowStart starts the options flow of an existing config
// entry. The handler is the entry ID; the reply is the first step.
func (c *RestClient) ConfigEntryOptionsFlowStart(entryID string) (map[string]interface{}, error) {
	return c.postMap("config/config_entries/options/flow", map[string]interface{}{
		"handler": entryID,
	})
}

// ConfigEntryOptionsFlowStep submits the fields of the current options-flow
// step. The server accepts form fields only: a repeated handler is rejected.
func (c *RestClient) ConfigEntryOptionsFlowStep(flowID string, data map[string]interface{}) (map[string]interface{}, error) {
	return c.postMap("config/config_entries/options/flow/"+flowID, data)
}

// ConfigEntryOptionsFlowAbort abandons an options flow that will not be finished.
func (c *RestClient) ConfigEntryOptionsFlowAbort(flowID string) error {
	_, err := c.Delete("config/config_entries/options/flow/" + flowID)
	return err
}

// ConfigEntryDelete deletes a config entry by ID
func (c *RestClient) ConfigEntryDelete(entryID string) error {
	_, err := c.Delete("config/config_entries/entry/" + entryID)
	return err
}

// ConfigEntryReload reloads a config entry by ID
func (c *RestClient) ConfigEntryReload(entryID string) (map[string]interface{}, error) {
	return c.postMap("config/config_entries/entry/"+entryID+"/reload", nil)
}

// GetEvents returns all registered event types and their listener counts
func (c *RestClient) GetEvents() ([]interface{}, error) {
	return c.getList("events")
}

// FireEvent fires a custom event on the Home Assistant event bus
func (c *RestClient) FireEvent(eventType string, data map[string]interface{}) error {
	if data == nil {
		data = map[string]interface{}{}
	}
	_, err := c.Post("events/"+eventType, data)
	return err
}
