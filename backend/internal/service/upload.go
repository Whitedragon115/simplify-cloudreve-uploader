package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/whitedragon/simplify-cloudreve-uploader/backend/internal/cloudreve"
	"github.com/whitedragon/simplify-cloudreve-uploader/backend/internal/naming"
	"github.com/whitedragon/simplify-cloudreve-uploader/backend/internal/store"
)

// uploaderClient is the slice of the Cloudreve client the uploader needs.
type uploaderClient interface {
	CreateUploadSession(ctx context.Context, req cloudreve.CreateUploadSessionRequest) (*cloudreve.UploadSession, error)
	UploadChunk(ctx context.Context, sessionID string, index int, chunk []byte) error
	DeleteUploadSession(ctx context.Context, sessionID string) error
	DirectLinkFor(ctx context.Context, uri string) (string, error)
}

// UploadInput is one image on its way to Cloudreve.
type UploadInput struct {
	// Content is read fully into memory; the size limit keeps that bounded.
	Content io.Reader
	// Size is the declared length. Zero means unknown, in which case the body
	// is read up to the configured limit.
	Size         int64
	FileName     string
	MIMEType     string
	LastModified time.Time

	Source   string
	APIKeyID string
}

// Uploader runs the three-step Cloudreve upload and records the result.
type Uploader struct {
	client   uploaderClient
	settings *SettingsService
	uploads  *store.UploadRepo
	log      *slog.Logger
}

// NewUploader wires the upload pipeline.
func NewUploader(client uploaderClient, settings *SettingsService, uploads *store.UploadRepo, log *slog.Logger) *Uploader {
	if log == nil {
		log = slog.Default()
	}
	return &Uploader{client: client, settings: settings, uploads: uploads, log: log.With("component", "uploader")}
}

// Upload validates the input, pushes it to Cloudreve, mints a direct link and
// stores the record. The returned Upload is what both API surfaces render.
func (u *Uploader) Upload(ctx context.Context, in UploadInput) (*store.Upload, error) {
	settings := u.settings.Current()

	if in.Size > settings.MaxSizeBytes {
		return nil, PayloadTooLargeError{Size: in.Size, Limit: settings.MaxSizeBytes}
	}

	// Read one byte past the limit so an undeclared oversize body is caught
	// rather than silently truncated.
	content, err := io.ReadAll(io.LimitReader(in.Content, settings.MaxSizeBytes+1))
	if err != nil {
		return nil, fmt.Errorf("service: read upload body: %w", err)
	}
	if int64(len(content)) > settings.MaxSizeBytes {
		return nil, PayloadTooLargeError{Size: int64(len(content)), Limit: settings.MaxSizeBytes}
	}
	if len(content) == 0 {
		return nil, ValidationError{Field: "file", Message: "file is empty"}
	}

	mimeType := resolveMIME(in.MIMEType, content)
	if !settings.AllowsMIME(mimeType) {
		return nil, UnsupportedMediaError{MIMEType: mimeType, Allowed: settings.AllowedMIME}
	}

	fileName := naming.Build(settings.FilenameStrategy, in.FileName, mimeType)
	now := time.Now().UTC()
	uri := settings.TargetDirectory(now) + "/" + fileName

	lastModified := in.LastModified
	if lastModified.IsZero() {
		lastModified = now
	}

	session, err := u.client.CreateUploadSession(ctx, cloudreve.CreateUploadSessionRequest{
		URI:          uri,
		Size:         int64(len(content)),
		MIMEType:     mimeType,
		PolicyID:     settings.PolicyID,
		LastModified: lastModified.UnixMilli(),
	})
	if err != nil {
		return nil, fmt.Errorf("service: create upload session: %w", err)
	}

	if err := u.sendChunks(ctx, session, content); err != nil {
		// Release the reservation so a retry with the same name can succeed.
		if delErr := u.client.DeleteUploadSession(context.WithoutCancel(ctx), session.SessionID); delErr != nil {
			u.log.Warn("could not clean up failed upload session", "session_id", session.SessionID, "error", delErr)
		}
		return nil, err
	}

	link, err := u.client.DirectLinkFor(ctx, uri)
	if err != nil {
		// The bytes are safely stored at this point, so surface the URL problem
		// without implying the upload itself failed.
		return nil, fmt.Errorf("service: file uploaded to %s but creating its direct link failed: %w", uri, err)
	}

	record := &store.Upload{
		ID:        uuid.NewString(),
		FileName:  fileName,
		URI:       uri,
		URL:       link,
		MIMEType:  mimeType,
		SizeBytes: int64(len(content)),
		Source:    in.Source,
		CreatedAt: now,
	}
	if in.APIKeyID != "" {
		record.APIKeyID = &in.APIKeyID
	}
	if err := u.uploads.Create(ctx, record); err != nil {
		// The upload succeeded; losing the gallery row must not fail the call.
		u.log.Error("upload succeeded but the record could not be saved", "uri", uri, "error", err)
	}

	u.log.Info("image uploaded", "uri", uri, "size", record.SizeBytes, "source", record.Source)
	return record, nil
}

// sendChunks pushes the body in the order Cloudreve requires. Chunks must go up
// sequentially from index 0, so this is deliberately serial even when the
// storage policy advertises concurrency.
func (u *Uploader) sendChunks(ctx context.Context, session *cloudreve.UploadSession, content []byte) error {
	total := int64(len(content))
	chunkSize := session.ChunkSize
	if chunkSize <= 0 || chunkSize >= total {
		if err := u.client.UploadChunk(ctx, session.SessionID, 0, content); err != nil {
			return fmt.Errorf("service: upload file: %w", err)
		}
		return nil
	}

	for index, offset := 0, int64(0); offset < total; index, offset = index+1, offset+chunkSize {
		end := min(offset+chunkSize, total)
		if err := u.client.UploadChunk(ctx, session.SessionID, index, content[offset:end]); err != nil {
			return fmt.Errorf("service: upload chunk %d: %w", index, err)
		}
	}
	return nil
}

// resolveMIME trusts a specific declared type and otherwise sniffs the content,
// which is what makes uploads from curl without a Content-Type work.
func resolveMIME(declared string, content []byte) string {
	declared = strings.ToLower(strings.TrimSpace(strings.Split(declared, ";")[0]))
	if declared != "" && declared != "application/octet-stream" {
		return declared
	}
	sniffed := http.DetectContentType(content)
	return strings.ToLower(strings.TrimSpace(strings.Split(sniffed, ";")[0]))
}

// RefreshLink re-mints the direct link for a stored upload, for use after a
// Cloudreve-side link expiry or policy change.
func (u *Uploader) RefreshLink(ctx context.Context, id string) (*store.Upload, error) {
	record, err := u.uploads.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	link, err := u.client.DirectLinkFor(ctx, record.URI)
	if err != nil {
		return nil, err
	}
	if link != record.URL {
		if err := u.uploads.UpdateURL(ctx, id, link); err != nil {
			return nil, err
		}
		record.URL = link
	}
	return record, nil
}

// IsNotFound reports whether an error came from a missing record.
func IsNotFound(err error) bool { return errors.Is(err, store.ErrNotFound) }
