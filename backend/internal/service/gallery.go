package service

import (
	"context"

	"github.com/whitedragon/simplify-cloudreve-uploader/backend/internal/store"
)

// defaultPageSize and maxPageSize bound gallery requests.
const (
	defaultPageSize = 24
	maxPageSize     = 100
)

// GalleryPage is one screen of the image library.
type GalleryPage struct {
	Items    []store.Upload `json:"items"`
	Total    int            `json:"total"`
	Page     int            `json:"page"`
	PageSize int            `json:"page_size"`
}

// Gallery reads the upload library.
type Gallery struct {
	uploads *store.UploadRepo
}

// NewGallery builds the gallery reader.
func NewGallery(uploads *store.UploadRepo) *Gallery { return &Gallery{uploads: uploads} }

// List returns a page of uploads, clamping pagination to sane bounds so a
// hostile query string cannot ask for the whole table.
func (g *Gallery) List(ctx context.Context, page, pageSize int, search string) (*GalleryPage, error) {
	if page < 1 {
		page = 1
	}
	switch {
	case pageSize <= 0:
		pageSize = defaultPageSize
	case pageSize > maxPageSize:
		pageSize = maxPageSize
	}

	items, total, err := g.uploads.List(ctx, store.UploadQuery{
		Search: search,
		Limit:  pageSize,
		Offset: (page - 1) * pageSize,
	})
	if err != nil {
		return nil, err
	}
	return &GalleryPage{Items: items, Total: total, Page: page, PageSize: pageSize}, nil
}

// Stats returns the dashboard counters.
func (g *Gallery) Stats(ctx context.Context) (*store.Stats, error) {
	return g.uploads.Stats(ctx)
}

// Forget removes an image from the gallery. The file itself stays in Cloudreve,
// which is deliberate: this service should not be able to destroy stored data.
func (g *Gallery) Forget(ctx context.Context, id string) error {
	return g.uploads.Delete(ctx, id)
}
