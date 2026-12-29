package automationdom

import (
	"bytes"
	"encoding/json"
	"strings"
)

// MaskedValue stands in for a stored call_api header value or body in API
// responses. Sent back in an update, it keeps the stored value.
const MaskedValue = "***"

// MapCallAPISecrets returns a call_api node's config with fn applied to every
// non-empty secret it holds: each header value and the body. The method, URL
// and header names are not secret and are left as they are, as is every other
// field. A config that is not an object is returned unchanged.
func MapCallAPISecrets(config json.RawMessage, fn func(header, value string) (string, error)) (json.RawMessage, error) {
	var fields map[string]any
	dec := json.NewDecoder(bytes.NewReader(config))
	dec.UseNumber()
	if len(config) == 0 || dec.Decode(&fields) != nil || fields == nil {
		return config, nil
	}
	apply := func(header string, v any) (any, error) {
		s, ok := v.(string)
		if !ok || s == "" {
			return v, nil
		}
		return fn(header, s)
	}
	// Matched as encoding/json matches the struct tags: ignoring case.
	for key, value := range fields {
		var err error
		switch {
		case strings.EqualFold(key, "body"):
			fields[key], err = apply("", value)
		case strings.EqualFold(key, "headers"):
			headers, ok := value.(map[string]any)
			if !ok {
				continue
			}
			for name, v := range headers {
				if headers[name], err = apply(name, v); err != nil {
					break
				}
			}
		}
		if err != nil {
			return nil, err
		}
	}
	return json.Marshal(fields)
}
