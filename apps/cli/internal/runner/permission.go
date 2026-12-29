package runner

import (
	"context"
	"crypto/rand"
	"encoding/json"

	"github.com/Paca-AI/paca/apps/cli/internal/acpclient"
)

const lostTurnMessage = "The local ACP bridge was restarted while the agent waited for this answer, so the " +
	"agent is no longer running. Send a message to continue."

// pendingPermission is a permission request of the agent that a person has not
// answered yet.
type pendingPermission struct {
	conversationID string
	projectID      string
	options        []acpclient.PermissionOption
	// answer receives the chosen option id, or "" when the request is
	// cancelled. Buffered, and sent to exactly once.
	answer chan string
}

// requestPermission reports req in the running turn's conversation and blocks
// until a person answers it or the turn ends. There is no time limit: the agent
// waits just as it would at the user's own terminal. It is the ACP client's
// PermissionHandler, so it runs on a goroutine of its own.
func (r *Runner) requestPermission(state *conversationState, req acpclient.PermissionRequest) string {
	state.mu.Lock()
	// No client: the session is still starting, so the agent has not been given
	// the turn's message and nobody could tell what the request is about.
	if state.client == nil || !state.turnRunning || state.turnFinalized || state.interruptedLocked() || len(req.Options) == 0 {
		state.mu.Unlock()
		return ""
	}
	id := rand.Text()
	p := &pendingPermission{
		conversationID: state.currentConversationID,
		projectID:      state.currentProjectID,
		options:        req.Options,
		answer:         make(chan string, 1),
	}
	if state.permissions == nil {
		state.permissions = make(map[string]*pendingPermission)
	}
	state.permissions[id] = p
	// Text the agent wrote before it asked belongs above the request.
	r.flushChunks(state, p.conversationID, p.projectID)
	payload, _ := json.Marshal(map[string]any{
		"requestId": id,
		"toolCall":  req.ToolCall,
		"options":   req.Options,
	})
	r.emitEvent(state, p.conversationID, p.projectID, "permission_request", "agent", payload)
	state.signalTurnOutputLocked()
	state.mu.Unlock()

	return <-p.answer
}

// AnswerPermission gives a waiting permission request the option a person
// chose. The first answer counts: anything later, unknown or not on offer is
// dropped.
func (r *Runner) AnswerPermission(msg map[string]any) {
	conversationID, _ := msg["conversation_id"].(string)
	requestID, _ := msg["request_id"].(string)
	optionID, _ := msg["option_id"].(string)
	answeredBy, _ := msg["answered_by"].(string)

	r.mu.Lock()
	state := r.conversations[r.convIndex[conversationID]]
	r.mu.Unlock()
	if state == nil {
		r.reportLostTurn(conversationID, "failed", lostTurnMessage)
		return
	}

	state.mu.Lock()
	defer state.mu.Unlock()
	p := state.permissions[requestID]
	if p == nil || p.conversationID != conversationID || !p.offers(optionID) {
		r.log.Warn("runner: dropping a permission answer that matches no waiting request",
			"conversation_id", conversationID, "request_id", requestID)
		return
	}
	r.resolvePermissionLocked(state, requestID, optionID, answeredBy)
}

// reportLostTurn ends a conversation that Paca believes is running here although
// this process never ran it: an earlier bridge process did, and while a
// permission request is open nothing else would ever move the conversation on.
func (r *Runner) reportLostTurn(conversationID, status, errorMessage string) {
	r.log.Warn("runner: the turn belongs to an earlier bridge process", "conversation_id", conversationID, "status", status)
	msg := map[string]any{"type": "turn_status", "conversation_id": conversationID, "status": status}
	if errorMessage != "" {
		msg["error_message"] = errorMessage
	}
	// Not inline: Send blocks while the bridge is offline.
	go func() {
		if err := r.send(context.Background(), msg); err != nil {
			r.log.Warn("runner: failed to report message", "type", "turn_status", "error", err)
		}
	}()
}

// Waiting implements bridge.Handler.
func (r *Runner) Waiting() []string {
	r.mu.Lock()
	states := make([]*conversationState, 0, len(r.conversations))
	for _, state := range r.conversations {
		states = append(states, state)
	}
	r.mu.Unlock()
	var ids []string
	for _, state := range states {
		state.mu.Lock()
		if len(state.permissions) > 0 {
			ids = append(ids, state.currentConversationID)
		}
		state.mu.Unlock()
	}
	return ids
}

func (p *pendingPermission) offers(optionID string) bool {
	for _, o := range p.options {
		if o.OptionID == optionID {
			return optionID != ""
		}
	}
	return false
}

// cancelPermissionsLocked closes every request still waiting, because the turn
// they belong to is over or is being stopped. ACP asks for exactly this answer
// after session/cancel. Caller holds state.mu.
func (r *Runner) cancelPermissionsLocked(state *conversationState) {
	for id := range state.permissions {
		r.resolvePermissionLocked(state, id, "", "")
	}
}

// resolvePermissionLocked records how a request ended and unblocks
// requestPermission. Caller holds state.mu.
func (r *Runner) resolvePermissionLocked(state *conversationState, requestID, optionID, answeredBy string) {
	p := state.permissions[requestID]
	delete(state.permissions, requestID)
	resolved := map[string]any{"requestId": requestID, "outcome": "cancelled"}
	if optionID != "" {
		resolved["outcome"] = "selected"
		resolved["optionId"] = optionID
		if answeredBy != "" {
			resolved["answeredBy"] = answeredBy
		}
	}
	payload, _ := json.Marshal(resolved)
	r.emitEvent(state, p.conversationID, p.projectID, "permission_resolved", "system", payload)
	p.answer <- optionID
}
