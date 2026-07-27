package httpapi

import (
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"
)

// Some HTTP clients — an Obsidian plugin, observed in the wild — send
// Access-Control-Allow-Origin as a *request* header on the preflight, which is
// normally a response-only header. gin-contrib/cors answers every preflight
// with a fixed Access-Control-Allow-Headers list rather than reflecting back
// what was asked for, so an unlisted header blocks the real request even
// though the origin, method and everything else about the response is fine.
func TestPreflightAllowsTheAccessControlAllowOriginRequestHeader(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(cors.New(corsConfig([]string{"app://obsidian.md"})))
	r.POST("/api/v1/upload", func(c *gin.Context) { c.Status(200) })

	req := httptest.NewRequest("OPTIONS", "/api/v1/upload", nil)
	req.Header.Set("Origin", "app://obsidian.md")
	req.Header.Set("Access-Control-Request-Method", "POST")
	req.Header.Set("Access-Control-Request-Headers", "authorization,access-control-allow-origin")

	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != 204 {
		t.Fatalf("preflight status = %d, want 204", rec.Code)
	}
	allowed := rec.Header().Get("Access-Control-Allow-Headers")
	if !containsHeaderCaseInsensitive(allowed, "Access-Control-Allow-Origin") {
		t.Fatalf("Access-Control-Allow-Headers = %q, want it to include Access-Control-Allow-Origin", allowed)
	}
}

func containsHeaderCaseInsensitive(list, name string) bool {
	for _, h := range strings.Split(list, ",") {
		if strings.EqualFold(strings.TrimSpace(h), name) {
			return true
		}
	}
	return false
}

// Desktop editors and browser extensions call the API from origins whose
// scheme is not http. The CORS package refuses to start unless each such
// scheme is declared, so these have to be picked out of the configured list.
func TestNonStandardSchemes(t *testing.T) {
	cases := []struct {
		name    string
		origins []string
		want    []string
	}{
		{
			name:    "plain http origins need nothing declared",
			origins: []string{"http://localhost:5173", "https://images.example.com"},
			want:    []string{},
		},
		{
			name:    "obsidian",
			origins: []string{"http://localhost:5173", "app://obsidian.md"},
			want:    []string{"app://"},
		},
		{
			name:    "a scheme is declared once however many origins use it",
			origins: []string{"app://obsidian.md", "app://another.app"},
			want:    []string{"app://"},
		},
		{
			name:    "browser extensions",
			origins: []string{"chrome-extension://abcdef", "moz-extension://123"},
			want:    []string{"chrome-extension://", "moz-extension://"},
		},
		{
			name:    "entries without a scheme are ignored rather than mangled",
			origins: []string{"localhost:5173", "app://obsidian.md"},
			want:    []string{"app://"},
		},
		{
			name:    "no origins",
			origins: nil,
			want:    []string{},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := nonStandardSchemes(tc.origins)
			if !slices.Equal(got, tc.want) {
				t.Errorf("nonStandardSchemes(%v) = %v, want %v", tc.origins, got, tc.want)
			}
		})
	}
}
