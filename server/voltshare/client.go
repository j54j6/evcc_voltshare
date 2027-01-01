package voltshare

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	requestTimeout       = 10 * time.Second
	maxBackendResponse   = 8 << 20
	codeControllerExists = "controller_exists"
	codeInvalidDevice    = "invalid_device"
	maxErrorLength       = 200
)

type RPCError struct {
	Status int
	Code   string
}

func (e *RPCError) Error() string {
	return e.Code
}

func hasCode(err error, code string) bool {
	rpcErr, ok := errors.AsType[*RPCError](err)
	if !ok {
		return false
	}
	return rpcErr.Code == code
}

// ValidateBackendURL accepts https URLs, and http only for localhost, 127.0.0.1 and hosts ending in .test or .internal.
func ValidateBackendURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("backend url: %w", err)
	}

	if u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" {
		return errors.New("backend url: must be scheme and host only")
	}

	if u.Scheme == "https" {
		return nil
	}

	if u.Scheme != "http" {
		return errors.New("backend url: must use https")
	}

	host := strings.ToLower(u.Hostname())
	if host == "localhost" || host == "127.0.0.1" || strings.HasSuffix(host, ".test") || strings.HasSuffix(host, ".internal") {
		return nil
	}

	return errors.New("backend url: http is only allowed for local test hosts")
}

type Client struct {
	baseURL     string
	anonKey     string
	evccVersion string
	httpClient  *http.Client
}

// NewClient validates the backend URL and returns a client that never follows redirects.
func NewClient(baseURL, anonKey, evccVersion string) (*Client, error) {
	if err := ValidateBackendURL(baseURL); err != nil {
		return nil, err
	}

	httpClient := &http.Client{
		Timeout: requestTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	client := &Client{
		baseURL:     strings.TrimSuffix(baseURL, "/"),
		anonKey:     anonKey,
		evccVersion: evccVersion,
		httpClient:  httpClient,
	}
	return client, nil
}

type Command struct {
	CommandID string          `json:"commandId"`
	Method    string          `json:"method"`
	Path      string          `json:"path"`
	Body      json.RawMessage `json:"body"`
}

type PollResult struct {
	Linked          bool      `json:"linked"`
	ChargepointID   string    `json:"chargepointId"`
	GuestLoadpoints []int     `json:"guestLoadpoints"`
	Commands        []Command `json:"commands"`
}

func (c *Client) Register(ctx context.Context, controllerID, secret string) error {
	params := map[string]any{
		"p_controller_id": controllerID,
		"p_secret":        secret,
		"p_evcc_version":  c.evccVersion,
	}
	return c.call(ctx, "controller_register", params, nil)
}

func (c *Client) SetPairingCode(ctx context.Context, controllerID, secret, pairingCode string) (time.Time, error) {
	params := map[string]any{
		"p_controller_id": controllerID,
		"p_secret":        secret,
		"p_pairing_code":  pairingCode,
	}

	var result struct {
		ExpiresAt time.Time `json:"expiresAt"`
	}
	err := c.call(ctx, "controller_set_pairing_code", params, &result)
	return result.ExpiresAt, err
}

func (c *Client) Poll(ctx context.Context, controllerID, secret string) (PollResult, error) {
	params := map[string]any{
		"p_controller_id": controllerID,
		"p_secret":        secret,
		"p_evcc_version":  c.evccVersion,
	}

	var result PollResult
	err := c.call(ctx, "controller_poll", params, &result)
	return result, err
}

func (c *Client) CompleteCommand(ctx context.Context, controllerID, secret, commandID string, status int, body json.RawMessage) error {
	params := map[string]any{
		"p_controller_id":   controllerID,
		"p_secret":          secret,
		"p_command_id":      commandID,
		"p_response_status": status,
		"p_response_body":   body,
	}
	return c.call(ctx, "controller_complete_command", params, nil)
}

func (c *Client) ReportState(ctx context.Context, controllerID, secret string, state json.RawMessage) error {
	params := map[string]any{
		"p_controller_id": controllerID,
		"p_secret":        secret,
		"p_state":         state,
	}
	return c.call(ctx, "controller_report_state", params, nil)
}

func (c *Client) SyncSessions(ctx context.Context, controllerID, secret string, sessions []json.RawMessage) (int, error) {
	params := map[string]any{
		"p_controller_id": controllerID,
		"p_secret":        secret,
		"p_sessions":      sessions,
	}

	var result struct {
		Stored int `json:"stored"`
	}
	err := c.call(ctx, "controller_sync_sessions", params, &result)
	return result.Stored, err
}

func (c *Client) call(ctx context.Context, function string, params map[string]any, result any) error {
	body, err := json.Marshal(params)
	if err != nil {
		return err
	}

	uri := c.baseURL + "/rest/v1/rpc/" + function
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, uri, bytes.NewReader(body))
	if err != nil {
		return err
	}

	req.Header.Set("apikey", c.anonKey)
	req.Header.Set("Authorization", "Bearer "+c.anonKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "voltshare-evcc/"+c.evccVersion)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("%s: %w", function, err)
	}
	defer resp.Body.Close()

	responseBody, err := io.ReadAll(io.LimitReader(resp.Body, maxBackendResponse))
	if err != nil {
		return fmt.Errorf("%s: %w", function, err)
	}

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return &RPCError{Status: resp.StatusCode, Code: errorCode(resp.StatusCode, responseBody)}
	}

	if result == nil || len(bytes.TrimSpace(responseBody)) == 0 {
		return nil
	}

	if err := json.Unmarshal(responseBody, result); err != nil {
		return fmt.Errorf("%s: invalid response: %w", function, err)
	}
	return nil
}

func errorCode(status int, body []byte) string {
	var message struct {
		Message string `json:"message"`
	}

	if err := json.Unmarshal(body, &message); err != nil || message.Message == "" {
		return fmt.Sprintf("http_%d", status)
	}
	return shorten(message.Message)
}

// shorten caps backend and error texts before they reach logs or the published status.
func shorten(text string) string {
	if len(text) <= maxErrorLength {
		return text
	}
	return strings.ToValidUTF8(text[:maxErrorLength], "")
}
