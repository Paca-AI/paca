package postgres

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"

	taskdom "github.com/Paca-AI/api/internal/domain/task"
	"github.com/Paca-AI/api/internal/platform/authz/iam"
)

func TestTaskLinkRepository_ListTaskLinks_Pages(t *testing.T) {
	db := newIAMPGTestDB(t)
	fx := newIAMFx(t, db)
	repo := NewTaskLinkRepository(db)
	project := fx.project()
	base := time.Now().UTC().Add(-time.Hour)

	hub := uuid.New()
	pgExec(t, db, `INSERT INTO tasks (id, project_id, task_number, title) VALUES ($1,$2,1,'hub')`, hub, project)
	var want []uuid.UUID // oldest first
	for i := 0; i < 5; i++ {
		other := uuid.New()
		pgExec(t, db, `INSERT INTO tasks (id, project_id, task_number, title) VALUES ($1,$2,$3,$4)`, other, project, i+2, fmt.Sprintf("other-%d", i))
		link := uuid.New()
		src, dst := hub, other
		if i%2 == 1 { // the hub is the target of some links
			src, dst = other, hub
		}
		pgExec(t, db, `INSERT INTO task_links (id, source_task_id, target_task_id, link_type, created_at) VALUES ($1,$2,$3,'relates_to',$4)`,
			link, src, dst, base.Add(time.Duration(i)*time.Minute))
		want = append(want, link)
	}
	// A link to a deleted task is not listed or counted.
	gone := uuid.New()
	pgExec(t, db, `INSERT INTO tasks (id, project_id, task_number, title, deleted_at) VALUES ($1,$2,99,'gone',now())`, gone, project)
	pgExec(t, db, `INSERT INTO task_links (id, source_task_id, target_task_id, link_type) VALUES ($1,$2,$3,'blocks')`, uuid.New(), hub, gone)

	var got []uuid.UUID
	var cursor *string
	for range 10 {
		page, hasMore, total, err := repo.ListTaskLinks(t.Context(), hub, cursor, 2)
		if err != nil {
			t.Fatal(err)
		}
		if total != 5 {
			t.Fatalf("total = %d, want 5", total)
		}
		for _, l := range page {
			got = append(got, l.ID)
			if l.LinkedTask == nil || l.LinkedTask.AssigneeIDs == nil || l.DisplayLinkType == "" {
				t.Fatalf("link must carry its linked task and display type: %+v", l)
			}
		}
		if !hasMore {
			break
		}
		c := taskdom.EncodeLinkCursor(page[len(page)-1])
		cursor = &c
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("paged links = %v, want %v", got, want)
	}
	if all, err := repo.ListAllTaskLinks(t.Context(), hub); err != nil || len(all) != 5 {
		t.Fatalf("ListAllTaskLinks = %d err=%v", len(all), err)
	}
	bad := "!!"
	if _, _, _, err := repo.ListTaskLinks(t.Context(), hub, &bad, 2); !errors.Is(err, taskdom.ErrInvalidCursor) {
		t.Fatalf("bad cursor err = %v", err)
	}
}

func TestTaskLinkRepository_ListProjectTaskLinks_Pages(t *testing.T) {
	db := newIAMPGTestDB(t)
	fx := newIAMFx(t, db)
	repo := NewTaskLinkRepository(db)
	project := fx.project()
	base := time.Now().UTC().Add(-time.Hour)

	var tasks []uuid.UUID
	for i := 0; i < 6; i++ {
		id := uuid.New()
		pgExec(t, db, `INSERT INTO tasks (id, project_id, task_number, title) VALUES ($1,$2,$3,$4)`, id, project, i+1, fmt.Sprintf("t-%d", i))
		tasks = append(tasks, id)
	}
	var want []uuid.UUID // oldest first
	for i := 0; i < 5; i++ {
		link := uuid.New()
		pgExec(t, db, `INSERT INTO task_links (id, source_task_id, target_task_id, link_type, created_at) VALUES ($1,$2,$3,'blocks',$4)`,
			link, tasks[i], tasks[i+1], base.Add(time.Duration(i)*time.Minute))
		want = append(want, link)
	}

	var got []uuid.UUID
	var cursor *string
	for range 10 {
		page, hasMore, err := repo.ListProjectTaskLinks(t.Context(), project, taskdom.LinkTypeBlocks, cursor, 2)
		if err != nil {
			t.Fatal(err)
		}
		for _, l := range page {
			got = append(got, l.ID)
			if l.LinkType != taskdom.LinkTypeBlocks || l.LinkedTask != nil {
				t.Fatalf("unexpected link shape: %+v", l)
			}
		}
		if !hasMore {
			break
		}
		c := taskdom.EncodeLinkCursor(page[len(page)-1])
		cursor = &c
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("paged links = %v, want %v", got, want)
	}
	bad := "!!"
	if _, _, err := repo.ListProjectTaskLinks(t.Context(), project, taskdom.LinkTypeBlocks, &bad, 2); !errors.Is(err, taskdom.ErrInvalidCursor) {
		t.Fatalf("bad cursor err = %v", err)
	}
}

// A link to a task the scope denies is still listed, but as a bare reference:
// nothing about the task leaks.
func TestTaskLinkRepository_ListTaskLinks_RestrictedTask(t *testing.T) {
	db := newIAMPGTestDB(t)
	fx := newIAMFx(t, db)
	repo := NewTaskLinkRepository(db)
	project := fx.project()

	hub, open, hidden := uuid.New(), uuid.New(), uuid.New()
	pgExec(t, db, `INSERT INTO tasks (id, project_id, task_number, title) VALUES ($1,$2,1,'hub')`, hub, project)
	pgExec(t, db, `INSERT INTO tasks (id, project_id, task_number, title) VALUES ($1,$2,2,'open')`, open, project)
	pgExec(t, db, `INSERT INTO tasks (id, project_id, task_number, title) VALUES ($1,$2,3,'secret title')`, hidden, project)
	pgExec(t, db, `INSERT INTO task_links (id, source_task_id, target_task_id, link_type, created_at) VALUES ($1,$2,$3,'relates_to', now() - interval '2 minute')`, uuid.New(), hub, open)
	pgExec(t, db, `INSERT INTO task_links (id, source_task_id, target_task_id, link_type, created_at) VALUES ($1,$2,$3,'relates_to', now() - interval '1 minute')`, uuid.New(), hub, hidden)

	check := func(name string, scope *iam.Node, wantOpenRestricted bool) {
		t.Helper()
		ctx := iam.WithScope(t.Context(), "task", scope)
		links, _, total, err := repo.ListTaskLinks(ctx, hub, nil, 10)
		if err != nil || total != 2 || len(links) != 2 {
			t.Fatalf("%s: %v total=%d n=%d", name, err, total, len(links))
		}
		o, h := links[0].LinkedTask, links[1].LinkedTask
		if o.ID != open || o.Restricted != wantOpenRestricted || (!wantOpenRestricted && o.Title != "open") {
			t.Fatalf("%s: open task = %+v", name, o)
		}
		if links[1].DisplayLinkType != "relates_to" {
			t.Fatalf("%s: restricted link lost its label: %q", name, links[1].DisplayLinkType)
		}
		if h.ID != hidden || !h.Restricted || h.Title != "" || h.TaskNumber != 0 {
			t.Fatalf("%s: hidden task leaked: %+v", name, h)
		}
	}
	check("deny one", iam.Not(&iam.Node{Kind: iam.NodeCond, Key: "resource.id", Op: "In", Values: []string{hidden.String()}}), false)
	check("deny all", iam.False(), true)
}
