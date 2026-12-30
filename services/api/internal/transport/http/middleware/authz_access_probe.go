package middleware

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"github.com/Paca-AI/api/internal/apierr"
	agentdom "github.com/Paca-AI/api/internal/domain/agent"
	"github.com/Paca-AI/api/internal/platform/authz/iam"
	"github.com/Paca-AI/api/internal/transport/http/presenter"
)

const (
	// maxAccessProbeChecks bounds one batch. Realtime coalesces the events of
	// a tick into a batch; anything larger is a client bug.
	maxAccessProbeChecks = 200
	maxAccessProbeBody   = 1 << 20
)

// AccessProbeCheck is one question of an access probe: may the caller perform
// Action on Resource?
type AccessProbeCheck struct {
	Action   string `json:"action"`
	Resource string `json:"resource"`
}

type accessProbeKey struct{}

// AccessProbeResultsFrom returns the answers ProbeAccess computed for the
// request, in the order the body asked them.
func AccessProbeResultsFrom(r *http.Request) ([]bool, bool) {
	v, ok := r.Context().Value(accessProbeKey{}).([]bool)
	return v, ok
}

// ProbeAccess answers, for the account the request authenticated as, whether
// each action-on-resource pair in the body is allowed. It reports and gates
// nothing: it is the batch form of the "my permissions" endpoints, so a
// consumer that must authorize something per event (services/realtime) asks
// the engine instead of re-implementing it. The evaluation lives here, in the
// router's middleware chain, and the handler only writes the answers.
//
// A check on a project conversation is also judged on its agent, as the
// conversation routes judge it, so a Deny on an agent holds here too.
//
// Every resource must lie inside the project in the URL (a probe is a
// project-scoped question), and an action the registry does not know simply
// comes back false, as it would from a gate. A malformed body is a 400; an
// authorizer failure is a 500, never an allow.
func ProbeAccess(a *iam.Authorizer, projectParam string, conversations ConversationLookup) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			p, err := IAMPrincipalFrom(r)
			if err != nil {
				presenter.Error(w, r, err)
				return
			}
			projectID, err := urlUUID(r, projectParam, "project")
			if err != nil {
				presenter.Error(w, r, err)
				return
			}
			buf, err := peekBodyLimit(r, maxAccessProbeBody)
			if err != nil {
				presenter.Error(w, r, err)
				return
			}
			var body struct {
				Checks []AccessProbeCheck `json:"checks"`
			}
			if err := json.Unmarshal(buf, &body); err != nil || len(body.Checks) == 0 || len(body.Checks) > maxAccessProbeChecks {
				presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "checks must hold between 1 and 200 action/resource pairs"))
				return
			}
			queries := make([]iam.Query, len(body.Checks))
			for i, c := range body.Checks {
				if _, _, inProject := iam.ParseResource(c.Resource); inProject != projectID || c.Action == "" {
					presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "every check needs an action and a resource inside this project"))
					return
				}
				queries[i] = iam.Query{Action: c.Action, Resource: c.Resource}
			}
			if a == nil {
				presenter.Error(w, r, apierr.New(apierr.CodeInternalError, "authorization not configured"))
				return
			}
			if err := addConversationAgents(r.Context(), conversations, queries); err != nil {
				presenter.Error(w, r, err)
				return
			}
			results, err := a.AuthorizeMany(r.Context(), p, queries)
			if err != nil {
				presenter.Error(w, r, err)
				return
			}
			allowed := make([]bool, len(results))
			for i, res := range results {
				allowed[i] = res.Allowed
			}
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), accessProbeKey{}, allowed)))
		})
	}
}

// addConversationAgents names, for each query on a project conversation, the
// conversation's agent as the resource reached through it. A conversation that
// does not exist, or is not in the project the query names, is left as it is,
// as by the route gates.
func addConversationAgents(ctx context.Context, lookup ConversationLookup, queries []iam.Query) error {
	// A batch asks several actions about one conversation.
	agents := map[string]string{}
	for i := range queries {
		kind, id, projectID := iam.ParseResource(queries[i].Resource)
		conversationID, err := uuid.Parse(id)
		if kind != "conversation" || err != nil {
			continue
		}
		through, seen := agents[queries[i].Resource]
		if !seen {
			if lookup == nil {
				return apierr.New(apierr.CodeInternalError, "authorization not configured")
			}
			c, err := lookup.FindConversationByID(ctx, conversationID)
			switch {
			case errors.Is(err, agentdom.ErrConversationNotFound):
			case err != nil:
				return err
			case strings.EqualFold(c.ProjectID.String(), projectID):
				through = "project/" + projectID + "/agent/" + c.AgentID.String()
			}
			agents[queries[i].Resource] = through
		}
		queries[i].Through = through
	}
	return nil
}
