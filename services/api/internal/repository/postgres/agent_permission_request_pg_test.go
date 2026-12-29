package postgres

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	agentdom "github.com/Paca-AI/api/internal/domain/agent"
)

func TestFindPermissionRequest_PG(t *testing.T) {
	db := newIAMPGTestDB(t)
	f := newIAMFx(t, db)
	repo := NewAgentRepository(db)
	ctx := t.Context()

	project := f.project()
	agentID := f.agent(&project, false)
	now := time.Now()
	conv := &agentdom.AgentConversation{
		ID: uuid.New(), AgentID: agentID, ProjectID: project, TriggerType: "automation_message",
		Status: "running", CreatedAt: now, UpdatedAt: now,
	}
	if err := repo.CreateConversation(ctx, conv); err != nil {
		t.Fatal(err)
	}
	index := 0
	event := func(eventType, payload string) {
		t.Helper()
		pgExec(t, db, `INSERT INTO agent_conversation_events (id, conversation_id, event_type, event_source, event_index, payload)
			VALUES ($1, $2, $3, 'agent', $4, $5::jsonb)`, uuid.New(), conv.ID, eventType, index, payload)
		index++
	}
	event("permission_request", `{"requestId":"r-0","options":[{"optionId":"yes"}]}`)
	event("user_message", `{"content":{"type":"text","text":"go on"}}`) // the bridge had crashed
	event("permission_request", `{"requestId":"r-1","toolCall":{"title":"rm"},"options":[{"optionId":"yes","kind":"allow_once"},{"optionId":"no","kind":"reject_once"}]}`)
	event("permission_request", `{"requestId":"r-2","options":[{"optionId":"yes"}]}`)
	event("permission_resolved", `{"requestId":"r-2","outcome":"cancelled"}`)
	event("permission_request", `{"requestId":"r-3"}`)

	for id, want := range map[string]agentdom.PermissionRequest{
		"r-0": {OptionIDs: []string{"yes"}, Resolved: true},
		"r-1": {OptionIDs: []string{"yes", "no"}},
		"r-2": {OptionIDs: []string{"yes"}, Resolved: true},
		"r-3": {OptionIDs: []string{}},
	} {
		got, err := repo.FindPermissionRequest(ctx, conv.ID, id)
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		if !slices.Equal(got.OptionIDs, want.OptionIDs) || got.Resolved != want.Resolved {
			t.Errorf("%s = %+v, want %+v", id, *got, want)
		}
	}
	if _, err := repo.FindPermissionRequest(ctx, conv.ID, "r-4"); !errors.Is(err, agentdom.ErrPermissionRequestNotFound) {
		t.Errorf("unknown request: err = %v", err)
	}
	if _, err := repo.FindPermissionRequest(ctx, uuid.New(), "r-1"); !errors.Is(err, agentdom.ErrPermissionRequestNotFound) {
		t.Errorf("another conversation: err = %v", err)
	}
}

func TestACPAutoApprove_PG(t *testing.T) {
	db := newIAMPGTestDB(t)
	f := newIAMFx(t, db)
	repo := NewAgentRepository(db)
	project := f.project()

	// Rows from before the column keep the behaviour they had.
	agent, err := repo.FindAgentByID(t.Context(), f.agent(&project, false))
	if err != nil {
		t.Fatal(err)
	}
	if !agent.ACPAutoApprove {
		t.Error("an existing agent does not approve by itself any more")
	}
	for _, want := range []bool{false, true} {
		agent.ACPAutoApprove = want
		if err := repo.UpdateAgent(t.Context(), agent); err != nil {
			t.Fatal(err)
		}
		if agent, err = repo.FindAgentByID(t.Context(), agent.ID); err != nil {
			t.Fatal(err)
		}
		if agent.ACPAutoApprove != want {
			t.Errorf("read back %v, want %v", agent.ACPAutoApprove, want)
		}
	}
}
