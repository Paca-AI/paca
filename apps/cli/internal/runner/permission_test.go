package runner

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Paca-AI/paca/apps/cli/internal/acpclient"
)

// startPermissionTurn runs a turn of the fake agent that asks for permission
// before it acts, and returns the reported request's payload.
func startPermissionTurn(t *testing.T, r *Runner, sent *capturedSends, provider string) map[string]any {
	t.Helper()
	if testing.Short() {
		t.Skip("spawns a real subprocess")
	}
	setFakeAgentEnv(t, "permission")
	r.mu.Lock()
	r.conversations["conv-1"] = &conversationState{
		key: "conv-1", chunks: newChunkBuffer(), acpProvider: provider, command: []string{os.Args[0]},
	}
	r.mu.Unlock()
	r.StartTurn(context.Background(), permissionTurn(false))
	return eventPayload(t, awaitEvent(t, sent, "permission_request"))
}

func permissionTurn(autoApprove any) map[string]any {
	msg := map[string]any{"conversation_id": "conv-1", "project_id": "proj-1", "message": "clean up"}
	if autoApprove != nil {
		msg["acp_auto_approve"] = autoApprove
	}
	return msg
}

// await returns the first message sent so far, or from now on, that matches.
// Unlike waitFor it can look back at one an earlier wait already read past.
func await(t *testing.T, sent *capturedSends, match func(map[string]any) bool) map[string]any {
	t.Helper()
	for deadline := time.Now().Add(testTimeout); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		for _, m := range sent.all() {
			if match(m) {
				return m
			}
		}
	}
	t.Fatalf("timed out waiting for a matching message; got %+v", sent.all())
	return nil
}

func awaitEvent(t *testing.T, sent *capturedSends, eventType string) map[string]any {
	t.Helper()
	return await(t, sent, func(m map[string]any) bool { return m["event_type"] == eventType })
}

func awaitStatus(t *testing.T, sent *capturedSends, status string) map[string]any {
	t.Helper()
	return await(t, sent, func(m map[string]any) bool { return m["status"] == status })
}

func eventPayload(t *testing.T, msg map[string]any) map[string]any {
	t.Helper()
	raw, ok := msg["payload"].(json.RawMessage)
	if !ok {
		t.Fatalf("payload is a %T", msg["payload"])
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func eventTypes(sent *capturedSends) []string {
	var types []string
	for _, m := range sent.all() {
		if m["type"] == "event" {
			types = append(types, m["event_type"].(string))
		}
	}
	return types
}

// agentHeard returns what the fake agent says it was answered.
func agentHeard(t *testing.T, sent *capturedSends) string {
	t.Helper()
	msg := await(t, sent, func(m map[string]any) bool {
		raw, _ := m["payload"].(json.RawMessage)
		return m["event_type"] == "agent_message_chunk" && strings.Contains(string(raw), "answer=")
	})
	_, heard, _ := strings.Cut(string(msg["payload"].(json.RawMessage)), "answer=")
	heard, _, _ = strings.Cut(heard, `"`)
	return heard
}

func TestPermissionRequestWaitsForAPersonsAnswer(t *testing.T) {
	r, sent := newTestRunner(t)
	request := startPermissionTurn(t, r, sent, "custom")

	if tool, _ := request["toolCall"].(map[string]any); tool["title"] != "rm -rf build" {
		t.Errorf("toolCall = %v, want the command the agent wants to run", request["toolCall"])
	}
	if options, _ := request["options"].([]any); len(options) != 2 {
		t.Errorf("options = %v, want both of the agent's options", request["options"])
	}
	// Answers that match no waiting request leave the agent waiting.
	id, _ := request["requestId"].(string)
	for _, wrong := range []map[string]any{
		{"conversation_id": "conv-1", "request_id": "other", "option_id": "yes"},
		{"conversation_id": "conv-1", "request_id": id, "option_id": "maybe"},
		{"conversation_id": "conv-1", "request_id": id, "option_id": ""},
	} {
		r.AnswerPermission(wrong)
	}
	time.Sleep(50 * time.Millisecond)
	if got := eventTypes(sent); got[len(got)-1] != "permission_request" {
		t.Fatalf("events = %v: the turn went on without an answer", got)
	}
	if got := r.Waiting(); !reflect.DeepEqual(got, []string{"conv-1"}) {
		t.Errorf("Waiting = %v, want conv-1", got)
	}

	r.AnswerPermission(map[string]any{
		"conversation_id": "conv-1", "request_id": id, "option_id": "no", "answered_by": "member-1",
	})
	// Only the first answer counts.
	r.AnswerPermission(map[string]any{"conversation_id": "conv-1", "request_id": id, "option_id": "yes"})
	awaitStatus(t, sent, "finished")

	if heard := agentHeard(t, sent); heard != "selected:no" {
		t.Errorf("the agent heard %q, want selected:no", heard)
	}
	if got := r.Waiting(); len(got) != 0 {
		t.Errorf("Waiting = %v after the answer", got)
	}
	want := []string{"user_message", "agent_message_chunk", "permission_request", "permission_resolved", "agent_message_chunk", "turn_end"}
	if got := eventTypes(sent); !reflect.DeepEqual(got, want) {
		t.Errorf("events = %v, want %v", got, want)
	}
	resolved := eventPayload(t, awaitEvent(t, sent, "permission_resolved"))
	if !reflect.DeepEqual(resolved, map[string]any{
		"requestId": id, "outcome": "selected", "optionId": "no", "answeredBy": "member-1",
	}) {
		t.Errorf("resolved = %v", resolved)
	}
}

func TestAnswerForATurnOfAnEarlierBridgeFailsTheConversation(t *testing.T) {
	r, sent := newTestRunner(t)
	r.AnswerPermission(map[string]any{"conversation_id": "conv-9", "request_id": "r", "option_id": "yes"})
	status := awaitStatus(t, sent, "failed")
	if message, _ := status["error_message"].(string); status["conversation_id"] != "conv-9" || !strings.Contains(message, "restarted") {
		t.Errorf("status = %v, want conv-9 failed because the bridge was restarted", status)
	}
}

// Under the default scope conversations on one task share a session, so an
// answer must also name the conversation the request was shown in.
func TestPermissionAnswerFromAnotherConversationOfTheSessionIsDropped(t *testing.T) {
	r, sent := newTestRunner(t)
	request := startPermissionTurn(t, r, sent, "custom")
	r.mu.Lock()
	r.convIndex["conv-2"] = r.convIndex["conv-1"]
	r.mu.Unlock()

	r.AnswerPermission(map[string]any{"conversation_id": "conv-2", "request_id": request["requestId"], "option_id": "yes"})
	time.Sleep(50 * time.Millisecond)
	if got := eventTypes(sent); got[len(got)-1] != "permission_request" {
		t.Fatalf("events = %v: another conversation answered", got)
	}
	r.AnswerPermission(map[string]any{"conversation_id": "conv-1", "request_id": request["requestId"], "option_id": "yes"})
	awaitStatus(t, sent, "finished")
}

// Paca pauses only a running conversation, so one that this process does not
// know was left running by an earlier one.
func TestPauseForATurnOfAnEarlierBridgeFinishesTheConversation(t *testing.T) {
	r, sent := newTestRunner(t)
	r.Interrupt("conv-9", true)
	if status := awaitStatus(t, sent, "finished"); status["conversation_id"] != "conv-9" {
		t.Errorf("status = %v, want conv-9 finished", status)
	}
	r.Interrupt("conv-8", false) // Paca has recorded a stop itself.
	time.Sleep(20 * time.Millisecond)
	if n := len(sent.all()); n != 1 {
		t.Errorf("sent %v, want only the pause's status", sent.all())
	}
}

func TestStoppingTheTurnCancelsItsPermissionRequest(t *testing.T) {
	for _, pause := range []bool{false, true} {
		r, sent := newTestRunner(t)
		request := startPermissionTurn(t, r, sent, "custom")

		r.Interrupt("conv-1", pause)
		if heard := agentHeard(t, sent); heard != "cancelled:" {
			t.Errorf("pause=%v: the agent heard %q, want cancelled", pause, heard)
		}
		resolved := eventPayload(t, awaitEvent(t, sent, "permission_resolved"))
		if resolved["outcome"] != "cancelled" || resolved["requestId"] != request["requestId"] {
			t.Errorf("pause=%v: resolved = %v", pause, resolved)
		}
		// Too late: there is nothing left to answer.
		r.AnswerPermission(map[string]any{
			"conversation_id": "conv-1", "request_id": request["requestId"], "option_id": "yes",
		})
		awaitEvent(t, sent, "turn_end")
		closeConversationClients(t, r)
	}
}

func TestAgentThatDiesWhileAskingClosesItsRequest(t *testing.T) {
	r, sent := newTestRunner(t)
	startPermissionTurn(t, r, sent, "custom")

	r.mu.Lock()
	state := r.conversations["conv-1"]
	r.mu.Unlock()
	state.mu.Lock()
	client := state.client
	state.mu.Unlock()
	_ = client.Close()

	resolved := eventPayload(t, awaitEvent(t, sent, "permission_resolved"))
	if resolved["outcome"] != "cancelled" {
		t.Errorf("resolved = %v, want cancelled", resolved)
	}
}

// Nothing would close such a request if the session then failed to start.
func TestPermissionRequestWhileTheSessionStartsIsCancelled(t *testing.T) {
	r, sent := newTestRunner(t)
	state := &conversationState{chunks: newChunkBuffer(), turnRunning: true, currentConversationID: "conv-1"}
	got := r.requestPermission(state, acpclient.PermissionRequest{Options: []acpclient.PermissionOption{{OptionID: "yes"}}})
	if got != "" || len(state.permissions) != 0 || len(sent.all()) != 0 {
		t.Errorf("answer = %q, open = %v, events = %v; want a silent cancel", got, state.permissions, sent.all())
	}
}

func TestPermissionRequestOutsideATurnIsCancelled(t *testing.T) {
	r, sent := newTestRunner(t)
	state := &conversationState{chunks: newChunkBuffer()}
	got := r.requestPermission(state, acpclient.PermissionRequest{Options: []acpclient.PermissionOption{{OptionID: "yes"}}})
	if got != "" || len(sent.all()) != 0 {
		t.Errorf("answer = %q, events = %v; want a silent cancel", got, sent.all())
	}
}

// With auto-approve on, or with a server that predates the setting, nobody is
// asked.
func TestAutoApproveAnswersByItself(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real subprocess")
	}
	for name, setting := range map[string]any{"on": true, "older server": nil} {
		t.Run(name, func(t *testing.T) {
			setFakeAgentEnv(t, "permission")
			r, sent := newTestRunner(t)
			r.mu.Lock()
			r.conversations["conv-1"] = &conversationState{
				key: "conv-1", chunks: newChunkBuffer(), acpProvider: "custom", command: []string{os.Args[0]},
			}
			r.mu.Unlock()
			r.StartTurn(context.Background(), permissionTurn(setting))
			awaitStatus(t, sent, "finished")
			if heard := agentHeard(t, sent); heard != "selected:yes" {
				t.Errorf("the agent heard %q, want selected:yes", heard)
			}
			for _, eventType := range eventTypes(sent) {
				if strings.HasPrefix(eventType, "permission_") {
					t.Errorf("reported %s although nobody has to answer", eventType)
				}
			}
		})
	}
}

// Codex restores a session in the mode it was last in. A session that ran with
// auto-approve on must not go on acting unasked once it is off.
func TestTurningAutoApproveOffRestartsTheSessionInAnAskingMode(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real subprocess")
	}
	log := filepath.Join(t.TempDir(), "calls")
	t.Setenv("PACA_FAKE_AGENT_LOG", log)
	t.Setenv("PACA_FAKE_AGENT_CURRENT_MODE", "agent-full-access")
	setFakeAgentEnv(t, "permission")
	r, sent := newTestRunner(t)
	r.mu.Lock()
	r.conversations["conv-1"] = &conversationState{
		key: "conv-1", chunks: newChunkBuffer(), acpProvider: "codex", command: []string{os.Args[0]},
	}
	r.mu.Unlock()
	r.StartTurn(context.Background(), permissionTurn(true))
	awaitStatus(t, sent, "finished")
	r.mu.Lock()
	state := r.conversations["conv-1"]
	r.mu.Unlock()
	waitForTurnEnd(t, state)

	r.StartTurn(context.Background(), permissionTurn(false))
	request := eventPayload(t, awaitEvent(t, sent, "permission_request"))
	r.AnswerPermission(map[string]any{
		"conversation_id": "conv-1", "request_id": request["requestId"], "option_id": "yes",
	})
	waitForTurnEnd(t, state)

	calls, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	want := "session/new\nmode:agent-full-access\nsession/load\nmode:read-only\n"
	if string(calls) != want {
		t.Errorf("calls =\n%swant\n%s", calls, want)
	}
}

// Codex's default edits files and runs commands in the workspace unasked, so
// that a new session never was in the bypass mode is not enough.
func TestAskingStartsWithTheFirstSession(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real subprocess")
	}
	log := filepath.Join(t.TempDir(), "calls")
	t.Setenv("PACA_FAKE_AGENT_LOG", log)
	t.Setenv("PACA_FAKE_AGENT_CURRENT_MODE", "agent")
	r, sent := newTestRunner(t)
	startPermissionTurn(t, r, sent, "codex")
	calls, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	if want := "session/new\nmode:read-only\n"; string(calls) != want {
		t.Errorf("calls =\n%swant\n%s", calls, want)
	}
}

func TestTurnFailsWhenTheAgentMayKeepItsBypassMode(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a real subprocess")
	}
	for _, mode := range []string{"agent-full-access", ""} { // "" = it does not say
		t.Run(mode, func(t *testing.T) { testTurnFailsInMode(t, mode) })
	}
}

func testTurnFailsInMode(t *testing.T, mode string) {
	t.Setenv("PACA_FAKE_AGENT_CURRENT_MODE", mode)
	t.Setenv("PACA_FAKE_AGENT_SET_MODE_FAILS", "1")
	setFakeAgentEnv(t, "permission")
	r, sent := newTestRunner(t)
	r.mu.Lock()
	r.conversations["conv-1"] = &conversationState{
		key: "conv-1", chunks: newChunkBuffer(), acpProvider: "codex", command: []string{os.Args[0]},
	}
	r.mu.Unlock()
	r.StartTurn(context.Background(), permissionTurn(false))
	status := awaitStatus(t, sent, "failed")
	if message, _ := status["error_message"].(string); !strings.Contains(message, "auto-approve is off") {
		t.Errorf("error_message = %q, want the reason", message)
	}
	if got := eventTypes(sent); len(got) != 0 {
		t.Errorf("events = %v: the agent ran anyway", got)
	}
}
