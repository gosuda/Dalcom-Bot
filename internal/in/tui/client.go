package tui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"gosuda.org/dalbang/internal/port"
)

const (
	apiVersionHeader     = "1"
	maxResponseBytes     = 2 << 20
	defaultRedirectLimit = 10
)

// Client speaks the dalbang /v1 JSON and WebSocket protocol.
type Client struct {
	baseURL    string
	httpClient *http.Client
	transport  http.RoundTripper
	timeout    time.Duration

	refreshMu sync.Mutex

	mu sync.RWMutex
	// +checklocks:mu
	token string
	// +checklocks:mu
	refresh string
}

// BotItem is a bot returned by GET /v1/bots.
type BotItem struct {
	ID           port.BotID     `json:"id"`
	Name         string         `json:"name"`
	Model        port.ModelRef  `json:"model"`
	Instructions string         `json:"instructions"`
	Status       port.BotStatus `json:"status"`
}

// EventEnvelope is one live event frame from GET /v1/bots/{id}/events.
type EventEnvelope struct {
	Type        string          `json:"type"`
	Seq         int64           `json:"seq"`
	ID          port.EventID    `json:"id"`
	Kind        port.EventKind  `json:"kind"`
	KindVersion int             `json:"kind_version"`
	Time        time.Time       `json:"time"`
	Payload     json.RawMessage `json:"payload"`
	ReplyTo     string          `json:"reply_to"`
	Code        string          `json:"code"`
	Message     string          `json:"message"`
}

type jsonRequest struct {
	method string
	path   string
	in     any
	out    any
	auth   bool
}

type apiError struct {
	Status  int
	Code    string
	Message string
	Field   string
}

func (e *apiError) Error() string {
	if e.Message != "" {
		if e.Field != "" {
			return fmt.Sprintf("%s (%s): %s", e.Code, e.Field, e.Message)
		}

		return fmt.Sprintf("%s: %s", e.Code, e.Message)
	}

	return fmt.Sprintf("server answered HTTP %d", e.Status)
}

// NewClient constructs a Client targeting baseURL. Plaintext http:// is
// allowed only for loopback addresses so credentials and bearer tokens never
// cross a network in cleartext.
func NewClient(baseURL string, httpClient *http.Client) (*Client, error) {
	trimmed := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	u, err := url.Parse(trimmed)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, errors.New("server URL must be an http:// or https:// origin")
	}

	if u.Scheme == "http" && !isLoopbackHost(u.Hostname()) {
		return nil, errors.New("remote server URL must use https:// (http:// is allowed only for loopback)")
	}

	hc, transport, timeout := resolveHTTPClient(httpClient)

	return &Client{
		baseURL:    trimmed,
		httpClient: hc,
		transport:  transport,
		timeout:    timeout,
	}, nil
}

func resolveHTTPClient(hc *http.Client) (*http.Client, http.RoundTripper, time.Duration) {
	if hc == nil {
		hc = &http.Client{Timeout: 20 * time.Second}
	}

	transport := hc.Transport
	if transport == nil {
		transport = http.DefaultTransport
	}

	timeout := hc.Timeout
	if timeout <= 0 {
		timeout = 20 * time.Second
	}

	return hc, transport, timeout
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}

	addr, err := netip.ParseAddr(host)

	return err == nil && addr.IsLoopback()
}

func (c *Client) httpClientForDial() *http.Client {
	var clone http.Client
	if c.httpClient != nil {
		clone = *c.httpClient
	}

	callerRedirect := clone.CheckRedirect
	clone.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if callerRedirect != nil {
			if err := callerRedirect(req, via); err != nil {
				return err
			}
		} else if len(via) >= defaultRedirectLimit {
			return fmt.Errorf("stopped after %d redirects", defaultRedirectLimit)
		}

		if req == nil || req.URL == nil {
			return errors.New("redirect with missing URL")
		}

		scheme := strings.ToLower(req.URL.Scheme)
		switch scheme {
		case "https", "wss":
			return nil
		case "http", "ws":
			if isLoopbackHost(req.URL.Hostname()) {
				return nil
			}
			return fmt.Errorf(
				"redirect to cleartext %s://%s not allowed for non-loopback host: use https:// or wss://",
				scheme, req.URL.Host,
			)
		default:
			return fmt.Errorf(
				"redirect to unsupported scheme %q: only https/wss or loopback http/ws allowed",
				req.URL.Scheme,
			)
		}
	}

	return &clone
}

// SetAccessToken configures an existing bearer access token.
func (c *Client) SetAccessToken(token string) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.token = strings.TrimSpace(token)
}

// SetTokens configures both the bearer access token and refresh token.
func (c *Client) SetTokens(accessToken, refreshToken string) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.token = strings.TrimSpace(accessToken)
	c.refresh = strings.TrimSpace(refreshToken)
}

// AccessToken returns the active bearer token.
func (c *Client) AccessToken() string {
	c.mu.RLock()
	defer c.mu.RUnlock()

	return c.token
}

func (c *Client) tokens() (string, string) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	return c.token, c.refresh
}

// SignIn authenticates with email and password against POST /v1/sessions.
func (c *Client) SignIn(ctx context.Context, email, password string) error {
	var out struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
	}

	err := c.doJSON(ctx, jsonRequest{
		method: http.MethodPost,
		path:   "/v1/sessions",
		in:     map[string]string{"email": email, "password": password},
		out:    &out,
	})
	if err != nil {
		return err
	}

	c.SetTokens(out.AccessToken, out.RefreshToken)

	return nil
}

// SignOut ends the current session on the server, clearing local tokens even if
// the server cannot be reached.
func (c *Client) SignOut(ctx context.Context) error {
	err := c.doJSON(ctx, jsonRequest{
		method: http.MethodDelete,
		path:   "/v1/sessions/current",
		auth:   true,
	})
	c.SetTokens("", "")

	return err
}

// Me reads the signed-in account from GET /v1/me.
func (c *Client) Me(ctx context.Context) (port.Account, error) {
	var out port.Account
	err := c.doJSON(ctx, jsonRequest{
		method: http.MethodGet,
		path:   "/v1/me",
		out:    &out,
		auth:   true,
	})

	return out, err
}

// ListBots reads the caller's bots from GET /v1/bots.
func (c *Client) ListBots(ctx context.Context) ([]BotItem, error) {
	var out struct {
		Bots []BotItem `json:"bots"`
	}

	err := c.doJSON(ctx, jsonRequest{
		method: http.MethodGet,
		path:   "/v1/bots",
		out:    &out,
		auth:   true,
	})
	if err != nil {
		return nil, err
	}

	return out.Bots, nil
}

// ListModels reads offered models from GET /v1/models.
func (c *Client) ListModels(ctx context.Context) ([]port.ModelRef, error) {
	var out struct {
		Models []struct {
			Model port.ModelRef `json:"model"`
		} `json:"models"`
	}

	err := c.doJSON(ctx, jsonRequest{
		method: http.MethodGet,
		path:   "/v1/models",
		out:    &out,
		auth:   true,
	})
	if err != nil {
		return nil, err
	}

	models := make([]port.ModelRef, 0, len(out.Models))
	for _, m := range out.Models {
		models = append(models, m.Model)
	}

	return models, nil
}

// CreateBot creates a bot via POST /v1/bots.
func (c *Client) CreateBot(ctx context.Context, name string, model port.ModelRef, instructions string) (BotItem, error) {
	var out BotItem
	body := map[string]any{
		"name":         name,
		"avatar":       "",
		"model":        model,
		"instructions": instructions,
	}
	err := c.doJSON(ctx, jsonRequest{
		method: http.MethodPost,
		path:   "/v1/bots",
		in:     body,
		out:    &out,
		auth:   true,
	})

	return out, err
}

// PostMessage posts text to botID via POST /v1/bots/{id}/messages.
func (c *Client) PostMessage(ctx context.Context, botID port.BotID, text string) (port.TaskID, error) {
	var out struct {
		Task port.TaskID `json:"task_id"`
	}

	err := c.doJSON(ctx, jsonRequest{
		method: http.MethodPost,
		path:   "/v1/bots/" + url.PathEscape(string(botID)) + "/messages",
		in:     map[string]string{"text": text},
		out:    &out,
		auth:   true,
	})

	return out.Task, err
}

// StopTask stops taskID via POST /v1/tasks/{id}/stop.
func (c *Client) StopTask(ctx context.Context, taskID port.TaskID) error {
	return c.doJSON(ctx, jsonRequest{
		method: http.MethodPost,
		path:   "/v1/tasks/" + url.PathEscape(string(taskID)) + "/stop",
		auth:   true,
	})
}

// DecideApproval submits verdict on approvalID via POST /v1/approvals/{id}/decision.
func (c *Client) DecideApproval(ctx context.Context, approvalID port.ApprovalID, verdict port.Verdict) error {
	return c.doJSON(ctx, jsonRequest{
		method: http.MethodPost,
		path:   "/v1/approvals/" + url.PathEscape(string(approvalID)) + "/decision",
		in:     map[string]any{"verdict": verdict, "scope": nil},
		auth:   true,
	})
}

// WatchBotEvents streams events of botID after seq over WebSocket.
func (c *Client) WatchBotEvents(ctx context.Context, botID port.BotID, after int64, onEvent func(EventEnvelope)) error {
	wsURL, err := c.wsEventsURL(botID, after)
	if err != nil {
		return err
	}

	conn, err := c.dialBotSocket(ctx, wsURL)
	if err != nil {
		return err
	}
	defer func() { _ = conn.CloseNow() }()

	sentToken := c.AccessToken()
	authPayload, err := json.Marshal(map[string]string{
		"type":         "auth",
		"access_token": sentToken,
	})
	if err != nil {
		return err
	}

	if err := conn.Write(ctx, websocket.MessageText, authPayload); err != nil {
		return err
	}

	return c.consumeWatchFrames(ctx, conn, sentToken, onEvent)
}

func (c *Client) dialBotSocket(ctx context.Context, wsURL string) (*websocket.Conn, error) {
	conn, resp, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPClient: c.httpClientForDial(),
		HTTPHeader: http.Header{"Dalbang-Api": {apiVersionHeader}},
	})
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		return nil, err
	}

	conn.SetReadLimit(maxResponseBytes)

	return conn, nil
}

func (c *Client) consumeWatchFrames(ctx context.Context, conn *websocket.Conn, sentToken string, onEvent func(EventEnvelope)) error {
	for {
		_, raw, err := conn.Read(ctx)
		if err != nil {
			return err
		}

		var env EventEnvelope
		if json.Unmarshal(raw, &env) != nil {
			continue
		}

		if env.Type == "error" {
			return c.handleSocketError(ctx, sentToken, env)
		}

		if env.Type == "event" {
			onEvent(env)
		}
	}
}

func (c *Client) handleSocketError(ctx context.Context, sentToken string, env EventEnvelope) error {
	if env.ReplyTo == "auth" && (env.Code == "expired" || env.Code == "unauthenticated") {
		_, _ = c.refreshAccessToken(ctx, sentToken)
	}

	if env.Message != "" {
		return fmt.Errorf("event stream error (%s): %s", env.Code, env.Message)
	}

	return errors.New("event stream closed by server")
}

func (c *Client) wsEventsURL(botID port.BotID, after int64) (string, error) {
	u, err := url.Parse(c.baseURL)
	if err != nil {
		return "", err
	}

	if u.Scheme == "https" {
		u.Scheme = "wss"
	} else {
		u.Scheme = "ws"
	}

	u.Path = strings.TrimRight(u.Path, "/") + "/v1/bots/" + url.PathEscape(string(botID)) + "/events"
	if after > 0 {
		q := u.Query()
		q.Set("after", strconv.FormatInt(after, 10))
		u.RawQuery = q.Encode()
	}

	return u.String(), nil
}

func (c *Client) doJSON(ctx context.Context, jr jsonRequest) error {
	sentToken, err := c.sendJSONOnce(ctx, jr)
	if err == nil || !jr.auth || !isRefreshableAuthError(err) {
		return err
	}

	refreshed, refreshErr := c.refreshAccessToken(ctx, sentToken)
	if refreshErr != nil || !refreshed {
		return err
	}

	_, retryErr := c.sendJSONOnce(ctx, jr)

	return retryErr
}

func isRefreshableAuthError(err error) bool {
	var ae *apiError

	return errors.As(err, &ae) && (ae.Code == "expired" || ae.Code == "unauthenticated")
}

func (c *Client) refreshAccessToken(ctx context.Context, failedToken string) (bool, error) {
	c.refreshMu.Lock()
	defer c.refreshMu.Unlock()

	curToken, refreshTok := c.tokens()
	if curToken != "" && curToken != failedToken {
		return true, nil
	}

	if refreshTok == "" {
		return false, nil
	}

	var out struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
	}

	_, err := c.sendJSONOnce(ctx, jsonRequest{
		method: http.MethodPost,
		path:   "/v1/sessions/refresh",
		in:     map[string]string{"refresh_token": refreshTok},
		out:    &out,
	})
	if err != nil {
		return false, err
	}

	c.SetTokens(out.AccessToken, out.RefreshToken)

	return true, nil
}

func (c *Client) sendJSONOnce(ctx context.Context, jr jsonRequest) (string, error) {
	reqCtx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	req, sentToken, err := c.buildHTTPRequest(reqCtx, jr)
	if err != nil {
		return "", err
	}

	resp, err := c.transport.RoundTrip(req)
	if err != nil {
		return sentToken, err
	}
	defer func() { _ = resp.Body.Close() }()

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return sentToken, err
	}

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return sentToken, decodeAPIError(resp.StatusCode, data)
	}

	if jr.out != nil && len(data) > 0 {
		if err := json.Unmarshal(data, jr.out); err != nil {
			return sentToken, fmt.Errorf("decode %s %s: %w", jr.method, jr.path, err)
		}
	}

	return sentToken, nil
}

func (c *Client) buildHTTPRequest(ctx context.Context, jr jsonRequest) (*http.Request, string, error) {
	var bodyReader io.Reader
	if jr.in != nil {
		raw, err := json.Marshal(jr.in)
		if err != nil {
			return nil, "", err
		}

		bodyReader = bytes.NewReader(raw)
	}

	req, err := http.NewRequestWithContext(ctx, jr.method, c.baseURL+jr.path, bodyReader)
	if err != nil {
		return nil, "", err
	}

	req.Header.Set("Dalbang-Api", apiVersionHeader)
	if jr.in != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	var sentToken string
	if jr.auth {
		sentToken = c.AccessToken()
		if sentToken != "" {
			req.Header.Set("Authorization", "Bearer "+sentToken)
		}
	}

	return req, sentToken, nil
}

func decodeAPIError(status int, data []byte) error {
	var errBody struct {
		Code    string `json:"code"`
		Message string `json:"message"`
		Field   string `json:"field"`
	}

	if json.Unmarshal(data, &errBody) == nil && (errBody.Message != "" || errBody.Code != "") {
		return &apiError{
			Status:  status,
			Code:    errBody.Code,
			Message: errBody.Message,
			Field:   errBody.Field,
		}
	}

	return &apiError{Status: status}
}
