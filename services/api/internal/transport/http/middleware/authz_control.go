package middleware

import (
	"bytes"
	"net/http"

	"github.com/Paca-AI/api/internal/apierr"
	"github.com/Paca-AI/api/internal/platform/authz/iam"
	"github.com/Paca-AI/api/internal/transport/http/presenter"
)

var errNotControllable = apierr.New(apierr.CodeForbidden,
	"you cannot change this account: it has a role that you neither hold nor may assign")

// RequireControl admits a caller who controls the account named by idParam
// (see iam.Authorizer.Controls). It gates changes to what an account executes,
// next to the route's action gate, never instead of it.
func RequireControl(a *iam.Authorizer, groups iam.GroupRoles, idParam string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			caller, err := IAMPrincipalFrom(r)
			if err != nil {
				presenter.Error(w, r, err)
				return
			}
			targetID, err := urlUUID(r, idParam, "account")
			if err != nil {
				presenter.Error(w, r, err)
				return
			}
			if a == nil || groups == nil {
				presenter.Error(w, r, apierr.New(apierr.CodeInternalError, "authorization not configured"))
				return
			}
			ok, err := a.Controls(r.Context(), caller, targetID, groups)
			if err != nil {
				presenter.Error(w, r, err)
				return
			}
			if !ok {
				presenter.Error(w, r, errNotControllable)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// maxEmailPeekBody bounds the body read to learn whether a user update sends
// an email.
const maxEmailPeekBody = 64 << 10

// RequireControlForEmail is RequireControl applied only to an update that
// sends an email: single sign-on can link accounts by it, so changing it can
// hand over the account, while changing a name cannot. A body it cannot read
// is left to the handler's own 400, which decodes it the same way.
func RequireControlForEmail(a *iam.Authorizer, groups iam.GroupRoles, idParam string) func(http.Handler) http.Handler {
	control := RequireControl(a, groups, idParam)
	return func(next http.Handler) http.Handler {
		gated := control(next)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			buf, err := peekBodyLimit(r, maxEmailPeekBody)
			if err != nil {
				presenter.Error(w, r, err)
				return
			}
			var body struct {
				Email string `json:"email"`
			}
			if decodeSingleJSON(bytes.NewReader(buf), &body) == nil && body.Email == "" {
				next.ServeHTTP(w, r)
				return
			}
			gated.ServeHTTP(w, r)
		})
	}
}

var errNoDefaultRoleAccess = apierr.New(apierr.CodeForbidden,
	"you cannot create this account: it starts with the default role, which you neither hold nor may assign")

// RequireDefaultRole admits a caller who holds, or may assign, the default
// role. It gates creating an account that starts with it: the creator chooses
// what controls the account, so can act with that role. With no default role
// the request passes to the service.
func RequireDefaultRole(a *iam.Authorizer, roles RoleLookup) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			caller, err := IAMPrincipalFrom(r)
			if err != nil {
				presenter.Error(w, r, err)
				return
			}
			if a == nil || roles == nil {
				presenter.Error(w, r, apierr.New(apierr.CodeInternalError, "authorization not configured"))
				return
			}
			role, err := roles.DefaultRole(r.Context())
			if err != nil {
				presenter.Error(w, r, err)
				return
			}
			if role.RoleID != "" {
				ok, err := a.HoldsOrMayAssign(r.Context(), caller, role)
				if err != nil {
					presenter.Error(w, r, err)
					return
				}
				if !ok {
					presenter.Error(w, r, errNoDefaultRoleAccess)
					return
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}
