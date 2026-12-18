package storage

import (
	"mime"
	"strings"
	"unicode"
)

// IsActiveContent reports whether a browser could execute script from a file
// of this declared content type or name when rendering it from the storage
// origin (which is the same origin as the app behind the bundled gateway).
// The content type is uploader-chosen, so the file name is checked as well.
func IsActiveContent(contentType, name string) bool {
	ct, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		base, _, _ := strings.Cut(contentType, ";")
		ct = strings.ToLower(strings.TrimSpace(base))
	}
	switch ct {
	case "text/html", "application/xhtml+xml", "image/svg+xml", "text/xml", "application/xml",
		"text/javascript", "application/javascript", "application/x-javascript", "text/css":
		return true
	}
	n := strings.ToLower(name)
	for _, ext := range []string{".html", ".htm", ".xhtml", ".svg", ".xml", ".js", ".mjs"} {
		if strings.HasSuffix(n, ext) {
			return true
		}
	}
	return false
}

// DownloadDisposition returns the Content-Disposition value to presign into a
// GET URL. Active content (see IsActiveContent) is always forced to
// "attachment" so it is downloaded rather than rendered; other files only get
// one when force is true. An empty result means no override.
func DownloadDisposition(contentType, name string, force bool) string {
	if !force && !IsActiveContent(contentType, name) {
		return ""
	}
	// Strip control characters (including CR/LF) to prevent header injection.
	safe := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, name)
	if safe == "" {
		safe = "file"
	}
	if cd := mime.FormatMediaType("attachment", map[string]string{"filename": safe}); cd != "" {
		return cd
	}
	return "attachment"
}
