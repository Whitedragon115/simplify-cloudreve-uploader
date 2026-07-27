package service

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/whitedragon/simplify-cloudreve-uploader/backend/internal/cloudreve"
	"github.com/whitedragon/simplify-cloudreve-uploader/backend/internal/config"
	"github.com/whitedragon/simplify-cloudreve-uploader/backend/internal/store"
)

// fakeCloudreve records what the uploader sent so tests can assert on the
// chunking plan and the cleanup behaviour.
type fakeCloudreve struct {
	mu sync.Mutex

	chunkSize   int64
	chunks      [][]byte
	indexes     []int
	sessionURI  string
	deleted     []string
	chunkErr    error
	linkErr     error
	sessionErr  error
	returnedURL string
}

func (f *fakeCloudreve) CreateUploadSession(_ context.Context, req cloudreve.CreateUploadSessionRequest) (*cloudreve.UploadSession, error) {
	if f.sessionErr != nil {
		return nil, f.sessionErr
	}
	f.sessionURI = req.URI
	return &cloudreve.UploadSession{SessionID: "session-1", ChunkSize: f.chunkSize}, nil
}

func (f *fakeCloudreve) UploadChunk(_ context.Context, _ string, index int, chunk []byte) error {
	if f.chunkErr != nil {
		return f.chunkErr
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.indexes = append(f.indexes, index)
	f.chunks = append(f.chunks, bytes.Clone(chunk))
	return nil
}

func (f *fakeCloudreve) DeleteUploadSession(_ context.Context, sessionID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deleted = append(f.deleted, sessionID)
	return nil
}

func (f *fakeCloudreve) DirectLinkFor(context.Context, string) (string, error) {
	if f.linkErr != nil {
		return "", f.linkErr
	}
	if f.returnedURL != "" {
		return f.returnedURL, nil
	}
	return "https://drive.example.com/f/abc123", nil
}

func newTestUploader(t *testing.T, client *fakeCloudreve, defaults config.UploadDefaults) (*Uploader, *store.Store) {
	t.Helper()

	db, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { db.Close() })

	settings, err := NewSettingsService(context.Background(), db.Settings, defaults)
	if err != nil {
		t.Fatalf("settings service: %v", err)
	}
	return NewUploader(client, settings, db.Uploads, nil), db
}

func testDefaults() config.UploadDefaults {
	return config.UploadDefaults{
		BaseURI:          "cloudreve://my/myblog/Image",
		MaxSizeBytes:     1 << 20,
		AllowedMIME:      []string{"image/png", "image/jpeg"},
		FilenameStrategy: config.FilenameHash,
		ChunkConcurrency: 1,
	}
}

// pngBytes is a minimal payload whose leading bytes sniff as image/png.
func pngBytes(size int) []byte {
	buf := make([]byte, size)
	copy(buf, []byte("\x89PNG\r\n\x1a\n"))
	return buf
}

func TestUploadSendsSingleChunkAndReturnsURL(t *testing.T) {
	client := &fakeCloudreve{returnedURL: "https://drive.example.com/f/xyz"}
	uploader, db := newTestUploader(t, client, testDefaults())

	content := pngBytes(2048)
	record, err := uploader.Upload(context.Background(), UploadInput{
		Content:  bytes.NewReader(content),
		Size:     int64(len(content)),
		FileName: "My Photo.PNG",
		MIMEType: "image/png",
		Source:   store.SourceAPI,
	})
	if err != nil {
		t.Fatalf("upload: %v", err)
	}

	if record.URL != "https://drive.example.com/f/xyz" {
		t.Fatalf("unexpected url %q", record.URL)
	}
	if len(client.chunks) != 1 || len(client.chunks[0]) != len(content) {
		t.Fatalf("want one full chunk, got %d chunks", len(client.chunks))
	}
	if !strings.HasPrefix(client.sessionURI, "cloudreve://my/myblog/Image/my-photo-") {
		t.Fatalf("unexpected target uri %q", client.sessionURI)
	}
	if !strings.HasSuffix(record.FileName, ".png") {
		t.Fatalf("extension was lost: %q", record.FileName)
	}

	// The gallery must be able to see it immediately.
	items, total, err := db.Uploads.List(context.Background(), store.UploadQuery{Limit: 10})
	if err != nil {
		t.Fatalf("list uploads: %v", err)
	}
	if total != 1 || len(items) != 1 || items[0].ID != record.ID {
		t.Fatalf("upload was not recorded, total=%d", total)
	}
}

func TestUploadSplitsIntoOrderedChunks(t *testing.T) {
	client := &fakeCloudreve{chunkSize: 1000}
	uploader, _ := newTestUploader(t, client, testDefaults())

	content := pngBytes(2500)
	if _, err := uploader.Upload(context.Background(), UploadInput{
		Content:  bytes.NewReader(content),
		Size:     int64(len(content)),
		FileName: "big.png",
		MIMEType: "image/png",
	}); err != nil {
		t.Fatalf("upload: %v", err)
	}

	wantSizes := []int{1000, 1000, 500}
	if len(client.chunks) != len(wantSizes) {
		t.Fatalf("want %d chunks, got %d", len(wantSizes), len(client.chunks))
	}
	for i, want := range wantSizes {
		if got := len(client.chunks[i]); got != want {
			t.Fatalf("chunk %d is %d bytes, want %d", i, got, want)
		}
		if client.indexes[i] != i {
			t.Fatalf("chunk %d was sent with index %d; Cloudreve requires sequential indexes", i, client.indexes[i])
		}
	}
	if rebuilt := bytes.Join(client.chunks, nil); !bytes.Equal(rebuilt, content) {
		t.Fatal("the reassembled chunks do not match the original content")
	}
}

func TestFailedChunkAbandonsTheSession(t *testing.T) {
	client := &fakeCloudreve{chunkErr: errors.New("network down")}
	uploader, _ := newTestUploader(t, client, testDefaults())

	content := pngBytes(512)
	if _, err := uploader.Upload(context.Background(), UploadInput{
		Content:  bytes.NewReader(content),
		Size:     int64(len(content)),
		FileName: "x.png",
		MIMEType: "image/png",
	}); err == nil {
		t.Fatal("want an error when a chunk fails")
	}

	if len(client.deleted) != 1 || client.deleted[0] != "session-1" {
		t.Fatalf("the failed session must be released, deleted=%v", client.deleted)
	}
}

func TestUploadRejectsDisallowedContentType(t *testing.T) {
	uploader, _ := newTestUploader(t, &fakeCloudreve{}, testDefaults())

	_, err := uploader.Upload(context.Background(), UploadInput{
		Content:  strings.NewReader("<?php echo 1; ?>"),
		Size:     16,
		FileName: "shell.php",
		MIMEType: "application/x-php",
	})

	var unsupported UnsupportedMediaError
	if !errors.As(err, &unsupported) {
		t.Fatalf("want UnsupportedMediaError, got %v", err)
	}
}

func TestUploadRejectsOversizeBodyEvenWhenSizeIsUnderstated(t *testing.T) {
	defaults := testDefaults()
	defaults.MaxSizeBytes = 1024
	uploader, _ := newTestUploader(t, &fakeCloudreve{}, defaults)

	content := pngBytes(4096)
	_, err := uploader.Upload(context.Background(), UploadInput{
		Content: bytes.NewReader(content),
		// A lying Content-Length must not get past the limit.
		Size:     10,
		FileName: "big.png",
		MIMEType: "image/png",
	})

	var tooLarge PayloadTooLargeError
	if !errors.As(err, &tooLarge) {
		t.Fatalf("want PayloadTooLargeError, got %v", err)
	}
}

func TestUploadSniffsContentTypeWhenTheClientSendsNone(t *testing.T) {
	client := &fakeCloudreve{}
	uploader, _ := newTestUploader(t, client, testDefaults())

	content := pngBytes(64)
	record, err := uploader.Upload(context.Background(), UploadInput{
		Content:  bytes.NewReader(content),
		Size:     int64(len(content)),
		FileName: "no-type",
		MIMEType: "",
	})
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	if record.MIMEType != "image/png" {
		t.Fatalf("want the sniffed type image/png, got %q", record.MIMEType)
	}
}

func TestDateSubfolderChangesTheTargetDirectory(t *testing.T) {
	client := &fakeCloudreve{}
	uploader, db := newTestUploader(t, client, testDefaults())

	settings, err := NewSettingsService(context.Background(), db.Settings, testDefaults())
	if err != nil {
		t.Fatalf("settings: %v", err)
	}
	current := settings.Current()
	current.DateSubfolder = true
	if _, err := settings.Update(context.Background(), current); err != nil {
		t.Fatalf("update settings: %v", err)
	}
	uploader.settings = settings

	content := pngBytes(32)
	if _, err := uploader.Upload(context.Background(), UploadInput{
		Content:  bytes.NewReader(content),
		Size:     int64(len(content)),
		FileName: "dated.png",
		MIMEType: "image/png",
	}); err != nil {
		t.Fatalf("upload: %v", err)
	}

	// cloudreve://my/myblog/Image/YYYY/MM/name.png
	if strings.Count(strings.TrimPrefix(client.sessionURI, "cloudreve://"), "/") != 5 {
		t.Fatalf("date folders were not applied: %q", client.sessionURI)
	}
}
