package service

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"crypto/rand"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/whitedragon/simplify-cloudreve-uploader/backend/internal/config"
	"github.com/whitedragon/simplify-cloudreve-uploader/backend/internal/store"
	"golang.org/x/crypto/bcrypt"
)

// ErrInvalidCredentials is returned for both a wrong username and a wrong
// password, so the response cannot be used to enumerate accounts.
var ErrInvalidCredentials = errors.New("service: invalid username or password")

// ErrInvalidSession means the presented admin token is missing, malformed or
// expired.
var ErrInvalidSession = errors.New("service: invalid or expired session")

// ErrInvalidAPIKey means the presented API key is unknown or revoked.
var ErrInvalidAPIKey = errors.New("service: invalid or revoked API key")

// apiKeyPrefix makes keys recognisable in logs and config files.
const apiKeyPrefix = "scu_"

// Auth issues and verifies admin sessions and API keys.
type Auth struct {
	admin   config.AdminConfig
	session config.SessionConfig
	keys    *store.APIKeyRepo
}

// NewAuth builds the auth service.
func NewAuth(admin config.AdminConfig, session config.SessionConfig, keys *store.APIKeyRepo) *Auth {
	return &Auth{admin: admin, session: session, keys: keys}
}

// LoginResult is what the UI receives after a successful sign in.
type LoginResult struct {
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expires_at"`
	Username  string    `json:"username"`
}

// Login verifies the operator credentials and issues a session token.
func (a *Auth) Login(username, password string) (*LoginResult, error) {
	// Compare both factors unconditionally so the response time does not reveal
	// whether the username was the part that was wrong.
	userMatch := subtle.ConstantTimeCompare([]byte(username), []byte(a.admin.Username)) == 1
	passMatch := bcrypt.CompareHashAndPassword([]byte(a.admin.PasswordHash), []byte(password)) == nil
	if !userMatch || !passMatch {
		return nil, ErrInvalidCredentials
	}

	now := time.Now()
	expiresAt := now.Add(a.session.TTL)
	claims := jwt.RegisteredClaims{
		Subject:   a.admin.Username,
		Issuer:    "simplify-cloudreve-uploader",
		IssuedAt:  jwt.NewNumericDate(now),
		ExpiresAt: jwt.NewNumericDate(expiresAt),
		ID:        uuid.NewString(),
	}
	signed, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(a.session.Secret)
	if err != nil {
		return nil, fmt.Errorf("service: sign session token: %w", err)
	}
	return &LoginResult{Token: signed, ExpiresAt: expiresAt, Username: a.admin.Username}, nil
}

// VerifySession validates an admin token and returns the username.
func (a *Auth) VerifySession(token string) (string, error) {
	parsed, err := jwt.ParseWithClaims(token, &jwt.RegisteredClaims{},
		func(t *jwt.Token) (any, error) {
			if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
				return nil, fmt.Errorf("unexpected signing method %v", t.Header["alg"])
			}
			return a.session.Secret, nil
		},
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
	)
	if err != nil || !parsed.Valid {
		return "", ErrInvalidSession
	}
	claims, ok := parsed.Claims.(*jwt.RegisteredClaims)
	if !ok || claims.Subject != a.admin.Username {
		return "", ErrInvalidSession
	}
	return claims.Subject, nil
}

// CreatedAPIKey carries the one and only view of a new key's plaintext.
type CreatedAPIKey struct {
	store.APIKey
	Secret string `json:"secret"`
}

// CreateAPIKey mints a key, returning the plaintext exactly once.
func (a *Auth) CreateAPIKey(ctx context.Context, name string) (*CreatedAPIKey, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, ValidationError{Field: "name", Message: "give the key a name so you can recognise it later"}
	}
	if len(name) > 64 {
		return nil, ValidationError{Field: "name", Message: "must be 64 characters or fewer"}
	}

	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return nil, fmt.Errorf("service: generate api key: %w", err)
	}
	secret := apiKeyPrefix + base64.RawURLEncoding.EncodeToString(buf)

	record := store.APIKey{
		ID:        uuid.NewString(),
		Name:      name,
		KeyPrefix: secret[:len(apiKeyPrefix)+6],
		CreatedAt: time.Now().UTC(),
	}
	if err := a.keys.Create(ctx, &record, hashAPIKey(secret)); err != nil {
		return nil, err
	}
	return &CreatedAPIKey{APIKey: record, Secret: secret}, nil
}

// ListAPIKeys returns every key, without secrets.
func (a *Auth) ListAPIKeys(ctx context.Context) ([]store.APIKey, error) {
	return a.keys.List(ctx)
}

// RevokeAPIKey disables a key immediately while keeping its record, so it stays
// visible in the list as evidence that it once existed.
func (a *Auth) RevokeAPIKey(ctx context.Context, id string) error {
	return a.keys.Revoke(ctx, id)
}

// DeleteAPIKey removes a key and its history for good.
func (a *Auth) DeleteAPIKey(ctx context.Context, id string) error {
	return a.keys.Delete(ctx, id)
}

// VerifyAPIKey resolves a presented key and records its use.
func (a *Auth) VerifyAPIKey(ctx context.Context, presented string) (*store.APIKey, error) {
	presented = strings.TrimSpace(presented)
	if presented == "" {
		return nil, ErrInvalidAPIKey
	}

	key, err := a.keys.FindByHash(ctx, hashAPIKey(presented))
	if errors.Is(err, store.ErrNotFound) {
		return nil, ErrInvalidAPIKey
	}
	if err != nil {
		return nil, err
	}
	if !key.Active() {
		return nil, ErrInvalidAPIKey
	}

	// Best effort: a failed timestamp write must not reject a valid request.
	_ = a.keys.TouchLastUsed(ctx, key.ID)
	return key, nil
}

// hashAPIKey is a plain SHA-256 rather than a password hash on purpose: keys
// are 256 bits of entropy, so there is nothing to brute force, and lookups
// happen on every upload.
func hashAPIKey(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}
