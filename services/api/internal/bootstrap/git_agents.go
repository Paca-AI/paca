package bootstrap

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"

	agentdom "github.com/Paca-AI/api/internal/domain/agent"
	gitdom "github.com/Paca-AI/api/internal/domain/git"
	"github.com/Paca-AI/api/internal/events"
	"github.com/Paca-AI/api/internal/platform/messaging"
	gitsvc "github.com/Paca-AI/api/internal/service/git"
)

// gitAgentLookup tells the Git handler whether an agent id from a URL is one of
// that URL's project's agents: its own, or a global agent invited into it.
type gitAgentLookup struct {
	repo interface {
		FindAgentByID(ctx context.Context, id uuid.UUID) (*agentdom.Agent, error)
		FindVisibleAgentInProject(ctx context.Context, projectID, agentID uuid.UUID) (*agentdom.Agent, error)
		FindConversationByID(ctx context.Context, id uuid.UUID) (*agentdom.AgentConversation, error)
	}
}

// AgentName names an agent for the footer of what it posts; empty when unknown.
func (l gitAgentLookup) AgentName(ctx context.Context, agentID uuid.UUID) string {
	a, err := l.repo.FindAgentByID(ctx, agentID)
	if err != nil {
		return ""
	}
	return a.Name
}

// OwnsConversation reports whether the conversation is the agent's, in the project.
func (l gitAgentLookup) OwnsConversation(ctx context.Context, projectID, agentID, conversationID uuid.UUID) bool {
	c, err := l.repo.FindConversationByID(ctx, conversationID)
	return err == nil && c.AgentID == agentID && c.ProjectID == projectID
}

func (l gitAgentLookup) AgentInProject(ctx context.Context, projectID, agentID uuid.UUID) (string, bool, error) {
	a, err := l.repo.FindVisibleAgentInProject(ctx, projectID, agentID)
	if err != nil {
		if errors.Is(err, agentdom.ErrAgentNotFound) {
			return "", false, nil
		}
		return "", false, err
	}
	return a.Name, true, nil
}

// gitAgentDirectory tells the Git router which agents a project has and how
// their conversations are doing.
type gitAgentDirectory struct {
	repo interface {
		ListAllAgents(ctx context.Context, projectID uuid.UUID, scope agentdom.AgentScope) ([]*agentdom.Agent, error)
		FindConversationByID(ctx context.Context, id uuid.UUID) (*agentdom.AgentConversation, error)
	}
	failer interface {
		FailTimedOutConversation(ctx context.Context, id uuid.UUID, errorMessage, interruptReason string) (failed, wasRunning bool, err error)
	}
	publisher *messaging.Publisher
}

func (d gitAgentDirectory) ProjectAgents(ctx context.Context, projectID uuid.UUID) ([]gitsvc.AgentRef, error) {
	list, err := d.repo.ListAllAgents(ctx, projectID, "")
	if err != nil {
		return nil, err
	}
	out := make([]gitsvc.AgentRef, 0, len(list))
	for _, a := range list {
		out = append(out, gitsvc.AgentRef{ID: a.ID, Handle: a.Handle, Name: a.Name})
	}
	return out, nil
}

func (d gitAgentDirectory) ConversationStatus(ctx context.Context, id uuid.UUID) (string, error) {
	c, err := d.repo.FindConversationByID(ctx, id)
	if err != nil {
		if errors.Is(err, agentdom.ErrConversationNotFound) {
			return "", gitdom.ErrNotFound
		}
		return "", err
	}
	return c.Status, nil
}

// FailTimedOutConversation fails a stuck running/queued conversation, stops a
// live agent-runner turn if one was running, and publishes both realtime and
// durable terminal status so AgentQueueConsumer advances the queue. If the DB
// transition succeeded but publication failed, the next call sees the
// timeout-marked failed row and retries publication without re-failing it.
func (d gitAgentDirectory) FailTimedOutConversation(ctx context.Context, conversationID uuid.UUID, errorMessage string) (bool, error) {
	if d.failer == nil {
		return false, errors.New("git agent directory: conversation failer not configured")
	}
	conv, err := d.repo.FindConversationByID(ctx, conversationID)
	if err != nil {
		if errors.Is(err, agentdom.ErrConversationNotFound) {
			return false, nil
		}
		return false, err
	}
	if conversationFailedByTimeout(conv, errorMessage) {
		// Previous call committed the DB transition but could not publish its
		// stop/terminal events; retry them without touching the failed row.
		if err := d.publishTimedOutConversation(ctx, conv, true); err != nil {
			return false, err
		}
		return true, nil
	}
	if conv.Status != string(agentdom.ConversationStatusRunning) && conv.Status != string(agentdom.ConversationStatusQueued) {
		return false, nil
	}
	failed, wasRunning, err := d.failer.FailTimedOutConversation(ctx, conversationID, errorMessage, agentdom.InterruptReasonTimeout)
	if err != nil || !failed {
		return false, err
	}
	if err := d.publishTimedOutConversation(ctx, conv, wasRunning); err != nil {
		return false, err
	}
	return true, nil
}

func conversationFailedByTimeout(conv *agentdom.AgentConversation, errorMessage string) bool {
	return conv.Status == string(agentdom.ConversationStatusFailed) &&
		conv.InterruptReason != nil && *conv.InterruptReason == agentdom.InterruptReasonTimeout &&
		conv.ErrorMessage != nil && *conv.ErrorMessage == errorMessage
}

func (d gitAgentDirectory) publishTimedOutConversation(ctx context.Context, conv *agentdom.AgentConversation, sendStop bool) error {
	if d.publisher == nil {
		return nil
	}
	if sendStop {
		payload := map[string]any{
			"type":            events.TopicAgentStop,
			"conversation_id": conv.ID.String(),
		}
		if conv.ProjectID != uuid.Nil {
			payload["project_id"] = conv.ProjectID.String()
		}
		if err := d.publisher.AppendFlat(ctx, events.StreamAgentTriggers, payload); err != nil {
			return fmt.Errorf("git agent directory: publish stop for timed-out conversation %s: %w", conv.ID, err)
		}
	}
	if err := d.publisher.AppendFlat(ctx, events.StreamAgentConversationStatus, map[string]any{
		"conversation_id": conv.ID.String(),
		"status":          string(agentdom.ConversationStatusFailed),
	}); err != nil {
		return fmt.Errorf("git agent directory: publish terminal status for timed-out conversation %s: %w", conv.ID, err)
	}
	payload := map[string]any{"conversation_id": conv.ID.String()}
	if conv.ProjectID != uuid.Nil {
		payload["project_id"] = conv.ProjectID.String()
	}
	if conv.ActorAccountID != nil {
		payload["actor_account_id"] = conv.ActorAccountID.String()
	}
	events.PublishRealtime(ctx, d.publisher, events.Event{
		Topic:     events.TopicAgentConversationFailed,
		ProjectID: conv.ProjectID,
		Payload:   payload,
	})
	return nil
}

// gitRunStarter starts an agent conversation from a Git event. The event's
// prompt is the conversation's first message, exactly like an automation message.
type gitRunStarter struct {
	agents interface {
		TriggerDirectMessage(ctx context.Context, projectID, agentID uuid.UUID, triggeredByMemberID *uuid.UUID, message string) (*agentdom.AgentConversation, error)
	}
}

func (s gitRunStarter) StartRun(ctx context.Context, projectID, agentID uuid.UUID, message string) (uuid.UUID, error) {
	c, err := s.agents.TriggerDirectMessage(ctx, projectID, agentID, nil, message)
	if err != nil {
		return uuid.Nil, err
	}
	if c == nil {
		// The agent has the automation_message trigger switched off, so the
		// trigger no-opped. Signal it distinctly so the router records the
		// run as cancelled/ignored, not failed.
		return uuid.Nil, fmt.Errorf("agent %s: %w", agentID, gitdom.ErrTriggerDisabled)
	}
	return c.ID, nil
}

// gitAutomationEmitter queues Git events for the automation engine, on the
// stream plugin-emitted trigger events use.
type gitAutomationEmitter struct{ pub *messaging.Publisher }

func (e gitAutomationEmitter) EmitAutomationEvent(ctx context.Context, topic string, payload map[string]any) error {
	return e.pub.Append(ctx, events.StreamPluginTriggerEvents, topic, payload)
}
