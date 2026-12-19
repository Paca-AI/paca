package configbundle

import "fmt"

// Error is one validation failure, located by its JSON path inside the
// bundle ("resources[0].spec.limits.max_turns"; empty for the document
// itself).
type Error struct {
	Path string
	Msg  string
}

func (e *Error) Error() string {
	if e.Path == "" {
		return e.Msg
	}
	return e.Path + ": " + e.Msg
}

// Errors collects every failure of one bundle so a preview can show them
// all at once instead of stopping at the first.
type Errors []*Error

func (es Errors) Error() string {
	switch len(es) {
	case 0:
		return "no errors"
	case 1:
		return es[0].Error()
	default:
		return fmt.Sprintf("%s (and %d more)", es[0], len(es)-1)
	}
}

func errf(path, format string, args ...any) *Error {
	return &Error{Path: path, Msg: fmt.Sprintf(format, args...)}
}
