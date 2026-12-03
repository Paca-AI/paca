package middleware

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	chimw "github.com/go-chi/chi/v5/middleware"

	auditdom "github.com/Paca-AI/api/internal/domain/audit"
	"github.com/Paca-AI/api/internal/transport/http/httpx"
)

// AuditRecorder appends one entry to the administrative audit log. It is
// satisfied by auditdom.Repository.
type AuditRecorder interface {
	Create(ctx context.Context, e *auditdom.Entry) error
}

const (
	// auditMaxBody bounds the request body kept with an entry. A larger body
	// is not recorded at all rather than truncated into invalid JSON.
	auditMaxBody = 16 << 10
	// auditWriteTimeout bounds the insert, which runs after the response.
	auditWriteTimeout = 5 * time.Second
	// auditRedacted replaces a secret-looking value.
	auditRedacted = "[redacted]"
)

// auditSecretKey matches JSON keys whose values must never reach the log:
// credentials themselves, and containers that usually hold them (an agent's
// "env" or an MCP server's "headers").
var auditSecretKey = regexp.MustCompile(`(?i)(password|passphrase|secret|token|credential|authorization|private|api_?key|^key$|^code$|^otp$|^env$|^headers$)`)

// Audit records every state-changing request that reaches it in the
// administrative audit log: who made it, which route, the outcome, and the
// request body with secret-looking values redacted. Read-only methods are
// skipped.
//
// Mount it right after Authn. Being a group middleware it also wraps the
// per-route permission guards, so a refused attempt (403) is recorded along
// with successes and failures; unauthenticated requests never get this far.
// The entry is written after the handler returns, so a failed insert cannot
// fail the request: it is logged at error level instead. A nil recorder
// disables auditing.
func Audit(rec AuditRecorder) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		if rec == nil {
			return next
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.Method {
			case http.MethodGet, http.MethodHead, http.MethodOptions:
				next.ServeHTTP(w, r)
				return
			}
			var body *bytes.Buffer
			if auditKeepsBody(r) {
				body = &bytes.Buffer{}
				r.Body = struct {
					io.Reader
					io.Closer
				}{io.TeeReader(r.Body, body), r.Body}
			}
			ww := chimw.NewWrapResponseWriter(w, r.ProtoMajor)
			next.ServeHTTP(ww, r)

			status := ww.Status()
			if status == 0 {
				status = http.StatusOK
			}
			entry := &auditdom.Entry{
				HTTPMethod: r.Method,
				Status:     status,
				Outcome:    auditdom.OutcomeForStatus(status),
				IP:         ClientIP(r),
				UserAgent:  truncate(r.UserAgent(), 512),
				RequestID:  httpx.RequestIDFromContext(r.Context()),
			}
			if p, ok := PrincipalFrom(r); ok {
				id := p.AccountID
				entry.ActorAccountID = &id
				entry.ActorKind = string(p.Kind)
				entry.AuthMethod = p.Method
			}
			// The route pattern and its parameters are complete only now that
			// routing has run all the way down to the handler.
			if rctx := chi.RouteContext(r.Context()); rctx != nil {
				entry.Route = rctx.RoutePattern()
				if n := len(rctx.URLParams.Values); n > 0 {
					entry.TargetID = truncate(rctx.URLParams.Values[n-1], 200)
				}
			}
			// A middleware that refuses the request before routing reaches a
			// handler (RequireFreshPassword, say) leaves only the group's
			// wildcard pattern. Fall back to the path itself, with ids
			// collapsed, so the entry still says what was attempted.
			if entry.Route == "" || strings.Contains(entry.Route, "*") {
				entry.Route = auditPathPattern(r.URL.Path)
			}
			entry.Resource = AuditResource(entry.Route)
			entry.Action = entry.Resource + ":" + auditVerb(r.Method)
			if body != nil {
				entry.Request = redactAuditBody(body.Bytes(), strings.Contains(entry.Route, "env-vars"))
			}

			ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), auditWriteTimeout)
			defer cancel()
			if err := rec.Create(ctx, entry); err != nil {
				slog.Error("audit log: entry not recorded", "error", err, "action", entry.Action,
					"status", status, "request_id", entry.RequestID)
			}
		})
	}
}

// auditKeepsBody reports whether r has a JSON body small enough to keep.
func auditKeepsBody(r *http.Request) bool {
	if r.Body == nil || r.Body == http.NoBody || r.ContentLength <= 0 || r.ContentLength > auditMaxBody {
		return false
	}
	return strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "application/json")
}

// AuditResource derives the audited resource from a route pattern: the static
// path segments after "/admin", joined by dots.
// "/api/v1/admin/users/{userId}/roles" is "users.roles".
func AuditResource(route string) string {
	if i := strings.Index(route, "/admin/"); i >= 0 {
		route = route[i+len("/admin/"):]
	}
	var parts []string
	for _, seg := range strings.Split(route, "/") {
		if seg == "" || strings.HasPrefix(seg, "{") || seg == "*" {
			continue
		}
		parts = append(parts, seg)
	}
	if len(parts) == 0 {
		return "unknown"
	}
	return strings.Join(parts, ".")
}

// auditIDSegment matches a path segment that is an id rather than a name: a
// UUID or a number.
var auditIDSegment = regexp.MustCompile(`^([0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}|[0-9]+)$`)

// auditPathPattern turns a concrete path into a pattern-like one by replacing
// id segments with "{id}", so AuditResource sees the same shape it gets from
// a matched route.
func auditPathPattern(path string) string {
	segs := strings.Split(path, "/")
	for i, seg := range segs {
		if auditIDSegment.MatchString(seg) {
			segs[i] = "{id}"
		}
	}
	return strings.Join(segs, "/")
}

func auditVerb(method string) string {
	switch method {
	case http.MethodPost:
		return "create"
	case http.MethodPut:
		return "replace"
	case http.MethodPatch:
		return "update"
	case http.MethodDelete:
		return "delete"
	}
	return strings.ToLower(method)
}

// redactAuditBody returns raw with every secret-looking value replaced, or
// nil when raw is not a JSON object or array. redactValue also hides "value"
// fields, for routes whose payload is a secret under that name (env vars).
func redactAuditBody(raw []byte, redactValue bool) json.RawMessage {
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil
	}
	switch v.(type) {
	case map[string]any, []any:
	default:
		return nil
	}
	out, err := json.Marshal(redactAuditValue(v, redactValue))
	if err != nil {
		return nil
	}
	return out
}

func redactAuditValue(v any, redactValue bool) any {
	switch t := v.(type) {
	case map[string]any:
		for k, val := range t {
			if auditSecretKey.MatchString(k) || (redactValue && strings.EqualFold(k, "value")) {
				t[k] = auditRedacted
				continue
			}
			t[k] = redactAuditValue(val, redactValue)
		}
		return t
	case []any:
		for i := range t {
			t[i] = redactAuditValue(t[i], redactValue)
		}
		return t
	}
	return v
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
