package integration_test

// Test for migrations/000109_workspace_unique_agent_handles.sql: seeds
// duplicate live handles across projects and global scope, applies the
// migration, and checks deterministic renaming plus the workspace-wide
// uniqueness trigger (including soft-delete reuse and restore rejection).
//
// Needs a disposable Postgres: set PACA_TEST_PG_DSN (see iam_migration_test.go).

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	agentdom "github.com/Paca-AI/api/internal/domain/agent"
	"github.com/Paca-AI/api/internal/platform/database"
	postgresrepo "github.com/Paca-AI/api/internal/repository/postgres"
)

const workspaceAgentHandlesMigrationFile = "000109_workspace_unique_agent_handles.sql"

func TestWorkspaceUniqueAgentHandlesMigration(t *testing.T) {
	db := newMigrationTestDB(t)
	if err := database.RunMigrationsFS(db, migrationsBefore(t, workspaceAgentHandlesMigrationFile)); err != nil {
		t.Fatalf("apply earlier migrations: %v", err)
	}

	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(t.Context(), q, args...); err != nil {
			t.Fatalf("exec %q: %v", q, err)
		}
	}
	insertAgent := func(id uuid.UUID, project any, handle string, created time.Time) error {
		if _, err := db.ExecContext(t.Context(),
			`INSERT INTO accounts (id, kind, name, created_at) VALUES ($1,'agent','A',$2)`,
			id, created); err != nil {
			return err
		}
		_, err := db.ExecContext(t.Context(),
			`INSERT INTO agents (id, project_id, handle, llm_provider, llm_model, llm_api_key_secret)
			 VALUES ($1,$2,$3,'a','m','s')`,
			id, project, handle)
		return err
	}
	expectHandleConflict := func(name string, err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), "uq_agents_handle") &&
			!strings.Contains(err.Error(), "duplicate live account") {
			t.Errorf("%s: want a workspace handle conflict, got %v", name, err)
		}
	}

	p1, p2 := uuid.New(), uuid.New()
	exec(`INSERT INTO projects (id, name) VALUES ($1,'P1'), ($2,'P2')`, p1, p2)

	oldest := uuid.New()
	existingSuffix := uuid.New()
	second := uuid.New()
	global := uuid.New()
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := insertAgent(oldest, p1, "reviewer", base); err != nil {
		t.Fatal(err)
	}
	if err := insertAgent(existingSuffix, p2, "reviewer-2", base.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := insertAgent(second, p2, "reviewer", base.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := insertAgent(global, nil, "reviewer", base.Add(3*time.Minute)); err != nil {
		t.Fatal(err)
	}

	if err := database.RunMigrationsFS(db, migrationsThrough(t, workspaceAgentHandlesMigrationFile)); err != nil {
		t.Fatalf("apply %s: %v", workspaceAgentHandlesMigrationFile, err)
	}

	t.Run("duplicate live handles are renamed deterministically", func(t *testing.T) {
		want := map[uuid.UUID]string{
			oldest:         "reviewer",
			existingSuffix: "reviewer-2",
			second:         "reviewer-3",
			global:         "reviewer-4",
		}
		for id, expected := range want {
			var got string
			if err := db.QueryRowContext(t.Context(), `SELECT handle FROM agents WHERE id = $1`, id).Scan(&got); err != nil {
				t.Fatalf("read handle %s: %v", id, err)
			}
			if got != expected {
				t.Errorf("agent %s handle = %q, want %q", id, got, expected)
			}
		}
	})

	t.Run("workspace-wide handle uniqueness is enforced by the trigger", func(t *testing.T) {
		expectHandleConflict("duplicate project handle", insertAgent(uuid.New(), p2, "reviewer", time.Now()))
		expectHandleConflict("duplicate global handle", insertAgent(uuid.New(), nil, "reviewer-2", time.Now()))
		if err := insertAgent(uuid.New(), p1, "fresh-handle", time.Now()); err != nil {
			t.Errorf("a new unique handle should be accepted: %v", err)
		}
	})

	t.Run("soft-deleted handles can be reused and restore is rejected", func(t *testing.T) {
		exec(`UPDATE accounts SET deleted_at = now() WHERE id = $1`, oldest)
		if err := insertAgent(uuid.New(), p1, "reviewer", time.Now()); err != nil {
			t.Fatalf("reusing a soft-deleted handle: %v", err)
		}
		_, err := db.ExecContext(t.Context(), `UPDATE accounts SET deleted_at = NULL WHERE id = $1`, oldest)
		expectHandleConflict("restoring duplicate handle", err)
	})

	t.Run("repository maps the trigger violation to ErrAgentHandleTaken", func(t *testing.T) {
		repo := postgresrepo.NewAgentRepository(sqlx.NewDb(db, "pgx"))
		agent, err := repo.FindAgentByID(t.Context(), second)
		if err != nil {
			t.Fatalf("find agent: %v", err)
		}
		agent.Handle = "reviewer-2"
		if err := repo.UpdateAgent(t.Context(), agent); !errors.Is(err, agentdom.ErrAgentHandleTaken) {
			t.Fatalf("UpdateAgent duplicate handle error = %v, want ErrAgentHandleTaken", err)
		}
	})
}
