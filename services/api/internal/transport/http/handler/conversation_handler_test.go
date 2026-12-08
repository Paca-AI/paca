package handler_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	agentdom "github.com/Paca-AI/api/internal/domain/agent"
	projectdom "github.com/Paca-AI/api/internal/domain/project"
	"github.com/Paca-AI/api/internal/transport/http/handler"
	httpmw "github.com/Paca-AI/api/internal/transport/http/middleware"
)

// fixedTime returns a stable timestamp for building test conversations —
// only its UTC-roundtrip stability through the cursor codec matters here.
func fixedTime() time.Time {
	return time.Date(2026, 3, 15, 10, 0, 0, 0, time.UTC)
}

// ---------------------------------------------------------------------------
// Router helper
// ---------------------------------------------------------------------------

func newConversationRouter(svc agentdom.Service) chi.Router {
	h := handler.NewConversationHandler(svc).WithMemberRepo(&fakeMemberRepo{
		findMember: func(_ context.Context, _, _ uuid.UUID) (*projectdom.ProjectMember, error) {
			return &projectdom.ProjectMember{ID: uuid.New()}, nil
		},
	})
	r := chi.NewRouter()
	r.Use(claimsMiddleware(uuid.NewString()))
	r.Route("/projects/{projectId}/conversations", func(r chi.Router) {
		r.Get("/", h.ListConversations)
		r.Get("/{conversationId}/events", h.ListConversationEvents)
		r.Patch("/{conversationId}", h.UpdateConversation)
		r.Delete("/{conversationId}", h.DeleteConversation)
		r.Post("/{conversationId}/retry", h.RetryConversation)
	})
	return r
}

// listConversationsResp decodes the standard envelope + list-conversations
// data shape returned by GET /projects/:projectId/conversations.
type listConversationsResp struct {
	Success bool `json:"success"`
	Data    struct {
		Items      []map[string]any `json:"items"`
		PageSize   int              `json:"page_size"`
		NextCursor *string          `json:"next_cursor"`
	} `json:"data"`
	ErrorCode string `json:"error_code"`
}

func doListConversations(t *testing.T, svc agentdom.Service, projectID, query string) (*httptest.ResponseRecorder, listConversationsResp) {
	t.Helper()
	r := newConversationRouter(svc)
	url := "/projects/" + projectID + "/conversations/"
	if query != "" {
		url += "?" + query
	}
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, url, nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	var resp listConversationsResp
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response body %q: %v", rec.Body.String(), err)
	}
	return rec, resp
}

// ---------------------------------------------------------------------------
// page_size handling
// ---------------------------------------------------------------------------

func TestListConversations_DefaultPageSize(t *testing.T) {
	svc := &mockAgentSvc{
		listConversations: func(_ context.Context, _ agentdom.ListConversationsFilter, _ int) ([]*agentdom.AgentConversation, bool, error) {
			return nil, false, nil
		},
	}
	rec, resp := doListConversations(t, svc, uuid.New().String(), "")
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if resp.Data.PageSize != 20 {
		t.Errorf("expected default page_size=20, got %d", resp.Data.PageSize)
	}
}

func TestListConversations_PageSizeValid(t *testing.T) {
	cases := []struct {
		name      string
		query     string
		wantLimit int
	}{
		{"absent_defaults", "", 20},
		{"valid_custom_size_kept", "page_size=50", 50},
		{"max_boundary_kept", "page_size=200", 200},
		{"min_boundary_kept", "page_size=1", 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var gotLimit int
			svc := &mockAgentSvc{
				listConversations: func(_ context.Context, _ agentdom.ListConversationsFilter, limit int) ([]*agentdom.AgentConversation, bool, error) {
					gotLimit = limit
					return nil, false, nil
				},
			}
			rec, resp := doListConversations(t, svc, uuid.New().String(), tc.query)
			if rec.Code != http.StatusOK {
				t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
			}
			if gotLimit != tc.wantLimit {
				t.Errorf("expected service called with limit=%d, got %d", tc.wantLimit, gotLimit)
			}
			if resp.Data.PageSize != tc.wantLimit {
				t.Errorf("expected response page_size=%d, got %d", tc.wantLimit, resp.Data.PageSize)
			}
		})
	}
}

// TestListConversations_PageSizeInvalidRejected covers the fix for silent
// page_size substitution: an explicitly supplied out-of-range or non-numeric
// value now fails the request instead of quietly running with a different
// page_size than the caller asked for (which broke offset math for callers
// paginating by page_size).
func TestListConversations_PageSizeInvalidRejected(t *testing.T) {
	cases := []string{
		"page_size=0",
		"page_size=-5",
		"page_size=201",
		"page_size=abc",
	}
	for _, query := range cases {
		t.Run(query, func(t *testing.T) {
			svc := &mockAgentSvc{
				listConversations: func(_ context.Context, _ agentdom.ListConversationsFilter, limit int) ([]*agentdom.AgentConversation, bool, error) {
					t.Fatalf("service should not be called for invalid page_size, got limit=%d", limit)
					return nil, false, nil
				},
			}
			rec, _ := doListConversations(t, svc, uuid.New().String(), query)
			if rec.Code != http.StatusBadRequest {
				t.Errorf("expected 400, got %d: %s", rec.Code, rec.Body.String())
			}
		})
	}
}

// ---------------------------------------------------------------------------
// ListConversationEvents: after/before/limit window handling
// ---------------------------------------------------------------------------

func doListConversationEvents(t *testing.T, svc agentdom.Service, projectID, conversationID, query string) *httptest.ResponseRecorder {
	t.Helper()
	r := newConversationRouter(svc)
	url := "/projects/" + projectID + "/conversations/" + conversationID + "/events"
	if query != "" {
		url += "?" + query
	}
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, url, nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

// listConversationEventsResp decodes the {items, total, next_cursor,
// prev_cursor} envelope returned by both events endpoints.
type listConversationEventsResp struct {
	Success bool `json:"success"`
	Data    struct {
		Items      []map[string]any `json:"items"`
		Total      int64            `json:"total"`
		NextCursor *string          `json:"next_cursor"`
		PrevCursor *string          `json:"prev_cursor"`
	} `json:"data"`
	ErrorCode string `json:"error_code"`
}

func TestListConversationEvents_WindowValid(t *testing.T) {
	cases := []struct {
		name      string
		query     string
		wantAfter *string
		wantLimit int
	}{
		{"absent_defaults", "", nil, 50},
		{"custom_limit_kept", "limit=25", nil, 25},
		{"limit_max_boundary_kept", "limit=200", nil, 200},
		{"limit_min_boundary_kept", "limit=1", nil, 1},
		{"after_cursor_forwarded", "after=some-opaque-cursor&limit=25", ptr("some-opaque-cursor"), 25},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got agentdom.ConversationEventWindow
			svc := &mockAgentSvc{
				listConversationEvents: func(_ context.Context, _ uuid.UUID, window agentdom.ConversationEventWindow) ([]*agentdom.AgentConversationEvent, int64, error) {
					got = window
					return nil, 0, nil
				},
			}
			rec := doListConversationEvents(t, svc, uuid.New().String(), uuid.New().String(), tc.query)
			if rec.Code != http.StatusOK {
				t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
			}
			if got.Limit != tc.wantLimit {
				t.Errorf("expected limit=%d, got %d", tc.wantLimit, got.Limit)
			}
			if (got.After == nil) != (tc.wantAfter == nil) || (got.After != nil && *got.After != *tc.wantAfter) {
				t.Errorf("expected After=%v, got %v", tc.wantAfter, got.After)
			}
		})
	}
}

func TestListConversationEvents_BeforeCursorForwarded(t *testing.T) {
	var got agentdom.ConversationEventWindow
	svc := &mockAgentSvc{
		listConversationEvents: func(_ context.Context, _ uuid.UUID, window agentdom.ConversationEventWindow) ([]*agentdom.AgentConversationEvent, int64, error) {
			got = window
			return nil, 0, nil
		},
	}
	rec := doListConversationEvents(t, svc, uuid.New().String(), uuid.New().String(), "before=some-opaque-cursor")
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if got.Before == nil || *got.Before != "some-opaque-cursor" {
		t.Errorf("expected Before=%q, got %v", "some-opaque-cursor", got.Before)
	}
	if got.After != nil {
		t.Errorf("expected After nil, got %v", got.After)
	}
}

// TestListConversationEvents_LimitInvalidRejected covers the same
// silent-substitution fix as TestListConversations_PageSizeInvalidRejected,
// applied to this endpoint's limit param: an explicitly supplied
// out-of-range or non-numeric value now fails the request instead of
// quietly running with a different limit than the caller asked for.
func TestListConversationEvents_LimitInvalidRejected(t *testing.T) {
	cases := []string{
		"limit=0",
		"limit=-5",
		"limit=201",
		"limit=abc",
	}
	for _, query := range cases {
		t.Run(query, func(t *testing.T) {
			svc := &mockAgentSvc{
				listConversationEvents: func(_ context.Context, _ uuid.UUID, window agentdom.ConversationEventWindow) ([]*agentdom.AgentConversationEvent, int64, error) {
					t.Fatalf("service should not be called for invalid limit, got window=%+v", window)
					return nil, 0, nil
				},
			}
			rec := doListConversationEvents(t, svc, uuid.New().String(), uuid.New().String(), query)
			if rec.Code != http.StatusBadRequest {
				t.Errorf("expected 400, got %d: %s", rec.Code, rec.Body.String())
			}
		})
	}
}

// TestListConversationEvents_AfterAndBeforeMutuallyExclusiveRejected covers
// the query-parsing guard against a caller supplying both bounds at once,
// which would otherwise leave it ambiguous which direction to page in.
func TestListConversationEvents_AfterAndBeforeMutuallyExclusiveRejected(t *testing.T) {
	svc := &mockAgentSvc{
		listConversationEvents: func(_ context.Context, _ uuid.UUID, window agentdom.ConversationEventWindow) ([]*agentdom.AgentConversationEvent, int64, error) {
			t.Fatalf("service should not be called when after and before are both set, got window=%+v", window)
			return nil, 0, nil
		},
	}
	rec := doListConversationEvents(t, svc, uuid.New().String(), uuid.New().String(), "after=a&before=b")
	if rec.Code != http.StatusBadRequest {
		t.Errorf("expected 400, got %d: %s", rec.Code, rec.Body.String())
	}
}

// ---------------------------------------------------------------------------
// ListConversationEvents: next_cursor/prev_cursor response wiring
// ---------------------------------------------------------------------------

func eventAt(index int) *agentdom.AgentConversationEvent {
	return &agentdom.AgentConversationEvent{ID: uuid.New(), EventIndex: index}
}

func TestListConversationEvents_PrevCursorAbsentAtStartOfStream(t *testing.T) {
	svc := &mockAgentSvc{
		listConversationEvents: func(_ context.Context, _ uuid.UUID, _ agentdom.ConversationEventWindow) ([]*agentdom.AgentConversationEvent, int64, error) {
			return []*agentdom.AgentConversationEvent{eventAt(0), eventAt(1)}, 2, nil
		},
	}
	_, resp := doListConversationEventsDecoded(t, svc, "")
	if resp.Data.PrevCursor != nil {
		t.Errorf("expected nil prev_cursor when the first event is index 0, got %q", *resp.Data.PrevCursor)
	}
}

func TestListConversationEvents_PrevCursorPresentMidStream(t *testing.T) {
	svc := &mockAgentSvc{
		listConversationEvents: func(_ context.Context, _ uuid.UUID, _ agentdom.ConversationEventWindow) ([]*agentdom.AgentConversationEvent, int64, error) {
			return []*agentdom.AgentConversationEvent{eventAt(50), eventAt(51)}, 100, nil
		},
	}
	_, resp := doListConversationEventsDecoded(t, svc, "")
	if resp.Data.PrevCursor == nil {
		t.Fatal("expected non-nil prev_cursor when earlier events exist")
	}
	cur, err := agentdom.DecodeConversationEventCursor(*resp.Data.PrevCursor)
	if err != nil {
		t.Fatalf("decode prev_cursor: %v", err)
	}
	if cur.EventIndex != 50 {
		t.Errorf("expected prev_cursor to encode the first event's index 50, got %d", cur.EventIndex)
	}
}

// TestListConversationEvents_NextCursorAlwaysPresentWhenNonEmpty covers the
// deliberate asymmetry with prev_cursor documented on
// writeConversationEventWindowResponse: unlike prev_cursor, next_cursor
// cannot definitively report "nothing more" on a live stream, so it is
// always returned for a non-empty page — even when this page is, as far as
// `total` is concerned, already the tail — leaving the decision of whether
// resuming is worthwhile to the caller (which weighs it against realtime's
// tail signal instead).
func TestListConversationEvents_NextCursorAlwaysPresentWhenNonEmpty(t *testing.T) {
	svc := &mockAgentSvc{
		listConversationEvents: func(_ context.Context, _ uuid.UUID, _ agentdom.ConversationEventWindow) ([]*agentdom.AgentConversationEvent, int64, error) {
			return []*agentdom.AgentConversationEvent{eventAt(98), eventAt(99)}, 100, nil
		},
	}
	_, resp := doListConversationEventsDecoded(t, svc, "")
	if resp.Data.NextCursor == nil {
		t.Fatal("expected non-nil next_cursor even when this page reaches the currently-known tail")
	}
	cur, err := agentdom.DecodeConversationEventCursor(*resp.Data.NextCursor)
	if err != nil {
		t.Fatalf("decode next_cursor: %v", err)
	}
	if cur.EventIndex != 99 {
		t.Errorf("expected next_cursor to encode the last event's index 99, got %d", cur.EventIndex)
	}
}

func TestListConversationEvents_BothCursorsAbsentForEmptyPage(t *testing.T) {
	svc := &mockAgentSvc{
		listConversationEvents: func(_ context.Context, _ uuid.UUID, _ agentdom.ConversationEventWindow) ([]*agentdom.AgentConversationEvent, int64, error) {
			return nil, 0, nil
		},
	}
	_, resp := doListConversationEventsDecoded(t, svc, "")
	if resp.Data.NextCursor != nil || resp.Data.PrevCursor != nil {
		t.Errorf("expected both cursors nil for an empty page, got next=%v prev=%v", resp.Data.NextCursor, resp.Data.PrevCursor)
	}
}

func doListConversationEventsDecoded(t *testing.T, svc agentdom.Service, query string) (*httptest.ResponseRecorder, listConversationEventsResp) {
	t.Helper()
	rec := doListConversationEvents(t, svc, uuid.New().String(), uuid.New().String(), query)
	var resp listConversationEventsResp
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response body %q: %v", rec.Body.String(), err)
	}
	return rec, resp
}

func ptr(s string) *string { return &s }

// ---------------------------------------------------------------------------
// Filter wiring
// ---------------------------------------------------------------------------

func TestListConversations_FiltersPassedToService(t *testing.T) {
	projectID := uuid.New()
	agentID := uuid.New()

	var gotFilter agentdom.ListConversationsFilter
	svc := &mockAgentSvc{
		listConversations: func(_ context.Context, filter agentdom.ListConversationsFilter, _ int) ([]*agentdom.AgentConversation, bool, error) {
			gotFilter = filter
			return nil, false, nil
		},
	}
	_, _ = doListConversations(t, svc, projectID.String(),
		"agent_id="+agentID.String()+"&status=running&cursor=some-opaque-cursor")

	if gotFilter.ProjectID == nil || *gotFilter.ProjectID != projectID {
		t.Errorf("expected ProjectID filter %v, got %v", projectID, gotFilter.ProjectID)
	}
	if !slices.Equal(gotFilter.AgentIDs, []uuid.UUID{agentID}) {
		t.Errorf("expected AgentIDs filter [%v], got %v", agentID, gotFilter.AgentIDs)
	}
	if !slices.Equal(gotFilter.Statuses, []string{"running"}) {
		t.Errorf("expected Statuses filter [%q], got %v", "running", gotFilter.Statuses)
	}
	if gotFilter.CursorAfter == nil || *gotFilter.CursorAfter != "some-opaque-cursor" {
		t.Errorf("expected CursorAfter filter %q, got %v", "some-opaque-cursor", gotFilter.CursorAfter)
	}
}

func TestListConversations_InvalidAgentIDIgnored(t *testing.T) {
	// A malformed agent_id query param should be silently dropped rather than
	// erroring the request — only valid UUIDs are added to the filter.
	var gotFilter agentdom.ListConversationsFilter
	svc := &mockAgentSvc{
		listConversations: func(_ context.Context, filter agentdom.ListConversationsFilter, _ int) ([]*agentdom.AgentConversation, bool, error) {
			gotFilter = filter
			return nil, false, nil
		},
	}
	rec, _ := doListConversations(t, svc, uuid.New().String(), "agent_id=not-a-uuid")
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if len(gotFilter.AgentIDs) != 0 {
		t.Errorf("expected AgentIDs filter to remain empty for malformed input, got %v", gotFilter.AgentIDs)
	}
}

func TestListConversations_MultiValueAgentIDAndStatus(t *testing.T) {
	agent1, agent2 := uuid.New(), uuid.New()
	var gotFilter agentdom.ListConversationsFilter
	svc := &mockAgentSvc{
		listConversations: func(_ context.Context, filter agentdom.ListConversationsFilter, _ int) ([]*agentdom.AgentConversation, bool, error) {
			gotFilter = filter
			return nil, false, nil
		},
	}
	_, _ = doListConversations(t, svc, uuid.New().String(),
		"agent_id="+agent1.String()+","+agent2.String()+"&status=running,paused")

	if !slices.Equal(gotFilter.AgentIDs, []uuid.UUID{agent1, agent2}) {
		t.Errorf("expected AgentIDs filter [%v, %v], got %v", agent1, agent2, gotFilter.AgentIDs)
	}
	if !slices.Equal(gotFilter.Statuses, []string{"running", "paused"}) {
		t.Errorf("expected Statuses filter [running paused], got %v", gotFilter.Statuses)
	}
}

func TestListConversations_TriggerTypeFilterPassedToService(t *testing.T) {
	var gotFilter agentdom.ListConversationsFilter
	svc := &mockAgentSvc{
		listConversations: func(_ context.Context, filter agentdom.ListConversationsFilter, _ int) ([]*agentdom.AgentConversation, bool, error) {
			gotFilter = filter
			return nil, false, nil
		},
	}
	_, _ = doListConversations(t, svc, uuid.New().String(), "trigger_type=task_assigned,chat_message")

	if !slices.Equal(gotFilter.TriggerTypes, []string{"task_assigned", "chat_message"}) {
		t.Errorf("expected TriggerTypes filter [task_assigned chat_message], got %v", gotFilter.TriggerTypes)
	}
}

func TestListConversations_SearchFilterPassedToService(t *testing.T) {
	var gotFilter agentdom.ListConversationsFilter
	svc := &mockAgentSvc{
		listConversations: func(_ context.Context, filter agentdom.ListConversationsFilter, _ int) ([]*agentdom.AgentConversation, bool, error) {
			gotFilter = filter
			return nil, false, nil
		},
	}
	_, _ = doListConversations(t, svc, uuid.New().String(), "search=%20fix+the+bug%20")

	if gotFilter.Search == nil || *gotFilter.Search != "fix the bug" {
		t.Errorf("expected trimmed Search filter %q, got %v", "fix the bug", gotFilter.Search)
	}
}

func TestListConversations_SearchAbsentWhenBlank(t *testing.T) {
	var gotFilter agentdom.ListConversationsFilter
	svc := &mockAgentSvc{
		listConversations: func(_ context.Context, filter agentdom.ListConversationsFilter, _ int) ([]*agentdom.AgentConversation, bool, error) {
			gotFilter = filter
			return nil, false, nil
		},
	}
	_, _ = doListConversations(t, svc, uuid.New().String(), "search=%20%20")

	if gotFilter.Search != nil {
		t.Errorf("expected nil Search filter for blank input, got %q", *gotFilter.Search)
	}
}

func TestListConversations_DateRangeFilterPassedToService(t *testing.T) {
	// A bare "YYYY-MM-DD" date is treated as a whole UTC day, inclusive on
	// both ends — so created_before=2026-01-31 becomes an exclusive bound of
	// UTC midnight on 2026-02-01. See parseCreatedAfterBound/
	// parseCreatedBeforeBound.
	var gotFilter agentdom.ListConversationsFilter
	svc := &mockAgentSvc{
		listConversations: func(_ context.Context, filter agentdom.ListConversationsFilter, _ int) ([]*agentdom.AgentConversation, bool, error) {
			gotFilter = filter
			return nil, false, nil
		},
	}
	_, _ = doListConversations(t, svc, uuid.New().String(), "created_after=2026-01-01&created_before=2026-01-31")

	wantAfter := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	wantBefore := time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)
	if gotFilter.CreatedAfter == nil || !gotFilter.CreatedAfter.Equal(wantAfter) {
		t.Errorf("expected CreatedAfter filter %v, got %v", wantAfter, gotFilter.CreatedAfter)
	}
	if gotFilter.CreatedBefore == nil || !gotFilter.CreatedBefore.Equal(wantBefore) {
		t.Errorf("expected CreatedBefore filter %v, got %v", wantBefore, gotFilter.CreatedBefore)
	}
}

func TestListConversations_DateRangeFilterAcceptsRFC3339Timestamp(t *testing.T) {
	// The frontend sends precise RFC3339 instants (computed from the user's
	// local calendar day) rather than bare dates, to avoid the UTC-day
	// mismatch a bare date would have for non-UTC users. Those must be used
	// exactly as given, with no additional whole-day adjustment.
	var gotFilter agentdom.ListConversationsFilter
	svc := &mockAgentSvc{
		listConversations: func(_ context.Context, filter agentdom.ListConversationsFilter, _ int) ([]*agentdom.AgentConversation, bool, error) {
			gotFilter = filter
			return nil, false, nil
		},
	}
	_, _ = doListConversations(t, svc, uuid.New().String(),
		"created_after="+url.QueryEscape("2026-01-01T08:00:00Z")+"&created_before="+url.QueryEscape("2026-01-31T08:00:00Z"))

	wantAfter := time.Date(2026, 1, 1, 8, 0, 0, 0, time.UTC)
	wantBefore := time.Date(2026, 1, 31, 8, 0, 0, 0, time.UTC)
	if gotFilter.CreatedAfter == nil || !gotFilter.CreatedAfter.Equal(wantAfter) {
		t.Errorf("expected CreatedAfter filter %v, got %v", wantAfter, gotFilter.CreatedAfter)
	}
	if gotFilter.CreatedBefore == nil || !gotFilter.CreatedBefore.Equal(wantBefore) {
		t.Errorf("expected CreatedBefore filter %v, got %v", wantBefore, gotFilter.CreatedBefore)
	}
}

func TestListConversations_InvalidDateRangeRejected(t *testing.T) {
	cases := []string{
		"created_after=not-a-date",
		"created_after=2026-13-40",
		"created_before=not-a-date",
	}
	for _, query := range cases {
		t.Run(query, func(t *testing.T) {
			svc := &mockAgentSvc{
				listConversations: func(_ context.Context, _ agentdom.ListConversationsFilter, _ int) ([]*agentdom.AgentConversation, bool, error) {
					t.Fatal("service should not be called for an invalid date filter")
					return nil, false, nil
				},
			}
			rec, _ := doListConversations(t, svc, uuid.New().String(), query)
			if rec.Code != http.StatusBadRequest {
				t.Errorf("expected 400, got %d: %s", rec.Code, rec.Body.String())
			}
		})
	}
}

func TestListConversations_InvalidStatusRejected(t *testing.T) {
	svc := &mockAgentSvc{
		listConversations: func(_ context.Context, _ agentdom.ListConversationsFilter, _ int) ([]*agentdom.AgentConversation, bool, error) {
			t.Fatal("service should not be called for an invalid status filter")
			return nil, false, nil
		},
	}
	rec, _ := doListConversations(t, svc, uuid.New().String(), "status=running,not-a-real-status")
	if rec.Code != http.StatusBadRequest {
		t.Errorf("expected 400, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestListConversations_InvalidTriggerTypeRejected(t *testing.T) {
	svc := &mockAgentSvc{
		listConversations: func(_ context.Context, _ agentdom.ListConversationsFilter, _ int) ([]*agentdom.AgentConversation, bool, error) {
			t.Fatal("service should not be called for an invalid trigger_type filter")
			return nil, false, nil
		},
	}
	rec, _ := doListConversations(t, svc, uuid.New().String(), "trigger_type=not-a-real-type")
	if rec.Code != http.StatusBadRequest {
		t.Errorf("expected 400, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestListConversations_NoCursorParam_FilterCursorNil(t *testing.T) {
	var gotFilter agentdom.ListConversationsFilter
	svc := &mockAgentSvc{
		listConversations: func(_ context.Context, filter agentdom.ListConversationsFilter, _ int) ([]*agentdom.AgentConversation, bool, error) {
			gotFilter = filter
			return nil, false, nil
		},
	}
	_, _ = doListConversations(t, svc, uuid.New().String(), "")
	if gotFilter.CursorAfter != nil {
		t.Errorf("expected nil CursorAfter when no cursor query param is set, got %q", *gotFilter.CursorAfter)
	}
}

// ---------------------------------------------------------------------------
// next_cursor response wiring
// ---------------------------------------------------------------------------

func TestListConversations_NextCursorPresentWhenHasMore(t *testing.T) {
	last := &agentdom.AgentConversation{ID: uuid.New(), CreatedAt: fixedTime()}
	svc := &mockAgentSvc{
		listConversations: func(_ context.Context, _ agentdom.ListConversationsFilter, _ int) ([]*agentdom.AgentConversation, bool, error) {
			return []*agentdom.AgentConversation{{ID: uuid.New(), CreatedAt: fixedTime()}, last}, true, nil
		},
	}
	_, resp := doListConversations(t, svc, uuid.New().String(), "")
	if resp.Data.NextCursor == nil || *resp.Data.NextCursor == "" {
		t.Fatal("expected non-empty next_cursor when hasMore=true")
	}
	wantCursor := agentdom.EncodeConversationCursor(last)
	if *resp.Data.NextCursor != wantCursor {
		t.Errorf("expected next_cursor encoded from the last item, got %q want %q", *resp.Data.NextCursor, wantCursor)
	}
}

func TestListConversations_NextCursorAbsentWhenNoMore(t *testing.T) {
	svc := &mockAgentSvc{
		listConversations: func(_ context.Context, _ agentdom.ListConversationsFilter, _ int) ([]*agentdom.AgentConversation, bool, error) {
			return []*agentdom.AgentConversation{{ID: uuid.New(), CreatedAt: fixedTime()}}, false, nil
		},
	}
	_, resp := doListConversations(t, svc, uuid.New().String(), "")
	if resp.Data.NextCursor != nil {
		t.Errorf("expected nil next_cursor when hasMore=false, got %q", *resp.Data.NextCursor)
	}
}

func TestListConversations_NextCursorAbsentWhenEmptyPage(t *testing.T) {
	// hasMore=true with zero items shouldn't happen in practice, but the
	// handler must not panic indexing into an empty slice.
	svc := &mockAgentSvc{
		listConversations: func(_ context.Context, _ agentdom.ListConversationsFilter, _ int) ([]*agentdom.AgentConversation, bool, error) {
			return nil, true, nil
		},
	}
	rec, resp := doListConversations(t, svc, uuid.New().String(), "")
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if resp.Data.NextCursor != nil {
		t.Errorf("expected nil next_cursor for an empty page, got %q", *resp.Data.NextCursor)
	}
}

func TestListConversations_ItemsMarshaledInOrder(t *testing.T) {
	id1, id2 := uuid.New(), uuid.New()
	svc := &mockAgentSvc{
		listConversations: func(_ context.Context, _ agentdom.ListConversationsFilter, _ int) ([]*agentdom.AgentConversation, bool, error) {
			return []*agentdom.AgentConversation{
				{ID: id1, Status: "running", CreatedAt: fixedTime()},
				{ID: id2, Status: "queued", CreatedAt: fixedTime()},
			}, false, nil
		},
	}
	_, resp := doListConversations(t, svc, uuid.New().String(), "")
	if len(resp.Data.Items) != 2 {
		t.Fatalf("expected 2 items, got %d", len(resp.Data.Items))
	}
	if resp.Data.Items[0]["id"] != id1.String() || resp.Data.Items[1]["id"] != id2.String() {
		t.Errorf("expected items in service-returned order [%s, %s], got %v", id1, id2, resp.Data.Items)
	}
}

// ---------------------------------------------------------------------------
// Error propagation
// ---------------------------------------------------------------------------

func TestListConversations_InvalidCursorReturnsBadRequest(t *testing.T) {
	svc := &mockAgentSvc{
		listConversations: func(_ context.Context, _ agentdom.ListConversationsFilter, _ int) ([]*agentdom.AgentConversation, bool, error) {
			return nil, false, agentdom.ErrConversationInvalidCursor
		},
	}
	rec, resp := doListConversations(t, svc, uuid.New().String(), "cursor=not-a-valid-cursor")
	if rec.Code != http.StatusBadRequest {
		t.Errorf("expected 400 for invalid cursor, got %d", rec.Code)
	}
	if resp.Success {
		t.Error("expected success=false in error envelope")
	}
	if resp.ErrorCode == "" {
		t.Error("expected non-empty error_code in error envelope")
	}
}

func TestListConversations_InvalidProjectIDReturnsBadRequest(t *testing.T) {
	svc := &mockAgentSvc{}
	rec, _ := doListConversations(t, svc, "not-a-uuid", "")
	if rec.Code != http.StatusBadRequest {
		t.Errorf("expected 400 for malformed project id, got %d", rec.Code)
	}
}

// ---------------------------------------------------------------------------
// UpdateConversation / DeleteConversation
// (PATCH|DELETE /projects/:projectId/conversations/:conversationId)
// ---------------------------------------------------------------------------

func doPatchConversation(t *testing.T, svc agentdom.Service, projectID, conversationID, body string) *httptest.ResponseRecorder {
	t.Helper()
	r := newConversationRouter(svc)
	req := httptest.NewRequestWithContext(context.Background(), http.MethodPatch,
		"/projects/"+projectID+"/conversations/"+conversationID, strings.NewReader(body))
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

func TestUpdateConversation_Success(t *testing.T) {
	projectID, convID := uuid.New(), uuid.New()
	var gotTitle string
	svc := &mockAgentSvc{
		updateConversationTitle: func(_ context.Context, gotProjectID, gotConvID, _ uuid.UUID, title string) (*agentdom.AgentConversation, error) {
			if gotProjectID != projectID || gotConvID != convID {
				t.Fatalf("unexpected ids project=%s conv=%s", gotProjectID, gotConvID)
			}
			gotTitle = title
			return &agentdom.AgentConversation{ID: convID, ProjectID: projectID, Title: &title}, nil
		},
	}
	rec := doPatchConversation(t, svc, projectID.String(), convID.String(), `{"title":"  Fix the login bug  "}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if gotTitle != "Fix the login bug" {
		t.Errorf("expected trimmed title %q forwarded to the service, got %q", "Fix the login bug", gotTitle)
	}
	var resp struct {
		Data struct {
			Title *string `json:"title"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.Data.Title == nil || *resp.Data.Title != "Fix the login bug" {
		t.Errorf("expected response title %q, got %v", "Fix the login bug", resp.Data.Title)
	}
}

func TestUpdateConversation_EmptyOrBlankTitleRejected(t *testing.T) {
	cases := []string{`{"title":""}`, `{"title":"   "}`, `{}`}
	for _, body := range cases {
		t.Run(body, func(t *testing.T) {
			svcCalled := false
			svc := &mockAgentSvc{
				updateConversationTitle: func(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, string) (*agentdom.AgentConversation, error) {
					svcCalled = true
					return nil, nil
				},
			}
			rec := doPatchConversation(t, svc, uuid.New().String(), uuid.New().String(), body)
			if rec.Code != http.StatusBadRequest {
				t.Errorf("expected 400, got %d: %s", rec.Code, rec.Body.String())
			}
			if svcCalled {
				t.Error("the service must not be called for an empty/blank title")
			}
		})
	}
}

func TestUpdateConversation_TooLongTitleRejected(t *testing.T) {
	svcCalled := false
	svc := &mockAgentSvc{
		updateConversationTitle: func(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, string) (*agentdom.AgentConversation, error) {
			svcCalled = true
			return nil, nil
		},
	}
	tooLong := strings.Repeat("a", handler.MaxConversationTitleLength+1)
	rec := doPatchConversation(t, svc, uuid.New().String(), uuid.New().String(), `{"title":"`+tooLong+`"}`)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("expected 400, got %d: %s", rec.Code, rec.Body.String())
	}
	if svcCalled {
		t.Error("the service must not be called for an over-length title")
	}
}

// TestUpdateConversation_MultiByteTitleWithinRuneLimitAccepted is the
// regression case for counting runes, not bytes: a 200-character Cyrillic
// title is exactly at MaxConversationTitleLength in real character count,
// but each character is 2 UTF-8 bytes — len() on the raw string would see
// 400 and wrongly reject it as "exceeds 200 characters".
func TestUpdateConversation_MultiByteTitleWithinRuneLimitAccepted(t *testing.T) {
	title := strings.Repeat("б", handler.MaxConversationTitleLength) // 200 runes, 400 bytes
	var gotTitle string
	svc := &mockAgentSvc{
		updateConversationTitle: func(_ context.Context, _, convID, _ uuid.UUID, t string) (*agentdom.AgentConversation, error) {
			gotTitle = t
			return &agentdom.AgentConversation{ID: convID, Title: &t}, nil
		},
	}
	rec := doPatchConversation(t, svc, uuid.New().String(), uuid.New().String(), `{"title":"`+title+`"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for a 200-rune (400-byte) title, got %d: %s", rec.Code, rec.Body.String())
	}
	if gotTitle != title {
		t.Errorf("expected the full title forwarded to the service, got %q", gotTitle)
	}
}

func TestUpdateConversation_NotFoundPropagates(t *testing.T) {
	svc := &mockAgentSvc{
		updateConversationTitle: func(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, string) (*agentdom.AgentConversation, error) {
			return nil, agentdom.ErrConversationNotFound
		},
	}
	rec := doPatchConversation(t, svc, uuid.New().String(), uuid.New().String(), `{"title":"New name"}`)
	if rec.Code != http.StatusNotFound {
		t.Errorf("expected 404, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestDeleteConversation_Success(t *testing.T) {
	projectID, convID := uuid.New(), uuid.New()
	var gotProjectID, gotConvID uuid.UUID
	svc := &mockAgentSvc{
		deleteConversation: func(_ context.Context, p, c, _ uuid.UUID) error {
			gotProjectID, gotConvID = p, c
			return nil
		},
	}
	r := newConversationRouter(svc)
	req := httptest.NewRequestWithContext(context.Background(), http.MethodDelete,
		"/projects/"+projectID.String()+"/conversations/"+convID.String(), nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if gotProjectID != projectID || gotConvID != convID {
		t.Errorf("expected ids project=%s conv=%s forwarded, got project=%s conv=%s", projectID, convID, gotProjectID, gotConvID)
	}
}

func TestDeleteConversation_NotFoundPropagates(t *testing.T) {
	svc := &mockAgentSvc{
		deleteConversation: func(context.Context, uuid.UUID, uuid.UUID, uuid.UUID) error {
			return agentdom.ErrConversationNotFound
		},
	}
	r := newConversationRouter(svc)
	req := httptest.NewRequestWithContext(context.Background(), http.MethodDelete,
		"/projects/"+uuid.New().String()+"/conversations/"+uuid.New().String(), nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Errorf("expected 404, got %d: %s", rec.Code, rec.Body.String())
	}
}

// ---------------------------------------------------------------------------
// ListGlobalConversations (GET /agents/conversations)
// ---------------------------------------------------------------------------

func newGlobalConversationsListRouter(svc agentdom.Service, subject string) chi.Router {
	h := handler.NewConversationHandler(svc)
	r := chi.NewRouter()
	r.Use(claimsMiddleware(subject))
	r.Get("/agents/conversations", h.ListGlobalConversations)
	return r
}

// The caller's own user id must always be forced as ActorAccountID, and
// GlobalOnly/ProjectID must never be left for the client to override via
// query params — this is the privacy boundary that keeps one user's global
// chats from leaking to another.
func TestListGlobalConversations_ScopesToCallerAndGlobalOnly(t *testing.T) {
	callerID := uuid.New()
	var gotActorAccountID uuid.UUID
	var gotFilter agentdom.ListConversationsFilter
	svc := &mockAgentSvc{
		listGlobalConversations: func(_ context.Context, actorAccountID uuid.UUID, filter agentdom.ListConversationsFilter, _ int) ([]*agentdom.AgentConversation, bool, error) {
			gotActorAccountID = actorAccountID
			gotFilter = filter
			return []*agentdom.AgentConversation{{ID: uuid.New()}}, false, nil
		},
	}
	r := newGlobalConversationsListRouter(svc, callerID.String())
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/agents/conversations", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if gotActorAccountID != callerID {
		t.Errorf("expected actorAccountID %s forced from claims, got %s", callerID, gotActorAccountID)
	}
	// The handler itself never sets GlobalOnly/ProjectID — that's the
	// service's job (see Service.ListGlobalConversations) so there's no
	// query param a client could smuggle those through with.
	if gotFilter.ProjectID != nil {
		t.Errorf("expected handler to leave ProjectID unset, got %v", gotFilter.ProjectID)
	}
}

func TestListGlobalConversations_Unauthenticated401s(t *testing.T) {
	svc := &mockAgentSvc{}
	h := handler.NewConversationHandler(svc)
	r := chi.NewRouter()
	r.Get("/agents/conversations", h.ListGlobalConversations)
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/agents/conversations", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Errorf("expected 401 with no claims in context, got %d", rec.Code)
	}
}

// ---------------------------------------------------------------------------
// Get/Stop/Pause/Heartbeat/SendMessage/Events on a single global conversation
// (GET|POST /agents/conversations/:conversationId[...])
// ---------------------------------------------------------------------------

// newGlobalConversationRouter wires every single-resource global-conversation
// route behind claims for the given subject, so ownership-enforcement tests
// can exercise each verb through the real HTTP layer.
func newGlobalConversationRouter(svc agentdom.Service, subject string) chi.Router {
	h := handler.NewConversationHandler(svc)
	r := chi.NewRouter()
	r.Use(claimsMiddleware(subject))
	r.Route("/agents/conversations/{conversationId}", func(r chi.Router) {
		r.Get("/", h.GetGlobalConversation)
		r.Get("/events", h.GetGlobalConversationEvents)
		r.Post("/stop", h.StopGlobalConversation)
		r.Post("/pause", h.PauseGlobalConversation)
		r.Post("/heartbeat", h.GlobalConversationHeartbeat)
		r.Post("/messages", h.SendGlobalConversationMessage)
		r.Patch("/", h.UpdateGlobalConversation)
		r.Delete("/", h.DeleteGlobalConversation)
	})
	return r
}

func TestGetGlobalConversationEvents_ReturnsEvents(t *testing.T) {
	convID := uuid.New()
	callerID := uuid.New()
	svc := &mockAgentSvc{
		getGlobalConversation: func(_ context.Context, id, actorAccountID uuid.UUID) (*agentdom.AgentConversation, error) {
			if id != convID {
				t.Fatalf("unexpected conversation id %s", id)
			}
			if actorAccountID != callerID {
				t.Fatalf("expected actorAccountID %s forced from claims, got %s", callerID, actorAccountID)
			}
			return &agentdom.AgentConversation{ID: convID, ActorAccountID: &callerID}, nil
		},
		listConversationEvents: func(_ context.Context, id uuid.UUID, _ agentdom.ConversationEventWindow) ([]*agentdom.AgentConversationEvent, int64, error) {
			if id != convID {
				t.Fatalf("unexpected conversation id %s", id)
			}
			return []*agentdom.AgentConversationEvent{{ID: uuid.New(), ConversationID: convID}}, 1, nil
		},
	}
	r := newGlobalConversationRouter(svc, callerID.String())
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/agents/conversations/"+convID.String()+"/events", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Data struct {
			Items []map[string]any `json:"items"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(resp.Data.Items) != 1 {
		t.Fatalf("expected 1 event, got %d", len(resp.Data.Items))
	}
}

// A conversation id that doesn't resolve to a global (project_id IS NULL)
// conversation must 404 via GetGlobalConversation's own scope check —
// ListConversationEvents must never be reached in that case, since it has
// no ownership check of its own to fall back on.
func TestGetGlobalConversationEvents_UnknownConversationNotFound(t *testing.T) {
	eventsCalled := false
	svc := &mockAgentSvc{
		getGlobalConversation: func(_ context.Context, _, _ uuid.UUID) (*agentdom.AgentConversation, error) {
			return nil, agentdom.ErrConversationNotFound
		},
		listConversationEvents: func(_ context.Context, _ uuid.UUID, _ agentdom.ConversationEventWindow) ([]*agentdom.AgentConversationEvent, int64, error) {
			eventsCalled = true
			return nil, 0, nil
		},
	}
	r := newGlobalConversationRouter(svc, uuid.New().String())
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/agents/conversations/"+uuid.New().String()+"/events", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Errorf("expected 404, got %d: %s", rec.Code, rec.Body.String())
	}
	if eventsCalled {
		t.Error("ListConversationEvents must not be called when the conversation isn't a valid global conversation")
	}
}

// ---------------------------------------------------------------------------
// Ownership enforcement — regression tests for the IDOR where a caller could
// read/stop/pause/heartbeat/message another user's global conversation
// simply by knowing its ID. Every handler below must forward the caller's
// own user ID (never a client-suppliable value) to the service, and the
// service is responsible for 404ing on a mismatch — these tests assert the
// handler side of that contract: the *right* actorAccountID reaches the mock.
// ---------------------------------------------------------------------------

func TestGetGlobalConversation_ForwardsCallerIDNotConversationOwner(t *testing.T) {
	convID := uuid.New()
	callerID := uuid.New()
	otherUsersConv := uuid.New() // the conversation's real owner — must never leak in.
	var gotActorAccountID uuid.UUID
	svc := &mockAgentSvc{
		getGlobalConversation: func(_ context.Context, _, actorAccountID uuid.UUID) (*agentdom.AgentConversation, error) {
			gotActorAccountID = actorAccountID
			// Simulate the service's real ownership check: this conversation
			// belongs to otherUsersConv, not the caller, so a correct handler
			// (forwarding callerID) gets ErrConversationNotFound back.
			if actorAccountID != otherUsersConv {
				return nil, agentdom.ErrConversationNotFound
			}
			return &agentdom.AgentConversation{ID: convID}, nil
		},
	}
	r := newGlobalConversationRouter(svc, callerID.String())
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/agents/conversations/"+convID.String(), nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if gotActorAccountID != callerID {
		t.Fatalf("handler must forward the authenticated caller's own id, got %s want %s", gotActorAccountID, callerID)
	}
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for a conversation the caller doesn't own, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestStopPauseHeartbeatGlobalConversation_ForwardCallerID(t *testing.T) {
	convID := uuid.New()
	callerID := uuid.New()

	cases := []struct {
		name   string
		method string
		path   string
	}{
		{"stop", http.MethodPost, "/stop"},
		{"pause", http.MethodPost, "/pause"},
		{"heartbeat", http.MethodPost, "/heartbeat"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var gotConvID, gotActorAccountID uuid.UUID
			svc := &mockAgentSvc{
				stopGlobalConversation: func(_ context.Context, id, actorAccountID uuid.UUID) error {
					gotConvID, gotActorAccountID = id, actorAccountID
					return agentdom.ErrConversationNotFound
				},
				pauseGlobalConversation: func(_ context.Context, id, actorAccountID uuid.UUID) error {
					gotConvID, gotActorAccountID = id, actorAccountID
					return agentdom.ErrConversationNotFound
				},
				globalHeartbeat: func(_ context.Context, id, actorAccountID uuid.UUID) error {
					gotConvID, gotActorAccountID = id, actorAccountID
					return agentdom.ErrConversationNotFound
				},
			}
			r := newGlobalConversationRouter(svc, callerID.String())
			req := httptest.NewRequestWithContext(context.Background(), tc.method, "/agents/conversations/"+convID.String()+tc.path, nil)
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)

			if gotConvID != convID {
				t.Errorf("expected conversation id %s forwarded, got %s", convID, gotConvID)
			}
			if gotActorAccountID != callerID {
				t.Errorf("expected caller id %s forwarded as actorAccountID, got %s", callerID, gotActorAccountID)
			}
			if rec.Code != http.StatusNotFound {
				t.Errorf("expected the service's not-found error to surface as 404, got %d: %s", rec.Code, rec.Body.String())
			}
		})
	}
}

func TestSendGlobalConversationMessage_ForwardsCallerIDNotBodySuppliedActor(t *testing.T) {
	convID := uuid.New()
	callerID := uuid.New()
	attackerSuppliedActor := uuid.New()
	var gotActorAccountID uuid.UUID
	svc := &mockAgentSvc{
		sendGlobalConversationMessage: func(_ context.Context, _ uuid.UUID, _ string, actorAccountID uuid.UUID, _ string) error {
			gotActorAccountID = actorAccountID
			return nil
		},
	}
	r := newGlobalConversationRouter(svc, callerID.String())
	body := `{"message":"hi","actor_account_id":"` + attackerSuppliedActor.String() + `"}`
	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost,
		"/agents/conversations/"+convID.String()+"/messages", strings.NewReader(body))
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if gotActorAccountID != callerID {
		t.Fatalf("actorAccountID must always be the authenticated caller (%s), never a client-suppliable body field (%s)", callerID, gotActorAccountID)
	}
}

// TestSendGlobalConversationMessage_RejectsInvalidContextItems pins that a
// malformed context_items payload (here: an unrecognized type) is rejected
// with 400 before the service is ever called — see
// agentdom.ValidateContextItems.
func TestSendGlobalConversationMessage_RejectsInvalidContextItems(t *testing.T) {
	convID := uuid.New()
	callerID := uuid.New()
	svcCalled := false
	svc := &mockAgentSvc{
		sendGlobalConversationMessage: func(_ context.Context, _ uuid.UUID, _ string, _ uuid.UUID, _ string) error {
			svcCalled = true
			return nil
		},
	}
	r := newGlobalConversationRouter(svc, callerID.String())
	body := `{"message":"hi","context_items":[{"type":"not-a-real-type","id":"x1","title":"x"}]}`
	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost,
		"/agents/conversations/"+convID.String()+"/messages", strings.NewReader(body))
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for an invalid context_items type, got %d: %s", rec.Code, rec.Body.String())
	}
	if svcCalled {
		t.Error("the service must not be called when context_items fails validation")
	}
}

func TestUpdateGlobalConversation_ForwardsCallerIDNotBodySuppliedActor(t *testing.T) {
	convID := uuid.New()
	callerID := uuid.New()
	var gotActorAccountID uuid.UUID
	var gotTitle string
	svc := &mockAgentSvc{
		updateGlobalConversationTitle: func(_ context.Context, id, actorAccountID uuid.UUID, title string) (*agentdom.AgentConversation, error) {
			if id != convID {
				t.Fatalf("unexpected conversation id %s", id)
			}
			gotActorAccountID = actorAccountID
			gotTitle = title
			return &agentdom.AgentConversation{ID: convID, ActorAccountID: &actorAccountID, Title: &title}, nil
		},
	}
	r := newGlobalConversationRouter(svc, callerID.String())
	req := httptest.NewRequestWithContext(context.Background(), http.MethodPatch,
		"/agents/conversations/"+convID.String(), strings.NewReader(`{"title":"Renamed chat"}`))
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if gotActorAccountID != callerID {
		t.Fatalf("actorAccountID must always be the authenticated caller (%s), got %s", callerID, gotActorAccountID)
	}
	if gotTitle != "Renamed chat" {
		t.Errorf("expected title %q forwarded to the service, got %q", "Renamed chat", gotTitle)
	}
}

func TestUpdateGlobalConversation_BlankTitleRejected(t *testing.T) {
	svcCalled := false
	svc := &mockAgentSvc{
		updateGlobalConversationTitle: func(context.Context, uuid.UUID, uuid.UUID, string) (*agentdom.AgentConversation, error) {
			svcCalled = true
			return nil, nil
		},
	}
	r := newGlobalConversationRouter(svc, uuid.New().String())
	req := httptest.NewRequestWithContext(context.Background(), http.MethodPatch,
		"/agents/conversations/"+uuid.New().String(), strings.NewReader(`{"title":"  "}`))
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Errorf("expected 400, got %d: %s", rec.Code, rec.Body.String())
	}
	if svcCalled {
		t.Error("the service must not be called for a blank title")
	}
}

func TestDeleteGlobalConversation_ForwardsCallerID(t *testing.T) {
	convID := uuid.New()
	callerID := uuid.New()
	var gotConvID, gotActorAccountID uuid.UUID
	svc := &mockAgentSvc{
		deleteGlobalConversation: func(_ context.Context, id, actorAccountID uuid.UUID) error {
			gotConvID, gotActorAccountID = id, actorAccountID
			return nil
		},
	}
	r := newGlobalConversationRouter(svc, callerID.String())
	req := httptest.NewRequestWithContext(context.Background(), http.MethodDelete, "/agents/conversations/"+convID.String(), nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if gotConvID != convID || gotActorAccountID != callerID {
		t.Errorf("expected conv=%s actor=%s forwarded, got conv=%s actor=%s", convID, callerID, gotConvID, gotActorAccountID)
	}
}

// ---------------------------------------------------------------------------
// Agent self-service conversation reads — GET /agents/me/conversations/:id
// (and its /events sibling). Distinct from both GetConversation (human
// member identity, project-scoped) and GetGlobalConversation (human actor
// identity, global-chat-only): these two authorize on the caller's verified
// agent identity alone — see agentdom.Service.GetConversationForAgent's
// doc comment for the full rule. These handler-level tests only pin the
// plumbing (identity forwarding, 401/404 mapping); the rule itself is covered by
// agent_service_test.go's TestGetConversationForAgent_* cases.
// ---------------------------------------------------------------------------

// newAgentSelfServiceConversationRouter wires GetConversationForAgent/
// GetConversationEventsForAgent behind a middleware that injects agentID
// via httpmw.WithAgentID — mirroring how the real Authn middleware attaches
// a verified X-Agent-ID to the request context (see setAPIKeyAuthContext) —
// or injects no agent identity at all when agentID is nil, to exercise the
// "agent identity required" 401 path a request with no X-Agent-ID takes.
func newAgentSelfServiceConversationRouter(svc agentdom.Service, agentID *uuid.UUID) chi.Router {
	h := handler.NewConversationHandler(svc)
	r := chi.NewRouter()
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if agentID != nil {
				r = r.WithContext(httpmw.WithAgentID(r.Context(), *agentID))
			}
			next.ServeHTTP(w, r)
		})
	})
	r.Route("/agents/me/conversations/{conversationId}", func(r chi.Router) {
		r.Get("/", h.GetConversationForAgent)
		r.Get("/events", h.GetConversationEventsForAgent)
	})
	return r
}

func TestGetConversationForAgent_NoAgentIdentity401s(t *testing.T) {
	svc := &mockAgentSvc{}
	r := newAgentSelfServiceConversationRouter(svc, nil)
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/agents/me/conversations/"+uuid.New().String(), nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 with no agent identity, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestGetConversationForAgent_ReturnsOwnConversation(t *testing.T) {
	agentID := uuid.New()
	convID := uuid.New()
	var gotAgentID uuid.UUID
	svc := &mockAgentSvc{
		getConversationForAgent: func(_ context.Context, id, callerAgentID uuid.UUID) (*agentdom.AgentConversation, error) {
			gotAgentID = callerAgentID
			if id != convID {
				t.Fatalf("unexpected conversation id %s", id)
			}
			return &agentdom.AgentConversation{ID: convID, AgentID: callerAgentID}, nil
		},
	}
	r := newAgentSelfServiceConversationRouter(svc, &agentID)
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/agents/me/conversations/"+convID.String(), nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if gotAgentID != agentID {
		t.Fatalf("handler must forward the authenticated agent's own id, got %s want %s", gotAgentID, agentID)
	}
	var resp struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.Data.ID != convID.String() {
		t.Errorf("expected conversation id %s in response, got %s", convID, resp.Data.ID)
	}
}

func TestGetConversationForAgent_DifferentAgentNotFound(t *testing.T) {
	agentID := uuid.New()
	svc := &mockAgentSvc{
		getConversationForAgent: func(_ context.Context, _, _ uuid.UUID) (*agentdom.AgentConversation, error) {
			return nil, agentdom.ErrConversationNotFound
		},
	}
	r := newAgentSelfServiceConversationRouter(svc, &agentID)
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/agents/me/conversations/"+uuid.New().String(), nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for a conversation the agent doesn't own, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestGetConversationEventsForAgent_NoAgentIdentity401s(t *testing.T) {
	svc := &mockAgentSvc{}
	r := newAgentSelfServiceConversationRouter(svc, nil)
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/agents/me/conversations/"+uuid.New().String()+"/events", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 with no agent identity, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestGetConversationEventsForAgent_ReturnsEvents(t *testing.T) {
	agentID := uuid.New()
	convID := uuid.New()
	svc := &mockAgentSvc{
		getConversationForAgent: func(_ context.Context, id, callerAgentID uuid.UUID) (*agentdom.AgentConversation, error) {
			return &agentdom.AgentConversation{ID: id, AgentID: callerAgentID}, nil
		},
		listConversationEvents: func(_ context.Context, id uuid.UUID, _ agentdom.ConversationEventWindow) ([]*agentdom.AgentConversationEvent, int64, error) {
			if id != convID {
				t.Fatalf("unexpected conversation id %s", id)
			}
			return []*agentdom.AgentConversationEvent{{ID: uuid.New(), ConversationID: convID}}, 1, nil
		},
	}
	r := newAgentSelfServiceConversationRouter(svc, &agentID)
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/agents/me/conversations/"+convID.String()+"/events", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Data struct {
			Items []map[string]any `json:"items"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(resp.Data.Items) != 1 {
		t.Fatalf("expected 1 event, got %d", len(resp.Data.Items))
	}
}

func TestGetConversationEventsForAgent_UnknownConversationNotFound(t *testing.T) {
	agentID := uuid.New()
	eventsCalled := false
	svc := &mockAgentSvc{
		getConversationForAgent: func(_ context.Context, _, _ uuid.UUID) (*agentdom.AgentConversation, error) {
			return nil, agentdom.ErrConversationNotFound
		},
		listConversationEvents: func(_ context.Context, _ uuid.UUID, _ agentdom.ConversationEventWindow) ([]*agentdom.AgentConversationEvent, int64, error) {
			eventsCalled = true
			return nil, 0, nil
		},
	}
	r := newAgentSelfServiceConversationRouter(svc, &agentID)
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/agents/me/conversations/"+uuid.New().String()+"/events", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d: %s", rec.Code, rec.Body.String())
	}
	if eventsCalled {
		t.Error("ListConversationEvents must not be called when the agent doesn't own the conversation")
	}
}

// ---------------------------------------------------------------------------
// Interrupted runs and retry
// ---------------------------------------------------------------------------

func TestListConversations_InterruptedFilter(t *testing.T) {
	reason := agentdom.InterruptReasonTimeout
	var gotFilter agentdom.ListConversationsFilter
	svc := &mockAgentSvc{
		listConversations: func(_ context.Context, filter agentdom.ListConversationsFilter, _ int) ([]*agentdom.AgentConversation, bool, error) {
			gotFilter = filter
			return []*agentdom.AgentConversation{{
				ID: uuid.New(), Status: "failed", InterruptReason: &reason, CreatedAt: fixedTime(),
			}}, false, nil
		},
	}
	rec, resp := doListConversations(t, svc, uuid.New().String(), "interrupted=true")
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if !gotFilter.Interrupted {
		t.Error("interrupted=true did not reach the filter")
	}
	if len(resp.Data.Items) != 1 || resp.Data.Items[0]["interrupt_reason"] != "timeout" {
		t.Errorf("items = %v, want one with interrupt_reason \"timeout\"", resp.Data.Items)
	}
}

func TestListConversations_InvalidInterruptedRejected(t *testing.T) {
	svc := &mockAgentSvc{
		listConversations: func(_ context.Context, _ agentdom.ListConversationsFilter, _ int) ([]*agentdom.AgentConversation, bool, error) {
			t.Fatal("service should not be called for an invalid interrupted filter")
			return nil, false, nil
		},
	}
	rec, _ := doListConversations(t, svc, uuid.New().String(), "interrupted=maybe")
	if rec.Code != http.StatusBadRequest {
		t.Errorf("expected 400, got %d: %s", rec.Code, rec.Body.String())
	}
}

func doRetryConversation(t *testing.T, svc agentdom.Service, projectID, convID uuid.UUID) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost,
		"/projects/"+projectID.String()+"/conversations/"+convID.String()+"/retry", nil)
	rec := httptest.NewRecorder()
	newConversationRouter(svc).ServeHTTP(rec, req)
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response body %q: %v", rec.Body.String(), err)
	}
	return rec, body
}

func TestRetryConversation_CreatesANewConversation(t *testing.T) {
	projectID, convID := uuid.New(), uuid.New()
	var gotProject, gotConv uuid.UUID
	svc := &mockAgentSvc{
		retryConversation: func(_ context.Context, p, c, _ uuid.UUID) (*agentdom.AgentConversation, error) {
			gotProject, gotConv = p, c
			return &agentdom.AgentConversation{
				ID: uuid.New(), ProjectID: p, Status: "queued", RetryOfConversationID: &c, CreatedAt: fixedTime(),
			}, nil
		},
	}
	rec, body := doRetryConversation(t, svc, projectID, convID)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	if gotProject != projectID || gotConv != convID {
		t.Errorf("service called with project %s conversation %s, want %s %s", gotProject, gotConv, projectID, convID)
	}
	data, _ := body["data"].(map[string]any)
	if data["retry_of_conversation_id"] != convID.String() {
		t.Errorf("retry_of_conversation_id = %v, want %s", data["retry_of_conversation_id"], convID)
	}
}

func TestRetryConversation_Conflicts(t *testing.T) {
	for _, tc := range []struct {
		err  error
		code string
	}{
		{agentdom.ErrConversationNotRetryable, "AGENT_CONVERSATION_NOT_RETRYABLE"},
		{agentdom.ErrConversationRetryInProgress, "AGENT_CONVERSATION_RETRY_IN_PROGRESS"},
	} {
		t.Run(tc.code, func(t *testing.T) {
			svc := &mockAgentSvc{
				retryConversation: func(context.Context, uuid.UUID, uuid.UUID, uuid.UUID) (*agentdom.AgentConversation, error) {
					return nil, tc.err
				},
			}
			rec, body := doRetryConversation(t, svc, uuid.New(), uuid.New())
			if rec.Code != http.StatusConflict {
				t.Fatalf("expected 409, got %d: %s", rec.Code, rec.Body.String())
			}
			if body["error_code"] != tc.code {
				t.Errorf("error_code = %v, want %s", body["error_code"], tc.code)
			}
		})
	}
}
