package middleware

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestBodyPlugin(t *testing.T) {
	id := uuid.New()
	named := `{"plugin_id":"` + id.String() + `","extension_point":"x"}`
	cases := []struct{ name, body, want string }{
		{"named", named, "plugin/" + id.String()},
		{"upper case id", `{"plugin_id":"` + strings.ToUpper(id.String()) + `"}`, "plugin/" + id.String()},
		// The handler reads the first value and ignores the rest, so the gate
		// must not fall back to plugin/* for such a body.
		{"trailing data", named + ` junk`, "plugin/" + id.String()},
		{"none", `{}`, "plugin/*"},
		{"not JSON", `nope`, "plugin/*"},
		{"empty", ``, "plugin/*"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := httptest.NewRequestWithContext(t.Context(), http.MethodPatch, "/", strings.NewReader(c.body))
			got, err := BodyPlugin()(r)
			if err != nil || got != c.want {
				t.Fatalf("BodyPlugin() = %q, %v; want %q", got, err, c.want)
			}
			if rest, _ := io.ReadAll(r.Body); string(rest) != c.body {
				t.Fatalf("body after the gate = %q, want %q", rest, c.body)
			}
		})
	}
}
