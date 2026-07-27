// Package cloudreve is a typed client for the Cloudreve v4 HTTP API. It knows
// nothing about this service's storage or business rules; it only speaks the
// wire protocol described at https://docs.cloudreve.org/en/api.
package cloudreve

import (
	"encoding/json"
	"fmt"
	"time"
)

// envelope is the response shape every Cloudreve v4 endpoint returns.
type envelope struct {
	Code          int             `json:"code"`
	Msg           string          `json:"msg"`
	Error         string          `json:"error"`
	CorrelationID string          `json:"correlation_id"`
	Data          json.RawMessage `json:"data"`
}

// APIError carries a non-zero Cloudreve response code or a transport-level
// failure, keeping the correlation id so failures can be traced upstream.
type APIError struct {
	StatusCode    int
	Code          int
	Message       string
	Detail        string
	CorrelationID string
}

func (e *APIError) Error() string {
	msg := e.Message
	if msg == "" {
		msg = "request failed"
	}
	if e.Detail != "" {
		msg = fmt.Sprintf("%s (%s)", msg, e.Detail)
	}
	return fmt.Sprintf("cloudreve: %s [http=%d code=%d correlation=%s]", msg, e.StatusCode, e.Code, e.CorrelationID)
}

// Unauthorized reports whether the failure was an authentication problem, which
// is the signal for the token manager to force a refresh and retry once.
func (e *APIError) Unauthorized() bool {
	return e.StatusCode == 401 || e.Code == 40001
}

// TokenSet is the result of an authorization-code exchange.
type TokenSet struct {
	AccessToken           string `json:"access_token"`
	RefreshToken          string `json:"refresh_token"`
	TokenType             string `json:"token_type"`
	ExpiresIn             int64  `json:"expires_in"`
	RefreshTokenExpiresIn int64  `json:"refresh_token_expires_in"`
}

// AccessExpiry converts the relative lifetime into an absolute instant.
func (t TokenSet) AccessExpiry(now time.Time) time.Time {
	return now.Add(time.Duration(t.ExpiresIn) * time.Second)
}

// RefreshExpiry converts the relative refresh lifetime into an absolute
// instant, defaulting to 90 days when the server omits it.
func (t TokenSet) RefreshExpiry(now time.Time) time.Time {
	if t.RefreshTokenExpiresIn <= 0 {
		return now.Add(90 * 24 * time.Hour)
	}
	return now.Add(time.Duration(t.RefreshTokenExpiresIn) * time.Second)
}

// RefreshedToken is the result of POST /session/token/refresh, which reports
// absolute expiry timestamps rather than durations.
type RefreshedToken struct {
	AccessToken    string    `json:"access_token"`
	RefreshToken   string    `json:"refresh_token"`
	AccessExpires  time.Time `json:"access_expires"`
	RefreshExpires time.Time `json:"refresh_expires"`
}

// UserInfo is the subset of the OAuth userinfo response we display.
type UserInfo struct {
	ID       string `json:"id"`
	Nickname string `json:"nickname"`
	Email    string `json:"email"`
}

// Label is the human readable identity shown in the admin UI.
func (u UserInfo) Label() string {
	switch {
	case u.Email != "" && u.Nickname != "":
		return fmt.Sprintf("%s <%s>", u.Nickname, u.Email)
	case u.Email != "":
		return u.Email
	case u.Nickname != "":
		return u.Nickname
	default:
		return u.ID
	}
}

// CreateUploadSessionRequest is the body of PUT /file/upload.
type CreateUploadSessionRequest struct {
	URI          string `json:"uri"`
	Size         int64  `json:"size"`
	LastModified int64  `json:"last_modified,omitempty"`
	MIMEType     string `json:"mime_type,omitempty"`
	PolicyID     string `json:"policy_id,omitempty"`
}

// UploadSession is the server's plan for one upload.
type UploadSession struct {
	SessionID     string   `json:"session_id"`
	UploadID      string   `json:"upload_id"`
	ChunkSize     int64    `json:"chunk_size"`
	Expires       int64    `json:"expires"`
	UploadURLs    []string `json:"upload_urls"`
	Credential    string   `json:"credential"`
	CompleteURL   string   `json:"completeURL"`
	MIMEType      string   `json:"mime_type"`
	StoragePolicy struct {
		ID   string `json:"id"`
		Name string `json:"name"`
		Type string `json:"type"`
	} `json:"storage_policy"`
}

// ChunkCount returns how many chunks a file of the given size needs. A
// chunk_size of zero means the policy has multipart upload disabled, so the
// whole body goes up as a single chunk at index 0.
func (s *UploadSession) ChunkCount(size int64) int {
	if s.ChunkSize <= 0 || size <= s.ChunkSize {
		return 1
	}
	count := size / s.ChunkSize
	if size%s.ChunkSize != 0 {
		count++
	}
	return int(count)
}

// FileInfo is the metadata Cloudreve returns for a stored file.
type FileInfo struct {
	Type          int       `json:"type"`
	ID            string    `json:"id"`
	Name          string    `json:"name"`
	Size          int64     `json:"size"`
	Path          string    `json:"path"`
	Owned         bool      `json:"owned"`
	PrimaryEntity string    `json:"primary_entity"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// DirectLink pairs a shareable URL with the file URI it points at.
type DirectLink struct {
	Link    string `json:"link"`
	FileURL string `json:"file_url"`
}
