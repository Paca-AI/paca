package agentsvc

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	agentdom "github.com/Paca-AI/api/internal/domain/agent"
)

func newHookService(repo *mockAgentRepo) *Service {
	return New(repo, &mockProjectRepo{}, nil, &mockPluginRepo{})
}

func TestAddHook_DefaultsAndTrim(t *testing.T) {
	agentID := uuid.New()
	var created *agentdom.AgentHook
	repo := &mockAgentRepo{
		findAgentByID: findAgentByIDReturning(agentdom.AgentTypeLLM),
		createHook: func(_ context.Context, h *agentdom.AgentHook) error {
			created = h
			return nil
		},
	}
	svc := newHookService(repo)
	position := 3

	got, err := svc.AddHook(context.Background(), agentID, agentdom.AddHookInput{
		Event:    " " + agentdom.HookEventToolCallBefore + " ",
		Matcher:  " developer__shell ",
		Command:  " exit 0 ",
		Position: &position,
	})

	require.NoError(t, err)
	require.NotNil(t, created)
	assert.Equal(t, created, got)
	assert.Equal(t, agentID, got.AgentID)
	assert.Equal(t, agentdom.HookEventToolCallBefore, got.Event)
	assert.Equal(t, "developer__shell", got.Matcher)
	assert.Equal(t, "exit 0", got.Command)
	assert.Equal(t, agentdom.DefaultHookTimeoutSeconds, got.TimeoutSeconds)
	assert.True(t, got.Blocking)
	assert.Equal(t, agentdom.HookOnErrorOpen, got.OnError)
	assert.True(t, got.Enabled)
	assert.Equal(t, 3, got.Position)
}

func TestAddHook_NonToolEventDefaultsNonBlocking(t *testing.T) {
	repo := &mockAgentRepo{
		findAgentByID: findAgentByIDReturning(agentdom.AgentTypeLLM),
		createHook:    func(context.Context, *agentdom.AgentHook) error { return nil },
	}
	svc := newHookService(repo)

	got, err := svc.AddHook(context.Background(), uuid.New(), agentdom.AddHookInput{
		Event:   agentdom.HookEventTurnEnd,
		Command: "notify",
	})
	require.NoError(t, err)
	assert.False(t, got.Blocking)
}

func TestAddHook_RejectsNonLLMAgents(t *testing.T) {
	for _, agentType := range []string{agentdom.AgentTypeACP, agentdom.AgentTypeProviderCLI} {
		t.Run(agentType, func(t *testing.T) {
			repo := &mockAgentRepo{
				findAgentByID: findAgentByIDReturning(agentType),
				createHook: func(context.Context, *agentdom.AgentHook) error {
					t.Fatal("createHook must not be called for non-llm agents")
					return nil
				},
			}
			svc := newHookService(repo)
			_, err := svc.AddHook(context.Background(), uuid.New(), agentdom.AddHookInput{
				Event:   agentdom.HookEventTurnStart,
				Command: "notify",
			})
			assert.ErrorIs(t, err, agentdom.ErrHookNotSupportedForAgentType)
		})
	}
}

func TestAddHook_InvalidInput(t *testing.T) {
	timeoutZero := 0
	blockingFalse, blockingTrue := false, true
	tests := []struct {
		name string
		in   agentdom.AddHookInput
		want error
	}{
		{name: "missing command", in: agentdom.AddHookInput{Event: agentdom.HookEventToolCallBefore}, want: agentdom.ErrHookCommandRequired},
		{name: "unknown event", in: agentdom.AddHookInput{Event: "tool.call", Command: "x"}, want: agentdom.ErrHookEventInvalid},
		{name: "timeout zero", in: agentdom.AddHookInput{Event: agentdom.HookEventToolCallBefore, Command: "x", TimeoutSeconds: &timeoutZero}, want: agentdom.ErrHookTimeoutInvalid},
		{name: "blocking false on tool hook", in: agentdom.AddHookInput{Event: agentdom.HookEventToolCallBefore, Command: "x", Blocking: &blockingFalse}, want: agentdom.ErrHookBlockingInvalid},
		{name: "blocking true on turn hook", in: agentdom.AddHookInput{Event: agentdom.HookEventTurnStart, Command: "x", Blocking: &blockingTrue}, want: agentdom.ErrHookBlockingInvalid},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := &mockAgentRepo{
				findAgentByID: findAgentByIDReturning(agentdom.AgentTypeLLM),
				createHook: func(context.Context, *agentdom.AgentHook) error {
					t.Fatal("createHook must not be called for invalid input")
					return nil
				},
			}
			svc := newHookService(repo)
			_, err := svc.AddHook(context.Background(), uuid.New(), tt.in)
			assert.ErrorIs(t, err, tt.want)
		})
	}
}

func TestUpdateHook_PatchesAndRetainsIdentity(t *testing.T) {
	agentID, hookID := uuid.New(), uuid.New()
	hook := &agentdom.AgentHook{
		ID: hookID, AgentID: agentID, Event: agentdom.HookEventToolCallBefore,
		Matcher: "shell", Command: "old", TimeoutSeconds: 5, Blocking: true,
		OnError: agentdom.HookOnErrorOpen, Enabled: true, Position: 1,
	}
	var saved *agentdom.AgentHook
	repo := &mockAgentRepo{
		findAgentByID: findAgentByIDReturning(agentdom.AgentTypeLLM),
		findHookByID: func(context.Context, uuid.UUID) (*agentdom.AgentHook, error) {
			return hook, nil
		},
		updateHook: func(_ context.Context, h *agentdom.AgentHook) error {
			saved = h
			return nil
		},
	}
	svc := newHookService(repo)
	command := " new "
	timeout := 30
	enabled := false
	position := 4

	got, err := svc.UpdateHook(context.Background(), agentID, hookID, agentdom.UpdateHookInput{
		Command:        &command,
		TimeoutSeconds: &timeout,
		Enabled:        &enabled,
		Position:       &position,
	})
	require.NoError(t, err)
	require.NotNil(t, saved)
	assert.Equal(t, got, saved)
	assert.Equal(t, "new", got.Command)
	assert.Equal(t, 30, got.TimeoutSeconds)
	assert.False(t, got.Enabled)
	assert.Equal(t, 4, got.Position)
}

func TestUpdateHook_EventChangeRecomputesBlocking(t *testing.T) {
	tests := []struct {
		name          string
		startEvent    string
		startBlocking bool
		newEvent      string
		wantBlocking  bool
	}{
		{name: "tool to turn", startEvent: agentdom.HookEventToolCallBefore, startBlocking: true, newEvent: agentdom.HookEventTurnEnd, wantBlocking: false},
		{name: "turn to tool", startEvent: agentdom.HookEventTurnEnd, startBlocking: false, newEvent: agentdom.HookEventToolCallBefore, wantBlocking: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			agentID, hookID := uuid.New(), uuid.New()
			hook := &agentdom.AgentHook{
				ID: hookID, AgentID: agentID, Event: tt.startEvent,
				Command: "exit 0", TimeoutSeconds: 10, Blocking: tt.startBlocking,
				OnError: agentdom.HookOnErrorOpen, Enabled: true,
			}
			repo := &mockAgentRepo{
				findAgentByID: findAgentByIDReturning(agentdom.AgentTypeLLM),
				findHookByID: func(context.Context, uuid.UUID) (*agentdom.AgentHook, error) {
					return hook, nil
				},
				updateHook: func(context.Context, *agentdom.AgentHook) error { return nil },
			}
			svc := newHookService(repo)
			event := tt.newEvent

			got, err := svc.UpdateHook(context.Background(), agentID, hookID, agentdom.UpdateHookInput{Event: &event})
			require.NoError(t, err)
			assert.Equal(t, tt.newEvent, got.Event)
			assert.Equal(t, tt.wantBlocking, got.Blocking)
		})
	}
}

func TestUpdateHook_OwnershipMismatch(t *testing.T) {
	hookID := uuid.New()
	hook := &agentdom.AgentHook{ID: hookID, AgentID: uuid.New(), Event: agentdom.HookEventToolCallBefore}
	repo := &mockAgentRepo{
		findHookByID: func(context.Context, uuid.UUID) (*agentdom.AgentHook, error) { return hook, nil },
		updateHook: func(context.Context, *agentdom.AgentHook) error {
			t.Fatal("updateHook must not be called for another agent's hook")
			return nil
		},
	}
	svc := newHookService(repo)

	_, err := svc.UpdateHook(context.Background(), uuid.New(), hookID, agentdom.UpdateHookInput{})
	assert.ErrorIs(t, err, agentdom.ErrHookNotFound)
}

func TestDeleteHook_OwnershipAndSuccess(t *testing.T) {
	agentID, hookID := uuid.New(), uuid.New()
	hook := &agentdom.AgentHook{ID: hookID, AgentID: agentID}
	deleted := false
	repo := &mockAgentRepo{
		findAgentByID: findAgentByIDReturning(agentdom.AgentTypeLLM),
		findHookByID: func(context.Context, uuid.UUID) (*agentdom.AgentHook, error) {
			return hook, nil
		},
		deleteHook: func(_ context.Context, id uuid.UUID) error {
			deleted = id == hookID
			return nil
		},
	}
	svc := newHookService(repo)

	require.NoError(t, svc.DeleteHook(context.Background(), agentID, hookID))
	assert.True(t, deleted)

	hook.AgentID = uuid.New()
	err := svc.DeleteHook(context.Background(), agentID, hookID)
	assert.True(t, errors.Is(err, agentdom.ErrHookNotFound))
}
