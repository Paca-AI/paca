package integration_test

// Test for migrations/000111_add_documents_locked_by.sql: a lock written
// before locked_by existed is assigned to the document's last editor; unlocked
// rows and a locked row with no editor stay NULL.
//
// Needs a disposable Postgres: set PACA_TEST_PG_DSN (see iam_migration_test.go).

import (
	"database/sql"
	"testing"

	"github.com/google/uuid"

	"github.com/Paca-AI/api/internal/platform/database"
)

const documentsLockedByMigrationFile = "000111_add_documents_locked_by.sql"

func TestDocumentsLockedByMigrationBackfill(t *testing.T) {
	db := newMigrationTestDB(t)
	if err := database.RunMigrationsFS(db, migrationsBefore(t, documentsLockedByMigrationFile)); err != nil {
		t.Fatalf("apply earlier migrations: %v", err)
	}

	// documents.updated_by is a project member id; locked_by is the member's account id.
	project, editor, member := uuid.New(), uuid.New(), uuid.New()
	mustExec(t, db, `INSERT INTO projects (id, name) VALUES ($1,'P')`, project)
	mustExec(t, db, `INSERT INTO accounts (id, kind, name) VALUES ($1,'agent','A')`, editor)
	mustExec(t, db, `INSERT INTO project_members (id, project_id, account_id) VALUES ($1,$2,$3)`, member, project, editor)
	insert := func(locked bool, updatedBy any) uuid.UUID {
		id := uuid.New()
		mustExec(t, db, `INSERT INTO documents (id, project_id, title, source_locked, updated_by) VALUES ($1,$2,'d',$3,$4)`,
			id, project, locked, updatedBy)
		return id
	}
	lockedEdited := insert(true, member)
	lockedNoEditor := insert(true, nil)
	unlocked := insert(false, member)

	seq := func(id uuid.UUID) int64 {
		var v int64
		if err := db.QueryRowContext(t.Context(), `SELECT seq FROM documents WHERE id = $1`, id).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	seqBefore := seq(lockedEdited)

	if err := database.RunMigrationsFS(db, migrationsThrough(t, documentsLockedByMigrationFile)); err != nil {
		t.Fatalf("apply %s: %v", documentsLockedByMigrationFile, err)
	}

	// The backfill is not a change a client can see, so it must not renumber
	// the row into the change feed.
	if got := seq(lockedEdited); got != seqBefore {
		t.Errorf("backfilled doc: seq = %d, want it unchanged at %d", got, seqBefore)
	}

	lockedBy := func(id uuid.UUID) sql.NullString {
		var v sql.NullString
		if err := db.QueryRowContext(t.Context(), `SELECT locked_by::text FROM documents WHERE id = $1`, id).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	if got := lockedBy(lockedEdited); !got.Valid || got.String != editor.String() {
		t.Errorf("locked doc: locked_by = %v, want its last editor %s", got, editor)
	}
	if got := lockedBy(lockedNoEditor); got.Valid {
		t.Errorf("locked doc with no editor: locked_by = %v, want NULL", got)
	}
	if got := lockedBy(unlocked); got.Valid {
		t.Errorf("unlocked doc: locked_by = %v, want NULL", got)
	}
}
