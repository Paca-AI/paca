package dto

import (
	"bytes"
	"encoding/json"

	"github.com/Paca-AI/api/internal/pkg/blocknote"
)

// ValidateBlockNoteContent checks that raw is either absent, JSON null, or a
// JSON array of BlockNote block objects whose types the web editor can render
// (see pkg/blocknote). Task descriptions and document content are stored as
// BlockNote documents and rendered client-side with block-array assumptions
// (e.g. `.map()` over the blocks); accepting anything else (a bare string, a
// single object, a block type the editor's schema does not know, ...) would
// store data the web app cannot render and crashes on. Activity/doc comment
// content goes through the same block-type check via IsCommentContentValid,
// which additionally allows the legacy {"text": "…"} shape, so this validator
// is still not the one comments use.
func ValidateBlockNoteContent(raw json.RawMessage) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return nil
	}
	return blocknote.Validate(json.RawMessage(trimmed))
}
