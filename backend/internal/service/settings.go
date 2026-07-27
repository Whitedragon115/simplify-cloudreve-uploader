package service

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/whitedragon/simplify-cloudreve-uploader/backend/internal/config"
	"github.com/whitedragon/simplify-cloudreve-uploader/backend/internal/naming"
	"github.com/whitedragon/simplify-cloudreve-uploader/backend/internal/store"
)

// Settings are the operator-editable knobs, resolved into typed values.
type Settings struct {
	BaseURI          string   `json:"base_uri"`
	PolicyID         string   `json:"policy_id"`
	MaxSizeBytes     int64    `json:"max_size_bytes"`
	AllowedMIME      []string `json:"allowed_mime"`
	FilenameStrategy string   `json:"filename_strategy"`
	DateSubfolder    bool     `json:"date_subfolder"`
}

// TargetDirectory returns the Cloudreve directory URI uploads land in,
// including the date folder when that option is on.
func (s Settings) TargetDirectory(now time.Time) string {
	if !s.DateSubfolder {
		return s.BaseURI
	}
	return s.BaseURI + "/" + now.Format("2006/01")
}

// AllowsMIME reports whether a content type may be uploaded. An empty allow
// list means every type is accepted.
func (s Settings) AllowsMIME(mimeType string) bool {
	if len(s.AllowedMIME) == 0 {
		return true
	}
	mimeType = strings.ToLower(strings.TrimSpace(strings.Split(mimeType, ";")[0]))
	for _, allowed := range s.AllowedMIME {
		if strings.EqualFold(allowed, mimeType) {
			return true
		}
	}
	return false
}

// SettingsService caches settings in memory because every upload reads them.
type SettingsService struct {
	repo *store.SettingsRepo

	mu     sync.RWMutex
	cached Settings
}

// NewSettingsService seeds any missing keys from the boot configuration and
// loads the effective values into memory.
func NewSettingsService(ctx context.Context, repo *store.SettingsRepo, defaults config.UploadDefaults) (*SettingsService, error) {
	seed := map[string]string{
		store.KeyUploadBaseURI:       defaults.BaseURI,
		store.KeyUploadPolicyID:      defaults.PolicyID,
		store.KeyUploadMaxSize:       strconv.FormatInt(defaults.MaxSizeBytes, 10),
		store.KeyUploadAllowedMIME:   strings.Join(defaults.AllowedMIME, ","),
		store.KeyUploadFilenameMode:  defaults.FilenameStrategy,
		store.KeyUploadDateSubfolder: "false",
	}
	if err := repo.PutMissing(ctx, seed); err != nil {
		return nil, err
	}

	s := &SettingsService{repo: repo}
	if err := s.reload(ctx); err != nil {
		return nil, err
	}
	return s, nil
}

// Current returns the in-memory settings.
func (s *SettingsService) Current() Settings {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cached
}

// Update validates and persists a change, then refreshes the cache.
func (s *SettingsService) Update(ctx context.Context, next Settings) (Settings, error) {
	if err := validateSettings(next); err != nil {
		return Settings{}, err
	}

	values := map[string]string{
		store.KeyUploadBaseURI:       strings.TrimRight(next.BaseURI, "/"),
		store.KeyUploadPolicyID:      next.PolicyID,
		store.KeyUploadMaxSize:       strconv.FormatInt(next.MaxSizeBytes, 10),
		store.KeyUploadAllowedMIME:   strings.Join(next.AllowedMIME, ","),
		store.KeyUploadFilenameMode:  next.FilenameStrategy,
		store.KeyUploadDateSubfolder: strconv.FormatBool(next.DateSubfolder),
	}
	if err := s.repo.Put(ctx, values); err != nil {
		return Settings{}, err
	}
	if err := s.reload(ctx); err != nil {
		return Settings{}, err
	}
	return s.Current(), nil
}

func (s *SettingsService) reload(ctx context.Context) error {
	raw, err := s.repo.All(ctx)
	if err != nil {
		return err
	}

	maxSize, err := strconv.ParseInt(raw[store.KeyUploadMaxSize], 10, 64)
	if err != nil {
		return fmt.Errorf("service: stored max upload size is invalid: %w", err)
	}
	dateSubfolder, err := strconv.ParseBool(raw[store.KeyUploadDateSubfolder])
	if err != nil {
		return fmt.Errorf("service: stored date subfolder flag is invalid: %w", err)
	}

	next := Settings{
		BaseURI:          raw[store.KeyUploadBaseURI],
		PolicyID:         raw[store.KeyUploadPolicyID],
		MaxSizeBytes:     maxSize,
		AllowedMIME:      splitCSV(raw[store.KeyUploadAllowedMIME]),
		FilenameStrategy: raw[store.KeyUploadFilenameMode],
		DateSubfolder:    dateSubfolder,
	}

	s.mu.Lock()
	s.cached = next
	s.mu.Unlock()
	return nil
}

func validateSettings(s Settings) error {
	if !strings.HasPrefix(s.BaseURI, "cloudreve://") {
		return ValidationError{Field: "base_uri", Message: "must start with cloudreve://"}
	}
	if s.MaxSizeBytes <= 0 || s.MaxSizeBytes > 2<<30 {
		return ValidationError{Field: "max_size_bytes", Message: "must be between 1 byte and 2 GiB"}
	}
	switch s.FilenameStrategy {
	case naming.StrategyOriginal, naming.StrategyHash, naming.StrategyUUID:
	default:
		return ValidationError{Field: "filename_strategy", Message: "must be original, hash or uuid"}
	}
	for _, m := range s.AllowedMIME {
		if !strings.Contains(m, "/") {
			return ValidationError{Field: "allowed_mime", Message: fmt.Sprintf("%q is not a MIME type", m)}
		}
	}
	return nil
}

func splitCSV(raw string) []string {
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if trimmed := strings.ToLower(strings.TrimSpace(p)); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}
