package cloudreve

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// TokenSource supplies bearer tokens for authenticated calls. The token manager
// implements it; splitting it out keeps this package free of storage concerns
// and makes the client trivial to test.
type TokenSource interface {
	// AccessToken returns a token that is valid now, refreshing if needed.
	AccessToken(ctx context.Context) (string, error)
	// ForceRefresh renews the token even if it looks valid. It is called once
	// after an unexpected 401, which covers server-side revocation.
	ForceRefresh(ctx context.Context) (string, error)
}

// Client talks to one Cloudreve instance.
type Client struct {
	baseURL string
	http    *http.Client
	tokens  TokenSource
}

// Option customises a Client at construction.
type Option func(*Client)

// WithHTTPClient overrides the default HTTP client.
func WithHTTPClient(h *http.Client) Option {
	return func(c *Client) { c.http = h }
}

// WithTokenSource attaches the credential provider used for authenticated calls.
func WithTokenSource(ts TokenSource) Option {
	return func(c *Client) { c.tokens = ts }
}

// New builds a client for the given Cloudreve site root, for example
// https://drive.example.com. The /api/v4 prefix is added internally.
func New(baseURL string, timeout time.Duration, opts ...Option) *Client {
	c := &Client{
		baseURL: strings.TrimRight(baseURL, "/"),
		http:    &http.Client{Timeout: timeout},
	}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

// SetTokenSource attaches the credential provider after construction, which
// breaks the cycle between the client and the token manager that uses it.
func (c *Client) SetTokenSource(ts TokenSource) { c.tokens = ts }

// SiteURL returns the configured Cloudreve root.
func (c *Client) SiteURL() string { return c.baseURL }

// apiURL builds an absolute URL for a v4 API path such as "/file/upload".
func (c *Client) apiURL(path string) string {
	return c.baseURL + "/api/v4" + path
}

// request describes one call to the Cloudreve API.
type request struct {
	method string
	path   string
	query  url.Values

	// Exactly one of jsonBody, formBody or rawBody may be set.
	jsonBody any
	formBody url.Values
	rawBody  []byte

	headers map[string]string

	// authenticated marks calls that need the service account bearer token.
	authenticated bool
}

// do executes a request and decodes the envelope's data field into out.
//
// Authenticated calls that come back 401 are retried exactly once after a
// forced token refresh. That single retry is what lets the service survive
// tokens revoked or rotated on the Cloudreve side without operator action.
func (c *Client) do(ctx context.Context, req request, out any) error {
	err := c.doOnce(ctx, req, out, false)
	if err == nil {
		return nil
	}

	apiErr, ok := err.(*APIError)
	if !ok || !req.authenticated || !apiErr.Unauthorized() || c.tokens == nil {
		return err
	}
	if _, refreshErr := c.tokens.ForceRefresh(ctx); refreshErr != nil {
		return fmt.Errorf("cloudreve: token refresh after 401 failed: %w", refreshErr)
	}
	return c.doOnce(ctx, req, out, true)
}

func (c *Client) doOnce(ctx context.Context, req request, out any, isRetry bool) error {
	var (
		body        io.Reader
		contentType string
	)

	switch {
	case req.jsonBody != nil:
		encoded, err := json.Marshal(req.jsonBody)
		if err != nil {
			return fmt.Errorf("cloudreve: encode request body: %w", err)
		}
		body = bytes.NewReader(encoded)
		contentType = "application/json"
	case req.formBody != nil:
		body = strings.NewReader(req.formBody.Encode())
		contentType = "application/x-www-form-urlencoded"
	case req.rawBody != nil:
		body = bytes.NewReader(req.rawBody)
		contentType = "application/octet-stream"
	}

	endpoint := c.apiURL(req.path)
	if len(req.query) > 0 {
		endpoint += "?" + req.query.Encode()
	}

	httpReq, err := http.NewRequestWithContext(ctx, req.method, endpoint, body)
	if err != nil {
		return fmt.Errorf("cloudreve: build request: %w", err)
	}
	if contentType != "" {
		httpReq.Header.Set("Content-Type", contentType)
	}
	httpReq.Header.Set("Accept", "application/json")
	for k, v := range req.headers {
		httpReq.Header.Set(k, v)
	}

	if req.authenticated {
		if c.tokens == nil {
			return fmt.Errorf("cloudreve: no token source configured")
		}
		var token string
		// On a retry the manager has just refreshed, so read the fresh value.
		if token, err = c.tokens.AccessToken(ctx); err != nil {
			return err
		}
		httpReq.Header.Set("Authorization", "Bearer "+token)
	}

	resp, err := c.http.Do(httpReq)
	if err != nil {
		return fmt.Errorf("cloudreve: %s %s: %w", req.method, req.path, err)
	}
	defer resp.Body.Close()

	// Responses are small JSON envelopes; the cap guards against a misbehaving
	// or misconfigured upstream streaming an unbounded body at us.
	payload, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return fmt.Errorf("cloudreve: read response: %w", err)
	}

	var env envelope
	if len(payload) > 0 {
		if err := json.Unmarshal(payload, &env); err != nil {
			// Non-JSON bodies mean a proxy or error page rather than Cloudreve.
			return &APIError{
				StatusCode: resp.StatusCode,
				Message:    "unexpected non-JSON response from Cloudreve",
				Detail:     truncate(string(payload), 200),
			}
		}
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 || env.Code != 0 {
		return &APIError{
			StatusCode:    resp.StatusCode,
			Code:          env.Code,
			Message:       firstNonEmpty(env.Msg, http.StatusText(resp.StatusCode)),
			Detail:        env.Error,
			CorrelationID: env.CorrelationID,
		}
	}

	if out == nil || len(env.Data) == 0 {
		return nil
	}
	if err := json.Unmarshal(env.Data, out); err != nil {
		return fmt.Errorf("cloudreve: decode response data: %w", err)
	}
	return nil
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func truncate(s string, max int) string {
	s = strings.TrimSpace(s)
	if len(s) <= max {
		return s
	}
	return s[:max] + "..."
}
