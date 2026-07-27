package naming

import (
	"path"
	"strings"
	"testing"
)

func TestBuildStripsPathTraversal(t *testing.T) {
	hostile := []string{
		"../../../etc/passwd.png",
		"..\\..\\windows\\system32\\evil.png",
		"/absolute/path.png",
		"....//nested.png",
	}

	for _, name := range hostile {
		got := Build(StrategyOriginal, name, "image/png")
		if strings.ContainsAny(got, `/\`) {
			t.Errorf("Build(%q) produced a path separator: %q", name, got)
		}
		if strings.HasPrefix(got, ".") {
			t.Errorf("Build(%q) produced a dotfile: %q", name, got)
		}
		if path.Base(got) != got {
			t.Errorf("Build(%q) is not a bare filename: %q", name, got)
		}
	}
}

func TestBuildKeepsTheExtension(t *testing.T) {
	cases := []struct {
		name     string
		mimeType string
		wantExt  string
	}{
		{"photo.JPG", "image/jpeg", ".jpg"},
		{"diagram.svg", "image/svg+xml", ".svg"},
		{"screenshot.png", "image/png", ".png"},
		// No extension on the name: fall back to the declared type.
		{"clipboard", "image/png", ".png"},
	}

	for _, tc := range cases {
		got := Build(StrategyHash, tc.name, tc.mimeType)
		if !strings.HasSuffix(got, tc.wantExt) {
			t.Errorf("Build(%q, %q) = %q, want suffix %q", tc.name, tc.mimeType, got, tc.wantExt)
		}
	}
}

func TestHashStrategyProducesDistinctNames(t *testing.T) {
	seen := make(map[string]bool)
	for range 200 {
		name := Build(StrategyHash, "shared-name.png", "image/png")
		if seen[name] {
			t.Fatalf("hash strategy repeated the name %q; uploads would overwrite each other", name)
		}
		seen[name] = true
	}
}

func TestNonASCIINameStillProducesUsableFilename(t *testing.T) {
	got := Build(StrategyHash, "照片.png", "image/png")
	if !strings.HasSuffix(got, ".png") {
		t.Fatalf("extension lost: %q", got)
	}
	if strings.HasPrefix(got, "-") || got == ".png" {
		t.Fatalf("want a usable fallback name, got %q", got)
	}
}

func TestOriginalStrategyLowercasesAndDashes(t *testing.T) {
	if got := Build(StrategyOriginal, "My Cool Photo.png", "image/png"); got != "my-cool-photo.png" {
		t.Fatalf("got %q, want my-cool-photo.png", got)
	}
}

func TestUUIDStrategyDropsTheOriginalName(t *testing.T) {
	got := Build(StrategyUUID, "secret-internal-name.png", "image/png")
	if strings.Contains(got, "secret") {
		t.Fatalf("uuid strategy leaked the original name: %q", got)
	}
	if !strings.HasSuffix(got, ".png") {
		t.Fatalf("extension lost: %q", got)
	}
}
