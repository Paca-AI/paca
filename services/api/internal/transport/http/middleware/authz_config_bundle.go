package middleware

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/google/uuid"

	"github.com/Paca-AI/api/internal/apierr"
	bundledom "github.com/Paca-AI/api/internal/domain/configbundle"
	"github.com/Paca-AI/api/internal/platform/authz/iam"
	"github.com/Paca-AI/api/internal/transport/http/presenter"
)

// RequireExportSelection authorizes every agent (agents:read) and automation
// (workflows:read) a config-bundle export request names in body.agent_ids and
// body.automation_ids, each as its own entity in project/<projectParam>. The
// route's project gate never sees which are requested, so a per-entity Deny or
// a condition on agent attributes (such as agent.environment_id) would not
// apply. Any one the caller is not allowed on refuses the whole request. More
// than bundledom.MaxResources ids of a kind is a 400 so one request cannot
// trigger unbounded checks; trailing JSON after the first value is also a 400.
// A body that does not match the handler's shape is left to the handler's own
// 400. What travels along with a named resource is narrowed by the list scopes
// the handler attaches. Declare it after the route's action gate.
func RequireExportSelection(a *iam.Authorizer, projectParam string) func(http.Handler) http.Handler {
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
			buf, err := peekBodyLimit(r, maxItemsPeekBody)
			if err != nil {
				presenter.Error(w, r, err)
				return
			}
			var body map[string]json.RawMessage
			switch err := decodeSingleJSON(bytes.NewReader(buf), &body); {
			case errors.Is(err, errTrailingJSON):
				presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, err.Error()))
				return
			case err != nil:
				next.ServeHTTP(w, r) // not the shape the handler binds: its 400
				return
			}
			if body, err = foldBodyKeys(body); err != nil {
				presenter.Error(w, r, err)
				return
			}
			var queries []iam.Query
			for _, sel := range []struct {
				key, kind, plural string
				action            iam.Action
			}{
				{"agent_ids", "agent", "agents", iam.ActionAgentsRead},
				{"automation_ids", "workflow", "automations", iam.ActionWorkflowsRead},
			} {
				var ids []uuid.UUID
				if raw, ok := body[sel.key]; ok {
					if err := json.Unmarshal(raw, &ids); err != nil {
						next.ServeHTTP(w, r) // the handler's 400
						return
					}
				}
				if len(ids) > bundledom.MaxResources {
					presenter.Error(w, r, apierr.New(apierr.CodeBadRequest,
						"at most "+strconv.Itoa(bundledom.MaxResources)+" "+sel.plural+" per request"))
					return
				}
				for _, id := range distinctIDStrings(ids) {
					queries = append(queries, iam.Query{
						Action:   string(sel.action),
						Resource: "project/" + projectID + "/" + sel.kind + "/" + id,
					})
				}
			}
			if a == nil {
				presenter.Error(w, r, apierr.New(apierr.CodeInternalError, "authorization not configured"))
				return
			}
			if len(queries) > 0 {
				results, err := a.AuthorizeMany(r.Context(), p, queries)
				if err != nil {
					presenter.Error(w, r, err)
					return
				}
				for i, res := range results {
					if !proceedWithResult(w, r, queries[i].Action, queries[i].Resource, p, res, nil) {
						return
					}
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}
