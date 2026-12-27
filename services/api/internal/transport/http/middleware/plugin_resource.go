package middleware

import (
	"bytes"
	"encoding/json"
	"net/http"

	"github.com/google/uuid"
)

// BodyPlugin names the plugin in the body's plugin_id ("plugin/<id>"). The
// body is decoded exactly as the handler decodes it (the first JSON value,
// whatever follows it), so the plugin that is authorized is the one that is
// used. A body naming none is checked on "plugin/*", and the handler answers it
// with a 400.
func BodyPlugin() ResourceResolver {
	return func(r *http.Request) (string, error) {
		buf, err := peekBody(r)
		if err != nil {
			return "", err
		}
		var body struct {
			PluginID uuid.UUID `json:"plugin_id"`
		}
		if json.NewDecoder(bytes.NewReader(buf)).Decode(&body) != nil || body.PluginID == uuid.Nil {
			return "plugin/*", nil
		}
		return "plugin/" + body.PluginID.String(), nil
	}
}
