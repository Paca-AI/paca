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

// RequireExportAgents authorizes action on every agent a config-bundle export
// request names in body.agent_ids, as project/<projectParam>/agent/<id>. The
// route's project gate never sees which agents are requested, so a per-agent
// Deny or a condition on agent attributes (such as agent.environment_id) would
// not apply. Any agent the caller is not allowed on refuses the whole request.
// More than bundledom.MaxResources ids is a 400 so one request cannot trigger
// unbounded checks; trailing JSON after the first value is also a 400. A body
// that does not match the handler's shape is left to the handler's own 400.
// Declare it after the route's action gate.
func RequireExportAgents(a *iam.Authorizer, action iam.Action, projectParam string) func(http.Handler) http.Handler {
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
			var ids []uuid.UUID
			if raw, ok := body["agent_ids"]; ok {
				if err := json.Unmarshal(raw, &ids); err != nil {
					next.ServeHTTP(w, r) // the handler's 400
					return
				}
			}
			if len(ids) > bundledom.MaxResources {
				presenter.Error(w, r, apierr.New(apierr.CodeBadRequest,
					"at most "+strconv.Itoa(bundledom.MaxResources)+" agents per request"))
				return
			}
			if a == nil {
				presenter.Error(w, r, apierr.New(apierr.CodeInternalError, "authorization not configured"))
				return
			}
			distinct := distinctIDStrings(ids)
			if len(distinct) > 0 {
				queries := make([]iam.Query, len(distinct))
				for i, id := range distinct {
					queries[i] = iam.Query{
						Action:   string(action),
						Resource: "project/" + projectID + "/agent/" + id,
					}
				}
				results, err := a.AuthorizeMany(r.Context(), p, queries)
				if err != nil {
					presenter.Error(w, r, err)
					return
				}
				for _, res := range results {
					if !proceedIfAllowed(w, r, res.Allowed, nil) {
						return
					}
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}
