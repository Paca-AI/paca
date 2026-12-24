package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	projectdom "github.com/Paca-AI/api/internal/domain/project"
	projectgroupdom "github.com/Paca-AI/api/internal/domain/projectgroup"
	roledom "github.com/Paca-AI/api/internal/domain/role"
	"github.com/Paca-AI/api/internal/platform/authz/iam"
)

type projectGroupMemberRow struct {
	AccountID uuid.UUID `db:"account_id"`
	Type      string    `db:"member_type"`
	Name      string    `db:"name"`
	Username  string    `db:"username"`
	SortKey   string    `db:"sort_key"`
	Roles     []byte    `db:"roles"`
	Limited   bool      `db:"limited"`
	Deleted   bool      `db:"deleted"`
}

// ListMembers implements projectgroupdom.Repository.
func (r *ProjectGroupRepository) ListMembers(ctx context.Context, groupID uuid.UUID, search string, limit int, cursorAfter *string) ([]*projectgroupdom.Member, *string, error) {
	// An unknown group is an error, not an empty list.
	var exists bool
	if err := r.db.GetContext(ctx, &exists, `SELECT EXISTS (SELECT 1 FROM project_groups WHERE id = $1)`, groupID); err != nil {
		return nil, nil, fmt.Errorf("project group repo: list members: %w", err)
	}
	if !exists {
		return nil, nil, projectgroupdom.ErrNotFound
	}
	args := &argList{args: []any{groupID}}
	where := memberSearchSQL(search, args)
	if cursorAfter != nil {
		key, id, err := projectdom.DecodeMemberCursor(*cursorAfter)
		if err != nil {
			return nil, nil, err
		}
		where += ` AND (` + memberNameSortKey + `, ac.id) > (LOWER(` + args.addArg(key) + `::text), ` + args.addArg(id) + `::uuid)`
	}
	rows, err := groupMembers(ctx, r.db, where, args, limit+1)
	if err != nil {
		return nil, nil, err
	}
	var next *string
	if len(rows) > limit {
		rows = rows[:limit]
		last := rows[limit-1]
		cursor := projectdom.EncodeMemberCursor(last.SortKey, last.AccountID)
		next = &cursor
	}
	members := make([]*projectgroupdom.Member, len(rows))
	for i := range rows {
		if members[i], err = rows[i].entity(); err != nil {
			return nil, nil, err
		}
	}
	return members, next, nil
}

// groupMembers reads members of the group in $1. where continues a WHERE clause
// over ac (the account), u (its user row) and a (its agent row).
func groupMembers(ctx context.Context, q sqlx.QueryerContext, where string, args *argList, limit int) ([]projectGroupMemberRow, error) {
	var rows []projectGroupMemberRow
	if err := sqlx.SelectContext(ctx, q, &rows, `
		SELECT ac.id AS account_id, CASE ac.kind WHEN 'user' THEN 'human' ELSE ac.kind END AS member_type,
		       COALESCE(NULLIF(ac.name, ''), u.username, a.handle, '') AS name,
		       COALESCE(u.username, a.handle, '') AS username,
		       `+memberSortKey+` AS sort_key,
		       (SELECT json_agg(json_build_object('id', r.id, 'name', r.name) ORDER BY r.name, r.id)
		          FROM project_group_members gm JOIN roles r ON r.id = gm.role_id
		         WHERE gm.group_id = $1 AND gm.account_id = ac.id) AS roles,
		       a.allowed_project_ids IS NOT NULL AND EXISTS (
		           SELECT 1 FROM projects p
		           WHERE p.project_group_id = $1 AND p.deleted_at IS NULL
		             AND NOT EXISTS (SELECT 1 FROM effective_role_attachments e
		                             WHERE e.project_id = p.id AND e.account_id = ac.id AND e.project_group_id = $1)) AS limited,
		       ac.deleted_at IS NOT NULL AS deleted
		FROM accounts ac
		LEFT JOIN users u ON u.id = ac.id
		LEFT JOIN agents a ON a.id = ac.id
		WHERE ac.id IN (SELECT account_id FROM project_group_members WHERE group_id = $1)`+where+`
		ORDER BY `+memberNameSortKey+`, ac.id
		LIMIT `+args.addArg(limit), args.args...); err != nil {
		return nil, fmt.Errorf("project group repo: read members: %w", err)
	}
	return rows, nil
}

func (r *projectGroupMemberRow) entity() (*projectgroupdom.Member, error) {
	m := &projectgroupdom.Member{AccountID: r.AccountID, Type: r.Type, Name: r.Name, Username: r.Username, LimitedByAllowlist: r.Limited, Deleted: r.Deleted}
	if err := json.Unmarshal(r.Roles, &m.Roles); err != nil {
		return nil, fmt.Errorf("project group repo: read member roles: %w", err)
	}
	return m, nil
}

// GroupRoleIDs returns the roles an account holds in a project group.
func (r *ProjectGroupRepository) GroupRoleIDs(ctx context.Context, groupID, accountID uuid.UUID) ([]uuid.UUID, error) {
	var ids []uuid.UUID
	if err := r.db.SelectContext(ctx, &ids, `
		SELECT role_id FROM project_group_members WHERE group_id = $1 AND account_id = $2`, groupID, accountID); err != nil {
		return nil, fmt.Errorf("project group repo: list role ids: %w", err)
	}
	return ids, nil
}

// GroupGrants implements iam.GroupRoles.
func (r *ProjectGroupRepository) GroupGrants(ctx context.Context, accountID string) ([]iam.GroupGrant, error) {
	var rows []struct {
		GroupID string `db:"group_id"`
		RoleID  string `db:"role_id"`
		Policy  []byte `db:"policy"`
	}
	if err := r.db.SelectContext(ctx, &rows, `
		SELECT gm.group_id::text AS group_id, gm.role_id::text AS role_id, r.policy
		FROM project_group_members gm JOIN roles r ON r.id = gm.role_id
		WHERE gm.account_id = $1::uuid`, accountID); err != nil {
		return nil, fmt.Errorf("project group repo: list grants: %w", err)
	}
	grants := make([]iam.GroupGrant, len(rows))
	for i, row := range rows {
		policy, err := iam.ParsePolicy(row.Policy)
		if err != nil {
			policy = nil
		}
		grants[i] = iam.GroupGrant{GroupID: row.GroupID, RoleID: row.RoleID, Policy: policy}
	}
	return grants, nil
}

// SetMember implements projectgroupdom.Repository.
func (r *ProjectGroupRepository) SetMember(ctx context.Context, in projectgroupdom.SetMemberInput) (*projectgroupdom.Member, error) {
	var member *projectgroupdom.Member
	err := WithTx(ctx, r.db, func(tx *sqlx.Tx) error {
		// The account row comes before the group, as when an account is deleted
		// or an agent's allow-list changes.
		live, projectAgent, err := lockAccountForGroupTx(ctx, tx, in.AccountID)
		if err != nil {
			return err
		}
		groups, err := lockGroupsTx(ctx, tx, in.GroupID)
		if err != nil {
			return err
		}
		if len(groups) == 0 {
			return projectgroupdom.ErrNotFound
		}
		// The rules are those of adding a member to a project. Somebody who may not
		// join can still be taken out.
		if len(in.RoleIDs) > 0 && !live {
			return roledom.ErrUserNotFound
		}
		if len(in.RoleIDs) > 0 && projectAgent {
			return projectdom.ErrAgentNotInvitable
		}
		if err := changeGroupAccessTx(ctx, tx, accessOfAccount, in.AccountID, groups, func() error {
			return replaceGroupRolesTx(ctx, tx, in)
		}); err != nil {
			return err
		}
		rows, err := groupMembers(ctx, tx, ` AND ac.id = $2`, &argList{args: []any{in.GroupID, in.AccountID}}, 1)
		if err != nil || len(rows) == 0 {
			return err
		}
		member, err = rows[0].entity()
		return err
	})
	if err != nil {
		return nil, err
	}
	return member, nil
}

// lockAccountForGroupTx holds the account as it is. live is false for a deleted
// or missing one, projectAgent true for an agent that belongs to one project.
func lockAccountForGroupTx(ctx context.Context, tx *sqlx.Tx, accountID uuid.UUID) (live, projectAgent bool, err error) {
	err = tx.QueryRowxContext(ctx, `
		SELECT ac.deleted_at IS NULL, a.project_id IS NOT NULL
		FROM accounts ac LEFT JOIN agents a ON a.id = ac.id
		WHERE ac.id = $1 FOR SHARE OF ac`, accountID).Scan(&live, &projectAgent)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, false, fmt.Errorf("project group repo: lock account: %w", err)
	}
	return live, projectAgent, nil
}

func replaceGroupRolesTx(ctx context.Context, tx *sqlx.Tx, in projectgroupdom.SetMemberInput) error {
	ids := dedupeUUIDs(in.RoleIDs)
	// Only a workspace role means the same in every project of the group. FOR
	// SHARE keeps the roles from being deleted meanwhile.
	var found []uuid.UUID
	if err := tx.SelectContext(ctx, &found, `
		SELECT id FROM roles WHERE id = ANY($1::uuid[]) AND project_id IS NULL FOR SHARE`, uuidStrings(ids)); err != nil {
		return fmt.Errorf("project group repo: load roles: %w", err)
	}
	if len(found) != len(ids) {
		return fmt.Errorf("%w: a group takes workspace roles only", roledom.ErrNotAttachable)
	}
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM project_group_members
		WHERE group_id = $1 AND account_id = $2 AND role_id <> ALL($3::uuid[])`,
		in.GroupID, in.AccountID, uuidStrings(ids)); err != nil {
		return fmt.Errorf("project group repo: remove roles: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO project_group_members (group_id, account_id, role_id, created_by)
		SELECT $1, $2, unnest($3::uuid[]), $4 ON CONFLICT DO NOTHING`,
		in.GroupID, in.AccountID, uuidStrings(ids), in.By); err != nil {
		return fmt.Errorf("project group repo: add roles: %w", err)
	}
	return nil
}
