package middleware

import (
	"strconv"
	"strings"

	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/google/uuid"

	"github.com/Paca-AI/api/internal/apierr"
	agentdom "github.com/Paca-AI/api/internal/domain/agent"
	taskdom "github.com/Paca-AI/api/internal/domain/task"
	"github.com/Paca-AI/api/internal/platform/authz/iam"
)

// maxPeekBody bounds how much of a request body a resolver reads to find the
// environment a chat will use.
const maxPeekBody = 1 << 20

// AgentEnvironmentLookup returns an agent's default environment, scoped to
// the project: agentdom.ErrAgentNotFound when the agent is not visible in it,
// nil when it has no default.
type AgentEnvironmentLookup interface {
	DefaultEnvironmentID(ctx context.Context, projectID, agentID uuid.UUID) (*uuid.UUID, error)
}

// SessionEnvironmentLookup returns the environment a chat session runs in
// (that of its latest conversation), scoped to the project and agent:
// agentdom.ErrChatSessionNotFound when the session is not that agent's in
// that project, nil when it has no environment.
type SessionEnvironmentLookup interface {
	SessionEnvironmentID(ctx context.Context, projectID, agentID, sessionID uuid.UUID) (*uuid.UUID, error)
}

// ChatEnvironmentResource names the environment a new chat will use:
// "project/<P>/environment/<E>" with E the request body's environment_id or,
// when the body names none, the default environment of the agent in the URL.
// With no environment at all it returns ErrNoResource.
//
// The body is read (bounded) and restored for the handler. It is decoded the
// way the handler decodes it — first JSON value only, same field type — so
// the two can never disagree on which environment was named. Syntactically
// invalid JSON is left to the handler's 400 (no environment is guessed); a
// body environment_id that is not a UUID is a 400 here.
func ChatEnvironmentResource(lookup AgentEnvironmentLookup, projectParam, agentParam string) ResourceResolver {
	return func(r *http.Request) (string, error) {
		projectID, err := urlUUID(r, projectParam, "project")
		if err != nil {
			return "", err
		}
		agentID, err := urlUUID(r, agentParam, "agent")
		if err != nil {
			return "", err
		}
		envID, err := bodyEnvironmentID(r)
		if err != nil {
			return "", err
		}
		if envID == nil {
			if lookup == nil {
				return "", apierr.New(apierr.CodeInternalError, "authorization not configured")
			}
			envID, err = lookup.DefaultEnvironmentID(r.Context(), uuid.MustParse(projectID), uuid.MustParse(agentID))
			if err != nil {
				return "", err
			}
		}
		if envID == nil {
			return "", ErrNoResource
		}
		return "project/" + projectID + "/environment/" + envID.String(), nil
	}
}

// bodyEnvironmentID peeks the body's environment_id and restores the body.
func bodyEnvironmentID(r *http.Request) (*uuid.UUID, error) {
	if r.Body == nil || r.Body == http.NoBody {
		return nil, nil
	}
	buf, err := io.ReadAll(io.LimitReader(r.Body, maxPeekBody+1))
	_ = r.Body.Close()
	if err != nil {
		return nil, apierr.New(apierr.CodeBadRequest, "could not read request body")
	}
	if len(buf) > maxPeekBody {
		return nil, apierr.New(apierr.CodeBadRequest, "request body too large")
	}
	r.Body = io.NopCloser(bytes.NewReader(buf))

	var req struct {
		EnvironmentID *uuid.UUID `json:"environment_id"`
	}
	err = json.NewDecoder(bytes.NewReader(buf)).Decode(&req)
	var syntax *json.SyntaxError
	switch {
	case err == nil:
		return req.EnvironmentID, nil
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF), errors.As(err, &syntax):
		return nil, nil // not JSON the handler can use either: its 400
	default:
		return nil, apierr.New(apierr.CodeBadRequest, "invalid environment_id")
	}
}

// SessionEnvironmentResource names the environment of the chat session in
// the URL: "project/<P>/environment/<E>", or ErrNoResource when the session
// has none. The lookup is scoped by the project, agent and session ids from
// the URL (not found -> the lookup's not-found error, a 404).
func SessionEnvironmentResource(lookup SessionEnvironmentLookup, projectParam, agentParam, sessionParam string) ResourceResolver {
	return func(r *http.Request) (string, error) {
		projectID, err := urlUUID(r, projectParam, "project")
		if err != nil {
			return "", err
		}
		agentID, err := urlUUID(r, agentParam, "agent")
		if err != nil {
			return "", err
		}
		sessionID, err := urlUUID(r, sessionParam, "session")
		if err != nil {
			return "", err
		}
		if lookup == nil {
			return "", apierr.New(apierr.CodeInternalError, "authorization not configured")
		}
		envID, err := lookup.SessionEnvironmentID(r.Context(), uuid.MustParse(projectID), uuid.MustParse(agentID), uuid.MustParse(sessionID))
		if err != nil {
			return "", err
		}
		if envID == nil {
			return "", ErrNoResource
		}
		return "project/" + projectID + "/environment/" + envID.String(), nil
	}
}

// TaskNumberLookup finds the task a project-scoped task number or global key names.
type TaskNumberLookup interface {
	FindTaskByNumber(ctx context.Context, projectID uuid.UUID, taskNumber int64) (*taskdom.Task, error)
	FindTaskByKey(ctx context.Context, prefix string, taskNumber int64) (*taskdom.Task, error)
}

// TaskByNumberResource names the task in the URL by its project-scoped number:
// "project/<P>/task/<T>". A number that names no task, or one that is not a
// number, falls back to the project itself ("project/<P>"), so the caller still
// needs project-level access before the handler answers 404/400 and nothing is
// revealed to someone without it.
func TaskByNumberResource(lookup TaskNumberLookup, projectParam, numberParam string) ResourceResolver {
	return func(r *http.Request) (string, error) {
		projectID, err := urlUUID(r, projectParam, "project")
		if err != nil {
			return "", err
		}
		n, err := strconv.ParseInt(chi.URLParam(r, numberParam), 10, 64)
		if err != nil || n < 1 {
			return "project/" + projectID, nil
		}
		if lookup == nil {
			return "", apierr.New(apierr.CodeInternalError, "authorization not configured")
		}
		t, err := lookup.FindTaskByNumber(r.Context(), uuid.MustParse(projectID), n)
		if errors.Is(err, taskdom.ErrTaskNotFound) {
			return "project/" + projectID, nil
		}
		if err != nil {
			return "", err
		}
		return "project/" + projectID + "/task/" + t.ID.String(), nil
	}
}

// TaskByKeyResource names the task in the URL by its global key (e.g. "PRJ-1"):
// "project/<P>/task/<T>". A key that is invalid or names no task resolves to
// a resource no policy names ("task-key/<raw>"), so the caller is refused
// unless they hold wildcard access. The endpoint's contract is therefore
// "403 for any key you cannot resolve": a mistyped key and a key to a task you
// may not read are indistinguishable (no existence oracle), and the handler's
// 400/404 answers are reachable only by wildcard-grant holders.
func TaskByKeyResource(lookup TaskNumberLookup, keyParam string) ResourceResolver {
	return func(r *http.Request) (string, error) {
		raw := chi.URLParam(r, keyParam)
		prefix, number, ok := taskdom.ParseTaskKey(raw)
		if !ok {
			return "task-key/" + raw, nil
		}
		if lookup == nil {
			return "", apierr.New(apierr.CodeInternalError, "authorization not configured")
		}
		t, err := lookup.FindTaskByKey(r.Context(), prefix, number)
		if errors.Is(err, taskdom.ErrTaskNotFound) {
			return "task-key/" + raw, nil
		}
		if err != nil {
			return "", err
		}
		return "project/" + t.ProjectID.String() + "/task/" + t.ID.String(), nil
	}
}

// missingChatResource is what an id that names no conversation or global chat
// session resolves to: every global agent ("agent/*"), as on the collection
// routes. Whoever may chat with global agents passes the gate and gets the
// service's 404, like for a deleted chat or someone else's; everyone else gets
// the gate's 403. Safe only while each handler behind these resolvers looks the
// id up before it does anything.
var missingChatResource = iam.PlatformRootFor(string(iam.ActionConversationsRead))

// ConversationLookup finds a conversation by id.
type ConversationLookup interface {
	FindConversationByID(ctx context.Context, id uuid.UUID) (*agentdom.AgentConversation, error)
}

// ConversationResource names the conversation in the URL from where it lives,
// for routes that address one by id alone (no project in the URL, as on the
// agent API and the global chat routes): "project/<P>/conversation/<C>" for a
// project conversation, or the owning agent's platform resource "agent/<A>"
// for a global chat. A conversation that does not exist resolves to
// missingChatResource.
func ConversationResource(lookup ConversationLookup, idParam string) ResourceResolver {
	return func(r *http.Request) (string, error) {
		id, err := urlUUID(r, idParam, "conversation")
		if err != nil {
			return "", err
		}
		if lookup == nil {
			return "", apierr.New(apierr.CodeInternalError, "authorization not configured")
		}
		c, err := lookup.FindConversationByID(r.Context(), uuid.MustParse(id))
		if errors.Is(err, agentdom.ErrConversationNotFound) {
			return missingChatResource, nil
		}
		if err != nil {
			return "", err
		}
		if c.ProjectID == uuid.Nil {
			return "agent/" + c.AgentID.String(), nil
		}
		return "project/" + c.ProjectID.String() + "/conversation/" + c.ID.String(), nil
	}
}

// projectConversation is the project conversation the URL names, for the gates
// that authorize what a conversation reaches (its agent, its environment).
// There is nothing to check (ErrNoResource) for a missing conversation, a
// global chat (gated on its agent already) or, on a route with a project in the
// URL, another project's conversation: the handler answers 404 for those.
func projectConversation(r *http.Request, lookup ConversationLookup, idParam string) (*agentdom.AgentConversation, error) {
	id, err := urlUUID(r, idParam, "conversation")
	if err != nil {
		return nil, err
	}
	if lookup == nil {
		return nil, apierr.New(apierr.CodeInternalError, "authorization not configured")
	}
	c, err := lookup.FindConversationByID(r.Context(), uuid.MustParse(id))
	if errors.Is(err, agentdom.ErrConversationNotFound) {
		return nil, ErrNoResource
	}
	if err != nil {
		return nil, err
	}
	if c.ProjectID == uuid.Nil {
		return nil, ErrNoResource
	}
	if p := chi.URLParam(r, "projectId"); p != "" && !strings.EqualFold(p, c.ProjectID.String()) {
		return nil, ErrNoResource
	}
	return c, nil
}

// ProjectConversationResource is ConversationResource for the gates that judge
// a project conversation together with what it reaches: ErrNoResource where
// ConversationAgentResource has none.
func ProjectConversationResource(lookup ConversationLookup, idParam string) ResourceResolver {
	return func(r *http.Request) (string, error) {
		c, err := projectConversation(r, lookup, idParam)
		if err != nil {
			return "", err
		}
		return "project/" + c.ProjectID.String() + "/conversation/" + c.ID.String(), nil
	}
}

// ConversationAgentResource names the agent of the project conversation in the
// URL, "project/<P>/agent/<A>", so what a role says about an agent holds for
// its conversations too.
func ConversationAgentResource(lookup ConversationLookup, idParam string) ResourceResolver {
	return func(r *http.Request) (string, error) {
		c, err := projectConversation(r, lookup, idParam)
		if err != nil {
			return "", err
		}
		return "project/" + c.ProjectID.String() + "/agent/" + c.AgentID.String(), nil
	}
}

// ConversationEnvironmentResource names the environment the conversation in the
// URL runs in, which a message to it drives, or ErrNoResource when it has none.
func ConversationEnvironmentResource(lookup ConversationLookup, idParam string) ResourceResolver {
	return func(r *http.Request) (string, error) {
		c, err := projectConversation(r, lookup, idParam)
		if err != nil {
			return "", err
		}
		if c.EnvironmentID == nil {
			return "", ErrNoResource
		}
		return "project/" + c.ProjectID.String() + "/environment/" + c.EnvironmentID.String(), nil
	}
}

// RetryEnvironmentResource names the environment a retry of the conversation in
// the URL will run in: its agent's default, not the one the original ran in.
func RetryEnvironmentResource(lookup ConversationLookup, envs AgentEnvironmentLookup, idParam string) ResourceResolver {
	return func(r *http.Request) (string, error) {
		c, err := projectConversation(r, lookup, idParam)
		if err != nil {
			return "", err
		}
		if envs == nil {
			return "", apierr.New(apierr.CodeInternalError, "authorization not configured")
		}
		envID, err := envs.DefaultEnvironmentID(r.Context(), c.ProjectID, c.AgentID)
		if err != nil {
			return "", err
		}
		if envID == nil {
			return "", ErrNoResource
		}
		return "project/" + c.ProjectID.String() + "/environment/" + envID.String(), nil
	}
}

// ChatSessionLookup finds a chat session by id.
type ChatSessionLookup interface {
	FindChatSessionByID(ctx context.Context, id uuid.UUID) (*agentdom.AgentChatSession, error)
}

// GlobalChatSessionResource names the agent a global chat session belongs to,
// "agent/<A>", for the route that addresses the session by id alone. A session
// that does not exist and one that belongs to a project (which has its own
// routes) both resolve to missingChatResource, and the service answers 404 for
// both.
func GlobalChatSessionResource(lookup ChatSessionLookup, idParam string) ResourceResolver {
	return func(r *http.Request) (string, error) {
		id, err := urlUUID(r, idParam, "chat session")
		if err != nil {
			return "", err
		}
		if lookup == nil {
			return "", apierr.New(apierr.CodeInternalError, "authorization not configured")
		}
		s, err := lookup.FindChatSessionByID(r.Context(), uuid.MustParse(id))
		if err != nil && !errors.Is(err, agentdom.ErrChatSessionNotFound) {
			return "", err
		}
		if err != nil || s.ProjectID != uuid.Nil {
			return missingChatResource, nil
		}
		return "agent/" + s.AgentID.String(), nil
	}
}

// AgentScopeLookup tells whether an agent visible in a project is a global
// agent: agentdom.ErrAgentNotFound when the agent is not visible in it.
type AgentScopeLookup interface {
	IsGlobalAgent(ctx context.Context, projectID, agentID uuid.UUID) (bool, error)
}

// ProjectAgentManageResource names the resource that configuring the agent in
// the URL is authorized on: "project/<P>/agent/<A>" for an agent the project
// owns, but "agent/<A>" (the platform-level resource the /admin/agents routes
// use) for a global agent. A global agent is one shared row and credential set
// across every project it is invited into, so a project-scoped grant must not
// reach its configuration, credentials or deletion (GHSA-4g24-wfv6-mqg9).
// An agent that is not visible in the project resolves to the project
// resource, as before, so the handler answers 404.
func ProjectAgentManageResource(lookup AgentScopeLookup, projectParam, agentParam string) ResourceResolver {
	projectChild := ProjectChildResource(projectParam, "agent", agentParam)
	return func(r *http.Request) (string, error) {
		res, err := projectChild(r)
		if err != nil {
			return "", err
		}
		if lookup == nil {
			return "", apierr.New(apierr.CodeInternalError, "authorization not configured")
		}
		projectID, _ := urlUUID(r, projectParam, "project")
		agentID, _ := urlUUID(r, agentParam, "agent")
		global, err := lookup.IsGlobalAgent(r.Context(), uuid.MustParse(projectID), uuid.MustParse(agentID))
		if errors.Is(err, agentdom.ErrAgentNotFound) {
			return res, nil
		}
		if err != nil {
			return "", err
		}
		if global {
			return "agent/" + agentID, nil
		}
		return res, nil
	}
}

// AgentRepoLookups implements both lookups over the agent repository.
type AgentRepoLookups struct{ Repo agentdom.Repository }

// IsGlobalAgent implements AgentScopeLookup.
func (l AgentRepoLookups) IsGlobalAgent(ctx context.Context, projectID, agentID uuid.UUID) (bool, error) {
	a, err := l.Repo.FindVisibleAgentInProject(ctx, projectID, agentID)
	if err != nil {
		return false, err
	}
	return a.AgentScope == agentdom.AgentScopeGlobal, nil
}

// DefaultEnvironmentID implements AgentEnvironmentLookup.
func (l AgentRepoLookups) DefaultEnvironmentID(ctx context.Context, projectID, agentID uuid.UUID) (*uuid.UUID, error) {
	a, err := l.Repo.FindVisibleAgentInProject(ctx, projectID, agentID)
	if err != nil {
		return nil, err
	}
	return a.DefaultEnvironmentID, nil
}

// SessionEnvironmentID implements SessionEnvironmentLookup.
func (l AgentRepoLookups) SessionEnvironmentID(ctx context.Context, projectID, agentID, sessionID uuid.UUID) (*uuid.UUID, error) {
	s, err := l.Repo.FindChatSessionByID(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if s.ProjectID != projectID || s.AgentID != agentID {
		return nil, agentdom.ErrChatSessionNotFound
	}
	latest, err := l.Repo.FindLatestConversationByChatSession(ctx, sessionID)
	if err != nil || latest == nil {
		return nil, err
	}
	return latest.EnvironmentID, nil
}
