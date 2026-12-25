package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
)

// Access through a project group needs a role and a membership. The role is
// read from project_group_members on every request (the view
// effective_role_attachments); the membership is a project_members row, because
// assignees, mentions and history point at one. The code below keeps those rows.
//
// Every transaction that changes who is in a group, which group a project is in,
// or an agent's allow-list makes the change inside changeGroupAccessTx. Every
// transaction that changes a project's members directly calls
// lockProjectMembersTx first. TestGroupAccessWriters looks for code that does
// neither.
//
// Lock order, for all of them: projects, the account, groups, and only then roles,
// memberships and attachments; rows of one table by id. The group row, locked FOR
// UPDATE, makes two changes within one group wait for each other.

// lockGroupsTx locks the groups in the order of their ids and returns those that
// exist.
func lockGroupsTx(ctx context.Context, tx *sqlx.Tx, ids ...uuid.UUID) ([]uuid.UUID, error) {
	var found []uuid.UUID
	if err := tx.SelectContext(ctx, &found, `
		SELECT id FROM project_groups WHERE id = ANY($1::uuid[]) ORDER BY id FOR UPDATE`, uuidStrings(ids)); err != nil {
		return nil, fmt.Errorf("lock project groups: %w", err)
	}
	return found, nil
}

// lockGroupsOfTx locks the groups an account is in and returns them. The caller
// holds the account row, so the account neither joins nor leaves one meanwhile.
func lockGroupsOfTx(ctx context.Context, tx *sqlx.Tx, accountID uuid.UUID) ([]uuid.UUID, error) {
	var ids []uuid.UUID
	if err := tx.SelectContext(ctx, &ids, `
		SELECT DISTINCT group_id FROM project_group_members WHERE account_id = $1`, accountID); err != nil {
		return nil, fmt.Errorf("list project groups of account: %w", err)
	}
	return lockGroupsTx(ctx, tx, ids...)
}

// lockProjectMembersTx is called before a project's members are changed
// directly. It keeps the project in its group, and holds that group so that
// nobody joins or leaves it until the change is stored. FOR SHARE, because
// FOR UPDATE would wait for every insert that refers to the project.
func lockProjectMembersTx(ctx context.Context, tx *sqlx.Tx, projectID uuid.UUID) error {
	var group uuid.NullUUID
	err := tx.GetContext(ctx, &group, `SELECT project_group_id FROM projects WHERE id = $1 FOR SHARE`, projectID)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !group.Valid) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("lock project members: %w", err)
	}
	_, err = lockGroupsTx(ctx, tx, group.UUID)
	return err
}

// groupAccessScope names whose access through groups changes: one project's or
// one account's. It is a column of effective_role_attachments.
type groupAccessScope string

const (
	accessOfProject groupAccessScope = "project_id"
	accessOfAccount groupAccessScope = "account_id"
)

// changeGroupAccessTx runs change and then makes the memberships of the project
// or account id in groups, which the transaction has locked, follow it: whoever
// has a group role in a project is a member there, and a membership that a group
// gave ends when no role is left. A deleted user keeps the roles in the group but
// joins no further project.
func changeGroupAccessTx(ctx context.Context, tx *sqlx.Tx, scope groupAccessScope, id uuid.UUID, groups []uuid.UUID, change func() error) error {
	in := `e.` + string(scope) + ` = $1 AND e.project_group_id = ANY($2::uuid[])`
	args := []any{id, uuidStrings(groups)}

	// Read before the change, so that only memberships a group gave can end. A
	// direct member without any role stays one.
	var before []struct {
		ProjectID uuid.UUID `db:"project_id"`
		AccountID uuid.UUID `db:"account_id"`
	}
	if err := tx.SelectContext(ctx, &before, `
		SELECT DISTINCT e.project_id, e.account_id FROM effective_role_attachments e WHERE `+in, args...); err != nil {
		return fmt.Errorf("group access: read: %w", err)
	}
	if err := change(); err != nil {
		return err
	}

	projects, accounts := make([]uuid.UUID, len(before)), make([]uuid.UUID, len(before))
	for i, b := range before {
		projects[i], accounts[i] = b.ProjectID, b.AccountID
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE project_members pm SET deleted_at = NOW()
		FROM unnest($1::uuid[], $2::uuid[]) AS was(project_id, account_id)
		WHERE pm.project_id = was.project_id AND pm.account_id = was.account_id AND pm.deleted_at IS NULL
		  AND NOT EXISTS (SELECT 1 FROM effective_role_attachments e
		                  WHERE e.project_id = pm.project_id AND e.account_id = pm.account_id)`,
		uuidStrings(projects), uuidStrings(accounts)); err != nil {
		return fmt.Errorf("group access: end memberships: %w", err)
	}

	// An earlier membership is taken up again, so that history keeps pointing at
	// one member. Direct roles left over from it are not: they count only as long
	// as somebody is a member, and nobody gave them back.
	if _, err := tx.ExecContext(ctx, `
		WITH missing AS (
			SELECT DISTINCT e.project_id, e.account_id FROM effective_role_attachments e
			WHERE `+in+` AND NOT EXISTS (
				SELECT 1 FROM project_members pm
				WHERE pm.project_id = e.project_id AND pm.account_id = e.account_id AND pm.deleted_at IS NULL)
			  AND EXISTS (SELECT 1 FROM accounts ac WHERE ac.id = e.account_id AND ac.deleted_at IS NULL)
		), stale AS (
			DELETE FROM role_attachments ra USING missing m
			WHERE ra.project_id = m.project_id AND ra.account_id = m.account_id
		), ended AS (
			SELECT DISTINCT ON (pm.project_id, pm.account_id) pm.id, pm.project_id, pm.account_id
			FROM project_members pm JOIN missing USING (project_id, account_id)
			ORDER BY pm.project_id, pm.account_id, pm.deleted_at DESC, pm.id
		), restored AS (
			UPDATE project_members pm SET deleted_at = NULL FROM ended WHERE pm.id = ended.id
		)
		INSERT INTO project_members (project_id, account_id)
		SELECT m.project_id, m.account_id FROM missing m
		WHERE NOT EXISTS (SELECT 1 FROM ended WHERE ended.project_id = m.project_id AND ended.account_id = m.account_id)`,
		args...); err != nil {
		return fmt.Errorf("group access: start memberships: %w", err)
	}
	return nil
}

// leaveGroupsTx takes a deleted account out of its groups. The caller holds the
// account row and ends all its memberships itself.
func leaveGroupsTx(ctx context.Context, tx *sqlx.Tx, accountID uuid.UUID) error {
	if _, err := lockGroupsOfTx(ctx, tx, accountID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM project_group_members WHERE account_id = $1`, accountID); err != nil {
		return fmt.Errorf("group access: leave groups: %w", err)
	}
	return nil
}

// hasGroupRoleTx reports whether the account holds a role in the project through
// the project's group.
func hasGroupRoleTx(ctx context.Context, tx *sqlx.Tx, projectID, accountID uuid.UUID) (bool, error) {
	var has bool
	if err := tx.GetContext(ctx, &has, `
		SELECT EXISTS (SELECT 1 FROM effective_role_attachments
		 WHERE project_id = $1 AND account_id = $2 AND project_group_id IS NOT NULL)`, projectID, accountID); err != nil {
		return false, fmt.Errorf("group access: check member: %w", err)
	}
	return has, nil
}
