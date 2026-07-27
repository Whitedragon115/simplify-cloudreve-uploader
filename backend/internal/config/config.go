// Package config loads and validates runtime configuration from the environment.
//
// Everything the service needs to boot lives here. Values that an operator may
// want to change while the service is running (upload target, size limits,
// filename strategy) are seeded from here into the settings store on first run
// and are editable from the admin UI afterwards.
package config

import (
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"
)

// Config is the fully resolved configuration for one process.
type Config struct {
	Env  string
	Addr string

	Cloudreve CloudreveConfig
	Admin     AdminConfig
	Session   SessionConfig
	Upload    UploadDefaults

	DatabasePath   string
	AllowedOrigins []string
	TrustedProxies []string
	PublicBaseURL  string
	// FrontendURL is where the OAuth callback sends the operator back to. The
	// callback is reached on the backend's origin, so without this the browser
	// would be stranded on an API host with no way back to the dashboard.
	FrontendURL string
}

// CloudreveConfig describes the upstream Cloudreve instance and OAuth client.
type CloudreveConfig struct {
	BaseURL      string
	ClientID     string
	ClientSecret string
	RedirectURI  string
	Scopes       []string
	Timeout      time.Duration
	// RefreshSkew is how long before expiry an access token is proactively renewed.
	RefreshSkew time.Duration
	// RefreshInterval is how often the background refresher inspects the token.
	RefreshInterval time.Duration
}

// AdminConfig holds the single operator account used by the web UI.
type AdminConfig struct {
	Username     string
	PasswordHash string
}

// SessionConfig controls admin JWT issuance.
type SessionConfig struct {
	Secret []byte
	TTL    time.Duration
}

// UploadDefaults seed the mutable settings store on first boot.
type UploadDefaults struct {
	BaseURI          string
	PolicyID         string
	MaxSizeBytes     int64
	AllowedMIME      []string
	FilenameStrategy string
	ChunkConcurrency int
}

const (
	// FilenameOriginal keeps the client supplied name, sanitised.
	FilenameOriginal = "original"
	// FilenameHash appends a short random suffix to the sanitised name.
	FilenameHash = "hash"
	// FilenameUUID replaces the name entirely with a UUID.
	FilenameUUID = "uuid"
)

// Load reads .env (when present) and builds a Config, failing fast on anything
// missing or malformed so misconfiguration surfaces at boot rather than on the
// first upload.
func Load() (*Config, error) {
	// A missing .env is fine: real deployments inject plain environment vars.
	_ = godotenv.Load()

	cfg := &Config{
		Env:          envOr("APP_ENV", "development"),
		Addr:         envOr("APP_ADDR", ":8080"),
		DatabasePath: envOr("DATABASE_PATH", "./data/uploader.db"),
		// An explicit empty value means "no cross-origin callers", which is the
		// correct setting when the dashboard and the API share one domain. It
		// has to be distinguishable from the variable being unset, or a
		// same-origin deployment would silently inherit the dev default.
		AllowedOrigins: envList("CORS_ALLOWED_ORIGINS", "http://localhost:5173"),
		TrustedProxies: splitList(os.Getenv("TRUSTED_PROXIES")),
		PublicBaseURL:  strings.TrimRight(os.Getenv("PUBLIC_BASE_URL"), "/"),
		FrontendURL:    strings.TrimRight(envOr("FRONTEND_URL", "http://localhost:5173"), "/"),
	}

	clientSecret, err := readSecret("CLOUDREVE_CLIENT_SECRET")
	if err != nil {
		return nil, err
	}
	cfg.Cloudreve = CloudreveConfig{
		BaseURL:      strings.TrimRight(os.Getenv("CLOUDREVE_BASE_URL"), "/"),
		ClientID:     os.Getenv("CLOUDREVE_CLIENT_ID"),
		ClientSecret: clientSecret,
		RedirectURI:  os.Getenv("CLOUDREVE_REDIRECT_URI"),
		// Cloudreve scopes are PascalCase and dotted (Files.Write), alongside
		// the standard OpenID ones. They must also be a subset of what the
		// OAuth client is registered for, or the consent page rejects the
		// request with "Invalid scope requested".
		Scopes: splitList(envOr("CLOUDREVE_SCOPES", "openid profile offline_access Files.Write")),
	}

	if cfg.Cloudreve.Timeout, err = envDuration("CLOUDREVE_TIMEOUT", 60*time.Second); err != nil {
		return nil, err
	}
	if cfg.Cloudreve.RefreshSkew, err = envDuration("CLOUDREVE_REFRESH_SKEW", 5*time.Minute); err != nil {
		return nil, err
	}
	if cfg.Cloudreve.RefreshInterval, err = envDuration("CLOUDREVE_REFRESH_INTERVAL", 10*time.Minute); err != nil {
		return nil, err
	}

	adminHash, err := readSecret("ADMIN_PASSWORD_HASH")
	if err != nil {
		return nil, err
	}
	cfg.Admin = AdminConfig{
		Username:     os.Getenv("ADMIN_USERNAME"),
		PasswordHash: normalizeBcryptHash(adminHash),
	}

	sessionTTL, err := envDuration("SESSION_TTL", 12*time.Hour)
	if err != nil {
		return nil, err
	}
	sessionSecret, err := readSecret("SESSION_SECRET")
	if err != nil {
		return nil, err
	}
	cfg.Session = SessionConfig{
		Secret: []byte(sessionSecret),
		TTL:    sessionTTL,
	}

	maxSize, err := envInt64("UPLOAD_MAX_SIZE_BYTES", 32<<20)
	if err != nil {
		return nil, err
	}
	chunkConcurrency, err := envInt("UPLOAD_CHUNK_CONCURRENCY", 1)
	if err != nil {
		return nil, err
	}
	cfg.Upload = UploadDefaults{
		BaseURI:          strings.TrimRight(envOr("CLOUDREVE_UPLOAD_URI", "cloudreve://my/myblog/Image"), "/"),
		PolicyID:         os.Getenv("CLOUDREVE_POLICY_ID"),
		MaxSizeBytes:     maxSize,
		AllowedMIME:      splitList(envOr("UPLOAD_ALLOWED_MIME", "image/jpeg,image/png,image/gif,image/webp,image/avif,image/svg+xml")),
		FilenameStrategy: envOr("UPLOAD_FILENAME_STRATEGY", FilenameHash),
		ChunkConcurrency: chunkConcurrency,
	}

	if err := cfg.validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

func (c *Config) validate() error {
	required := map[string]string{
		"CLOUDREVE_BASE_URL":      c.Cloudreve.BaseURL,
		"CLOUDREVE_CLIENT_ID":     c.Cloudreve.ClientID,
		"CLOUDREVE_CLIENT_SECRET": c.Cloudreve.ClientSecret,
		"CLOUDREVE_REDIRECT_URI":  c.Cloudreve.RedirectURI,
		"ADMIN_USERNAME":          c.Admin.Username,
		"ADMIN_PASSWORD_HASH":     c.Admin.PasswordHash,
	}
	for key, value := range required {
		if strings.TrimSpace(value) == "" {
			return fmt.Errorf("config: %s is required", key)
		}
	}

	if err := validateBcryptHash(c.Admin.PasswordHash); err != nil {
		return err
	}
	if len(c.Session.Secret) < 32 {
		return fmt.Errorf("config: SESSION_SECRET must be at least 32 bytes")
	}
	if !strings.HasPrefix(c.Upload.BaseURI, "cloudreve://") {
		return fmt.Errorf("config: CLOUDREVE_UPLOAD_URI must start with cloudreve://")
	}
	switch c.Upload.FilenameStrategy {
	case FilenameOriginal, FilenameHash, FilenameUUID:
	default:
		return fmt.Errorf("config: UPLOAD_FILENAME_STRATEGY must be one of %s, %s, %s",
			FilenameOriginal, FilenameHash, FilenameUUID)
	}
	if c.Upload.MaxSizeBytes <= 0 {
		return fmt.Errorf("config: UPLOAD_MAX_SIZE_BYTES must be positive")
	}
	if c.Upload.ChunkConcurrency < 1 {
		return fmt.Errorf("config: UPLOAD_CHUNK_CONCURRENCY must be at least 1")
	}
	// offline_access is what makes long-lived unattended operation possible.
	if !c.hasScope("offline_access") {
		return fmt.Errorf("config: CLOUDREVE_SCOPES must include offline_access so tokens can be refreshed")
	}
	return nil
}

// bcryptHashPattern matches a well formed bcrypt hash: a version tag, a two
// digit cost, and a 53 character salt-and-digest tail.
var bcryptHashPattern = regexp.MustCompile(`^\$2[aby]?\$\d{2}\$[./A-Za-z0-9]{53}$`)

// validateBcryptHash rejects a mangled ADMIN_PASSWORD_HASH at boot.
//
// This exists because of a specific trap: .env values are variable-expanded
// unless single-quoted, so an unquoted bcrypt hash has its "$2a" and "$10"
// eaten and arrives corrupted. bcrypt then rejects every password, which looks
// exactly like a wrong password and is very hard to diagnose from the login
// screen. Failing loudly here turns that into a one-line fix.
func validateBcryptHash(hash string) error {
	if bcryptHashPattern.MatchString(hash) {
		return nil
	}
	if hash == "" {
		return fmt.Errorf("config: ADMIN_PASSWORD_HASH is empty. " + hashHelp)
	}
	if !strings.HasPrefix(hash, "$2") {
		return fmt.Errorf(
			"config: ADMIN_PASSWORD_HASH is not a bcrypt hash, it should start with $2a$ but starts with %q. "+
				hashHelp, firstRunes(hash, 4))
	}
	// Getting here almost always means the dollar signs were eaten: the value
	// still looks bcrypt-ish but characters are missing, and no amount of
	// re-reading recovers them.
	return fmt.Errorf(
		"config: ADMIN_PASSWORD_HASH is %d characters, but a bcrypt hash is exactly 60. "+
			"Characters were most likely stripped by variable expansion, since the hash contains $ signs. "+
			hashHelp, len(hash))
}

// hashHelp is appended to every hash failure. Each of these traps has cost real
// debugging time, so the fix is spelled out rather than implied.
const hashHelp = "Generate it with: go run ./cmd/hashpassword \"your password\". " +
	"Then, depending on where you put it: " +
	"in a .env read by the app, single-quote it — ADMIN_PASSWORD_HASH='$2a$10$...'; " +
	"in a Docker Compose .env or a hosting panel that expands variables, double every dollar — " +
	"ADMIN_PASSWORD_HASH=$$2a$$10$$...; " +
	"or sidestep quoting entirely by writing the hash to a file and setting ADMIN_PASSWORD_HASH_FILE to its path."

// normalizeBcryptHash collapses doubled dollar signs.
//
// Platforms that interpolate environment values need each $ escaped as $$, but
// not all of them actually perform the substitution, so the app can receive
// either form. A real bcrypt hash never contains an empty field, so "$$" is
// unambiguously an escape rather than data.
func normalizeBcryptHash(hash string) string {
	return strings.ReplaceAll(hash, "$$", "$")
}

// readSecret reads a value from the environment, or from a file when
// <KEY>_FILE is set. The file form is immune to every quoting and expansion
// rule that env vars are subject to, and is how Docker and Kubernetes secrets
// are normally mounted.
func readSecret(key string) (string, error) {
	if path := strings.TrimSpace(os.Getenv(key + "_FILE")); path != "" {
		data, err := os.ReadFile(path)
		if err != nil {
			return "", fmt.Errorf("config: could not read %s_FILE at %s: %w", key, path, err)
		}
		return strings.TrimSpace(string(data)), nil
	}
	return os.Getenv(key), nil
}

// firstRunes returns a short prefix for error messages without risking a slice
// panic on a short or multi-byte value.
func firstRunes(s string, n int) string {
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	return string(runes[:n])
}

func (c *Config) hasScope(scope string) bool {
	for _, s := range c.Cloudreve.Scopes {
		if s == scope {
			return true
		}
	}
	return false
}

// IsProduction reports whether the service runs with production defaults.
func (c *Config) IsProduction() bool { return c.Env == "production" }

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func envDuration(key string, fallback time.Duration) (time.Duration, error) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback, nil
	}
	d, err := time.ParseDuration(raw)
	if err != nil {
		return 0, fmt.Errorf("config: %s must be a duration such as 30s or 10m: %w", key, err)
	}
	return d, nil
}

func envInt(key string, fallback int) (int, error) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback, nil
	}
	v, err := strconv.Atoi(raw)
	if err != nil {
		return 0, fmt.Errorf("config: %s must be an integer: %w", key, err)
	}
	return v, nil
}

func envInt64(key string, fallback int64) (int64, error) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback, nil
	}
	v, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("config: %s must be an integer: %w", key, err)
	}
	return v, nil
}

// envList reads a list variable, treating an explicitly empty value as an
// empty list rather than as "unset". envOr cannot express that difference.
func envList(key, fallback string) []string {
	if raw, ok := os.LookupEnv(key); ok {
		return splitList(raw)
	}
	return splitList(fallback)
}

// splitList parses a comma or space separated list, dropping empty entries.
func splitList(raw string) []string {
	fields := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ' ' || r == '\t' || r == '\n'
	})
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		if trimmed := strings.TrimSpace(f); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}
