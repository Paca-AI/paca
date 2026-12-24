package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Paca-AI/api/internal/platform/authz/iam"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jmoiron/sqlx"

	roledom "github.com/Paca-AI/api/internal/domain/role"
)

// RoleRepository is the sqlx implementation of roledom.Repository over the
// roles and role_attachments tables.
type RoleRepository struct {
	db *sqlx.DB
}

// NewRoleRepository returns a RoleRepository.
func NewRoleRepository(db *sqlx.DB) *RoleRepository { return &RoleRepository{db: db} }

var _ roledom.Repository = (*RoleRepository)(nil)

// Advisory lock keys (transaction-scoped) that serialise the operations whose
// invariants span rows: the set of platform-wide full-access holders, and the
// single default role.
const (
	lockWildcardHolders = "paca.iam.wildcard_holders"
	lockDefaultRole     = "paca.iam.default_role"
)

type roleRecord struct {
	ID              string    `db:"id"`
	Name            string    `db:"name"`
	Description     string    `db:"description"`
	Policy          []byte    `db:"policy"`
	ProjectID       *string   `db:"project_id"`
	IsSystem        bool      `db:"is_system"`
	IsDefault       bool      `db:"is_default"`
	AttachmentCount int       `db:"attachment_count"`
	CreatedAt       time.Time `db:"created_at"`
	UpdatedAt       time.Time `db:"updated_at"`
}

const roleCols = `r.id, r.name, r.description, r.policy, r.project_id, r.is_system, r.is_default, r.created_at, r.updated_at`

func (rec *roleRecord) entity() (*roledom.Role, error) {
	id, err := uuid.Parse(rec.ID)
	if err != nil {
		return nil, fmt.Errorf("role repo: bad role id %q: %w", rec.ID, err)
	}
	r := &roledom.Role{
		ID: id, Name: rec.Name, Description: rec.Description, Policy: rec.Policy,
		IsSystem: rec.IsSystem, IsDefault: rec.IsDefault, AttachmentCount: rec.AttachmentCount,
		CreatedAt: rec.CreatedAt, UpdatedAt: rec.UpdatedAt,
	}
	if rec.ProjectID != nil {
		p, err := uuid.Parse(*rec.ProjectID)
		if err != nil {
			return nil, fmt.Errorf("role repo: bad project id %q: %w", *rec.ProjectID, err)
		}
		r.ProjectID = &p
	}
	return r, nil
}

func entities(recs []roleRecord) ([]*roledom.Role, error) {
	out := make([]*roledom.Role, 0, len(recs))
	for i := range recs {
		r, err := recs[i].entity()
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, nil
}

func uuidStrings(ids []uuid.UUID) []string {
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = id.String()
	}
	return out
}

// defaultRolePageSize is the page size role lists use when none is given.
const defaultRolePageSize = 30

// roleFilterSQL appends the search and id conditions of f (roles aliased r),
// adding their arguments to sink.
func roleFilterSQL(f roledom.RoleFilter, sink *argList) string {
	var q string
	for _, word := range strings.Fields(f.Search) {
		p := sink.addArg("%" + escapeLike(word) + "%")
		q += ` AND (LOWER(r.name) LIKE LOWER(` + p + `) ESCAPE '\' OR LOWER(r.description) LIKE LOWER(` + p + `) ESCAPE '\')`
	}
	if len(f.IDs) > 0 {
		q += ` AND r.id = ANY(` + sink.addArg(uuidStrings(f.IDs)) + `::uuid[])`
	}
	return q
}

// listRoles runs a paged role query. from/where select the roles (alias r),
// countExpr is the attachment-count subquery, and shared is the SQL
// expression that is true for the roles listed after the scope's own (empty
// for a single group). Pages are ordered by (shared, LOWER(name), id).
func (r *RoleRepository) listRoles(ctx context.Context, where, countExpr, shared string, sink *argList, filter roledom.RoleFilter, cursorAfter *string, limit int) ([]*roledom.Role, bool, int, error) {
	if limit <= 0 {
		limit = defaultRolePageSize
	}
	where += roleFilterSQL(filter, sink)
	var total int
	if err := r.db.GetContext(ctx, &total, `SELECT COUNT(*) FROM roles r WHERE `+where, sink.args...); err != nil {
		return nil, false, 0, fmt.Errorf("role repo: count: %w", err)
	}
	rank := `0::int`
	if shared != "" {
		rank = `(CASE WHEN ` + shared + ` THEN 1 ELSE 0 END)`
	}
	if cursorAfter != nil && filter.Offset == 0 {
		sharedRank, name, id, err := roledom.DecodeCursor(*cursorAfter)
		if err != nil {
			return nil, false, 0, err
		}
		if shared == "" {
			sharedRank = 0 // a single group: the cursor's own/shared flag does not apply
		}
		where += ` AND (` + rank + `, LOWER(r.name), r.id) > (` + sink.addArg(sharedRank) + `::int, LOWER(` + sink.addArg(name) + `::text), ` + sink.addArg(id.String()) + `::uuid)`
	}
	var recs []roleRecord
	q := `SELECT ` + roleCols + `, ` + countExpr + ` AS attachment_count FROM roles r WHERE ` + where +
		` ORDER BY ` + rank + `, LOWER(r.name), r.id` + fmt.Sprintf(` LIMIT %d OFFSET %d`, limit+1, filter.Offset)
	if err := r.db.SelectContext(ctx, &recs, q, sink.args...); err != nil {
		return nil, false, 0, fmt.Errorf("role repo: list: %w", err)
	}
	hasMore := len(recs) > limit
	if hasMore {
		recs = recs[:limit]
	}
	out, err := entities(recs)
	return out, hasMore, total, err
}

// workspaceHoldersSQL counts a role's holders in the whole workspace: every
// attachment, and everybody who holds it in a project group, once per group.
const workspaceHoldersSQL = `((SELECT COUNT(*) FROM role_attachments ra WHERE ra.role_id = r.id)
	+ (SELECT COUNT(*) FROM project_group_members gm WHERE gm.role_id = r.id))`

// projectHoldersFrom selects who holds a role in the project given by param,
// directly or through its group. Through the group only its members do: a deleted
// user stays in the group, but joins no further projects.
func projectHoldersFrom(param string) string {
	return `FROM effective_role_attachments ra
	WHERE ra.role_id = r.id AND ra.project_id = ` + param + `::uuid
	  AND (ra.project_group_id IS NULL OR EXISTS (SELECT 1 FROM project_members pm
	       WHERE pm.project_id = ra.project_id AND pm.account_id = ra.account_id AND pm.deleted_at IS NULL))`
}

// projectHoldersSQL counts them.
func projectHoldersSQL(param string) string {
	return `(SELECT COUNT(DISTINCT ra.account_id) ` + projectHoldersFrom(param) + `)`
}

// holdersSQL counts a role's holders in the project given by param, or in the
// whole workspace when that is NULL.
func holdersSQL(param string) string {
	return `(CASE WHEN ` + param + `::uuid IS NULL THEN ` + workspaceHoldersSQL + ` ELSE ` + projectHoldersSQL(param) + ` END)`
}

// ListPlatform implements roledom.Repository.
func (r *RoleRepository) ListPlatform(ctx context.Context, filter roledom.RoleFilter, cursorAfter *string, limit int) ([]*roledom.Role, bool, int, error) {
	sink := &argList{}
	return r.listRoles(ctx, `r.project_id IS NULL`,
		workspaceHoldersSQL,
		"", sink, filter, cursorAfter, limit)
}

// ListForProject implements roledom.Repository.
func (r *RoleRepository) ListForProject(ctx context.Context, projectID uuid.UUID, filter roledom.RoleFilter, cursorAfter *string, limit int) ([]*roledom.Role, bool, int, error) {
	sink := &argList{args: []any{projectID.String()}}
	return r.listRoles(ctx, `(r.project_id = $1::uuid
		   OR EXISTS (SELECT 1 `+projectHoldersFrom("$1")+`))`,
		projectHoldersSQL("$1"),
		`r.project_id IS NULL`, sink, filter, cursorAfter, limit)
}

// FindByID implements roledom.Repository.
func (r *RoleRepository) FindByID(ctx context.Context, id uuid.UUID, countProject *uuid.UUID) (*roledom.Role, error) {
	var rec roleRecord
	err := r.db.GetContext(ctx, &rec, `
		SELECT `+roleCols+`, `+holdersSQL("$2")+` AS attachment_count
		FROM roles r WHERE r.id = $1::uuid`, id.String(), nullableUUID(countProject))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, roledom.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("role repo: find by id: %w", err)
	}
	return rec.entity()
}

// FindByIDs implements roledom.Repository.
func (r *RoleRepository) FindByIDs(ctx context.Context, ids []uuid.UUID) ([]*roledom.Role, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	var recs []roleRecord
	err := r.db.SelectContext(ctx, &recs, `
		SELECT `+roleCols+`, 0 AS attachment_count
		FROM roles r WHERE r.id = ANY($1::uuid[]) ORDER BY r.name`, uuidStrings(ids))
	if err != nil {
		return nil, fmt.Errorf("role repo: find by ids: %w", err)
	}
	return entities(recs)
}

func nullableUUID(id *uuid.UUID) any {
	if id == nil {
		return nil
	}
	return id.String()
}

func isRoleNameViolation(err error) bool {
	c, ok := uniqueViolationConstraint(err)
	return ok && (c == "uq_roles_platform_name" || c == "uq_roles_project_name")
}

// Create implements roledom.Repository.
func (r *RoleRepository) Create(ctx context.Context, role *roledom.Role) error {
	var rec struct {
		ID        string    `db:"id"`
		CreatedAt time.Time `db:"created_at"`
		UpdatedAt time.Time `db:"updated_at"`
	}
	err := r.db.GetContext(ctx, &rec, `
		INSERT INTO roles (name, description, policy, project_id)
		VALUES ($1, $2, $3::jsonb, $4::uuid)
		RETURNING id, created_at, updated_at`,
		role.Name, role.Description, string(role.Policy), nullableUUID(role.ProjectID))
	if err != nil {
		if isRoleNameViolation(err) {
			return roledom.ErrNameTaken
		}
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23503" {
			return roledom.ErrProjectNotFound
		}
		return fmt.Errorf("role repo: create: %w", err)
	}
	id, err := uuid.Parse(rec.ID)
	if err != nil {
		return fmt.Errorf("role repo: create: bad id: %w", err)
	}
	role.ID, role.CreatedAt, role.UpdatedAt = id, rec.CreatedAt, rec.UpdatedAt
	return nil
}

// Update implements roledom.Repository.
func (r *RoleRepository) Update(ctx context.Context, role *roledom.Role) error {
	return WithTx(ctx, r.db, func(tx *sqlx.Tx) error {
		if err := lockKey(ctx, tx, lockWildcardHolders); err != nil {
			return err
		}
		var locked string
		err := tx.GetContext(ctx, &locked, `SELECT id FROM roles WHERE id = $1::uuid FOR UPDATE`, role.ID.String())
		if errors.Is(err, sql.ErrNoRows) {
			return roledom.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("role repo: update (lock): %w", err)
		}
		before, err := wildcardHolders(ctx, tx)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE roles SET name = $2, description = $3, policy = $4::jsonb, updated_at = NOW()
			WHERE id = $1::uuid`, role.ID.String(), role.Name, role.Description, string(role.Policy)); err != nil {
			if isRoleNameViolation(err) {
				return roledom.ErrNameTaken
			}
			return fmt.Errorf("role repo: update: %w", err)
		}
		return checkWildcardHolders(ctx, tx, before)
	})
}

// Delete implements roledom.Repository.
func (r *RoleRepository) Delete(ctx context.Context, id uuid.UUID) error {
	return WithTx(ctx, r.db, func(tx *sqlx.Tx) error {
		if err := lockKey(ctx, tx, lockWildcardHolders); err != nil {
			return err
		}
		var cur struct {
			IsSystem  bool `db:"is_system"`
			IsDefault bool `db:"is_default"`
		}
		err := tx.GetContext(ctx, &cur, `SELECT is_system, is_default FROM roles WHERE id = $1::uuid FOR UPDATE`, id.String())
		if errors.Is(err, sql.ErrNoRows) {
			return roledom.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("role repo: delete (lock): %w", err)
		}
		if cur.IsSystem {
			return roledom.ErrSystemRole
		}
		if cur.IsDefault {
			return roledom.ErrIsDefault
		}
		before, err := wildcardHolders(ctx, tx)
		if err != nil {
			return err
		}
		// role_attachments rows go with the role (ON DELETE CASCADE), a role held
		// through a project group stays (ON DELETE RESTRICT).
		if _, err := tx.ExecContext(ctx, `DELETE FROM roles WHERE id = $1::uuid`, id.String()); err != nil {
			if isRoleUsedByProjectGroup(err) {
				return roledom.ErrUsedByProjectGroup
			}
			return fmt.Errorf("role repo: delete: %w", err)
		}
		return checkWildcardHolders(ctx, tx, before)
	})
}

// SetDefault implements roledom.Repository.
func (r *RoleRepository) SetDefault(ctx context.Context, id uuid.UUID) error {
	return WithTx(ctx, r.db, func(tx *sqlx.Tx) error {
		if err := lockKey(ctx, tx, lockDefaultRole); err != nil {
			return err
		}
		var cur struct {
			ProjectID *string `db:"project_id"`
		}
		err := tx.GetContext(ctx, &cur, `SELECT project_id FROM roles WHERE id = $1::uuid FOR UPDATE`, id.String())
		if errors.Is(err, sql.ErrNoRows) || (err == nil && cur.ProjectID != nil) {
			return roledom.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("role repo: set default (lock): %w", err)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE roles SET is_default = false, updated_at = NOW() WHERE is_default AND id <> $1::uuid`, id.String()); err != nil {
			return fmt.Errorf("role repo: set default (clear): %w", err)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE roles SET is_default = true, updated_at = NOW() WHERE id = $1::uuid AND NOT is_default`, id.String()); err != nil {
			return fmt.Errorf("role repo: set default (set): %w", err)
		}
		return nil
	})
}

// AccountExists implements roledom.Repository.
func (r *RoleRepository) AccountExists(ctx context.Context, kind string, id uuid.UUID) (bool, error) {
	var ok bool
	err := r.db.GetContext(ctx, &ok, `
		SELECT EXISTS (SELECT 1 FROM accounts a
		 WHERE a.id = $1::uuid AND a.kind = $2 AND a.deleted_at IS NULL
		   AND NOT EXISTS (SELECT 1 FROM agents g WHERE g.id = a.id AND g.project_id IS NOT NULL))`,
		id.String(), kind)
	if err != nil {
		return false, fmt.Errorf("role repo: account exists: %w", err)
	}
	return ok, nil
}

// ProjectExists implements roledom.Repository.
func (r *RoleRepository) ProjectExists(ctx context.Context, id uuid.UUID) (bool, error) {
	return r.exists(ctx, `SELECT EXISTS (SELECT 1 FROM projects WHERE id = $1::uuid AND deleted_at IS NULL)`, id)
}

func (r *RoleRepository) exists(ctx context.Context, q string, id uuid.UUID) (bool, error) {
	var ok bool
	if err := r.db.GetContext(ctx, &ok, q, id.String()); err != nil {
		return false, fmt.Errorf("role repo: exists: %w", err)
	}
	return ok, nil
}

// FindMember implements roledom.Repository.
func (r *RoleRepository) FindMember(ctx context.Context, projectID, memberID uuid.UUID) (*roledom.Member, error) {
	var accountID string
	err := r.db.GetContext(ctx, &accountID, `
		SELECT pm.account_id
		FROM project_members pm
		JOIN accounts a ON a.id = pm.account_id AND a.deleted_at IS NULL
		WHERE pm.id = $1::uuid AND pm.project_id = $2::uuid AND pm.deleted_at IS NULL`,
		memberID.String(), projectID.String())
	if errors.Is(err, sql.ErrNoRows) {
		return nil, roledom.ErrMemberNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("role repo: find member: %w", err)
	}
	m := &roledom.Member{ID: memberID, ProjectID: projectID}
	if m.AccountID, err = uuid.Parse(accountID); err != nil {
		return nil, fmt.Errorf("role repo: find member: bad account id: %w", err)
	}
	return m, nil
}

// ListAttached implements roledom.Repository.
func (r *RoleRepository) ListAttached(ctx context.Context, accountID uuid.UUID, projectID *uuid.UUID) ([]*roledom.Role, error) {
	var recs []roleRecord
	err := r.db.SelectContext(ctx, &recs, `
		SELECT `+roleCols+`, `+holdersSQL("$2")+` AS attachment_count
		FROM roles r
		WHERE r.id IN (SELECT ra.role_id FROM role_attachments ra
		                WHERE ra.account_id = $1::uuid
		                  AND ra.project_id IS NOT DISTINCT FROM $2::uuid)
		ORDER BY r.name`, accountID.String(), nullableUUID(projectID))
	if err != nil {
		return nil, fmt.Errorf("role repo: list attached: %w", err)
	}
	return entities(recs)
}

// ReplaceAttachments implements roledom.Repository.
func (r *RoleRepository) ReplaceAttachments(ctx context.Context, in roledom.ReplaceAttachmentsInput) ([]uuid.UUID, error) {
	var changed []uuid.UUID
	err := WithTx(ctx, r.db, func(tx *sqlx.Tx) error {
		changed = nil
		if in.ProjectID == nil {
			if err := lockKey(ctx, tx, lockWildcardHolders); err != nil {
				return err
			}
		} else if err := lockMembershipTx(ctx, tx, *in.ProjectID, in.AccountID); err != nil {
			return err
		}
		// The requested roles must exist and be attachable in this scope. FOR
		// SHARE keeps them from being deleted while the attachments are written.
		var found []struct {
			ID        string  `db:"id"`
			ProjectID *string `db:"project_id"`
			Policy    string  `db:"policy"`
		}
		if len(in.RoleIDs) > 0 {
			if err := tx.SelectContext(ctx, &found, `SELECT id, project_id, policy FROM roles WHERE id = ANY($1::uuid[]) FOR SHARE`, uuidStrings(in.RoleIDs)); err != nil {
				return fmt.Errorf("role repo: replace (roles): %w", err)
			}
		}
		byID := make(map[string]*string, len(found))
		template := make(map[string]bool, len(found))
		for _, f := range found {
			byID[f.ID] = f.ProjectID
			template[f.ID] = f.ProjectID == nil && roledom.PolicyIsProjectTemplate(json.RawMessage(f.Policy))
		}
		for _, id := range in.RoleIDs {
			owner, ok := byID[id.String()]
			switch {
			case !ok:
				return fmt.Errorf("%w: unknown role %s", roledom.ErrNotAttachable, id)
			case owner != nil && (in.ProjectID == nil || *owner != in.ProjectID.String()):
				return fmt.Errorf("%w: role %s belongs to another scope", roledom.ErrNotAttachable, id)
			case in.ProjectID == nil && template[id.String()]:
				return fmt.Errorf("%w: role %s is a project template", roledom.ErrNotAttachable, id)
			}
		}

		var before int
		if in.ProjectID == nil {
			var err error
			if before, err = wildcardHolders(ctx, tx); err != nil {
				return err
			}
		}

		scope := nullableUUID(in.ProjectID)
		var existing []string
		if err := tx.SelectContext(ctx, &existing, `
			SELECT role_id::text FROM role_attachments
			WHERE account_id = $1::uuid AND project_id IS NOT DISTINCT FROM $2::uuid`,
			in.AccountID.String(), scope); err != nil {
			return fmt.Errorf("role repo: replace (existing): %w", err)
		}
		want := uuidStrings(in.RoleIDs)
		var stale []string
		for _, e := range existing {
			if !slices.Contains(want, e) {
				stale = append(stale, e)
			}
		}
		if len(stale) > 0 {
			if _, err := tx.ExecContext(ctx, `
				DELETE FROM role_attachments
				WHERE account_id = $1::uuid AND project_id IS NOT DISTINCT FROM $2::uuid
				  AND role_id = ANY($3::uuid[])`,
				in.AccountID.String(), scope, stale); err != nil {
				return fmt.Errorf("role repo: replace (delete): %w", err)
			}
		}
		for _, w := range want {
			if slices.Contains(existing, w) {
				continue
			}
			if _, err := tx.ExecContext(ctx, `
				INSERT INTO role_attachments (role_id, account_id, project_id, created_by)
				VALUES ($1::uuid, $2::uuid, $3::uuid, $4::uuid)`,
				w, in.AccountID.String(), scope, nullableUUID(in.CreatedBy)); err != nil {
				var pgErr *pgconn.PgError
				if errors.As(err, &pgErr) && pgErr.Code == "23503" {
					// created_by or project vanished, or the role was deleted
					// between the check and the insert.
					return fmt.Errorf("%w: %s", roledom.ErrNotAttachable, pgErr.ConstraintName)
				}
				return fmt.Errorf("role repo: replace (insert): %w", err)
			}
			if id, perr := uuid.Parse(w); perr == nil {
				changed = append(changed, id)
			}
		}
		for _, s := range stale {
			if id, perr := uuid.Parse(s); perr == nil {
				changed = append(changed, id)
			}
		}
		if in.ProjectID == nil {
			return checkWildcardHolders(ctx, tx, before)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return changed, nil
}

// lockMembershipTx keeps the account's membership in the project as it is while
// roles are attached to it. It is ErrMemberNotFound when the membership ended
// since the caller looked it up: the roles would count for nothing.
func lockMembershipTx(ctx context.Context, tx *sqlx.Tx, projectID, accountID uuid.UUID) error {
	if err := lockProjectMembersTx(ctx, tx, projectID); err != nil {
		return err
	}
	var ended bool
	if err := tx.GetContext(ctx, &ended, `
		SELECT COALESCE(bool_and(deleted_at IS NOT NULL), false) FROM project_members
		WHERE project_id = $1 AND account_id = $2`, projectID, accountID); err != nil {
		return fmt.Errorf("role repo: check member: %w", err)
	}
	if ended {
		return roledom.ErrMemberNotFound
	}
	return nil
}

// RolePolicies implements roledom.Repository.
func (r *RoleRepository) RolePolicies(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID][]byte, error) {
	out := make(map[uuid.UUID][]byte, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	var rows []struct {
		ID     string `db:"id"`
		Policy []byte `db:"policy"`
	}
	if err := r.db.SelectContext(ctx, &rows, `SELECT id, policy FROM roles WHERE id = ANY($1::uuid[])`, uuidStrings(ids)); err != nil {
		return nil, fmt.Errorf("role repo: role policies: %w", err)
	}
	for _, row := range rows {
		id, err := uuid.Parse(row.ID)
		if err != nil {
			return nil, fmt.Errorf("role repo: role policies: bad id %q: %w", row.ID, err)
		}
		out[id] = row.Policy
	}
	return out, nil
}

func lockKey(ctx context.Context, tx *sqlx.Tx, key string) error {
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, key); err != nil {
		return fmt.Errorf("role repo: lock: %w", err)
	}
	return nil
}

// wildcardHoldersSQL counts the accounts that hold, platform-wide, a platform
// role with an unconditional Allow of every action on every resource:
// live users that can sign in (password_hash '!' marks the seeded agent-bot
// account, which cannot) — the people who can administer the workspace.
const wildcardHoldersSQL = `
SELECT COUNT(DISTINCT ra.account_id)
FROM role_attachments ra
JOIN roles r ON r.id = ra.role_id
JOIN users u ON u.id = ra.account_id
JOIN accounts ac ON ac.id = u.id
WHERE ra.project_id IS NULL
  AND r.project_id IS NULL
  AND ac.deleted_at IS NULL
  AND u.password_hash <> '!'
  AND EXISTS (
        SELECT 1
        FROM jsonb_array_elements(CASE WHEN jsonb_typeof(r.policy -> 'statements') = 'array'
                                       THEN r.policy -> 'statements' ELSE '[]'::jsonb END) AS s(stmt)
        WHERE s.stmt ->> 'effect' = 'Allow'
          AND s.stmt -> 'actions' @> '"*"'::jsonb
          AND s.stmt -> 'resources' @> '"*"'::jsonb
          AND COALESCE(s.stmt -> 'conditions', '{}'::jsonb) = '{}'::jsonb)`

func wildcardHolders(ctx context.Context, tx *sqlx.Tx) (int, error) {
	var n int
	if err := tx.GetContext(ctx, &n, wildcardHoldersSQL); err != nil {
		return 0, fmt.Errorf("role repo: count full-access holders: %w", err)
	}
	return n, nil
}

// checkWildcardHolders refuses (by returning ErrLastWildcard, which rolls the
// transaction back) a change that took the number of full-access holders from
// at least one to none. A workspace that had no holder to begin with is not
// blocked.
func checkWildcardHolders(ctx context.Context, tx *sqlx.Tx, before int) error {
	if before == 0 {
		return nil
	}
	after, err := wildcardHolders(ctx, tx)
	if err != nil {
		return err
	}
	if after == 0 {
		return roledom.ErrLastWildcard
	}
	return nil
}

// DefaultRole returns the platform attachment of the default role, or a zero
// Grant when there is none. A policy that does not parse is left nil, which
// covers nothing.
func (r *RoleRepository) DefaultRole(ctx context.Context) (iam.Grant, error) {
	var rows []struct {
		ID     string `db:"id"`
		Policy []byte `db:"policy"`
	}
	if err := r.db.SelectContext(ctx, &rows, `SELECT id::text AS id, policy FROM roles WHERE is_default`); err != nil {
		return iam.Grant{}, fmt.Errorf("role repository: default role: %w", err)
	}
	if len(rows) == 0 {
		return iam.Grant{}, nil
	}
	policy, err := iam.ParsePolicy(rows[0].Policy)
	if err != nil {
		policy = nil
	}
	return iam.Grant{RoleID: rows[0].ID, Policy: policy}, nil
}

// AccountRoleIDs returns the platform-wide roles attached to the account. An
// account that does not exist has none.
func (r *RoleRepository) AccountRoleIDs(ctx context.Context, accountID uuid.UUID) ([]uuid.UUID, error) {
	// Deleting a user leaves their attachments behind, so check the account.
	live, err := r.exists(ctx, `SELECT EXISTS (SELECT 1 FROM accounts WHERE id = $1::uuid AND deleted_at IS NULL)`, accountID)
	if err != nil || !live {
		return nil, err
	}
	return r.attachedIDs(ctx, accountID, nil)
}

// MemberRoleIDs returns the roles a project member holds in the project. A
// member that does not exist has none.
func (r *RoleRepository) MemberRoleIDs(ctx context.Context, projectID, memberID uuid.UUID) ([]uuid.UUID, error) {
	m, err := r.FindMember(ctx, projectID, memberID)
	if errors.Is(err, roledom.ErrMemberNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return r.attachedIDs(ctx, m.AccountID, &projectID)
}

func (r *RoleRepository) attachedIDs(ctx context.Context, accountID uuid.UUID, projectID *uuid.UUID) ([]uuid.UUID, error) {
	roles, err := r.ListAttached(ctx, accountID, projectID)
	if err != nil {
		return nil, err
	}
	ids := make([]uuid.UUID, len(roles))
	for i, role := range roles {
		ids[i] = role.ID
	}
	return ids, nil
}
