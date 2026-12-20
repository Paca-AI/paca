package configbundle

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

const referencePrefix = "ref:"

// ReferenceLocation points at one JSON field inside an Automation node's
// config. From strings serialize it as
// "<resource key>#<node key><JSON pointer>" (for example
// "automation/Triage#node-1/member_id").
type ReferenceLocation struct {
	ResourceKey string
	NodeKey     string
	Path        []string
}

func (l ReferenceLocation) String() string {
	var b strings.Builder
	b.WriteString(l.ResourceKey)
	b.WriteByte('#')
	b.WriteString(l.NodeKey)
	for _, token := range l.Path {
		b.WriteByte('/')
		b.WriteString(escapePointerToken(token))
	}
	return b.String()
}

// ParseReferenceLocation parses From. It accepts only the pointer form of
// ReferenceLocation: a non-empty pointer, with no empty tokens.
func ParseReferenceLocation(from string) (ReferenceLocation, error) {
	var out ReferenceLocation
	hash := strings.IndexByte(from, '#')
	if hash <= 0 || hash == len(from)-1 || strings.Count(from, "#") != 1 {
		return out, fmt.Errorf("from must look like <resource key>#<node key>/<path>")
	}
	out.ResourceKey = from[:hash]
	rest := from[hash+1:]
	slash := strings.IndexByte(rest, '/')
	if slash <= 0 || slash == len(rest)-1 {
		return out, fmt.Errorf("from must name a node and a JSON pointer path")
	}
	out.NodeKey = rest[:slash]
	pointer := rest[slash:]
	tokens, err := parsePointer(pointer)
	if err != nil {
		return out, err
	}
	out.Path = tokens
	return out, nil
}

// ParseReferenceTarget checks To and returns the referenced resource key.
func ParseReferenceTarget(to string) (string, error) {
	if !strings.HasPrefix(to, referencePrefix) {
		return "", fmt.Errorf("to must start with %q", referencePrefix)
	}
	key := strings.TrimPrefix(to, referencePrefix)
	if key == "" || strings.Contains(key, "#") {
		return "", fmt.Errorf("to must name one resource key")
	}
	return key, nil
}

// FormatReferenceTarget builds the To string for a resource key.
func FormatReferenceTarget(resourceKey string) string {
	return referencePrefix + resourceKey
}

// DecodeJSONConfig decodes an Automation node config as a JSON object. An
// empty or null config is the empty object.
func DecodeJSONConfig(raw []byte) (map[string]any, error) {
	if len(bytes.TrimSpace(raw)) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return map[string]any{}, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var value any
	if err := dec.Decode(&value); err != nil {
		return nil, err
	}
	if dec.More() {
		return nil, fmt.Errorf("trailing data after config")
	}
	obj, ok := value.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("config must be a JSON object")
	}
	return obj, nil
}

// EncodeJSONConfig encodes a node config object back to JSON.
func EncodeJSONConfig(config any) (json.RawMessage, error) {
	data, err := json.Marshal(config)
	if err != nil {
		return nil, err
	}
	return json.RawMessage(data), nil
}

// GetJSONPointer returns the value at tokens inside value, if present.
func GetJSONPointer(value any, tokens []string) (any, bool) {
	current := value
	for _, token := range tokens {
		switch node := current.(type) {
		case map[string]any:
			next, ok := node[token]
			if !ok {
				return nil, false
			}
			current = next
		case []any:
			index, err := strconv.Atoi(token)
			if err != nil || index < 0 || index >= len(node) {
				return nil, false
			}
			current = node[index]
		default:
			return nil, false
		}
	}
	return current, true
}

// SetJSONPointer overwrites the value at tokens inside value. The path must
// already exist; references were validated against the same config.
func SetJSONPointer(value any, tokens []string, replacement any) error {
	if len(tokens) == 0 {
		return fmt.Errorf("empty JSON pointer")
	}
	var parent any = value
	for _, token := range tokens[:len(tokens)-1] {
		switch node := parent.(type) {
		case map[string]any:
			next, ok := node[token]
			if !ok {
				return fmt.Errorf("JSON pointer path does not exist")
			}
			parent = next
		case []any:
			index, err := strconv.Atoi(token)
			if err != nil || index < 0 || index >= len(node) {
				return fmt.Errorf("JSON pointer path does not exist")
			}
			parent = node[index]
		default:
			return fmt.Errorf("JSON pointer path does not exist")
		}
	}
	last := tokens[len(tokens)-1]
	switch node := parent.(type) {
	case map[string]any:
		if _, ok := node[last]; !ok {
			return fmt.Errorf("JSON pointer field does not exist")
		}
		node[last] = replacement
		return nil
	case []any:
		index, err := strconv.Atoi(last)
		if err != nil || index < 0 || index >= len(node) {
			return fmt.Errorf("JSON pointer index does not exist")
		}
		node[index] = replacement
		return nil
	default:
		return fmt.Errorf("JSON pointer parent is not an object or array")
	}
}

// SetConfigPointer applies one reference replacement to raw node config.
func SetConfigPointer(raw json.RawMessage, tokens []string, replacement any) (json.RawMessage, error) {
	config, err := DecodeJSONConfig(raw)
	if err != nil {
		return nil, err
	}
	if err := SetJSONPointer(config, tokens, replacement); err != nil {
		return nil, err
	}
	return EncodeJSONConfig(config)
}

func parsePointer(pointer string) ([]string, error) {
	if !strings.HasPrefix(pointer, "/") {
		return nil, fmt.Errorf("JSON pointer must start with '/'")
	}
	raw := strings.Split(pointer[1:], "/")
	tokens := make([]string, len(raw))
	for i, token := range raw {
		if token == "" {
			return nil, fmt.Errorf("JSON pointer has an empty token")
		}
		unescaped, err := unescapePointerToken(token)
		if err != nil {
			return nil, err
		}
		tokens[i] = unescaped
	}
	return tokens, nil
}

func escapePointerToken(token string) string {
	token = strings.ReplaceAll(token, "~", "~0")
	return strings.ReplaceAll(token, "/", "~1")
}

func unescapePointerToken(token string) (string, error) {
	var b strings.Builder
	for i := 0; i < len(token); i++ {
		if token[i] != '~' {
			b.WriteByte(token[i])
			continue
		}
		if i+1 >= len(token) {
			return "", fmt.Errorf("truncated JSON pointer escape")
		}
		switch token[i+1] {
		case '0':
			b.WriteByte('~')
		case '1':
			b.WriteByte('/')
		default:
			return "", fmt.Errorf("unknown JSON pointer escape %q", token[i+1])
		}
		i++
	}
	return b.String(), nil
}
