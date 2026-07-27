package cloudreve

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
)

// CreateUploadSession reserves an upload slot and returns the chunking plan.
func (c *Client) CreateUploadSession(ctx context.Context, req CreateUploadSessionRequest) (*UploadSession, error) {
	var session UploadSession
	if err := c.do(ctx, request{
		method:        http.MethodPut,
		path:          "/file/upload",
		jsonBody:      req,
		authenticated: true,
	}, &session); err != nil {
		return nil, err
	}
	if session.SessionID == "" {
		return nil, fmt.Errorf("cloudreve: upload session response carried no session_id")
	}
	return &session, nil
}

// UploadChunk sends one chunk of a session. Chunks must be sent in order
// starting at index 0, and every chunk except the last must be exactly the
// session's chunk_size.
func (c *Client) UploadChunk(ctx context.Context, sessionID string, index int, chunk []byte) error {
	return c.do(ctx, request{
		method:  http.MethodPost,
		path:    fmt.Sprintf("/file/upload/%s/%d", url.PathEscape(sessionID), index),
		rawBody: chunk,
		headers: map[string]string{
			"Content-Length": strconv.Itoa(len(chunk)),
		},
		authenticated: true,
	}, nil)
}

// DeleteUploadSession abandons a session so Cloudreve can release the
// placeholder. It is best-effort cleanup after a failed upload.
func (c *Client) DeleteUploadSession(ctx context.Context, sessionID string) error {
	return c.do(ctx, request{
		method:        http.MethodDelete,
		path:          "/file/upload/" + url.PathEscape(sessionID),
		authenticated: true,
	}, nil)
}

// PutFileContent writes a whole file in one request. It is the simplest path
// for small images and is used when the storage policy reports no chunking.
func (c *Client) PutFileContent(ctx context.Context, uri string, content []byte) (*FileInfo, error) {
	q := url.Values{}
	q.Set("uri", uri)

	var info FileInfo
	if err := c.do(ctx, request{
		method:  http.MethodPut,
		path:    "/file/content",
		query:   q,
		rawBody: content,
		headers: map[string]string{
			"Content-Length": strconv.Itoa(len(content)),
		},
		authenticated: true,
	}, &info); err != nil {
		return nil, err
	}
	return &info, nil
}

// CreateDirectLinks produces shareable URLs for the given file URIs.
func (c *Client) CreateDirectLinks(ctx context.Context, uris []string) ([]DirectLink, error) {
	if len(uris) == 0 {
		return nil, nil
	}

	var links []DirectLink
	if err := c.do(ctx, request{
		method:        http.MethodPut,
		path:          "/file/source",
		jsonBody:      map[string][]string{"uris": uris},
		authenticated: true,
	}, &links); err != nil {
		return nil, err
	}
	return links, nil
}

// DirectLinkFor returns the single link for one URI.
func (c *Client) DirectLinkFor(ctx context.Context, uri string) (string, error) {
	links, err := c.CreateDirectLinks(ctx, []string{uri})
	if err != nil {
		return "", err
	}
	if len(links) == 0 || links[0].Link == "" {
		return "", fmt.Errorf("cloudreve: no direct link returned for %s, check that direct links are enabled for this storage policy", uri)
	}
	return links[0].Link, nil
}
