package storage

import (
	"strings"
	"testing"
)

func TestIsActiveContent(t *testing.T) {
	active := []struct {
		label string
		ct    string
		name  string
	}{
		// Existing HTML/SVG/XML/JS/CSS types
		{"html", "text/html", "page.html"},
		{"html with params", "text/html; charset=utf-8", "doc.bin"},
		{"xhtml", "application/xhtml+xml", "page.bin"},
		{"svg", "image/svg+xml", "icon.png"},
		{"text xml", "text/xml", "feed.bin"},
		{"app xml", "application/xml", "feed.bin"},
		{"js", "application/javascript", "a.bin"},
		{"css", "text/css", "a.bin"},

		// +xml structured syntax suffix MIME types (WHATWG XML MIME types)
		{"rss+xml", "application/rss+xml", "feed.dat"},
		{"atom+xml", "application/atom+xml; charset=utf-8", "feed.dat"},
		{"mathml+xml", "application/mathml+xml", "formula.dat"},
		{"rdf+xml", "application/rdf+xml", "graph.dat"},
		{"xslt+xml", "application/xslt+xml", "transform.dat"},
		{"wap xhtml+xml", "application/vnd.wap.xhtml+xml", "page.dat"},
		{"custom +xml uppercase", "Application/Vnd.Example+XML; charset=utf-8", "doc.dat"},
		{"malformed +xml params", "application/rss+xml; bad=a/b", "feed.dat"},
		{"malformed whitespace-separated type", "text/html text/plain", "report.png"},
		{"malformed trailing html token", "text/plain text/html", "report.png"},
		{"malformed unparseable token", "not-a-mime-type", "report.png"},
		{"empty content type", "", "report.png"},

		// Additional WHATWG JS, XSL, and MHTML MIME types
		{"text ecmascript", "text/ecmascript", "a.dat"},
		{"app ecmascript", "application/ecmascript", "a.dat"},
		{"text x-javascript", "text/x-javascript", "a.dat"},
		{"app x-ecmascript", "application/x-ecmascript", "a.dat"},
		{"text x-ecmascript", "text/x-ecmascript", "a.dat"},
		{"text jscript", "text/jscript", "a.dat"},
		{"text livescript", "text/livescript", "a.dat"},
		{"text javascript1.5", "text/javascript1.5", "a.dat"},
		{"text xsl", "text/xsl", "style.dat"},
		{"multipart related mhtml", "multipart/related", "archive.dat"},
		{"message rfc822 mhtml", "message/rfc822", "archive.dat"},

		// Active extensions with benign content types
		{"css ext", "text/plain", "styles.css"},
		{"cjs ext", "text/plain", "bundle.cjs"},
		{"xht ext", "text/plain", "page.xht"},
		{"shtml ext", "text/plain", "page.shtml"},
		{"svgz ext", "application/octet-stream", "icon.svgz"},
		{"xsl ext", "text/plain", "style.xsl"},
		{"xslt ext", "text/plain", "style.xslt"},
		{"mhtml ext", "text/plain", "page.mhtml"},
		{"mht ext", "text/plain", "page.mht"},

		// Trailing whitespace or control characters on active filenames
		{"html trailing space", "text/plain", "evil.html "},
		{"svg trailing crlf", "application/octet-stream", "evil.svg\r\n"},
		{"xml uppercase trailing tab", "text/plain", "EVIL.XML\t"},
		{"html embedded nul", "text/plain", "evil.ht\x00ml"},
	}

	for _, tc := range active {
		t.Run("active/"+tc.label, func(t *testing.T) {
			if !IsActiveContent(tc.ct, tc.name) {
				t.Errorf("IsActiveContent(%q, %q) = false, want true", tc.ct, tc.name)
			}
			cd := DownloadDisposition(tc.ct, tc.name, false)
			if !strings.HasPrefix(cd, "attachment") {
				t.Errorf("DownloadDisposition(%q, %q, false) = %q, want attachment", tc.ct, tc.name, cd)
			}
		})
	}

	safe := []struct {
		label string
		ct    string
		name  string
	}{
		{"png", "image/png", "photo.png"},
		{"jpeg", "image/jpeg", "photo.jpg"},
		{"pdf", "application/pdf", "report.pdf"},
		{"plain text", "text/plain; charset=utf-8", "notes.txt"},
		{"json", "application/json", "data.json"},
		{"docx", "application/vnd.openxmlformats-officedocument.wordprocessingml.document", "doc.docx"},
		{"octet stream bin", "application/octet-stream", "archive.tar.gz"},
		{"xml substring in name", "text/plain", "xml_notes.txt"},
	}

	for _, tc := range safe {
		t.Run("safe/"+tc.label, func(t *testing.T) {
			if IsActiveContent(tc.ct, tc.name) {
				t.Errorf("IsActiveContent(%q, %q) = true, want false", tc.ct, tc.name)
			}
			if cd := DownloadDisposition(tc.ct, tc.name, false); cd != "" {
				t.Errorf("DownloadDisposition(%q, %q, false) = %q, want empty", tc.ct, tc.name, cd)
			}
		})
	}
}

func TestDownloadDispositionForceAndControlChars(t *testing.T) {
	cd := DownloadDisposition("image/png", "photo.png", true)
	if !strings.HasPrefix(cd, "attachment") || !strings.Contains(cd, "photo.png") {
		t.Fatalf("forced disposition = %q, want attachment with photo.png", cd)
	}
	cd = DownloadDisposition("text/html", "evil.html\r\nX-Injected: 1", false)
	if !strings.HasPrefix(cd, "attachment") || strings.ContainsAny(cd, "\r\n") {
		t.Fatalf("disposition = %q, want attachment without CR/LF", cd)
	}
}
