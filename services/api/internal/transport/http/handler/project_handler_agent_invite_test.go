package handler_test

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"github.com/google/uuid"

	projectdom "github.com/Paca-AI/api/internal/domain/project"
)

func TestAddMember_AgentHandleConflictReturns409(t *testing.T) {
	projID := uuid.New()
	agentID := uuid.New()
	r := newProjectRouter(&mockProjectSvc{
		addMember: func(_ context.Context, _ uuid.UUID, in projectdom.AddMemberInput) (*projectdom.ProjectMember, error) {
			if in.AgentID == nil || *in.AgentID != agentID {
				t.Fatalf("expected agent id %s, got %v", agentID, in.AgentID)
			}
			return nil, projectdom.ErrAgentHandleConflict
		},
	})

	w := do(t, r, http.MethodPost, fmt.Sprintf("/projects/%s/members", projID),
		jsonBody(t, map[string]any{"agent_id": agentID, "role_ids": []uuid.UUID{uuid.New()}}))
	if w.Code != http.StatusConflict {
		t.Fatalf("expected 409, got %d: %s", w.Code, w.Body.String())
	}
	if code := errorCode(t, w); code != "PROJECT_AGENT_HANDLE_CONFLICT" {
		t.Fatalf("unexpected error_code: %s", code)
	}
}

func TestAddMember_AgentNotInvitableReturns409(t *testing.T) {
	projID := uuid.New()
	r := newProjectRouter(&mockProjectSvc{
		addMember: func(_ context.Context, _ uuid.UUID, in projectdom.AddMemberInput) (*projectdom.ProjectMember, error) {
			if in.AgentID == nil {
				t.Fatal("expected agent_id in request")
			}
			return nil, projectdom.ErrAgentNotInvitable
		},
	})

	w := do(t, r, http.MethodPost, fmt.Sprintf("/projects/%s/members", projID),
		jsonBody(t, map[string]any{"agent_id": uuid.New(), "role_ids": []uuid.UUID{uuid.New()}}))
	if w.Code != http.StatusConflict {
		t.Fatalf("expected 409, got %d: %s", w.Code, w.Body.String())
	}
	if code := errorCode(t, w); code != "PROJECT_AGENT_NOT_INVITABLE" {
		t.Fatalf("unexpected error_code: %s", code)
	}
}
