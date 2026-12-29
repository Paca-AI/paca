package agentdom

import "slices"

// PermissionRequest is a permission request of an acp agent, as the bridge
// reported it in the conversation's permission_request event.
type PermissionRequest struct {
	OptionIDs []string
	// Resolved is set once the request was answered or cancelled, or the turn
	// that made it is over.
	Resolved bool
}

// CheckAnswer reports why optionID cannot answer the request, or nil.
func (p *PermissionRequest) CheckAnswer(optionID string) error {
	if p.Resolved {
		return ErrPermissionRequestClosed
	}
	if !slices.Contains(p.OptionIDs, optionID) {
		return ErrPermissionOptionInvalid
	}
	return nil
}
