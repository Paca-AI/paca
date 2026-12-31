package activitysvc_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	activitydom "github.com/Paca-AI/api/internal/domain/activity"
	projectdom "github.com/Paca-AI/api/internal/domain/project"
	"github.com/Paca-AI/api/internal/events"
	activitysvc "github.com/Paca-AI/api/internal/service/activity"
)

var (
	errNotFound     = errors.New("not found")
	errForbidden    = errors.New("forbidden")
	errNotAComment  = errors.New("not a comment")
	errInvalid      = errors.New("invalid")
	errUnidentified = errors.New("unidentified")
)

var testKind = activitysvc.CommentKind{
	EntityType:           events.EntityTask,
	IDKey:                "task_id",
	TopicAdded:           "task.comment.added",
	TopicUpdated:         "task.comment.updated",
	TopicDeleted:         "task.comment.deleted",
	ErrNotFound:          errNotFound,
	ErrForbidden:         errForbidden,
	ErrNotAComment:       errNotAComment,
	ErrContentInvalid:    errInvalid,
	ErrActorUnidentified: errUnidentified,
}

// membersByUser resolves each user to a member with the same ID.
type membersByUser struct{}

func (membersByUser) FindMember(_ context.Context, _, actorID uuid.UUID) (*projectdom.ProjectMember, error) {
	return &projectdom.ProjectMember{ID: actorID}, nil
}

// recorded captures every entry recorded.
type recorded struct{ entries []activitysvc.Entry }

func (r *recorded) Record(_ context.Context, e activitysvc.Entry) { r.entries = append(r.entries, e) }

var content = json.RawMessage(`[{"type":"paragraph","content":[{"type":"text","text":"hi"}]}]`)

func newService() (*activitysvc.Service, *activitysvc.MemoryRepository, *recorded) {
	repo := activitysvc.NewMemoryRepository()
	rec := &recorded{}
	return activitysvc.New(repo, membersByUser{}, rec), repo, rec
}

func addComment(t *testing.T, svc *activitysvc.Service, projectID, author uuid.UUID) *activitydom.Activity {
	t.Helper()
	a, _, err := svc.AddComment(context.Background(), testKind, activitysvc.CommentInput{
		ProjectID: projectID, EntityID: uuid.New(), ActorID: author, Content: content,
	})
	if err != nil {
		t.Fatalf("AddComment: %v", err)
	}
	return a
}

func TestAddComment_StoresAndPublishes(t *testing.T) {
	svc, repo, rec := newService()
	projectID, author := uuid.New(), uuid.New()

	a := addComment(t, svc, projectID, author)

	stored, err := repo.FindByID(context.Background(), a.ID)
	if err != nil {
		t.Fatalf("comment not stored: %v", err)
	}
	if stored.ActivityType != activitydom.TypeComment || stored.Origin != string(events.OriginUser) {
		t.Errorf("unexpected stored comment: %+v", stored)
	}
	if len(rec.entries) != 1 || rec.entries[0].Topic != testKind.TopicAdded || !rec.entries[0].Plugins {
		t.Fatalf("expected one plugin-visible %q entry, got %+v", testKind.TopicAdded, rec.entries)
	}
	payload := rec.entries[0].Payload.(map[string]any)
	if payload["id"] != a.ID || payload["task_id"] != a.EntityIDOrNil() {
		t.Errorf("payload must carry the comment id and task_id, got %v", payload)
	}
}

func TestAddComment_InvalidContent(t *testing.T) {
	svc, _, _ := newService()
	// The last two are block arrays the web editor cannot render: every block
	// type is resolved against its schema, so an HTML tag name crashes the
	// whole task view instead of failing one comment.
	for _, c := range []string{``, `[]`, `null`, `"text"`, `{"text":"  "}`,
		`[{"type":"p","content":[{"type":"text","text":"hi"}]}]`,
		`[{"type":"paragraph","children":[{"type":"p"}]}]`,
	} {
		_, _, err := svc.AddComment(context.Background(), testKind, activitysvc.CommentInput{
			ProjectID: uuid.New(), EntityID: uuid.New(), ActorID: uuid.New(), Content: json.RawMessage(c),
		})
		if !errors.Is(err, errInvalid) {
			t.Errorf("content %q: expected the kind's invalid-content error, got %v", c, err)
		}
	}
}

func TestUpdateComment_OnlyAuthor(t *testing.T) {
	svc, _, _ := newService()
	projectID, author := uuid.New(), uuid.New()
	a := addComment(t, svc, projectID, author)
	entityID := a.EntityIDOrNil()

	if _, err := svc.UpdateComment(context.Background(), testKind, a.ID, projectID, entityID, uuid.New(), content); !errors.Is(err, errForbidden) {
		t.Fatalf("expected forbidden for a non-author, got %v", err)
	}
	if _, err := svc.UpdateComment(context.Background(), testKind, a.ID, projectID, entityID, author, content); err != nil {
		t.Fatalf("author update failed: %v", err)
	}
}

func TestComment_OtherProjectOrKindIsNotFound(t *testing.T) {
	svc, _, _ := newService()
	projectID, author := uuid.New(), uuid.New()
	a := addComment(t, svc, projectID, author)
	entityID := a.EntityIDOrNil()

	if err := svc.DeleteComment(context.Background(), testKind, a.ID, uuid.New(), entityID, author); !errors.Is(err, errNotFound) {
		t.Errorf("cross-project delete: expected not found, got %v", err)
	}
	if _, err := svc.UpdateComment(context.Background(), testKind, a.ID, projectID, uuid.New(), author, content); !errors.Is(err, errNotFound) {
		t.Errorf("wrong entity update: expected not found, got %v", err)
	}
	if err := svc.DeleteComment(context.Background(), testKind, a.ID, projectID, uuid.New(), author); !errors.Is(err, errNotFound) {
		t.Errorf("wrong entity delete: expected not found, got %v", err)
	}
	docKind := testKind
	docKind.EntityType = events.EntityDoc
	if err := svc.DeleteComment(context.Background(), docKind, a.ID, projectID, entityID, author); !errors.Is(err, errNotFound) {
		t.Errorf("a task comment addressed as a doc comment: expected not found, got %v", err)
	}
	if err := svc.DeleteComment(context.Background(), testKind, uuid.New(), projectID, entityID, author); !errors.Is(err, errNotFound) {
		t.Errorf("unknown id: expected not found, got %v", err)
	}
}

func TestDeleteComment_ThenEditIsNotFound(t *testing.T) {
	svc, repo, _ := newService()
	projectID, author := uuid.New(), uuid.New()
	a := addComment(t, svc, projectID, author)
	entityID := a.EntityIDOrNil()

	if err := svc.DeleteComment(context.Background(), testKind, a.ID, projectID, entityID, author); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if items, _, _ := repo.ListForEntity(context.Background(), "task", entityID, nil, 10); len(items) != 0 {
		t.Errorf("deleted comment still on the timeline")
	}
	if _, err := svc.UpdateComment(context.Background(), testKind, a.ID, projectID, entityID, author, content); !errors.Is(err, errNotFound) {
		t.Errorf("editing a deleted comment: expected not found, got %v", err)
	}
}

func TestNotAComment(t *testing.T) {
	svc, repo, _ := newService()
	projectID := uuid.New()
	entityID := uuid.New()
	id := uuid.New()
	_ = repo.Create(context.Background(), &activitydom.Activity{
		ID: id, ProjectID: projectID, EntityType: "task", EntityID: &entityID, ActivityType: "task.created",
	})
	if err := svc.DeleteComment(context.Background(), testKind, id, projectID, entityID, uuid.New()); !errors.Is(err, errNotAComment) {
		t.Errorf("expected not-a-comment, got %v", err)
	}
}

func TestList_FiltersAndPaginates(t *testing.T) {
	svc, repo, _ := newService()
	projectID := uuid.New()
	for i := 0; i < 3; i++ {
		_ = repo.Create(context.Background(), &activitydom.Activity{ID: uuid.New(), ProjectID: projectID, EntityType: "sprint", ActivityType: "sprint.created"})
	}
	_ = repo.Create(context.Background(), &activitydom.Activity{ID: uuid.New(), ProjectID: projectID, EntityType: "task", ActivityType: "task.created"})
	_ = repo.Create(context.Background(), &activitydom.Activity{ID: uuid.New(), ProjectID: uuid.New(), EntityType: "sprint", ActivityType: "sprint.created"})

	page, more, err := svc.List(context.Background(), activitydom.ListFilter{ProjectID: projectID, EntityTypes: []string{"sprint"}}, 2)
	if err != nil || len(page) != 2 || !more {
		t.Fatalf("expected a full first page with more, got %d items more=%v err=%v", len(page), more, err)
	}
	cur, _ := activitydom.DecodeCursor(activitydom.EncodeCursor(page[1]))
	rest, more, _ := svc.List(context.Background(), activitydom.ListFilter{ProjectID: projectID, EntityTypes: []string{"sprint"}, Cursor: cur}, 2)
	if len(rest) != 1 || more {
		t.Fatalf("expected the last sprint entry on page two, got %d more=%v", len(rest), more)
	}
}

func TestDiscardAndNilRecorderAreSafe(t *testing.T) {
	activitysvc.Discard.Record(context.Background(), activitysvc.Entry{Topic: "x"})
	activitysvc.NewRecorder(nil).Record(context.Background(), activitysvc.Entry{Topic: "x"})
	activitysvc.New(activitysvc.NewMemoryRepository(), nil, nil).Record(context.Background(), activitysvc.Entry{Topic: "x"})
}

func TestListForEntity_NewestFirstAcrossPagesAndRejectsBadCursor(t *testing.T) {
	svc, repo, _ := newService()
	ctx := context.Background()
	project, entity := uuid.New(), uuid.New()
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	var ids []uuid.UUID
	for i := 0; i < 5; i++ {
		a := &activitydom.Activity{
			ID: uuid.New(), ProjectID: project, EntityType: string(events.EntityTask), EntityID: &entity,
			ActivityType: "task.updated", Content: json.RawMessage(`{}`),
			CreatedAt: base.Add(time.Duration(i) * time.Minute),
		}
		a.UpdatedAt = a.CreatedAt
		if err := repo.Create(ctx, a); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, a.ID)
	}
	// An entry for another entity must never leak in.
	other := uuid.New()
	if err := repo.Create(ctx, &activitydom.Activity{ID: uuid.New(), ProjectID: project, EntityType: string(events.EntityTask), EntityID: &other, ActivityType: "task.updated", Content: json.RawMessage(`{}`), CreatedAt: base}); err != nil {
		t.Fatal(err)
	}

	var got []uuid.UUID
	var cursor *string
	for pages := 0; ; pages++ {
		if pages > 5 {
			t.Fatal("pagination did not terminate")
		}
		items, next, err := svc.ListForEntity(ctx, events.EntityTask, entity, cursor, 2)
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range items {
			got = append(got, a.ID)
		}
		if next == nil {
			break
		}
		cursor = next
	}
	want := []uuid.UUID{ids[4], ids[3], ids[2], ids[1], ids[0]}
	if len(got) != len(want) {
		t.Fatalf("got %d entries, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("order mismatch at %d: got %v want %v", i, got, want)
		}
	}

	bad := "not-a-cursor"
	if _, _, err := svc.ListForEntity(ctx, events.EntityTask, entity, &bad, 2); !errors.Is(err, activitydom.ErrInvalidCursor) {
		t.Fatalf("bad cursor err = %v", err)
	}
}

// membersWithList adds ListAllMembers so mention linking has someone to link.
type membersWithList struct {
	membersByUser
	list []*projectdom.ProjectMember
}

func (m membersWithList) ListAllMembers(context.Context, uuid.UUID) ([]*projectdom.ProjectMember, error) {
	return m.list, nil
}

func TestAddComment_LinksPlainTextMentions(t *testing.T) {
	agentID, userID, memberID := uuid.New(), uuid.New(), uuid.New()
	svc := activitysvc.New(activitysvc.NewMemoryRepository(), membersWithList{list: []*projectdom.ProjectMember{
		{ID: memberID, AccountID: agentID, MemberType: "agent", AgentID: &agentID, Username: "claude4", FullName: "Assistant (QA)"},
		{ID: uuid.New(), AccountID: userID, UserID: userID, MemberType: "human", Username: "admin", FullName: "Admin"},
	}}, nil)
	suffix := ". see #Login (id: " + uuid.New().String() + ") mail a@admin.com @nobody"
	text := `@Assistant (QA) (id: ` + memberID.String() + `) hi @admin` + suffix
	raw, _ := json.Marshal([]any{map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": text, "styles": map[string]any{}}}}})

	a, _, err := svc.AddComment(context.Background(), testKind, activitysvc.CommentInput{
		ProjectID: uuid.New(), EntityID: uuid.New(), ActorID: uuid.New(), Content: raw,
	})
	if err != nil {
		t.Fatalf("AddComment: %v", err)
	}
	var blocks []struct {
		Content []struct {
			Type  string         `json:"type"`
			Text  string         `json:"text"`
			Props map[string]any `json:"props"`
		} `json:"content"`
	}
	if err := json.Unmarshal(a.Content, &blocks); err != nil {
		t.Fatal(err)
	}
	c := blocks[0].Content
	if len(c) != 4 || c[0].Type != "teamMention" || c[0].Props["id"] != agentID.String() || c[0].Props["name"] != "Assistant (QA)" {
		t.Fatalf("agent mention not linked by agent id: %+v", c)
	}
	if c[1].Text != " hi " || c[2].Type != "teamMention" || c[2].Props["id"] != userID.String() {
		t.Fatalf("user mention not linked: %+v", c)
	}
	if c[3].Text != suffix {
		t.Fatalf("unknown/e-mail text altered: %q", c[3].Text)
	}
}

func TestAddComment_LinkMentionsIgnoresNilUUIDAndHonorsCodeBool(t *testing.T) {
	agentID, userID, memberID := uuid.New(), uuid.New(), uuid.New()
	svc := activitysvc.New(activitysvc.NewMemoryRepository(), membersWithList{list: []*projectdom.ProjectMember{
		// Agent members have UserID == uuid.Nil.
		{ID: memberID, AccountID: agentID, MemberType: "agent", AgentID: &agentID, Username: "claude4", FullName: "Claude Agent 4"},
		{ID: uuid.New(), AccountID: userID, UserID: userID, MemberType: "human", Username: "admin", FullName: "Admin"},
	}}, nil)

	nilMention := "@Fake (id: " + uuid.Nil.String() + ") "
	raw, _ := json.Marshal([]any{map[string]any{
		"type": "paragraph",
		"content": []any{
			map[string]any{"type": "text", "text": nilMention, "styles": map[string]any{}},
			map[string]any{"type": "text", "text": "@admin", "styles": map[string]any{"code": false}},
			map[string]any{"type": "text", "text": " @admin", "styles": map[string]any{"code": true}},
		},
	}})

	a, _, err := svc.AddComment(context.Background(), testKind, activitysvc.CommentInput{
		ProjectID: uuid.New(), EntityID: uuid.New(), ActorID: uuid.New(), Content: raw,
	})
	if err != nil {
		t.Fatalf("AddComment: %v", err)
	}

	var blocks []struct {
		Content []struct {
			Type  string         `json:"type"`
			Text  string         `json:"text"`
			Props map[string]any `json:"props"`
		} `json:"content"`
	}
	if err := json.Unmarshal(a.Content, &blocks); err != nil {
		t.Fatal(err)
	}
	c := blocks[0].Content
	if len(c) != 3 {
		t.Fatalf("expected 3 inline nodes, got %d: %+v", len(c), c)
	}
	if c[0].Type != "text" || c[0].Text != nilMention {
		t.Fatalf("nil UUID mention must stay plain text, got %+v", c[0])
	}
	if c[1].Type != "teamMention" || c[1].Props["id"] != userID.String() {
		t.Fatalf("code:false mention should link to admin, got %+v", c[1])
	}
	if c[2].Type != "text" || c[2].Text != " @admin" {
		t.Fatalf("code:true mention must stay plain text, got %+v", c[2])
	}
}

// A task, document or comment reference after a username has an id of its own, which isn't the member's.
func TestAddComment_LinksUsernameBeforeReference(t *testing.T) {
	userID := uuid.New()
	svc := activitysvc.New(activitysvc.NewMemoryRepository(), membersWithList{list: []*projectdom.ProjectMember{
		{ID: uuid.New(), AccountID: userID, UserID: userID, MemberType: "human", Username: "admin", FullName: "Admin"},
	}}, nil)
	for _, tc := range []struct {
		text  string
		links bool
	}{
		{"@admin see #Login (id: %s)", true},
		{"@admin see 📄 Setup (id: %s)", true},
		{"@admin see [Comment reference (id: %s)]", true},
		{"@admin Smith (id: %s) is nobody here", false},
	} {
		text := fmt.Sprintf(tc.text, uuid.New())
		raw, _ := json.Marshal([]any{map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": text, "styles": map[string]any{}}}}})
		a, _, err := svc.AddComment(context.Background(), testKind, activitysvc.CommentInput{
			ProjectID: uuid.New(), EntityID: uuid.New(), ActorID: uuid.New(), Content: raw,
		})
		if err != nil {
			t.Fatal(err)
		}
		linked := strings.Contains(string(a.Content), "teamMention") && strings.Contains(string(a.Content), userID.String())
		if linked != tc.links {
			t.Errorf("%q: linked %t, stored %s", text, linked, a.Content)
		}
	}
}
