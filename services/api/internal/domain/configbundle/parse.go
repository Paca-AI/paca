package configbundle

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
)

const maxJSONDepth = 128

// Parse reads and shape-checks a bundle file: size limit, strict JSON (no
// duplicate object keys, bounded nesting depth, no trailing tokens), and an
// allowlist of field names at every level (unknown fields are rejected with
// their path). Semantic rules live in Validate.
func Parse(data []byte) (*Bundle, error) {
	if len(data) > MaxFileBytes {
		return nil, errf("", "file is %d bytes, over the %d-byte limit", len(data), MaxFileBytes)
	}
	raw, err := decodeStrictJSON(data)
	if err != nil {
		return nil, err
	}
	obj, ok := raw.(map[string]any)
	if !ok {
		return nil, errf("", "bundle must be a JSON object")
	}
	if err := checkShape(obj); err != nil {
		return nil, err
	}

	var b Bundle
	if err := json.Unmarshal(data, &b); err != nil {
		return nil, errf("", "invalid bundle: %v", err)
	}
	return &b, nil
}

// decodeStrictJSON decodes a single JSON document using json.Number for
// numbers while rejecting duplicate object keys at any nesting depth,
// excessive nesting, and trailing tokens after the root value.
func decodeStrictJSON(data []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	val, err := decodeStrictValue(dec, "", 0)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		if err == nil {
			return nil, errf("", "invalid JSON: trailing data after the document")
		}
		return nil, errf("", "invalid JSON: trailing data after the document: %v", err)
	}
	return val, nil
}

func decodeStrictValue(dec *json.Decoder, path string, depth int) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, errf("", "invalid JSON: %v", err)
	}
	delim, ok := tok.(json.Delim)
	if !ok {
		return tok, nil
	}
	if depth >= maxJSONDepth {
		return nil, errf(path, "invalid JSON: nesting depth exceeds %d", maxJSONDepth)
	}
	switch delim {
	case '{':
		obj := make(map[string]any)
		for dec.More() {
			ktok, err := dec.Token()
			if err != nil {
				return nil, errf("", "invalid JSON: %v", err)
			}
			key, ok := ktok.(string)
			if !ok {
				return nil, errf(path, "invalid JSON: expected object key string")
			}
			kp := key
			if path != "" {
				kp = path + "." + key
			}
			if _, dup := obj[key]; dup {
				return nil, errf(kp, "duplicate key")
			}
			val, err := decodeStrictValue(dec, kp, depth+1)
			if err != nil {
				return nil, err
			}
			obj[key] = val
		}
		end, err := dec.Token()
		if err != nil {
			return nil, errf("", "invalid JSON: %v", err)
		}
		if end != json.Delim('}') {
			return nil, errf(path, "invalid JSON: expected closing '}'")
		}
		return obj, nil
	case '[':
		arr := make([]any, 0)
		for i := 0; dec.More(); i++ {
			ep := fmt.Sprintf("%s[%d]", path, i)
			val, err := decodeStrictValue(dec, ep, depth+1)
			if err != nil {
				return nil, err
			}
			arr = append(arr, val)
		}
		end, err := dec.Token()
		if err != nil {
			return nil, errf("", "invalid JSON: %v", err)
		}
		if end != json.Delim(']') {
			return nil, errf(path, "invalid JSON: expected closing ']'")
		}
		return arr, nil
	default:
		return nil, errf(path, "invalid JSON: unexpected delimiter %q", delim)
	}
}

// checkShape walks the raw document and rejects unknown field names (with
// their path) and sensitive field names carrying a value.
func checkShape(obj map[string]any) error {
	err := checkFields(obj, "", "schema", "source", "resources", "references", "secrets_required")
	if err != nil {
		return err
	}
	if src, ok := obj["source"]; ok && src != nil {
		m, ok := src.(map[string]any)
		if !ok {
			return errf("source", "must be an object")
		}
		if err := checkFields(m, "source", "instance", "project", "exported_at"); err != nil {
			return err
		}
	}
	if res, ok := obj["resources"]; ok {
		list, ok := res.([]any)
		if !ok {
			return errf("resources", "must be an array")
		}
		for i, r := range list {
			path := fmt.Sprintf("resources[%d]", i)
			m, ok := r.(map[string]any)
			if !ok {
				return errf(path, "must be an object")
			}
			if err := checkFields(m, path, "key", "kind", "spec"); err != nil {
				return err
			}
			if spec, ok := m["spec"]; ok {
				s, ok := spec.(map[string]any)
				if !ok {
					return errf(path+".spec", "must be an object")
				}
				kind, _ := m["kind"].(string)
				if kind == KindAutomation {
					if err := checkAutomationSpec(s, path+".spec"); err != nil {
						return err
					}
				} else if err := checkAgentSpec(s, path+".spec"); err != nil {
					return err
				}
			}
		}
	}
	if refs, ok := obj["references"]; ok {
		list, ok := refs.([]any)
		if !ok {
			return errf("references", "must be an array")
		}
		for i, r := range list {
			path := fmt.Sprintf("references[%d]", i)
			m, ok := r.(map[string]any)
			if !ok {
				return errf(path, "must be an object")
			}
			if err := checkFields(m, path, "from", "to"); err != nil {
				return err
			}
		}
	}
	return nil
}

func checkAgentSpec(spec map[string]any, path string) error {
	err := checkFields(spec, path,
		"name", "handle", "agent_type", "cli_provider", "cli_model", "llm_provider", "llm_model", "llm_base_url",
		"system_prompt", "limits", "mcp_servers", "skills", "env_vars", "role_names")
	if err != nil {
		return err
	}
	if lim, ok := spec["limits"]; ok && lim != nil {
		m, ok := lim.(map[string]any)
		if !ok {
			return errf(path+".limits", "must be an object")
		}
		if err := checkFields(m, path+".limits", "parallelism", "max_iterations", "timeout_minutes"); err != nil {
			return err
		}
	}
	if servers, ok := spec["mcp_servers"]; ok {
		list, ok := servers.([]any)
		if !ok {
			return errf(path+".mcp_servers", "must be an array")
		}
		for i, s := range list {
			sp := fmt.Sprintf("%s.mcp_servers[%d]", path, i)
			m, ok := s.(map[string]any)
			if !ok {
				return errf(sp, "must be an object")
			}
			if err := checkFields(m, sp, "name", "type", "command", "args", "url", "env"); err != nil {
				return err
			}
			if err := checkEnvList(m["env"], sp+".env"); err != nil {
				return err
			}
		}
	}
	if skills, ok := spec["skills"]; ok {
		list, ok := skills.([]any)
		if !ok {
			return errf(path+".skills", "must be an array")
		}
		for i, s := range list {
			sp := fmt.Sprintf("%s.skills[%d]", path, i)
			m, ok := s.(map[string]any)
			if !ok {
				return errf(sp, "must be an object")
			}
			if err := checkFields(m, sp, "name", "content"); err != nil {
				return err
			}
		}
	}
	return checkEnvList(spec["env_vars"], path+".env_vars")
}

func checkAutomationSpec(spec map[string]any, path string) error {
	if err := checkFields(spec, path, "name", "description", "nodes", "edges"); err != nil {
		return err
	}
	if nodes, ok := spec["nodes"]; ok && nodes != nil {
		list, ok := nodes.([]any)
		if !ok {
			return errf(path+".nodes", "must be an array")
		}
		for i, item := range list {
			np := fmt.Sprintf("%s.nodes[%d]", path, i)
			m, ok := item.(map[string]any)
			if !ok {
				return errf(np, "must be an object")
			}
			if err := checkFields(m, np, "key", "kind", "type", "config", "pos_x", "pos_y"); err != nil {
				return err
			}
			if cfg, ok := m["config"]; ok && cfg != nil {
				obj, ok := cfg.(map[string]any)
				if !ok {
					return errf(np+".config", "must be an object")
				}
				if err := checkSensitiveJSON(obj, np+".config"); err != nil {
					return err
				}
			}
		}
	}
	if edges, ok := spec["edges"]; ok && edges != nil {
		list, ok := edges.([]any)
		if !ok {
			return errf(path+".edges", "must be an array")
		}
		for i, item := range list {
			ep := fmt.Sprintf("%s.edges[%d]", path, i)
			m, ok := item.(map[string]any)
			if !ok {
				return errf(ep, "must be an object")
			}
			if err := checkFields(m, ep, "from", "to", "source_handle"); err != nil {
				return err
			}
		}
	}
	return nil
}

// checkSensitiveJSON rejects a sensitive-looking key carrying a value inside
// arbitrary Automation node config, at any nesting depth.
func checkSensitiveJSON(v any, path string) error {
	switch x := v.(type) {
	case map[string]any:
		for k, val := range x {
			kp := path + "." + k
			if IsSensitiveName(k) && hasValue(val) {
				return errf(kp, "sensitive field must be empty or null")
			}
			if err := checkSensitiveJSON(val, kp); err != nil {
				return err
			}
		}
	case []any:
		for i, item := range x {
			if err := checkSensitiveJSON(item, fmt.Sprintf("%s[%d]", path, i)); err != nil {
				return err
			}
		}
	}
	return nil
}

// checkEnvList checks an optional array of {key, required} items.
func checkEnvList(v any, path string) error {
	if v == nil {
		return nil
	}
	list, ok := v.([]any)
	if !ok {
		return errf(path, "must be an array")
	}
	for i, item := range list {
		ip := fmt.Sprintf("%s[%d]", path, i)
		m, ok := item.(map[string]any)
		if !ok {
			return errf(ip, "must be an object")
		}
		if err := checkFields(m, ip, "key", "required"); err != nil {
			return err
		}
	}
	return nil
}

// checkFields rejects unknown field names and sensitive names carrying a
// value.
func checkFields(m map[string]any, path string, allowed ...string) error {
	set := make(map[string]struct{}, len(allowed))
	for _, a := range allowed {
		set[a] = struct{}{}
	}
	for k, v := range m {
		kp := k
		if path != "" {
			kp = path + "." + k
		}
		if _, ok := set[k]; !ok {
			return errf(kp, "unknown field")
		}
		if IsSensitiveName(k) && hasValue(v) {
			return errf(kp, "sensitive field must be empty or null")
		}
	}
	return nil
}

// hasValue reports whether a JSON value carries anything beyond null or "".
func hasValue(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case string:
		return x != ""
	default:
		return true
	}
}
