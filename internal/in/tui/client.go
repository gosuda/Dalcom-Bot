package tui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"gosuda.org/dalbang/internal/port"
)

const (
	apiVersionHeader = "1"
	maxResponseBytes = 2 << 20
)

// Client speaks the dalbang /v1 JSON and WebSocket protocol.
type Client struct {
	baseURL    string
	httpClient *http.Client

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
}

// NewClient constructs a Client targeting baseURL.
func NewClient(baseURL string, httpClient *http.Client) (*Client, error) {
	trimmed := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	u, err := url.Parse(trimmed)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, errors.New("server URL must be an http:// or https:// origin")
	}

	if httpClient == nil {
		httpClient = &http.Client{Timeout: 20 * time.Second}
	}

	return &Client{baseURL: trimmed, httpClient: httpClient}, nil
}

// SetAccessToken configures an existing bearer access token.
func (c *Client) SetAccessToken(token string) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.token = strings.TrimSpace(token)
}

// AccessToken returns the active bearer token.
func (c *Client) AccessToken() string {
	c.mu.RLock()
	defer c.mu.RUnlock()

	return c.token
}

// SignIn authenticates with email and password against POST /v1/sessions.
func (c *Client) SignIn(ctx context.Context, email, password string) error {
	var out struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
	}

	payload := map[string]string{"email": email, "password": password}
	if err := c.doJSON(ctx, http.MethodPost, "/v1/sessions", payload, &out, false); err != nil {
		return err
	}

	c.mu.Lock()
	c.token = out.AccessToken
	c.refresh = out.RefreshToken
	c.mu.Unlock()

	return nil
}

// SignOut ends the current session on the server, clearing local tokens even if
// the server cannot be reached.
func (c *Client) SignOut(ctx context.Context) error {
	err := c.doJSON(ctx, http.MethodDelete, "/v1/sessions/current", nil, nil, true)

	c.mu.Lock()
	c.token = ""
	c.refresh = ""
	c.mu.Unlock()

	return err
}

// Me reads the signed-in account from GET /v1/me.
func (c *Client) Me(ctx context.Context) (port.Account, error) {
	var out port.Account
	err := c.doJSON(ctx, http.MethodGet, "/v1/me", nil, &out, true)

	return out, err
}

// ListBots reads the caller's bots from GET /v1/bots.
func (c *Client) ListBots(ctx context.Context) ([]BotItem, error) {
	var out struct {
		Bots []BotItem `json:"bots"`
	}

	if err := c.doJSON(ctx, http.MethodGet, "/v1/bots", nil, &out, true); err != nil {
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

	if err := c.doJSON(ctx, http.MethodGet, "/v1/models", nil, &out, true); err != nil {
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
	err := c.doJSON(ctx, http.MethodPost, "/v1/bots", body, &out, true)

	return out, err
}

// PostMessage posts text to botID via POST /v1/bots/{id}/messages.
func (c *Client) PostMessage(ctx context.Context, botID port.BotID, text string) (port.TaskID, error) {
	var out struct {
		Task port.TaskID `json:"task_id"`
	}

	path := "/v1/bots/" + url.PathEscape(string(botID)) + "/messages"
	err := c.doJSON(ctx, http.MethodPost, path, map[string]string{"text": text}, &out, true)

	return out.Task, err
}

// StopTask stops taskID via POST /v1/tasks/{id}/stop.
func (c *Client) StopTask(ctx context.Context, taskID port.TaskID) error {
	path := "/v1/tasks/" + url.PathEscape(string(taskID)) + "/stop"

	return c.doJSON(ctx, http.MethodPost, path, nil, nil, true)
}

// DecideApproval submits verdict on approvalID via POST /v1/approvals/{id}/decision.
func (c *Client) DecideApproval(ctx context.Context, approvalID port.ApprovalID, verdict port.Verdict) error {
	path := "/v1/approvals/" + url.PathEscape(string(approvalID)) + "/decision"
	body := map[string]any{"verdict": verdict, "scope": nil}

	return c.doJSON(ctx, http.MethodPost, path, body, nil, true)
}

// WatchBotEvents streams events of botID after seq over WebSocket.
func (c *Client) WatchBotEvents(ctx context.Context, botID port.BotID, after int64, onEvent func(EventEnvelope)) error {
	wsURL, err := c.wsEventsURL(botID, after)
	if err != nil {
		return err
	}

	headers := http.Header{"Dalbang-Api": {apiVersionHeader}}
	conn, resp, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPClient: c.httpClient,
		HTTPHeader: headers,
	})
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		return err
	}
	defer func() { _ = conn.CloseNow() }()

	authPayload, err := json.Marshal(map[string]string{
		"type":         "auth",
		"access_token": c.AccessToken(),
	})
	if err != nil {
		return err
	}

	if err := conn.Write(ctx, websocket.MessageText, authPayload); err != nil {
		return err
	}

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
			return errors.New("event stream closed by server")
		}

		if env.Type == "event" {
			onEvent(env)
		}
	}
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

func (c *Client) doJSON(ctx context.Context, method, path string, in, out any, auth bool) error {
	var bodyReader io.Reader
	if in != nil {
		raw, err := json.Marshal(in)
		if err != nil {
			return err
		}

		bodyReader = bytes.NewReader(raw)
	}

	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, bodyReader)
	if err != nil {
		return err
	}

	req.Header.Set("Dalbang-Api", apiVersionHeader)
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if auth {
		if tok := c.AccessToken(); tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return err
	}

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return decodeAPIError(resp.StatusCode, data)
	}

	if out != nil && len(data) > 0 {
		if err := json.Unmarshal(data, out); err != nil {
			return fmt.Errorf("decode %s %s: %w", method, path, err)
		}
	}

	return nil
}

func decodeAPIError(status int, data []byte) error {
	var errBody struct {
		Code    string `json:"code"`
		Message string `json:"message"`
		Field   string `json:"field"`
	}

	if json.Unmarshal(data, &errBody) == nil && errBody.Message != "" {
		if errBody.Field != "" {
			return fmt.Errorf("%s (%s): %s", errBody.Code, errBody.Field, errBody.Message)
		}

		return fmt.Errorf("%s: %s", errBody.Code, errBody.Message)
	}

	return fmt.Errorf("server answered HTTP %d", status)
}
