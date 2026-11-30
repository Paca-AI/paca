// Package blocknote provides validation for BlockNote block arrays, the shape
// task descriptions, document content and comments are stored in.
package blocknote

import (
	"encoding/json"
	"fmt"
)

// Types are the block types the web editor can render: BlockNote's
// defaultBlockSpecs plus the custom blocks registered in
// apps/web/src/components/shared/blocknote-schema.tsx. The editor resolves a
// block type against its schema while rendering and throws on a miss, which
// takes the whole task or document view down, so a write carrying any other
// type is rejected instead of stored.
//
// shortcut: a BlockNote upgrade or a new custom block must extend this list,
// otherwise the API rejects content the editor produces; the web schema file
// is the source of truth to diff against.
var Types = map[string]struct{}{
	"paragraph":        {},
	"heading":          {},
	"bulletListItem":   {},
	"numberedListItem": {},
	"checkListItem":    {},
	"toggleListItem":   {},
	"quote":            {},
	"divider":          {},
	"codeBlock":        {},
	"table":            {},
	"image":            {},
	"video":            {},
	"audio":            {},
	"file":             {},
	"mermaid":          {},
	"annotationCard":   {},
}

// Validate reports the first block, nested children included, whose type the
// web editor cannot render. raw must already be a JSON array of block objects;
// the surrounding shape (string, single object, null) is the caller's check.
func Validate(raw json.RawMessage) error {
	var blocks []json.RawMessage
	if err := json.Unmarshal(raw, &blocks); err != nil {
		return fmt.Errorf("content must be a BlockNote document (a JSON array of blocks)")
	}
	return validateBlocks(blocks, "")
}

func validateBlocks(blocks []json.RawMessage, path string) error {
	for i, raw := range blocks {
		var block struct {
			Type     string            `json:"type"`
			Children []json.RawMessage `json:"children"`
		}
		if err := json.Unmarshal(raw, &block); err != nil {
			return fmt.Errorf("content block at index %s%d is not an object", path, i)
		}
		if block.Type == "" {
			return fmt.Errorf("content block at index %s%d is missing a \"type\" field", path, i)
		}
		if _, ok := Types[block.Type]; !ok {
			return fmt.Errorf("content block at index %s%d has unsupported type %q", path, i, block.Type)
		}
		if err := validateBlocks(block.Children, fmt.Sprintf("%s%d.children.", path, i)); err != nil {
			return err
		}
	}
	return nil
}
