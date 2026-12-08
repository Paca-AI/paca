package agentsvc

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	agentdom "github.com/Paca-AI/api/internal/domain/agent"
	"github.com/Paca-AI/api/internal/events"
)

// retryFixture is a failed task_assigned conversation plus a mock repository
// that serves it and records what a retry creates and dispatches.
type retryFixture struct {
	projectID, agentID, memberID uuid.UUID
	orig                         *agentdom.AgentConversation
	repo                         *mockAgentRepo
	created                      *agentdom.AgentConversation
	savedTopic                   string
	savedPayload                 map[string]string
}

func newRetryFixture(t *testing.T) *retryFixture {
	t.Helper()
	f := &retryFixture{projectID: uuid.New(), agentID: uuid.New(), memberID: uuid.New()}
	taskID := uuid.New()
	origMember := uuid.New()
	reason := agentdom.InterruptReasonRunnerShutdown
	f.orig = &agentdom.AgentConversation{
		ID:                  uuid.New(),
		AgentID:             f.agentID,
		ProjectID:           f.projectID,
		TriggerType:         "task_assigned",
		TaskID:              &taskID,
		TriggeredByMemberID: &origMember,
		Audience:            agentdom.AudienceProjectShared,
		Status:              string(agentdom.ConversationStatusFailed),
		InterruptReason:     &reason,
	}
	f.repo = &mockAgentRepo{
		findConversationByID: func(_ context.Context, id uuid.UUID) (*agentdom.AgentConversation, error) {
			if id == f.orig.ID {
				return f.orig, nil
			}
			return nil, agentdom.ErrConversationNotFound
		},
		findAgentByID: func(_ context.Context, id uuid.UUID) (*agentdom.Agent, error) {
			return &agentdom.Agent{ID: id}, nil
		},
		findConversationTrigger: func(_ context.Context, id uuid.UUID) (string, map[string]string, bool, error) {
			require.Equal(t, f.orig.ID, id)
			return events.TopicAgentTaskAssigned, map[string]string{
				"conversation_id": f.orig.ID.String(),
				"project_id":      f.projectID.String(),
				"agent_id":        f.agentID.String(),
				"task_id":         taskID.String(),
				"trigger_type":    "task_assigned",
				"message":         "set the status to 'Done' when you finish",
				"actor_member_id": origMember.String(),
				"environment_id":  uuid.NewString(),
				"workdir":         "/old/workdir",
				"repo_plugin_ids": "com.paca.old",
			}, true, nil
		},
		createConversation: func(_ context.Context, c *agentdom.AgentConversation) error {
			f.created = c
			return nil
		},
		saveConversationTrigger: func(_ context.Context, id uuid.UUID, topic string, payload map[string]string) error {
			require.NotNil(t, f.created)
			require.Equal(t, f.created.ID, id, "the trigger must be stored on the new conversation")
			f.savedTopic, f.savedPayload = topic, payload
			return nil
		},
	}
	return f
}

func (f *retryFixture) retry() (*agentdom.AgentConversation, error) {
	svc := New(f.repo, &mockProjectRepo{}, nil, &mockPluginRepo{})
	return svc.RetryConversation(context.Background(), f.projectID, f.orig.ID, f.memberID)
}

func TestRetryConversation_ReplaysTheStoredTrigger(t *testing.T) {
	f := newRetryFixture(t)

	conv, err := f.retry()
	require.NoError(t, err)

	require.NotNil(t, conv.RetryOfConversationID)
	assert.Equal(t, f.orig.ID, *conv.RetryOfConversationID)
	assert.NotEqual(t, f.orig.ID, conv.ID)
	assert.Equal(t, "task_assigned", conv.TriggerType)
	assert.Equal(t, f.orig.TaskID, conv.TaskID)
	require.NotNil(t, conv.TriggeredByMemberID)
	assert.Equal(t, f.memberID, *conv.TriggeredByMemberID, "the member who asked for the retry triggered it")
	assert.Equal(t, string(agentdom.ConversationStatusQueued), conv.Status)

	assert.Equal(t, events.TopicAgentTaskAssigned, f.savedTopic)
	assert.Equal(t, conv.ID.String(), f.savedPayload["conversation_id"])
	assert.Equal(t, "set the status to 'Done' when you finish", f.savedPayload["message"], "the original instructions are kept")
	assert.Equal(t, f.orig.TriggeredByMemberID.String(), f.savedPayload["actor_member_id"])
	_, hasEnv := f.savedPayload["environment_id"]
	assert.False(t, hasEnv, "a stale environment must not be replayed; it is resolved again")
	_, hasWorkdir := f.savedPayload["workdir"]
	assert.False(t, hasWorkdir)
	assert.Equal(t, "", f.savedPayload["repo_plugin_ids"], "Git provider plugins are gathered again")
}

func TestRetryConversation_Stopped(t *testing.T) {
	f := newRetryFixture(t)
	f.orig.Status = string(agentdom.ConversationStatusStopped)

	_, err := f.retry()
	assert.NoError(t, err)
}

func TestRetryConversation_RejectsWhatCannotBeRetried(t *testing.T) {
	for _, status := range []agentdom.ConversationStatus{
		agentdom.ConversationStatusQueued,
		agentdom.ConversationStatusRunning,
		agentdom.ConversationStatusPaused,
		agentdom.ConversationStatusFinished,
	} {
		t.Run(string(status), func(t *testing.T) {
			f := newRetryFixture(t)
			f.orig.Status = string(status)
			_, err := f.retry()
			assert.ErrorIs(t, err, agentdom.ErrConversationNotRetryable)
			assert.Nil(t, f.created)
		})
	}

	t.Run("chat", func(t *testing.T) {
		f := newRetryFixture(t)
		f.orig.TriggerType = "chat_message"
		_, err := f.retry()
		assert.ErrorIs(t, err, agentdom.ErrConversationNotRetryable)
		assert.Nil(t, f.created)
	})
}

func TestRetryConversation_RetryAlreadyActive(t *testing.T) {
	f := newRetryFixture(t)
	f.repo.hasActiveRetry = func(_ context.Context, id uuid.UUID) (bool, error) {
		return id == f.orig.ID, nil
	}

	_, err := f.retry()
	assert.ErrorIs(t, err, agentdom.ErrConversationRetryInProgress)
	assert.Nil(t, f.created)
}

func TestRetryConversation_OtherProjectIsNotFound(t *testing.T) {
	f := newRetryFixture(t)
	f.orig.ProjectID = uuid.New()

	_, err := f.retry()
	assert.ErrorIs(t, err, agentdom.ErrConversationNotFound)
}

func TestRetryConversation_LegacyConversationWithoutStoredTrigger(t *testing.T) {
	noStoredTrigger := func(context.Context, uuid.UUID) (string, map[string]string, bool, error) {
		return "", nil, false, nil
	}

	t.Run("task_assigned is rebuilt from the row", func(t *testing.T) {
		f := newRetryFixture(t)
		f.repo.findConversationTrigger = noStoredTrigger
		_, err := f.retry()
		require.NoError(t, err)
		assert.Equal(t, events.TopicAgentTaskAssigned, f.savedTopic)
		assert.Equal(t, f.orig.TaskID.String(), f.savedPayload["task_id"])
	})

	t.Run("description_write is rebuilt from the row", func(t *testing.T) {
		f := newRetryFixture(t)
		f.orig.TriggerType = "description_write"
		f.repo.findConversationTrigger = noStoredTrigger
		_, err := f.retry()
		require.NoError(t, err)
		assert.Equal(t, events.TopicAgentDescriptionWrite, f.savedTopic)
		assert.Equal(t, descriptionWriteMessage, f.savedPayload["message"])
	})

	for _, triggerType := range []string{"comment_mention", "automation_message"} {
		t.Run(triggerType+" cannot be rebuilt", func(t *testing.T) {
			f := newRetryFixture(t)
			f.orig.TriggerType = triggerType
			f.repo.findConversationTrigger = noStoredTrigger
			_, err := f.retry()
			assert.ErrorIs(t, err, agentdom.ErrConversationNotRetryable)
			assert.Nil(t, f.created)
		})
	}
}

func TestTriggerDirectMessage_StoresItsTrigger(t *testing.T) {
	var savedTopic string
	var savedPayload map[string]string
	repo := &mockAgentRepo{
		saveConversationTrigger: func(_ context.Context, _ uuid.UUID, topic string, payload map[string]string) error {
			savedTopic, savedPayload = topic, payload
			return nil
		},
	}
	svc := New(repo, &mockProjectRepo{}, nil, &mockPluginRepo{})

	_, err := svc.TriggerDirectMessage(context.Background(), uuid.New(), uuid.New(), nil, "do the thing")
	require.NoError(t, err)
	assert.Equal(t, events.TopicAgentAutomationMessage, savedTopic)
	assert.Equal(t, "do the thing", savedPayload["message"], "an automation message must be kept so it can be retried")
}
