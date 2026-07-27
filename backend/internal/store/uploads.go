package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Upload sources.
const (
	SourceAPI = "api"
	SourceWeb = "web"
)

// Upload is the record of one image that reached Cloudreve. The gallery reads
// from this table rather than listing the remote directory, so it stays fast
// and keeps working even while Cloudreve is briefly unreachable.
type Upload struct {
	ID        string    `json:"id"`
	FileName  string    `json:"file_name"`
	URI       string    `json:"uri"`
	URL       string    `json:"url"`
	MIMEType  string    `json:"mime_type"`
	SizeBytes int64     `json:"size_bytes"`
	Source    string    `json:"source"`
	APIKeyID  *string   `json:"api_key_id,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// UploadQuery filters and paginates the gallery.
type UploadQuery struct {
	Search   string
	Limit    int
	Offset   int
	Source   string
	APIKeyID string
}

// UploadRepo persists upload records.
type UploadRepo struct{ db *sql.DB }

// Create stores one upload record.
func (r *UploadRepo) Create(ctx context.Context, u *Upload) error {
	const query = `
		INSERT INTO uploads (id, file_name, uri, url, mime_type, size_bytes, source, api_key_id, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`

	_, err := r.db.ExecContext(ctx, query,
		u.ID, u.FileName, u.URI, u.URL, u.MIMEType,
		u.SizeBytes, u.Source, u.APIKeyID, u.CreatedAt,
	)
	if err != nil {
		return fmt.Errorf("store: create upload: %w", err)
	}
	return nil
}

// Get returns one upload by id.
func (r *UploadRepo) Get(ctx context.Context, id string) (*Upload, error) {
	const query = `
		SELECT id, file_name, uri, url, mime_type, size_bytes, source, api_key_id, created_at
		FROM uploads WHERE id = ?`

	var u Upload
	err := r.db.QueryRowContext(ctx, query, id).Scan(
		&u.ID, &u.FileName, &u.URI, &u.URL, &u.MIMEType,
		&u.SizeBytes, &u.Source, &u.APIKeyID, &u.CreatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("store: get upload: %w", err)
	}
	return &u, nil
}

// List returns a page of uploads plus the total number of matches, so the UI
// can render pagination without a second round trip.
func (r *UploadRepo) List(ctx context.Context, q UploadQuery) ([]Upload, int, error) {
	where := []string{"1 = 1"}
	args := []any{}

	if search := strings.TrimSpace(q.Search); search != "" {
		where = append(where, "file_name LIKE ?")
		args = append(args, "%"+search+"%")
	}
	if q.Source != "" {
		where = append(where, "source = ?")
		args = append(args, q.Source)
	}
	if q.APIKeyID != "" {
		where = append(where, "api_key_id = ?")
		args = append(args, q.APIKeyID)
	}
	clause := strings.Join(where, " AND ")

	var total int
	if err := r.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM uploads WHERE `+clause, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("store: count uploads: %w", err)
	}

	listQuery := `
		SELECT id, file_name, uri, url, mime_type, size_bytes, source, api_key_id, created_at
		FROM uploads WHERE ` + clause + `
		ORDER BY created_at DESC, id DESC
		LIMIT ? OFFSET ?`

	rows, err := r.db.QueryContext(ctx, listQuery, append(args, q.Limit, q.Offset)...)
	if err != nil {
		return nil, 0, fmt.Errorf("store: list uploads: %w", err)
	}
	defer rows.Close()

	uploads := make([]Upload, 0, q.Limit)
	for rows.Next() {
		var u Upload
		if err := rows.Scan(&u.ID, &u.FileName, &u.URI, &u.URL, &u.MIMEType,
			&u.SizeBytes, &u.Source, &u.APIKeyID, &u.CreatedAt); err != nil {
			return nil, 0, fmt.Errorf("store: scan upload: %w", err)
		}
		uploads = append(uploads, u)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("store: iterate uploads: %w", err)
	}
	return uploads, total, nil
}

// UpdateURL refreshes the direct link of an existing record.
func (r *UploadRepo) UpdateURL(ctx context.Context, id, url string) error {
	if _, err := r.db.ExecContext(ctx, `UPDATE uploads SET url = ? WHERE id = ?`, url, id); err != nil {
		return fmt.Errorf("store: update upload url: %w", err)
	}
	return nil
}

// Delete removes an upload record. It does not touch the remote file.
func (r *UploadRepo) Delete(ctx context.Context, id string) error {
	res, err := r.db.ExecContext(ctx, `DELETE FROM uploads WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("store: delete upload: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("store: delete upload: %w", err)
	}
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}

// Stats summarises the library for the dashboard header.
type Stats struct {
	TotalUploads int   `json:"total_uploads"`
	TotalBytes   int64 `json:"total_bytes"`
	UploadsToday int   `json:"uploads_today"`
}

// Stats computes the dashboard counters in a single query.
func (r *UploadRepo) Stats(ctx context.Context) (*Stats, error) {
	const query = `
		SELECT
			COUNT(*),
			COALESCE(SUM(size_bytes), 0),
			COALESCE(SUM(CASE WHEN created_at >= ? THEN 1 ELSE 0 END), 0)
		FROM uploads`

	since := time.Now().UTC().Add(-24 * time.Hour)
	var s Stats
	if err := r.db.QueryRowContext(ctx, query, since).Scan(&s.TotalUploads, &s.TotalBytes, &s.UploadsToday); err != nil {
		return nil, fmt.Errorf("store: upload stats: %w", err)
	}
	return &s, nil
}
