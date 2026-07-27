package cloudreve

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// OAuth endpoint paths, relative to the /api/v4 root except for the
// authorization page, which is a browser-facing route on the site itself.
const (
	authorizePath = "/session/authorize"
	tokenPath     = "/session/oauth/token"
	refreshPath   = "/session/token/refresh"
	userInfoPath  = "/session/oauth/userinfo"
)

// AuthorizeParams are the values that build the consent URL.
type AuthorizeParams struct {
	ClientID            string
	RedirectURI         string
	Scopes              []string
	State               string
	CodeChallenge       string
	CodeChallengeMethod string
}

// AuthorizeURL builds the URL the operator visits to grant access. PKCE
// parameters are included when supplied; this service always supplies them.
func (c *Client) AuthorizeURL(p AuthorizeParams) string {
	q := url.Values{}
	q.Set("response_type", "code")
	q.Set("client_id", p.ClientID)
	q.Set("redirect_uri", p.RedirectURI)
	q.Set("scope", strings.Join(p.Scopes, " "))
	if p.State != "" {
		q.Set("state", p.State)
	}
	if p.CodeChallenge != "" {
		q.Set("code_challenge", p.CodeChallenge)
		q.Set("code_challenge_method", p.CodeChallengeMethod)
	}
	return c.baseURL + authorizePath + "?" + q.Encode()
}

// ExchangeParams carry an authorization code back to Cloudreve.
type ExchangeParams struct {
	ClientID     string
	ClientSecret string
	Code         string
	CodeVerifier string
	RedirectURI  string
}

// ExchangeCode trades an authorization code for a token pair.
func (c *Client) ExchangeCode(ctx context.Context, p ExchangeParams) (*TokenSet, error) {
	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("client_id", p.ClientID)
	form.Set("client_secret", p.ClientSecret)
	form.Set("code", p.Code)
	if p.RedirectURI != "" {
		form.Set("redirect_uri", p.RedirectURI)
	}
	if p.CodeVerifier != "" {
		form.Set("code_verifier", p.CodeVerifier)
	}

	var tokens TokenSet
	if err := c.doOAuth(ctx, http.MethodPost, tokenPath,
		strings.NewReader(form.Encode()), "application/x-www-form-urlencoded", &tokens); err != nil {
		return nil, err
	}
	if tokens.AccessToken == "" {
		return nil, fmt.Errorf("cloudreve: token exchange returned no access token")
	}
	if tokens.RefreshToken == "" {
		return nil, fmt.Errorf("cloudreve: token exchange returned no refresh token, is the offline_access scope granted?")
	}
	return &tokens, nil
}

// RefreshToken exchanges a refresh token for a fresh pair. Cloudreve rotates
// the refresh token on every call, so the result must always be persisted.
func (c *Client) RefreshToken(ctx context.Context, refreshToken string) (*RefreshedToken, error) {
	body, err := json.Marshal(map[string]string{"refresh_token": refreshToken})
	if err != nil {
		return nil, fmt.Errorf("cloudreve: encode refresh request: %w", err)
	}

	var refreshed RefreshedToken
	if err := c.doOAuth(ctx, http.MethodPost, refreshPath,
		strings.NewReader(string(body)), "application/json", &refreshed); err != nil {
		return nil, err
	}
	if refreshed.AccessToken == "" {
		return nil, fmt.Errorf("cloudreve: refresh returned no access token")
	}
	return &refreshed, nil
}

// UserInfo reads the profile of the authorised account, used to label the
// connection in the admin UI and as a cheap connectivity probe.
func (c *Client) UserInfo(ctx context.Context) (*UserInfo, error) {
	var info UserInfo
	err := c.do(ctx, request{
		method:        http.MethodGet,
		path:          userInfoPath,
		authenticated: true,
	}, &info)
	if err != nil {
		return nil, err
	}
	return &info, nil
}

// doOAuth performs a token endpoint call. These endpoints are inconsistent:
// the exchange returns a bare token object while the refresh wraps it in the
// standard envelope, so both shapes are accepted here.
func (c *Client) doOAuth(ctx context.Context, method, path string, body io.Reader, contentType string, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, c.apiURL(path), body)
	if err != nil {
		return fmt.Errorf("cloudreve: build oauth request: %w", err)
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Accept", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("cloudreve: oauth %s: %w", path, err)
	}
	defer resp.Body.Close()

	payload, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return fmt.Errorf("cloudreve: read oauth response: %w", err)
	}

	var env envelope
	if err := json.Unmarshal(payload, &env); err != nil {
		return &APIError{
			StatusCode: resp.StatusCode,
			Message:    "unexpected non-JSON response from Cloudreve OAuth endpoint",
			Detail:     truncate(string(payload), 200),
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

	// A wrapped response carries the token in data; a bare one is the token.
	target := env.Data
	if len(target) == 0 {
		target = payload
	}
	if err := json.Unmarshal(target, out); err != nil {
		return fmt.Errorf("cloudreve: decode oauth response: %w", err)
	}
	return nil
}
