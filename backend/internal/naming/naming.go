// Package naming turns whatever filename a client sends into something safe to
// place in a Cloudreve path.
package naming

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"mime"
	"path"
	"strings"
	"unicode"

	"github.com/google/uuid"
)

// Strategy names, mirroring config.Filename* constants.
const (
	StrategyOriginal = "original"
	StrategyHash     = "hash"
	StrategyUUID     = "uuid"
)

// maxBaseLength keeps generated paths comfortably inside filesystem limits on
// every storage backend Cloudreve supports.
const maxBaseLength = 64

// Build produces the final filename for an upload.
//
// The original name is always sanitised first, so even the "original" strategy
// cannot introduce a path separator or a leading dot.
func Build(strategy, originalName, mimeType string) string {
	ext := extension(originalName, mimeType)
	base := sanitize(strings.TrimSuffix(path.Base(originalName), path.Ext(originalName)))
	if base == "" {
		base = "image"
	}
	if len(base) > maxBaseLength {
		base = base[:maxBaseLength]
	}

	switch strategy {
	case StrategyOriginal:
		return base + ext
	case StrategyUUID:
		return uuid.NewString() + ext
	default: // StrategyHash
		return fmt.Sprintf("%s-%s%s", base, randomHex(4), ext)
	}
}

// extension picks a file extension, falling back to the MIME type when the
// client sent a name without one.
func extension(originalName, mimeType string) string {
	if ext := strings.ToLower(path.Ext(originalName)); isSafeExtension(ext) {
		return ext
	}
	if exts, err := mime.ExtensionsByType(mimeType); err == nil && len(exts) > 0 {
		// ExtensionsByType is not ordered by preference, so prefer the
		// canonical short form when it is offered.
		for _, preferred := range []string{".jpg", ".png", ".gif", ".webp", ".avif", ".svg"} {
			for _, ext := range exts {
				if ext == preferred {
					return ext
				}
			}
		}
		if isSafeExtension(strings.ToLower(exts[0])) {
			return strings.ToLower(exts[0])
		}
	}
	return ""
}

func isSafeExtension(ext string) bool {
	if len(ext) < 2 || len(ext) > 8 || !strings.HasPrefix(ext, ".") {
		return false
	}
	for _, r := range ext[1:] {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			return false
		}
	}
	return true
}

// sanitize reduces a name to ASCII letters, digits, dashes and underscores.
// Non-ASCII characters are dropped rather than transliterated, which keeps
// URLs predictable at the cost of losing, say, a fully Chinese filename; the
// hash and uuid strategies exist for exactly that case.
func sanitize(name string) string {
	var b strings.Builder
	lastDash := false
	for _, r := range name {
		switch {
		case r < unicode.MaxASCII && (unicode.IsLetter(r) || unicode.IsDigit(r)):
			b.WriteRune(unicode.ToLower(r))
			lastDash = false
		case r == '-' || r == '_' || r == ' ' || r == '.':
			if !lastDash && b.Len() > 0 {
				b.WriteRune('-')
				lastDash = true
			}
		}
	}
	return strings.Trim(b.String(), "-")
}

func randomHex(n int) string {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		// crypto/rand does not fail in practice; a UUID keeps uniqueness if it does.
		return strings.ReplaceAll(uuid.NewString(), "-", "")[:n*2]
	}
	return hex.EncodeToString(buf)
}
