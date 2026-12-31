package middleware

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/Paca-AI/api/internal/apierr"
	"github.com/Paca-AI/api/internal/platform/authz/iam"
	"github.com/Paca-AI/api/internal/transport/http/httpx"
	"github.com/Paca-AI/api/internal/transport/http/presenter"
)

// EnforceActions writes the rejection itself and reports whether the caller
// passes every check (see RequireActions).
func EnforceActions(w http.ResponseWriter, r *http.Request, a *iam.Authorizer, checks ...ActionCheck) bool {
	allowed, err := authorizeAll(r, a, checks)
	return proceedIfAllowed(w, r, allowed, err)
}

// proceedIfAllowed turns a check's result into a response: nothing (and true)
// when the request may proceed, otherwise the matching error (and false).
func proceedIfAllowed(w http.ResponseWriter, r *http.Request, allowed bool, err error) bool {
	switch {
	case err != nil:
		presenter.Error(w, r, err)
		return false
	case !allowed:
		presenter.Error(w, r, apierr.New(apierr.CodeForbidden, "insufficient permissions"))
		return false
	}
	return true
}

// proceedWithResult handles an IAM authorization result from attribute-aware
// checks (AuthorizeCreate, AuthorizeChange, AuthorizeBulk). When an attribute
// expander rejects an unknown or cross-project reference, it answers 400
// naming the failing field instead of a misleading 403 role denial, and logs
// every denial at debug level with the principal, action, resource and
// request_id.
func proceedWithResult(w http.ResponseWriter, r *http.Request, action, resource string, p iam.Principal, res iam.Result, err error) bool {
	if err != nil {
		presenter.Error(w, r, err)
		return false
	}
	if res.Allowed {
		return true
	}
	LogAuthzDeny(r.Context(), action, resource, p, res)
	if res.InvalidAttribute != "" {
		presenter.Error(w, r, InvalidAttributeError(res))
		return false
	}
	presenter.Error(w, r, apierr.New(apierr.CodeForbidden, "insufficient permissions"))
	return false
}

// InvalidAttributeError converts an IAM invalid-attribute rejection into a 400
// apierr naming the offending request field.
func InvalidAttributeError(res iam.Result) error {
	field := res.InvalidAttribute
	if _, after, ok := strings.Cut(field, "."); ok {
		field = after
	}
	if res.InvalidValue != "" {
		return apierr.New(apierr.CodeBadRequest, fmt.Sprintf("%s %s not found in project", field, res.InvalidValue))
	}
	return apierr.New(apierr.CodeBadRequest, fmt.Sprintf("%s not found in project", field))
}

// LogAuthzDeny emits a debug log with the denied action, resource, principal,
// request_id, and any invalid attribute details.
func LogAuthzDeny(ctx context.Context, action, resource string, p iam.Principal, res iam.Result) {
	attrs := []any{
		"action", action,
		"resource", resource,
		"principal_type", p.Type,
		"principal_id", p.ID,
		"request_id", httpx.RequestIDFromContext(ctx),
	}
	if res.InvalidAttribute != "" {
		attrs = append(attrs, "invalid_attribute", res.InvalidAttribute)
		if res.InvalidValue != "" {
			attrs = append(attrs, "invalid_value", res.InvalidValue)
		}
	}
	slog.DebugContext(ctx, "authz denied", attrs...)
}
