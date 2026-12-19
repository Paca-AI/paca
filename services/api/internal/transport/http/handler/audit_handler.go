package handler

import (
	"encoding/base64"
	"encoding/csv"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Paca-AI/api/internal/apierr"
	auditdom "github.com/Paca-AI/api/internal/domain/audit"
	"github.com/Paca-AI/api/internal/transport/http/dto"
	"github.com/Paca-AI/api/internal/transport/http/presenter"
)

const (
	auditDefaultPageSize = 50
	auditMaxPageSize     = 200
	// auditExportMaxRows bounds one CSV export; narrow the date range for more.
	auditExportMaxRows = 10000
)

// AuditHandler serves the administrative audit log. The router gates it; the
// handler only reads.
type AuditHandler struct {
	repo auditdom.Repository
}

// NewAuditHandler returns a handler reading from repo.
func NewAuditHandler(repo auditdom.Repository) *AuditHandler {
	return &AuditHandler{repo: repo}
}

// List handles GET /admin/audit-log: one page, newest first. Filters:
// actor_id, resource (also matches its sub-resources), outcome, from and to
// (RFC 3339; from inclusive, to exclusive).
func (h *AuditHandler) List(w http.ResponseWriter, r *http.Request) {
	filter, err := parseAuditFilter(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	pageSize, err := parsePageSize(r, auditDefaultPageSize, auditMaxPageSize)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	var after *auditdom.Cursor
	if raw := parseCursorParam(r); raw != nil {
		c, err := decodeAuditCursor(*raw)
		if err != nil {
			presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "invalid cursor"))
			return
		}
		after = c
	}
	entries, hasMore, err := h.repo.List(r.Context(), filter, after, pageSize)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	resp := dto.AuditLogResponse{Items: make([]dto.AuditEntryResponse, 0, len(entries)), PageSize: pageSize}
	for _, e := range entries {
		resp.Items = append(resp.Items, dto.AuditEntryFromEntity(e))
	}
	if hasMore && len(entries) > 0 {
		last := entries[len(entries)-1]
		next := encodeAuditCursor(auditdom.Cursor{OccurredAt: last.OccurredAt, ID: last.ID})
		resp.NextCursor = &next
	}
	presenter.OK(w, r, resp)
}

// Export handles POST /admin/audit-log/export: the filtered log as CSV, newest
// first, at most auditExportMaxRows rows. It is a POST so the export itself
// is recorded by the Audit middleware.
func (h *AuditHandler) Export(w http.ResponseWriter, r *http.Request) {
	filter, err := parseAuditFilter(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	// Read everything before the first byte is written, so a failure can
	// still be reported as an error response.
	var all []*auditdom.Entry
	var after *auditdom.Cursor
	for len(all) < auditExportMaxRows {
		page, hasMore, err := h.repo.List(r.Context(), filter, after, auditMaxPageSize)
		if err != nil {
			presenter.Error(w, r, err)
			return
		}
		all = append(all, page...)
		if !hasMore || len(page) == 0 {
			break
		}
		last := page[len(page)-1]
		after = &auditdom.Cursor{OccurredAt: last.OccurredAt, ID: last.ID}
	}
	if len(all) > auditExportMaxRows {
		all = all[:auditExportMaxRows]
	}

	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="audit-log.csv"`)
	w.WriteHeader(http.StatusOK)
	// The BOM makes Excel open the file as UTF-8, like the project export.
	_, _ = w.Write([]byte(auditCSVBOM))
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"occurred_at", "actor_name", "actor_account_id", "actor_kind", "auth_method", "action",
		"target_id", "outcome", "status", "http_method", "route", "ip", "request_id", "request"})
	for _, e := range all {
		_ = cw.Write(auditCSVRow(e))
	}
	cw.Flush()
}

// auditCSVBOM is the UTF-8 byte order mark.
const auditCSVBOM = "\xef\xbb\xbf"

// auditCSVRow renders one entry. Every cell goes through csvSafe, not only
// the ones known to be caller-supplied today: the request id, route, target
// and body all come from the client, and a column added later must not be
// able to miss the protection.
func auditCSVRow(e *auditdom.Entry) []string {
	actor := ""
	if e.ActorAccountID != nil {
		actor = e.ActorAccountID.String()
	}
	row := []string{
		e.OccurredAt.UTC().Format(time.RFC3339), e.ActorName, actor, e.ActorKind, e.AuthMethod, e.Action,
		e.TargetID, string(e.Outcome), strconv.Itoa(e.Status), e.HTTPMethod, e.Route, e.IP, e.RequestID,
		string(e.Request),
	}
	for i := range row {
		row[i] = csvSafe(row[i])
	}
	return row
}

// csvSafe neutralises a cell a spreadsheet would run as a formula (CSV
// injection): one starting with = + - @, or with a tab or CR that some apps
// strip before checking. A leading apostrophe makes it plain text.
func csvSafe(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

func parseAuditFilter(r *http.Request) (auditdom.Filter, error) {
	q := r.URL.Query()
	var f auditdom.Filter
	if raw := q.Get("actor_id"); raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil {
			return f, apierr.New(apierr.CodeBadRequest, "invalid actor_id")
		}
		f.ActorAccountID = &id
	}
	if raw := strings.TrimSpace(q.Get("resource")); raw != "" {
		if len(raw) > 200 {
			return f, apierr.New(apierr.CodeBadRequest, "invalid resource")
		}
		f.Resource = raw
	}
	if raw := q.Get("outcome"); raw != "" {
		if !auditdom.ValidOutcomes[auditdom.Outcome(raw)] {
			return f, apierr.New(apierr.CodeBadRequest, "outcome must be success, denied or failed")
		}
		f.Outcome = auditdom.Outcome(raw)
	}
	for name, dst := range map[string]**time.Time{"from": &f.From, "to": &f.To} {
		raw := q.Get(name)
		if raw == "" {
			continue
		}
		t, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			return f, apierr.New(apierr.CodeBadRequest, name+" must be an RFC 3339 timestamp")
		}
		*dst = &t
	}
	return f, nil
}

func encodeAuditCursor(c auditdom.Cursor) string {
	return base64.RawURLEncoding.EncodeToString([]byte(c.OccurredAt.UTC().Format(time.RFC3339Nano) + "|" + c.ID.String()))
}

func decodeAuditCursor(raw string) (*auditdom.Cursor, error) {
	b, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return nil, auditdom.ErrInvalidCursor
	}
	ts, id, ok := strings.Cut(string(b), "|")
	if !ok {
		return nil, auditdom.ErrInvalidCursor
	}
	at, err := time.Parse(time.RFC3339Nano, ts)
	if err != nil {
		return nil, auditdom.ErrInvalidCursor
	}
	uid, err := uuid.Parse(id)
	if err != nil {
		return nil, auditdom.ErrInvalidCursor
	}
	return &auditdom.Cursor{OccurredAt: at, ID: uid}, nil
}
