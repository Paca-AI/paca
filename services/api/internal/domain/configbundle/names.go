package configbundle

import (
	"fmt"
	"strings"
)

// sensitiveSuffixes are the normalised field-name endings that must never
// carry a value in a bundle. Matching is on the whole normalised name, so
// max_tokens ("maxtokens") passes while access_token ("accesstoken") does
// not.
var sensitiveSuffixes = []string{
	"token", "secret", "password", "passwd", "authorization",
	"credential", "apikey", "privatekey", "accesskey",
}

// IsSensitiveName reports whether a field name looks like it carries a
// secret: lowercase, with "_" and "-" removed, ending in one of
// sensitiveSuffixes.
func IsSensitiveName(name string) bool {
	n := strings.ToLower(name)
	n = strings.NewReplacer("_", "", "-", "").Replace(n)
	for _, s := range sensitiveSuffixes {
		if strings.HasSuffix(n, s) {
			return true
		}
	}
	return false
}

// EncodeHandle percent-encodes the only three characters that would break
// the key grammar: % -> %25, / -> %2F, # -> %23. Every other handle
// character is kept as is.
func EncodeHandle(h string) string {
	var b strings.Builder
	b.Grow(len(h))
	for _, r := range h {
		switch r {
		case '%':
			b.WriteString("%25")
		case '/':
			b.WriteString("%2F")
		case '#':
			b.WriteString("%23")
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// DecodeHandle reverses EncodeHandle. It accepts only those three escapes,
// with uppercase hex, so a key is either canonical or rejected.
func DecodeHandle(s string) (string, error) {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c != '%' {
			b.WriteByte(c)
			continue
		}
		if i+2 >= len(s) {
			return "", fmt.Errorf("truncated escape at offset %d", i)
		}
		switch s[i+1 : i+3] {
		case "25":
			b.WriteByte('%')
		case "2F":
			b.WriteByte('/')
		case "23":
			b.WriteByte('#')
		default:
			return "", fmt.Errorf("unsupported escape %%%s at offset %d", s[i+1:i+3], i)
		}
		i += 2
	}
	return b.String(), nil
}

// CanonicalKey builds the key of a resource: kind plus the encoded handle.
func CanonicalKey(kind, handle string) string {
	return kind + "/" + EncodeHandle(handle)
}
