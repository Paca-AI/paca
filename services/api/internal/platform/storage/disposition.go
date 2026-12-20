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
		// Fail closed on missing or malformed Content-Type values (such as
		// "text/html text/plain"): browsers fall back to MIME sniffing on
		// unparseable types even when X-Content-Type-Options: nosniff is set.
		return true
	}
	mediaType, subtype, ok := strings.Cut(ct, "/")
	if !ok || mediaType == "" || subtype == "" {
		return true
	}
	// Any +xml structured syntax suffix (RSS, Atom, MathML, RDF, XSLT, SVG,
	// XHTML, etc.) is parsed as XML by browsers, allowing inline <script>
	// execution in the XHTML namespace on the storage origin.
	if strings.HasSuffix(ct, "+xml") {
		return true
	}
	switch ct {
	case "text/html", "text/xml", "application/xml", "text/xsl", "text/css",
		"text/javascript", "application/javascript", "application/x-javascript", "text/x-javascript",
		"text/ecmascript", "application/ecmascript", "application/x-ecmascript", "text/x-ecmascript",
		"text/javascript1.0", "text/javascript1.1", "text/javascript1.2",
		"text/javascript1.3", "text/javascript1.4", "text/javascript1.5",
		"text/jscript", "text/livescript",
		"multipart/related", "message/rfc822":
		return true
	}
	n := strings.ToLower(strings.TrimSpace(stripControlChars(name)))
	for _, ext := range []string{
		".html", ".htm", ".shtml", ".xhtml", ".xht",
		".svg", ".svgz",
		".xml", ".xsl", ".xslt",
		".js", ".mjs", ".cjs", ".css",
		".mhtml", ".mht",
	} {
		if strings.HasSuffix(n, ext) {
			return true
		}
	}
	return false
}

func stripControlChars(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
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
	safe := stripControlChars(name)
	if safe == "" {
		safe = "file"
	}
	if cd := mime.FormatMediaType("attachment", map[string]string{"filename": safe}); cd != "" {
		return cd
	}
	return "attachment"
}
