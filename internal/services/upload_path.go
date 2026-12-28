package services

import (
	"net/url"
	"path"
	"path/filepath"
	"strings"
)

// uploadFilePath turns a stored upload URL into the file it names. The URL comes
// from a database row, so anything that would resolve outside uploadsDir is refused.
func uploadFilePath(uploadsDir, stored string) (string, bool) {
	parsed, err := url.Parse(stored)
	if err != nil {
		return "", false
	}
	rel, ok := strings.CutPrefix(path.Clean("/"+parsed.Path), "/static/uploads/")
	if !ok || !filepath.IsLocal(filepath.FromSlash(rel)) {
		return "", false
	}
	return filepath.Join(uploadsDir, filepath.FromSlash(rel)), true
}
