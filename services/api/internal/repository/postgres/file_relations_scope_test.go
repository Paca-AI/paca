package postgres

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/Paca-AI/api/internal/platform/authz/iam"
)

func TestFileRelationsTaskQuery_AppliesTaskScope(t *testing.T) {
	projectID, fileID := uuid.New(), uuid.New()

	t.Run("unscoped context leaves query unrestricted", func(t *testing.T) {
		q, args, skip, err := fileRelationsTaskQuery(context.Background(), projectID, fileID)
		if err != nil || skip {
			t.Fatalf("skip=%v err=%v", skip, err)
		}
		if len(args) != 2 {
			t.Fatalf("args len = %d, want 2", len(args))
		}
		if !strings.Contains(q, "JOIN tasks ON tasks.id = att.task_id") {
			t.Fatalf("query must expose unaliased tasks table for taskScopeColumns: %s", q)
		}
	})

	t.Run("deny-all task scope skips query", func(t *testing.T) {
		ctx := iam.WithScope(context.Background(), "task", iam.False())
		q, args, skip, err := fileRelationsTaskQuery(ctx, projectID, fileID)
		if err != nil || !skip || q != "" || args != nil {
			t.Fatalf("q=%q args=%v skip=%v err=%v", q, args, skip, err)
		}
	})

	t.Run("restricted task scope appends predicate with $3 arg", func(t *testing.T) {
		ctx := iam.WithScope(context.Background(), "task", condNode("task.sprint_id", "In", "s1"))
		q, args, skip, err := fileRelationsTaskQuery(ctx, projectID, fileID)
		if err != nil || skip {
			t.Fatalf("skip=%v err=%v", skip, err)
		}
		if len(args) != 3 {
			t.Fatalf("args = %v, want 3 args", args)
		}
		if !strings.Contains(q, "tasks.sprint_id") || !strings.Contains(q, "$3") {
			t.Fatalf("expected sprint scope using $3 in query: %s", q)
		}
	})

	t.Run("unmappable task attribute fails closed", func(t *testing.T) {
		ctx := iam.WithScope(context.Background(), "task", condNode("task.unknown", "In", "x"))
		if _, _, _, err := fileRelationsTaskQuery(ctx, projectID, fileID); err == nil {
			t.Fatal("expected error for unmappable task condition")
		}
	})

	t.Run("deny-all task and doc scopes return empty relations without touching DB", func(t *testing.T) {
		ctx := iam.WithScope(context.Background(), "task", iam.False())
		ctx = iam.WithScope(ctx, "doc", iam.False())
		repo := NewFileRepository(nil)
		rel, err := repo.Relations(ctx, projectID, fileID)
		if err != nil {
			t.Fatalf("Relations() err = %v", err)
		}
		if rel.Task != nil || len(rel.Documents) != 0 {
			t.Fatalf("Relations() = %+v, want empty", rel)
		}
	})
}
