package blocknote_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Paca-AI/api/internal/pkg/blocknote"
)

func TestValidate(t *testing.T) {
	valid := []string{
		`[]`,
		`[{"type":"paragraph","content":[{"type":"text","text":"hi","styles":{}}],"children":[]}]`,
		`[{"type":"heading","props":{"level":2}}]`,
		`[{"type":"bulletListItem","content":[],"children":[{"type":"numberedListItem"}]}]`,
		`[{"type":"mermaid","props":{"code":"graph TD"}}]`,
		`[{"type":"annotationCard","props":{}}]`,
		`[{"type":"table","content":{"type":"tableContent","rows":[]}}]`,
	}
	for _, raw := range valid {
		if err := blocknote.Validate(json.RawMessage(raw)); err != nil {
			t.Errorf("expected %s to be accepted, got %v", raw, err)
		}
	}
}

func TestValidate_RejectsUnknownType(t *testing.T) {
	// An HTML tag name instead of a block type: the exact data that crashed
	// the task view with `t.nodes[e.type].isInGroup` being undefined.
	err := blocknote.Validate(json.RawMessage(`[{"type":"p","content":[{"type":"text","text":"hi"}]}]`))
	if err == nil {
		t.Fatal("expected an unknown block type to be rejected")
	}
	if !strings.Contains(err.Error(), `"p"`) || !strings.Contains(err.Error(), "index 0") {
		t.Errorf("error must name the block index and type, got %q", err)
	}
}

func TestValidate_RejectsUnknownNestedChildType(t *testing.T) {
	raw := `[{"type":"paragraph","children":[{"type":"p"}]}]`
	err := blocknote.Validate(json.RawMessage(raw))
	if err == nil {
		t.Fatal("expected an unknown nested block type to be rejected")
	}
	if !strings.Contains(err.Error(), "0.children.0") {
		t.Errorf("error must point at the nested block, got %q", err)
	}
}

func TestValidate_RejectsMissingType(t *testing.T) {
	if err := blocknote.Validate(json.RawMessage(`[{"content":[]}]`)); err == nil {
		t.Fatal("expected a block without a type field to be rejected")
	}
}
