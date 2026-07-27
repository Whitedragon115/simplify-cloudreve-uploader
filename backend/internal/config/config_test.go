package config

import (
	"strings"
	"testing"
)

// A real hash, for the shape assertions below.
const goodHash = "$2a$10$maYKFECXambgSYfBJsl4seX5J/JdH4YgQNUzgrgRwdGWacBiN1cBu"

func TestValidateBcryptHashAcceptsRealHashes(t *testing.T) {
	valid := []string{
		goodHash,
		"$2b$12$abcdefghijklmnopqrstuv0123456789ABCDEFGHIJKLMNOPQRSTU",
		"$2y$04$abcdefghijklmnopqrstuv0123456789ABCDEFGHIJKLMNOPQRSTU",
	}
	for _, hash := range valid {
		if err := validateBcryptHash(hash); err != nil {
			t.Errorf("validateBcryptHash(%q) rejected a valid hash: %v", hash, err)
		}
	}
}

// The regression this guard exists for: godotenv expands variables in unquoted
// and double-quoted values, so "$2a$10$..." loses its "$2a" and "$10".
func TestValidateBcryptHashCatchesTheEnvExpansionCorruption(t *testing.T) {
	mangled := "a$maYKFECXambgSYfBJsl4seX5J/JdH4YgQNUzgrgRwdGWacBiN1cBu"

	err := validateBcryptHash(mangled)
	if err == nil {
		t.Fatal("a hash corrupted by .env variable expansion must be rejected at boot")
	}
	// The message has to point at the fix, or it is no better than a bad login.
	if !strings.Contains(err.Error(), "single quotes") {
		t.Errorf("the error should explain the single-quote fix, got: %v", err)
	}
}

func TestValidateBcryptHashRejectsMalformedValues(t *testing.T) {
	invalid := map[string]string{
		"empty":         "",
		"plaintext":     "hunter2",
		"truncated":     goodHash[:40],
		"overlong":      goodHash + "extra",
		"bad cost":      "$2a$1$maYKFECXambgSYfBJsl4seX5J/JdH4YgQNUzgrgRwdGWacBiN1cB",
		"illegal chars": "$2a$10$maYKFECXambgSYfBJsl4seX5J/JdH4YgQNUzgrgRwdGWacBiN1c!!",
	}
	for name, hash := range invalid {
		if err := validateBcryptHash(hash); err == nil {
			t.Errorf("%s: validateBcryptHash(%q) should have failed", name, hash)
		}
	}
}

// A single-domain deployment sets CORS_ALLOWED_ORIGINS to an empty string,
// meaning "nothing cross-origin". That has to be distinguishable from the
// variable being absent, or production would inherit the dev origin.
func TestEnvListTreatsExplicitEmptyAsAnEmptyList(t *testing.T) {
	const key = "TEST_CORS_LIST"

	t.Setenv(key, "")
	if got := envList(key, "http://localhost:5173"); len(got) != 0 {
		t.Fatalf("an explicitly empty value must yield no origins, got %v", got)
	}

	t.Setenv(key, "https://a.example.com, https://b.example.com")
	if got := envList(key, "http://localhost:5173"); len(got) != 2 {
		t.Fatalf("want 2 origins, got %v", got)
	}
}

func TestEnvListFallsBackWhenUnset(t *testing.T) {
	got := envList("TEST_CORS_LIST_DEFINITELY_UNSET", "http://localhost:5173")
	if len(got) != 1 || got[0] != "http://localhost:5173" {
		t.Fatalf("an unset variable must use the fallback, got %v", got)
	}
}

func TestFirstRunesHandlesShortAndMultiByteValues(t *testing.T) {
	cases := []struct{ in, want string }{
		{"", ""},
		{"ab", "ab"},
		{"abcdef", "abcd"},
		{"日本語テスト", "日本語テ"},
	}
	for _, tc := range cases {
		if got := firstRunes(tc.in, 4); got != tc.want {
			t.Errorf("firstRunes(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
