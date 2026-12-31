package middleware

import (
	"bytes"
	"net/http"

	"github.com/google/uuid"

	"github.com/Paca-AI/api/internal/apierr"
	"github.com/Paca-AI/api/internal/platform/authz/iam"
)

// BodyProjectGroup names the group in the body's project_group_id
// ("project_group/<id>"). When the body names none it names the resource in
// without, or answers ErrNoResource when that is empty.
func BodyProjectGroup(without string) ResourceResolver {
	return func(r *http.Request) (string, error) {
		groupID, err := bodyProjectGroupID(r)
		switch {
		case err != nil:
			return "", err
		case groupID != nil:
			return "project_group/" + groupID.String(), nil
		case without == "":
			return "", ErrNoResource
		}
		return without, nil
	}
}

// bodyProjectGroupID peeks the body's project_group_id. The body is decoded
// the way BindJSON and the handlers' structs decode it, so the group that is
// authorized is the group that is used. A body that does not decode names no
// group here, and the handler answers it with a 400.
func bodyProjectGroupID(r *http.Request) (*uuid.UUID, error) {
	buf, err := peekBody(r)
	if err != nil {
		return nil, err
	}
	var body struct {
		ProjectGroupID *uuid.UUID `json:"project_group_id"`
	}
	if decodeSingleJSON(bytes.NewReader(buf), &body) != nil {
		return nil, nil
	}
	return body.ProjectGroupID, nil
}

// RequireAssignEveryRole admits the caller who may assign every role inside the
// project in projectParam: roles:assign on "project/<id>/role/*", with no Deny
// in the way. It is asked for changes that decide who has access to the project
// without naming a role.
func RequireAssignEveryRole(a *iam.Authorizer, projectParam string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			allowed, err := assignsEveryRole(r, a, projectParam)
			if proceedIfAllowed(w, r, allowed, err) {
				next.ServeHTTP(w, r)
			}
		})
	}
}

func assignsEveryRole(r *http.Request, a *iam.Authorizer, projectParam string) (bool, error) {
	p, err := IAMPrincipalFrom(r)
	if err != nil {
		return false, err
	}
	if a == nil {
		return false, apierr.New(apierr.CodeInternalError, "authorization not configured")
	}
	projectID, err := urlUUID(r, projectParam, "project")
	if err != nil {
		return false, err
	}
	resource := "project/" + projectID + "/role/*"
	allowed, err := a.AuthorizeAll(r.Context(), p, iam.ActionRolesAssign, resource)
	if err == nil && !allowed {
		LogAuthzDeny(r.Context(), string(iam.ActionRolesAssign), resource, p, iam.Result{})
	}
	return allowed, err
}
