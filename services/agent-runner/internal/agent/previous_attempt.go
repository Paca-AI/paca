package agent

// PreviousAttempt is what the database holds about the run a retry re-runs
// (agent_conversations.retry_of_conversation_id).
type PreviousAttempt struct {
	// InterruptReason is one of the Interrupt* values, or empty.
	InterruptReason string
	// ChangeRequests covers the whole retry chain, not just the direct
	// predecessor, so a third attempt still sees what the first one opened.
	ChangeRequests []PreviousChangeRequest
	// Narrative is the end of the predecessor's reply text.
	Narrative string
	// ToolNames are the predecessor's most recent tool calls, oldest first,
	// without arguments.
	ToolNames []string
}

// PreviousChangeRequest is a change request an earlier attempt opened through
// Paca's own tools, with its state as last stored from webhooks.
type PreviousChangeRequest struct {
	Repository string `db:"full_path"`
	Number     string `db:"number"`
	State      string `db:"state"`
	HeadRef    string `db:"head_ref"`
}
