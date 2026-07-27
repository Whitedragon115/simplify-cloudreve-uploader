// Package service holds the business rules that sit between the HTTP layer and
// the Cloudreve client. Handlers stay thin: they parse, delegate, and render.
package service

import "fmt"

// ValidationError is a caller mistake. The HTTP layer maps it to 400 and shows
// the message to the client, so messages must be safe to expose.
type ValidationError struct {
	Field   string
	Message string
}

func (e ValidationError) Error() string {
	if e.Field == "" {
		return e.Message
	}
	return fmt.Sprintf("%s: %s", e.Field, e.Message)
}

// PayloadTooLargeError signals a file above the configured limit. It maps to
// 413 so clients can distinguish it from other rejections.
type PayloadTooLargeError struct {
	Size  int64
	Limit int64
}

func (e PayloadTooLargeError) Error() string {
	return fmt.Sprintf("file is %d bytes, which exceeds the %d byte limit", e.Size, e.Limit)
}

// UnsupportedMediaError signals a content type outside the allow list. It maps
// to 415.
type UnsupportedMediaError struct {
	MIMEType string
	Allowed  []string
}

func (e UnsupportedMediaError) Error() string {
	return fmt.Sprintf("content type %q is not allowed", e.MIMEType)
}
