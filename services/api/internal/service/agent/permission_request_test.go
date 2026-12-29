package agentsvc

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	agentdom "github.com/Paca-AI/api/internal/domain/agent"
	"github.com/Paca-AI/api/internal/events"
	"github.com/Paca-AI/api/internal/platform/messaging"
)

// answerFixture is a service over one conversation with one permission request,
// "r-1", offering "allow" and "reject".
type answerFixture struct {
	svc     *Service
	conv    *agentdom.AgentConversation
	request agentdom.PermissionRequest
	client  *redis.Client
}

func newAnswerFixture(t *testing.T) *answerFixture {
	t.Helper()
	mr, err := miniredis.Run()
	require.NoError(t, err)
	t.Cleanup(mr.Close)
	f := &answerFixture{
		conv:    &agentdom.AgentConversation{ID: uuid.New(), Status: "running"},
		request: agentdom.PermissionRequest{OptionIDs: []string{"allow", "reject"}},
		client:  redis.NewClient(&redis.Options{Addr: mr.Addr()}),
	}
	t.Cleanup(func() { _ = f.client.Close() })
	repo := &mockAgentRepo{
		findConversationByID: func(context.Context, uuid.UUID) (*agentdom.AgentConversation, error) { return f.conv, nil },
		findPermissionRequest: func(_ context.Context, conversationID uuid.UUID, requestID string) (*agentdom.PermissionRequest, error) {
			if conversationID != f.conv.ID || requestID != "r-1" {
				return nil, agentdom.ErrPermissionRequestNotFound
			}
			return &f.request, nil
		},
	}
	publisher := messaging.NewPublisher(f.client, slog.New(slog.NewTextHandler(io.Discard, nil)))
	f.svc = New(repo, &mockProjectRepo{}, publisher, &mockPluginRepo{})
	return f
}

// sent returns what was handed to the agent-runner.
func (f *answerFixture) sent(t *testing.T) []map[string]any {
	t.Helper()
	entries, err := f.client.XRange(context.Background(), events.StreamAgentTriggers, "-", "+").Result()
	require.NoError(t, err)
	var out []map[string]any
	for _, e := range entries {
		out = append(out, e.Values)
	}
	return out
}

func TestAnswerPermissionRequest_SendsTheChoiceToTheAgent(t *testing.T) {
	f := newAnswerFixture(t)
	f.conv.ProjectID = uuid.New()
	member := uuid.New()

	require.NoError(t, f.svc.AnswerPermissionRequest(t.Context(), f.conv.ProjectID, f.conv.ID, member, "r-1", "reject"))
	assert.Equal(t, []map[string]any{{
		"type":            "agent.permission_answer",
		"conversation_id": f.conv.ID.String(),
		"project_id":      f.conv.ProjectID.String(),
		"request_id":      "r-1",
		"option_id":       "reject",
		"answered_by":     member.String(),
	}}, f.sent(t))
}

func TestAnswerGlobalPermissionRequest_OnlyForItsOwner(t *testing.T) {
	f := newAnswerFixture(t)
	owner := uuid.New()
	f.conv.ActorAccountID = &owner

	assert.ErrorIs(t, f.svc.AnswerGlobalPermissionRequest(t.Context(), f.conv.ID, uuid.New(), "r-1", "allow"), agentdom.ErrConversationNotFound)
	assert.Empty(t, f.sent(t))
	require.NoError(t, f.svc.AnswerGlobalPermissionRequest(t.Context(), f.conv.ID, owner, "r-1", "allow"))
	assert.Equal(t, []map[string]any{{
		"type": "agent.permission_answer", "conversation_id": f.conv.ID.String(), "request_id": "r-1", "option_id": "allow",
	}}, f.sent(t))
}

func TestAnswerPermissionRequest_RefusesWhatCannotBeAnswered(t *testing.T) {
	for name, tc := range map[string]struct {
		change          func(*answerFixture)
		request, option string
		want            error
	}{
		"unknown request":     {request: "r-2", option: "allow", want: agentdom.ErrPermissionRequestNotFound},
		"option not on offer": {request: "r-1", option: "allow_everything", want: agentdom.ErrPermissionOptionInvalid},
		"no option":           {request: "r-1", want: agentdom.ErrPermissionOptionInvalid},
		"answered before": {
			change:  func(f *answerFixture) { f.request.Resolved = true },
			request: "r-1", option: "allow", want: agentdom.ErrPermissionRequestClosed,
		},
		"the turn ended without closing it": {
			change:  func(f *answerFixture) { f.conv.Status = "failed" },
			request: "r-1", option: "allow", want: agentdom.ErrConversationNotRunning,
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newAnswerFixture(t)
			f.conv.ProjectID = uuid.New()
			if tc.change != nil {
				tc.change(f)
			}
			err := f.svc.AnswerPermissionRequest(t.Context(), f.conv.ProjectID, f.conv.ID, uuid.New(), tc.request, tc.option)
			assert.ErrorIs(t, err, tc.want)
			assert.Empty(t, f.sent(t))
		})
	}
}
