package httpapi

import (
	"slices"
	"testing"
)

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
