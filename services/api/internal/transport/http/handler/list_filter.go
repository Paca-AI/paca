package handler

import (
	"context"
	"net/http"

	"github.com/google/uuid"

	"github.com/Paca-AI/api/internal/platform/authz/iam"
	"github.com/Paca-AI/api/internal/transport/http/middleware"
)

// ListScoper is the part of *iam.Authorizer list endpoints use to learn which
// children of a project the caller may act on. Route gates only check the
// parent project, so a Deny on one agent (or an Allow limited to one sprint's
// tasks) must also constrain what the list returns.
type ListScoper interface {
	ListScope(ctx context.Context, p iam.Principal, action, projectID, kind string) (*iam.Node, error)
	// ListPlatformScope is ListScope for resources outside any project.
	ListPlatformScope(ctx context.Context, p iam.Principal, action, kind string) (*iam.Node, error)
	ListScopes(ctx context.Context, p iam.Principal, action string, projectIDs []string, kind string) (map[string]*iam.Node, error)
}

// ConversationListScoper is a ListScoper that can also scope conversations,
// which each reach an agent.
type ConversationListScoper interface {
	ListScoper
	ListScopeThrough(ctx context.Context, p iam.Principal, action, projectID, kind, through string, keys map[string]string) (*iam.Node, error)
}

// conversationAgentKeys names the conversation attribute holding each agent
// attribute a Deny on a conversation's agent may test.
var conversationAgentKeys = map[string]string{
	"resource.id":          "conversation.agent_id",
	"agent.environment_id": "agent.environment_id",
}

// conversationScopedContext is scopedContext for a project's conversations,
// which a Deny on their agent hides too.
func conversationScopedContext(r *http.Request, s ConversationListScoper, projectID uuid.UUID) (context.Context, error) {
	if s == nil {
		return r.Context(), nil
	}
	principal, err := middleware.IAMPrincipalFrom(r)
	if err != nil {
		return nil, err
	}
	n, err := s.ListScopeThrough(r.Context(), principal, string(iam.ActionConversationsRead), projectID.String(),
		"conversation", "agent", conversationAgentKeys)
	if err != nil {
		return nil, err
	}
	return iam.WithScope(r.Context(), "conversation", n), nil
}

// projectScopesContext returns r's context carrying one scope per project in
// projectIDs, resolved with one batched authorizer query. A nil scoper leaves
// the context unchanged. An authorizer error is returned so the request fails
// closed instead of listing everything.
func (h *TaskHandler) projectScopesContext(r *http.Request, projectIDs []uuid.UUID) (context.Context, error) {
	if h.listScoper == nil {
		return r.Context(), nil
	}
	principal, err := middleware.IAMPrincipalFrom(r)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(projectIDs))
	for _, pid := range projectIDs {
		ids = append(ids, pid.String())
	}
	byProject, err := h.listScoper.ListScopes(r.Context(), principal, string(iam.ActionTasksRead), ids, "task")
	if err != nil {
		return nil, err
	}
	return iam.WithProjectScopes(r.Context(), "task", byProject), nil
}

// scopedContext returns r's context carrying the caller's scope for kind, which
// the repository applies inside the list query: filtering happens in the
// database, before pagination, counts and sums, never on a fetched page. A nil
// scoper leaves the context unchanged. An authorizer error is returned so the
// request fails closed instead of listing everything.
func scopedContext(r *http.Request, s ListScoper, action iam.Action, projectID uuid.UUID, kind string) (context.Context, error) {
	if s == nil {
		return r.Context(), nil
	}
	principal, err := middleware.IAMPrincipalFrom(r)
	if err != nil {
		return nil, err
	}
	n, err := s.ListScope(r.Context(), principal, string(action), projectID.String(), kind)
	if err != nil {
		return nil, err
	}
	return iam.WithScope(r.Context(), kind, n), nil
}

// scopedRead is one list scope a request needs: what action allows, on what kind.
type scopedRead struct {
	action iam.Action
	kind   string
}

// scopedContexts is scopedContext for a query that shows entities of several
// kinds: it attaches one scope per read.
func scopedContexts(r *http.Request, s ListScoper, projectID uuid.UUID, reads ...scopedRead) (context.Context, error) {
	ctx := r.Context()
	for _, read := range reads {
		var err error
		if ctx, err = scopedContext(r.WithContext(ctx), s, read.action, projectID, read.kind); err != nil {
			return nil, err
		}
	}
	return ctx, nil
}

// platformScopedContext is scopedContext for a list of platform resources
// ("agent/<id>"), which belong to no project.
func platformScopedContext(r *http.Request, s ListScoper, action iam.Action, kind string) (context.Context, error) {
	if s == nil {
		return r.Context(), nil
	}
	principal, err := middleware.IAMPrincipalFrom(r)
	if err != nil {
		return nil, err
	}
	n, err := s.ListPlatformScope(r.Context(), principal, string(action), kind)
	if err != nil {
		return nil, err
	}
	return iam.WithScope(r.Context(), kind, n), nil
}
