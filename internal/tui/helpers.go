package tui

import (
	"os"
	"path/filepath"
	"strings"

	"nssh/internal/textutil"
)

// baseName is filepath.Base with Windows separators normalized for display.
func baseName(p string) string {
	return filepath.Base(filepath.FromSlash(p))
}

// shortFP abbreviates a fingerprint for dense lists.
func shortFP(fp string) string {
	return textutil.Truncate(fp, 18)
}

// readFile reads a small text file (public keys, etc).
func readFile(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// joinTags renders tags as "[a,b]".
func joinTags(tags []string) string {
	if len(tags) == 0 {
		return ""
	}
	return "[" + strings.Join(tags, ",") + "]"
}
