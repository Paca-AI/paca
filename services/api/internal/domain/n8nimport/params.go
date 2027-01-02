package n8nimport

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// params reads the parameters of one node and remembers which ones were read.
// finish reports the rest, so a parameter the converter does not know blocks
// the import instead of being dropped. Messages name parameters, never values:
// a value may be a secret.
type params struct {
	node   *sourceNode
	values map[string]any
	path   string
	read   map[string]bool
	nested []*params
}

func newParams(n *sourceNode, values map[string]any, path string) *params {
	return &params{node: n, values: values, path: path, read: make(map[string]bool)}
}

func (p *params) take(key string) any {
	p.read[key] = true
	return p.values[key]
}

// text returns a fixed string. An n8n expression is reported, as is a value of
// another type.
func (p *params) text(key, fallback string) string {
	value := p.take(key)
	if value == nil {
		return fallback
	}
	s, ok := value.(string)
	if !ok {
		p.node.unsupported("parameter %q must be text", p.path+key)
		return fallback
	}
	if isExpression(s) {
		p.node.unsupported("parameter %q uses an expression", p.path+key)
		return fallback
	}
	return s
}

func (p *params) whole(key string, fallback int) int {
	value := p.take(key)
	if value == nil {
		return fallback
	}
	number, ok := toNumber(value)
	if !ok || number != float64(int(number)) {
		p.node.unsupported("parameter %q must be a whole number", p.path+key)
		return fallback
	}
	return int(number)
}

func (p *params) flag(key string) bool {
	value := p.take(key)
	on, ok := value.(bool)
	if !ok && !isBlank(value) {
		p.node.unsupported("parameter %q must be true or false", p.path+key)
	}
	return on
}

func (p *params) object(key string) *params {
	value := p.take(key)
	m, ok := value.(map[string]any)
	if !ok && !isBlank(value) {
		p.node.unsupported("parameter %q has an unexpected shape", p.path+key)
	}
	child := newParams(p.node, m, p.path+key+".")
	p.nested = append(p.nested, child)
	return child
}

func (p *params) objects(key string) []*params {
	value := p.take(key)
	list, ok := value.([]any)
	if !ok && !isBlank(value) {
		p.node.unsupported("parameter %q has an unexpected shape", p.path+key)
	}
	children := make([]*params, 0, len(list))
	for i, item := range list {
		path := fmt.Sprintf("%s%s[%d]", p.path, key, i)
		m, ok := item.(map[string]any)
		if !ok {
			p.node.unsupported("parameter %q has an unexpected shape", path)
			continue
		}
		child := newParams(p.node, m, path+".")
		p.nested = append(p.nested, child)
		children = append(children, child)
	}
	return children
}

// finish reports every parameter that has a value and was not read.
func (p *params) finish() {
	for _, key := range sortedKeys(p.values) {
		if !p.read[key] && !isBlank(p.values[key]) {
			p.node.unsupported("parameter %q is not supported", p.path+key)
		}
	}
	for _, child := range p.nested {
		child.finish()
	}
}

// isExpression reports whether n8n would evaluate the value: it marks those
// with a leading "=".
func isExpression(s string) bool {
	return strings.HasPrefix(s, "=")
}

// isBlank reports whether a value holds nothing, at any depth: n8n exports
// options that were opened and left alone as empty objects.
func isBlank(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case string:
		return x == ""
	case bool:
		return !x
	case []any:
		return !slices.ContainsFunc(x, func(item any) bool { return !isBlank(item) })
	case map[string]any:
		for _, item := range x {
			if !isBlank(item) {
				return false
			}
		}
		return true
	default:
		return false
	}
}

func toNumber(v any) (float64, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	f, err := n.Float64()
	return f, err == nil
}

func sortedKeys(m map[string]any) []string {
	return slices.Sorted(maps.Keys(m))
}
