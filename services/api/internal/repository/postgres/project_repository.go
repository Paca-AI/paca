package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"

	projectdom "github.com/Paca-AI/api/internal/domain/project"
	projectgroupdom "github.com/Paca-AI/api/internal/domain/projectgroup"
	roledom "github.com/Paca-AI/api/internal/domain/role"
)

// --- sqlx models ------------------------------------------------------------

type projectRecord struct {
	ID              string     `db:"id"`
	Name            string     `db:"name"`
	Description     string     `db:"description"`
	TaskIDPrefix    string     `db:"task_id_prefix"`
	Settings        []byte     `db:"settings"`
	AvatarKey       *string    `db:"avatar_key"`
	AvatarThumbKey  *string    `db:"avatar_thumb_key"`
	CreatedBy       *string    `db:"created_by"`
	CreatedAt       time.Time  `db:"created_at"`
	DeletedAt       *time.Time `db:"deleted_at"`
	JevAPIKeySecret string     `db:"jev_api_key_secret"`
	JevBaseURL      string     `db:"jev_base_url"`
	JevModel        string     `db:"jev_model"`
	ProjectGroupID  *uuid.UUID `db:"project_group_id"`
}

// projectMemberReadRow is the result of the SELECT … JOIN query.
type projectMemberReadRow struct {
	ID                  string     `db:"id"`
	ProjectID           string     `db:"project_id"`
	AccountID           string     `db:"account_id"`
	UserID              *string    `db:"user_id"`
	MemberType          string     `db:"member_type"`
	AgentID             *string    `db:"agent_id"`
	Username            string     `db:"username"`
	FullName            string     `db:"full_name"`
	AgentName           string     `db:"agent_name"`
	AgentHandle         string     `db:"agent_handle"`
	UserAvatarKey       *string    `db:"user_avatar_key"`
	UserAvatarThumbKey  *string    `db:"user_avatar_thumb_key"`
	AgentAvatarKey      *string    `db:"agent_avatar_key"`
	AgentAvatarThumbKey *string    `db:"agent_avatar_thumb_key"`
	AgentType           string     `db:"agent_type"`
	AgentLLMProvider    string     `db:"agent_llm_provider"`
	AgentACPProvider    *string    `db:"agent_acp_provider"`
	AgentCLIProvider    *string    `db:"agent_cli_provider"`
	AgentDescription    string     `db:"agent_description"`
	Description         string     `db:"description"`
	CreatedAt           time.Time  `db:"created_at"`
	DeletedAt           *time.Time `db:"deleted_at"`
}

// --- Repository -------------------------------------------------------------

// ProjectRepository is the sqlx implementation of projectdom.Repository.
type ProjectRepository struct {
	db *sqlx.DB
}

// NewProjectRepository returns a new ProjectRepository.
func NewProjectRepository(db *sqlx.DB) *ProjectRepository {
	return &ProjectRepository{db: db}
}

const projectSelectCols = `id, name, description, task_id_prefix, settings, avatar_key, avatar_thumb_key, created_by, created_at, deleted_at, jev_api_key_secret, jev_base_url, jev_model, project_group_id`
const projectSelectColsQualified = `projects.id, projects.name, projects.description, projects.task_id_prefix, projects.settings, projects.avatar_key, projects.avatar_thumb_key, projects.created_by, projects.created_at, projects.deleted_at, projects.jev_api_key_secret, projects.jev_base_url, projects.jev_model, projects.project_group_id`

// --- Projects ---------------------------------------------------------------

// List returns a page of projects and the total count.
func (r *ProjectRepository) List(ctx context.Context, offset, limit int) ([]*projectdom.Project, int64, error) {
	var total int64
	if err := r.db.GetContext(ctx, &total, `SELECT COUNT(*) FROM projects WHERE deleted_at IS NULL`); err != nil {
		return nil, 0, fmt.Errorf("project repo: list count: %w", err)
	}

	var records []projectRecord
	if err := r.db.SelectContext(ctx, &records, `SELECT `+projectSelectCols+` FROM projects WHERE deleted_at IS NULL ORDER BY created_at ASC OFFSET $1 LIMIT $2`, offset, limit); err != nil {
		return nil, 0, fmt.Errorf("project repo: list: %w", err)
	}

	projects, err := toProjectEntities(records)
	return projects, total, err
}

// ListAccessible returns the projects that the given user is an active member of.
func (r *ProjectRepository) ListAccessible(ctx context.Context, accountID uuid.UUID, offset, limit int) ([]*projectdom.Project, int64, error) {
	var total int64
	if err := r.db.GetContext(ctx, &total, `
		SELECT COUNT(*) FROM projects
		JOIN project_members ON project_members.project_id = projects.id
		WHERE project_members.account_id = $1 AND project_members.deleted_at IS NULL AND projects.deleted_at IS NULL`, accountID.String()); err != nil {
		return nil, 0, fmt.Errorf("project repo: list accessible count: %w", err)
	}

	var records []projectRecord
	if err := r.db.SelectContext(ctx, &records, `
		SELECT `+projectSelectColsQualified+` FROM projects
		JOIN project_members ON project_members.project_id = projects.id
		WHERE project_members.account_id = $1 AND project_members.deleted_at IS NULL AND projects.deleted_at IS NULL
		ORDER BY projects.created_at ASC OFFSET $2 LIMIT $3`, accountID.String(), offset, limit); err != nil {
		return nil, 0, fmt.Errorf("project repo: list accessible: %w", err)
	}

	projects, err := toProjectEntities(records)
	return projects, total, err
}

// ListByGroup is List, or ListAccessible when accountID is set, in the order of
// the groups: grouped projects first, by the name of their group, then their
// own. The ids give equal names one order on every page.
func (r *ProjectRepository) ListByGroup(ctx context.Context, accountID *uuid.UUID, offset, limit int) ([]*projectdom.Project, int64, error) {
	args := &argList{}
	visible := visibleProjectSQL(accountID, args)

	var total int64
	if err := r.db.GetContext(ctx, &total, `SELECT COUNT(*) FROM projects WHERE `+visible, args.args...); err != nil {
		return nil, 0, fmt.Errorf("project repo: list by group count: %w", err)
	}

	var records []projectRecord
	if err := r.db.SelectContext(ctx, &records, `
		SELECT `+projectSelectColsQualified+` FROM projects
		LEFT JOIN project_groups g ON g.id = projects.project_group_id
		WHERE `+visible+`
		ORDER BY g.id IS NULL, lower(g.name), g.id, lower(projects.name), projects.id
		OFFSET `+args.addArg(offset)+` LIMIT `+args.addArg(limit), args.args...); err != nil {
		return nil, 0, fmt.Errorf("project repo: list by group: %w", err)
	}
	projects, err := toProjectEntities(records)
	return projects, total, err
}

// visibleProjectSQL is the rule of GET /projects over the projects table: live,
// and with accountID set one that account is an active member of.
func visibleProjectSQL(accountID *uuid.UUID, args *argList) string {
	if accountID == nil {
		return `projects.deleted_at IS NULL`
	}
	return `projects.deleted_at IS NULL AND EXISTS (SELECT 1 FROM project_members pm
		WHERE pm.project_id = projects.id AND pm.deleted_at IS NULL AND pm.account_id = ` + args.addArg(*accountID) + `)`
}

// FindByID returns a project by its primary key.
func (r *ProjectRepository) FindByID(ctx context.Context, id uuid.UUID) (*projectdom.Project, error) {
	var record projectRecord
	err := r.db.GetContext(ctx, &record, `SELECT `+projectSelectCols+` FROM projects WHERE id = $1 AND deleted_at IS NULL`, id.String())
	if errors.Is(err, sql.ErrNoRows) {
		return nil, projectdom.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("project repo: find by id: %w", err)
	}
	return toProjectEntity(&record)
}

// FindByTaskIDPrefix returns the active project whose non-empty task_id_prefix matches
// the given prefix (case-insensitive).  Returns projectdom.ErrNotFound when
// no match exists.
func (r *ProjectRepository) FindByTaskIDPrefix(ctx context.Context, prefix string) (*projectdom.Project, error) {
	var record projectRecord
	err := r.db.GetContext(ctx, &record, `SELECT `+projectSelectCols+` FROM projects WHERE upper(task_id_prefix) = upper($1) AND task_id_prefix <> '' AND deleted_at IS NULL`, prefix)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, projectdom.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("project repo: find by task id prefix: %w", err)
	}
	return toProjectEntity(&record)
}

// Create persists a new project together with what setup describes — its
// roles and the creator's membership and role attachment — in one
// transaction, so a project never exists without them. The members of its group
// become members too.
func (r *ProjectRepository) Create(ctx context.Context, p *projectdom.Project, setup projectdom.ProjectSetup) error {
	rec, err := fromProjectEntity(p)
	if err != nil {
		return err
	}
	create := func(tx *sqlx.Tx) error {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO projects (id, name, description, task_id_prefix, settings, created_by, created_at, project_group_id)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
			rec.ID, rec.Name, rec.Description, rec.TaskIDPrefix,
			rec.Settings, rec.CreatedBy, rec.CreatedAt, rec.ProjectGroupID,
		); err != nil {
			if constraint, ok := uniqueViolationConstraint(err); ok && constraint == "idx_projects_task_id_prefix" {
				return projectdom.ErrPrefixTaken
			}
			if isUniqueViolation(err) {
				return projectdom.ErrNameTaken
			}
			return fmt.Errorf("project repo: create: %w", err)
		}

		roleIDs := make(map[string]uuid.UUID, len(setup.Roles))
		for _, role := range setup.Roles {
			var id string
			if err := tx.GetContext(ctx, &id, `
				INSERT INTO roles (name, description, policy, project_id, is_system)
				VALUES ($1, $2, $3::jsonb, $4::uuid, $5) RETURNING id`,
				role.Name, role.Description, string(role.Policy), p.ID.String(), role.System); err != nil {
				if isRoleNameViolation(err) {
					return roledom.ErrNameTaken
				}
				return fmt.Errorf("project repo: create role %s: %w", role.Name, err)
			}
			parsed, err := uuid.Parse(id)
			if err != nil {
				return fmt.Errorf("project repo: create role %s: bad id: %w", role.Name, err)
			}
			roleIDs[role.Name] = parsed
		}

		if setup.Creator == nil {
			return nil
		}
		creatorRole, ok := roleIDs[setup.CreatorRole]
		if !ok {
			return fmt.Errorf("project repo: creator role %q is not among the project roles", setup.CreatorRole)
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO project_members (id, project_id, account_id, created_at, deleted_at)
			VALUES ($1, $2, $3, NOW(), NULL)`,
			uuid.NewString(), p.ID.String(), setup.Creator.String()); err != nil {
			return fmt.Errorf("project repo: add creator: %w", err)
		}
		_, err := attachRolesTx(ctx, tx, *setup.Creator, &p.ID,
			[]uuid.UUID{creatorRole}, setup.Creator)
		return err
	}
	return WithTx(ctx, r.db, func(tx *sqlx.Tx) error {
		if p.ProjectGroupID == nil {
			return create(tx)
		}
		groups, err := lockGroupsTx(ctx, tx, *p.ProjectGroupID)
		if err != nil {
			return err
		}
		if len(groups) == 0 {
			return projectgroupdom.ErrNotFound
		}
		return changeGroupAccessTx(ctx, tx, accessOfProject, p.ID, groups, func() error { return create(tx) })
	})
}

// Update saves changes to a project, except the group it is in (MoveToGroup).
func (r *ProjectRepository) Update(ctx context.Context, p *projectdom.Project) error {
	settings, err := json.Marshal(p.Settings)
	if err != nil {
		return fmt.Errorf("project repo: marshal settings: %w", err)
	}

	var createdBy *string
	if p.CreatedBy != nil {
		s := p.CreatedBy.String()
		createdBy = &s
	}

	result, err := r.db.ExecContext(ctx, `
		UPDATE projects SET name=$1, description=$2, task_id_prefix=$3, settings=$4,
		  avatar_key=$5, avatar_thumb_key=$6, created_by=$7
		WHERE id=$8`,
		p.Name, p.Description, p.TaskIDPrefix, settings,
		p.AvatarKey, p.AvatarThumbKey, createdBy, p.ID.String(),
	)
	if err != nil {
		if constraint, ok := uniqueViolationConstraint(err); ok && constraint == "idx_projects_task_id_prefix" {
			return projectdom.ErrPrefixTaken
		}
		if isUniqueViolation(err) {
			return projectdom.ErrNameTaken
		}
		return fmt.Errorf("project repo: update: %w", err)
	}
	n, _ := result.RowsAffected()
	if n == 0 {
		return projectdom.ErrNotFound
	}
	return nil
}

// UpdateJevConfig sets a project's Jev (AI decision API) credentials — a
// dedicated statement separate from Update, mirroring how agents.
// llm_api_key_secret is written through its own statement rather than
// folded into the general agent update (see agent_repository.go's
// UpdateAgent). apiKeySecret is stored exactly as given (already encrypted
// by the caller, service/project's encryptJevKey) — this method has no
// encryption awareness of its own.
func (r *ProjectRepository) UpdateJevConfig(ctx context.Context, projectID uuid.UUID, apiKeySecret, baseURL, model string) error {
	result, err := r.db.ExecContext(ctx, `
		UPDATE projects SET jev_api_key_secret=$1, jev_base_url=$2, jev_model=$3
		WHERE id=$4 AND deleted_at IS NULL`,
		apiKeySecret, baseURL, model, projectID.String(),
	)
	if err != nil {
		return fmt.Errorf("project repo: update jev config: %w", err)
	}
	n, _ := result.RowsAffected()
	if n == 0 {
		return projectdom.ErrNotFound
	}
	return nil
}

// MoveToGroup puts a live project into a group, or takes it out of its group
// when groupID is nil. The people of the old group lose the access they had
// through it, and those of the new one gain it. moved is false when nothing had
// to change, which includes a project that does not exist.
func (r *ProjectRepository) MoveToGroup(ctx context.Context, projectID uuid.UUID, groupID *uuid.UUID) (moved bool, err error) {
	err = WithTx(ctx, r.db, func(tx *sqlx.Tx) error {
		// The lock an UPDATE of the project takes, only earlier: FOR UPDATE would
		// deadlock with an insert that refers to the project.
		var from *uuid.UUID
		err := tx.GetContext(ctx, &from, `
			SELECT project_group_id FROM projects WHERE id = $1 AND deleted_at IS NULL FOR NO KEY UPDATE`, projectID)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("project repo: move to group: %w", err)
		}
		if from == groupID || (from != nil && groupID != nil && *from == *groupID) {
			return nil
		}
		var ids []uuid.UUID
		for _, id := range []*uuid.UUID{from, groupID} {
			if id != nil {
				ids = append(ids, *id)
			}
		}
		groups, err := lockGroupsTx(ctx, tx, ids...)
		if err != nil {
			return err
		}
		if len(groups) < len(ids) { // the old one cannot go while a project is in it
			return projectgroupdom.ErrNotFound
		}
		moved = true
		return changeGroupAccessTx(ctx, tx, accessOfProject, projectID, groups, func() error {
			if _, err := tx.ExecContext(ctx, `UPDATE projects SET project_group_id = $2 WHERE id = $1`, projectID, groupID); err != nil {
				return fmt.Errorf("project repo: move to group: %w", err)
			}
			return nil
		})
	})
	return moved && err == nil, err
}

// Delete soft-deletes a project by setting deleted_at.
func (r *ProjectRepository) Delete(ctx context.Context, id uuid.UUID) error {
	result, err := r.db.ExecContext(ctx, `UPDATE projects SET deleted_at = $1 WHERE id = $2 AND deleted_at IS NULL`, time.Now(), id.String())
	if err != nil {
		return fmt.Errorf("project repo: delete: %w", err)
	}
	n, _ := result.RowsAffected()
	if n == 0 {
		return projectdom.ErrNotFound
	}
	return nil
}

// --- Project Members --------------------------------------------------------

// projectMemberCols reads a member: the membership row (pm), the shared
// identity from the member's account (ac) and the kind-specific rows (u for a
// user, a for an agent). member_type is the account kind, with 'human' for a
// user. It must be used with projectMemberFrom.
const projectMemberCols = `
	pm.id, pm.project_id, pm.account_id,
	CASE WHEN ac.kind = 'user' THEN pm.account_id END AS user_id,
	CASE ac.kind WHEN 'user' THEN 'human' ELSE ac.kind END AS member_type,
	CASE WHEN ac.kind = 'agent' THEN pm.account_id END AS agent_id,
	pm.created_at,
	COALESCE(u.username, '') AS username,
	CASE WHEN ac.kind <> 'agent' THEN ac.name ELSE '' END AS full_name,
	CASE WHEN ac.kind = 'agent' THEN ac.name ELSE '' END AS agent_name,
	COALESCE(a.handle, '') AS agent_handle,
	CASE WHEN ac.kind <> 'agent' THEN ac.avatar_key END AS user_avatar_key,
	CASE WHEN ac.kind <> 'agent' THEN ac.avatar_thumb_key END AS user_avatar_thumb_key,
	CASE WHEN ac.kind = 'agent' THEN ac.avatar_key END AS agent_avatar_key,
	CASE WHEN ac.kind = 'agent' THEN ac.avatar_thumb_key END AS agent_avatar_thumb_key,
	COALESCE(a.agent_type, '') AS agent_type, COALESCE(a.llm_provider, '') AS agent_llm_provider,
	a.acp_provider AS agent_acp_provider,
	a.cli_provider AS agent_cli_provider,
	CASE WHEN ac.kind = 'agent' THEN ac.description ELSE '' END AS agent_description,
	COALESCE(pm.description, '') AS description`

const projectMemberFrom = `project_members pm
		JOIN accounts ac ON ac.id = pm.account_id
		LEFT JOIN users u ON u.id = pm.account_id
		LEFT JOIN agents a ON a.id = pm.account_id`

// ListAllMembers returns all active (non-deleted) members of a project enriched with user and role info.
func (r *ProjectRepository) ListAllMembers(ctx context.Context, projectID uuid.UUID) ([]*projectdom.ProjectMember, error) {
	var rows []projectMemberReadRow
	if err := r.db.SelectContext(ctx, &rows, `
		SELECT `+projectMemberCols+`
		FROM `+projectMemberFrom+`
		WHERE pm.project_id = $1 AND pm.deleted_at IS NULL
		ORDER BY COALESCE(u.username, a.handle, ac.name) ASC`, projectID.String()); err != nil {
		return nil, fmt.Errorf("project repo: list members: %w", err)
	}

	members := make([]*projectdom.ProjectMember, 0, len(rows))
	for i := range rows {
		members = append(members, toMemberEntity(&rows[i]))
	}
	if err := r.loadMemberRoles(ctx, members); err != nil {
		return nil, err
	}
	return members, nil
}

// ListMembershipsOfAccount returns the active memberships of one account, with
// their roles, in every project that is not deleted.
func (r *ProjectRepository) ListMembershipsOfAccount(ctx context.Context, accountID uuid.UUID) ([]*projectdom.ProjectMember, error) {
	var rows []projectMemberReadRow
	if err := r.db.SelectContext(ctx, &rows, `
		SELECT `+projectMemberCols+`
		FROM `+projectMemberFrom+`
		JOIN projects p ON p.id = pm.project_id AND p.deleted_at IS NULL
		WHERE pm.account_id = $1 AND pm.deleted_at IS NULL
		ORDER BY pm.project_id`, accountID.String()); err != nil {
		return nil, fmt.Errorf("project repo: list memberships of account: %w", err)
	}
	members := make([]*projectdom.ProjectMember, 0, len(rows))
	for i := range rows {
		members = append(members, toMemberEntity(&rows[i]))
	}
	if err := r.loadMemberRoles(ctx, members); err != nil {
		return nil, err
	}
	return members, nil
}

// memberSortKey is ProjectMember.SortKey in SQL; lists order by its lowercase.
const (
	memberSortKey     = `COALESCE(u.username, a.handle, ac.name)`
	memberNameSortKey = `LOWER(` + memberSortKey + `)`
)

// memberListWhere builds the WHERE clause (and args, numbered from $1) for a
// project's member list.
func memberListWhere(projectID uuid.UUID, filter projectdom.MemberFilter) (string, []any) {
	args := []any{projectID.String()}
	where := `pm.project_id = $1 AND pm.deleted_at IS NULL`
	if filter.RoleID != nil {
		args = append(args, filter.RoleID.String())
		where += fmt.Sprintf(` AND EXISTS (
			SELECT 1 FROM effective_role_attachments ra
			WHERE ra.project_id = pm.project_id AND ra.account_id = pm.account_id
			  AND ra.role_id = $%d::uuid)`, len(args))
	}
	if filter.MemberType != "" {
		args = append(args, filter.MemberType)
		where += fmt.Sprintf(` AND (CASE ac.kind WHEN 'user' THEN 'human' ELSE ac.kind END) = $%d`, len(args))
	}
	if len(filter.AccountIDs) > 0 {
		ids := make([]string, 0, len(filter.AccountIDs))
		for _, id := range filter.AccountIDs {
			ids = append(ids, id.String())
		}
		args = append(args, ids)
		where += fmt.Sprintf(` AND (pm.account_id = ANY($%[1]d::uuid[]) OR pm.id = ANY($%[1]d::uuid[]))`, len(args))
	}
	list := &argList{args: args}
	where += memberSearchSQL(filter.Search, list)
	return where, list.args
}

// memberSearchSQL is the condition that every word of search is in the name of
// the account ac, the username of its user row u or the handle of its agent row a.
func memberSearchSQL(search string, args *argList) string {
	var where string
	for _, word := range strings.Fields(search) {
		p := args.addArg("%" + escapeLike(word) + "%")
		where += ` AND (LOWER(COALESCE(u.username, '')) LIKE LOWER(` + p + `) ESCAPE '\' OR LOWER(ac.name) LIKE LOWER(` + p + `) ESCAPE '\' OR LOWER(COALESCE(a.handle, '')) LIKE LOWER(` + p + `) ESCAPE '\')`
	}
	return where
}

// CountMembers returns the number of active members of the project matching filter.
func (r *ProjectRepository) CountMembers(ctx context.Context, projectID uuid.UUID, filter projectdom.MemberFilter) (int64, error) {
	where, args := memberListWhere(projectID, filter)
	var n int64
	if err := r.db.GetContext(ctx, &n, `SELECT COUNT(*) FROM `+projectMemberFrom+` WHERE `+where, args...); err != nil {
		return 0, fmt.Errorf("project repo: count members: %w", err)
	}
	return n, nil
}

// ListMembers returns up to limit members ordered by name after the
// member named by cursorAfter, and whether more follow. Filtering happens in
// the query, before the page is cut.
func (r *ProjectRepository) ListMembers(ctx context.Context, projectID uuid.UUID, limit int, cursorAfter *string, filter projectdom.MemberFilter) ([]*projectdom.ProjectMember, bool, error) {
	if limit <= 0 {
		limit = 20
	}
	where, args := memberListWhere(projectID, filter)
	if cursorAfter != nil {
		key, cursorID, err := projectdom.DecodeMemberCursor(*cursorAfter)
		if err != nil {
			return nil, false, err
		}
		args = append(args, key, cursorID.String())
		where += fmt.Sprintf(` AND (`+memberNameSortKey+`, pm.id) > (LOWER($%d::text), $%d::uuid)`, len(args)-1, len(args))
	}
	args = append(args, limit+1)

	var rows []projectMemberReadRow
	if err := r.db.SelectContext(ctx, &rows, `
		SELECT `+projectMemberCols+`
		FROM `+projectMemberFrom+`
		WHERE `+where+fmt.Sprintf(`
		ORDER BY `+memberNameSortKey+`, pm.id
		LIMIT $%d`, len(args)), args...); err != nil {
		return nil, false, fmt.Errorf("project repo: list members after: %w", err)
	}
	hasMore := len(rows) > limit
	if hasMore {
		rows = rows[:limit]
	}
	members := make([]*projectdom.ProjectMember, 0, len(rows))
	for i := range rows {
		members = append(members, toMemberEntity(&rows[i]))
	}
	if !filter.SkipRoles {
		if err := r.loadMemberRoles(ctx, members); err != nil {
			return nil, false, err
		}
	}
	return members, hasMore, nil
}

// loadMemberRoles fills in Roles and GroupRoles: for each member, the roles its
// principal holds inside its project directly and through the project's group,
// sorted by name.
func (r *ProjectRepository) loadMemberRoles(ctx context.Context, members []*projectdom.ProjectMember) error {
	if len(members) == 0 {
		return nil
	}
	type key struct{ project, account string }
	projects, accounts := make([]string, 0, len(members)), make([]string, 0, len(members))
	for _, m := range members {
		projects, accounts = append(projects, m.ProjectID.String()), append(accounts, m.AccountID.String())
	}
	var rows []struct {
		ProjectID string `db:"project_id"`
		AccountID string `db:"account_id"`
		RoleID    string `db:"role_id"`
		Name      string `db:"name"`
		ViaGroup  bool   `db:"via_group"`
	}
	if err := r.db.SelectContext(ctx, &rows, `
		SELECT ra.project_id::text AS project_id, ra.account_id::text AS account_id, r.id::text AS role_id, r.name,
		       ra.project_group_id IS NOT NULL AS via_group
		FROM effective_role_attachments ra JOIN roles r ON r.id = ra.role_id
		WHERE ra.project_id = ANY($1::uuid[]) AND ra.account_id = ANY($2::uuid[])
		ORDER BY r.name, r.id`, projects, accounts); err != nil {
		return fmt.Errorf("project repo: load member roles: %w", err)
	}
	direct, viaGroup := make(map[key][]roledom.Summary, len(rows)), make(map[key][]roledom.Summary)
	for _, row := range rows {
		rid, err := uuid.Parse(row.RoleID)
		if err != nil {
			return fmt.Errorf("project repo: load member roles: bad role id %q: %w", row.RoleID, err)
		}
		roles := direct
		if row.ViaGroup {
			roles = viaGroup
		}
		k := key{row.ProjectID, row.AccountID}
		roles[k] = append(roles[k], roledom.Summary{ID: rid, Name: row.Name})
	}
	for _, m := range members {
		k := key{m.ProjectID.String(), m.AccountID.String()}
		m.Roles = direct[k]
		if m.Roles == nil {
			m.Roles = []roledom.Summary{}
		}
		m.GroupRoles = viaGroup[k]
	}
	return nil
}

// memberWithRoles loads the roles of a single member read.
func (r *ProjectRepository) memberWithRoles(ctx context.Context, m *projectdom.ProjectMember) (*projectdom.ProjectMember, error) {
	if err := r.loadMemberRoles(ctx, []*projectdom.ProjectMember{m}); err != nil {
		return nil, err
	}
	return m, nil
}

// CountDistinctAgentsByProjects returns the number of distinct agents with
// an active membership across all of projectIDs, in a single query — the
// cross-project equivalent of calling ListAllMembers once per project and
// deduping agent_id in application code. The per-project agent scopes attached
// to ctx (iam.WithProjectScopes) limit it to the agents the caller may read.
func (r *ProjectRepository) CountDistinctAgentsByProjects(ctx context.Context, projectIDs []uuid.UUID) (int64, error) {
	if len(projectIDs) == 0 {
		return 0, nil
	}

	b := newQueryBuilder()
	b.addInClause("pm.project_id", uuidSliceToStrSlice(projectIDs))
	clause, none, err := projectScopesSQL(ctx, "agent", memberAgentScopeColumns, "pm.project_id", b)
	if err != nil {
		return 0, err
	}
	if none {
		return 0, nil
	}
	if clause != "" {
		b.whereClauses = append(b.whereClauses, clause)
	}

	var count int64
	query := `
		SELECT COUNT(DISTINCT pm.account_id)
		FROM project_members pm
		JOIN accounts ac ON ac.id = pm.account_id AND ac.kind = 'agent'
		WHERE pm.deleted_at IS NULL AND ` + strings.Join(b.whereClauses, " AND ")
	if err := r.db.GetContext(ctx, &count, query, b.args...); err != nil {
		return 0, fmt.Errorf("project repo: count distinct agents: %w", err)
	}
	return count, nil
}

// FindMember returns the active member record of an account (user, agent or
// service account) in the project.
func (r *ProjectRepository) FindMember(ctx context.Context, projectID, accountID uuid.UUID) (*projectdom.ProjectMember, error) {
	var row projectMemberReadRow
	err := r.db.GetContext(ctx, &row, `
		SELECT `+projectMemberCols+`
		FROM `+projectMemberFrom+`
		WHERE pm.project_id = $1 AND pm.account_id = $2 AND pm.deleted_at IS NULL`,
		projectID.String(), accountID.String())
	if errors.Is(err, sql.ErrNoRows) {
		return nil, projectdom.ErrMemberNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("project repo: find member: %w", err)
	}
	return r.memberWithRoles(ctx, toMemberEntity(&row))
}

// FindMemberByID returns the active member record for the given project_members.id.
// Used by the notification service to resolve an assignee member ID to a user ID.
func (r *ProjectRepository) FindMemberByID(ctx context.Context, memberID uuid.UUID) (*projectdom.ProjectMember, error) {
	var row projectMemberReadRow
	err := r.db.GetContext(ctx, &row, `
		SELECT `+projectMemberCols+`
		FROM `+projectMemberFrom+`
		WHERE pm.id = $1 AND pm.deleted_at IS NULL`, memberID.String())
	if errors.Is(err, sql.ErrNoRows) {
		return nil, projectdom.ErrMemberNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("project repo: find member by id: %w", err)
	}
	return r.memberWithRoles(ctx, toMemberEntity(&row))
}

// AddMember inserts a project_members row, or restores a previously
// soft-deleted one, and attaches roleIDs to the member inside the project, all
// in one transaction. Whatever role attachments the principal still has in
// the project are dropped first, so the member starts with exactly roleIDs.
func (r *ProjectRepository) AddMember(ctx context.Context, m *projectdom.ProjectMember, roleIDs []uuid.UUID, createdBy *uuid.UUID) error {
	return WithTx(ctx, r.db, func(tx *sqlx.Tx) error {
		if err := lockProjectMembersTx(ctx, tx, m.ProjectID); err != nil {
			return err
		}
		// First try to restore a previously soft-deleted membership for this
		// project+user pair, updating its description (preserving original
		// created_at).
		restore, err := tx.ExecContext(ctx, `
			UPDATE project_members
			SET description = $3, deleted_at = NULL
			WHERE project_id = $1 AND account_id = $2 AND deleted_at IS NOT NULL`,
			m.ProjectID.String(), m.AccountID.String(), m.Description,
		)
		if err != nil {
			return fmt.Errorf("project repo: restore member: %w", err)
		}
		restored, _ := restore.RowsAffected()
		if restored == 0 {
			// No soft-deleted row to restore; insert a fresh membership.
			result, err := tx.ExecContext(ctx, `
				INSERT INTO project_members (id, project_id, account_id, description, created_at, deleted_at)
				VALUES ($1, $2, $3, $4, NOW(), NULL)
				ON CONFLICT (project_id, account_id) WHERE deleted_at IS NULL DO NOTHING`,
				m.ID.String(), m.ProjectID.String(), m.AccountID.String(), m.Description,
			)
			if err != nil {
				return fmt.Errorf("project repo: add member: %w", err)
			}
			if n, _ := result.RowsAffected(); n == 0 {
				return projectdom.ErrMemberAlreadyAdded
			}
		}
		return replaceProjectAttachmentsTx(ctx, tx, m.AccountID, m.ProjectID, roleIDs, createdBy)
	})
}

// AddAgentMember inserts a project_members row for an AI agent and attaches
// roleIDs to the agent inside the project, in one transaction.
func (r *ProjectRepository) AddAgentMember(ctx context.Context, memberID, projectID, agentID uuid.UUID, roleIDs []uuid.UUID, createdBy *uuid.UUID) error {
	return WithTx(ctx, r.db, func(tx *sqlx.Tx) error {
		if err := lockProjectMembersTx(ctx, tx, projectID); err != nil {
			return err
		}
		result, err := tx.ExecContext(ctx, `
			INSERT INTO project_members (id, project_id, account_id, created_at, deleted_at)
			VALUES ($1, $2, $3, NOW(), NULL)
			ON CONFLICT (project_id, account_id) WHERE deleted_at IS NULL DO NOTHING`,
			memberID.String(), projectID.String(), agentID.String(),
		)
		if err != nil {
			return fmt.Errorf("project repo: add agent member: %w", err)
		}
		if n, _ := result.RowsAffected(); n == 0 {
			return projectdom.ErrMemberAlreadyAdded
		}
		return replaceProjectAttachmentsTx(ctx, tx, agentID, projectID, roleIDs, createdBy)
	})
}

// replaceProjectAttachmentsTx makes the principal's attachments inside the
// project exactly roleIDs. It is used right after a membership row was
// created, when any attachment the principal still has there is stale (the
// principal was not an active member, so it granted nothing).
func replaceProjectAttachmentsTx(ctx context.Context, tx *sqlx.Tx, accountID, projectID uuid.UUID, roleIDs []uuid.UUID, createdBy *uuid.UUID) error {
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM role_attachments
		WHERE project_id = $1::uuid AND account_id = $2::uuid`,
		projectID.String(), accountID.String()); err != nil {
		return fmt.Errorf("project repo: clear stale attachments: %w", err)
	}
	_, err := attachRolesTx(ctx, tx, accountID, &projectID, roleIDs, createdBy)
	return err
}

// RemoveAgentMember soft-deletes the membership row for the given agent.
func (r *ProjectRepository) RemoveAgentMember(ctx context.Context, projectID, agentID uuid.UUID) error {
	_, err := r.removeMember(ctx, projectID, agentID)
	return err
}

// removeMemberSQL soft-deletes the active project_members row of a project and
// account (with $1 = deleted_at) and, in the same statement, deletes the removed
// principal's role_attachments scoped to that project, so a removed member
// keeps no IAM role there (re-adding them starts from nothing). It returns
// whether there was such a row.
const removeMemberSQL = `
		WITH removed AS (
			UPDATE project_members SET deleted_at = $1
			WHERE project_id = $2 AND account_id = $3 AND deleted_at IS NULL
			RETURNING project_id, account_id
		), detached AS (
			DELETE FROM role_attachments ra
			USING removed m
			WHERE ra.project_id = m.project_id AND ra.account_id = m.account_id
			RETURNING 1
		)
		SELECT EXISTS (SELECT 1 FROM removed)`

// removeMember ends a membership and reports whether there was one. A member who
// has access through the project's group stays: ErrMemberFromGroup.
func (r *ProjectRepository) removeMember(ctx context.Context, projectID, accountID uuid.UUID) (removed bool, err error) {
	err = WithTx(ctx, r.db, func(tx *sqlx.Tx) error {
		if err := lockProjectMembersTx(ctx, tx, projectID); err != nil {
			return err
		}
		viaGroup, err := hasGroupRoleTx(ctx, tx, projectID, accountID)
		if err != nil {
			return err
		}
		if viaGroup {
			return projectdom.ErrMemberFromGroup
		}
		if err := tx.GetContext(ctx, &removed, removeMemberSQL,
			time.Now().UTC(), projectID.String(), accountID.String()); err != nil {
			return fmt.Errorf("project repo: remove member: %w", err)
		}
		return nil
	})
	return removed, err
}

// RemoveMember soft-deletes the membership row for the given project + user.
func (r *ProjectRepository) RemoveMember(ctx context.Context, projectID, accountID uuid.UUID) error {
	removed, err := r.removeMember(ctx, projectID, accountID)
	if err != nil {
		return err
	}
	if !removed {
		return projectdom.ErrMemberNotFound
	}
	return nil
}

// UpdateMemberDescription changes the Jev-facing description of an existing
// active project member by member ID.
func (r *ProjectRepository) UpdateMemberDescription(ctx context.Context, memberID uuid.UUID, description string) error {
	result, err := r.db.ExecContext(ctx, `
		UPDATE project_members SET description = $1 WHERE id = $2 AND deleted_at IS NULL`,
		description, memberID.String(),
	)
	if err != nil {
		return fmt.Errorf("project repo: update member description: %w", err)
	}
	if n, _ := result.RowsAffected(); n == 0 {
		return projectdom.ErrMemberNotFound
	}
	return nil
}

// RemoveMemberByMemberID soft-deletes the membership row for the given member ID.
func (r *ProjectRepository) RemoveMemberByMemberID(ctx context.Context, memberID uuid.UUID) error {
	var m struct {
		ProjectID uuid.UUID `db:"project_id"`
		AccountID uuid.UUID `db:"account_id"`
	}
	err := r.db.GetContext(ctx, &m, `
		SELECT project_id, account_id FROM project_members WHERE id = $1 AND deleted_at IS NULL`, memberID)
	if errors.Is(err, sql.ErrNoRows) {
		return projectdom.ErrMemberNotFound
	}
	if err != nil {
		return fmt.Errorf("project repo: remove member: %w", err)
	}
	return r.RemoveMember(ctx, m.ProjectID, m.AccountID)
}

// --- Mapping helpers --------------------------------------------------------

func toProjectEntity(rec *projectRecord) (*projectdom.Project, error) {
	id, err := uuid.Parse(rec.ID)
	if err != nil {
		return nil, fmt.Errorf("project repo: parse id: %w", err)
	}
	settings := map[string]any{}
	if len(rec.Settings) > 0 {
		if err := json.Unmarshal(rec.Settings, &settings); err != nil {
			return nil, fmt.Errorf("project repo: unmarshal settings: %w", err)
		}
	}
	var createdBy *uuid.UUID
	if rec.CreatedBy != nil {
		if uid, err := uuid.Parse(*rec.CreatedBy); err == nil {
			createdBy = &uid
		}
	}
	return &projectdom.Project{
		ID:              id,
		Name:            rec.Name,
		Description:     rec.Description,
		TaskIDPrefix:    rec.TaskIDPrefix,
		Settings:        settings,
		AvatarKey:       rec.AvatarKey,
		AvatarThumbKey:  rec.AvatarThumbKey,
		CreatedBy:       createdBy,
		CreatedAt:       rec.CreatedAt,
		DeletedAt:       rec.DeletedAt,
		JevAPIKeySecret: rec.JevAPIKeySecret,
		JevBaseURL:      rec.JevBaseURL,
		JevModel:        rec.JevModel,
		ProjectGroupID:  rec.ProjectGroupID,
	}, nil
}

func toProjectEntities(records []projectRecord) ([]*projectdom.Project, error) {
	projects := make([]*projectdom.Project, len(records))
	for i := range records {
		p, err := toProjectEntity(&records[i])
		if err != nil {
			return nil, err
		}
		projects[i] = p
	}
	return projects, nil
}

func fromProjectEntity(p *projectdom.Project) (*projectRecord, error) {
	settings, err := json.Marshal(p.Settings)
	if err != nil {
		return nil, fmt.Errorf("project repo: marshal settings: %w", err)
	}
	var createdBy *string
	if p.CreatedBy != nil {
		s := p.CreatedBy.String()
		createdBy = &s
	}
	return &projectRecord{
		ID:             p.ID.String(),
		Name:           p.Name,
		Description:    p.Description,
		TaskIDPrefix:   p.TaskIDPrefix,
		Settings:       settings,
		CreatedBy:      createdBy,
		CreatedAt:      p.CreatedAt,
		ProjectGroupID: p.ProjectGroupID,
	}, nil
}

func toMemberEntity(row *projectMemberReadRow) *projectdom.ProjectMember {
	id, _ := uuid.Parse(row.ID)
	projectID, _ := uuid.Parse(row.ProjectID)
	m := &projectdom.ProjectMember{
		ID:                  id,
		ProjectID:           projectID,
		Roles:               []roledom.Summary{},
		Username:            row.Username,
		FullName:            row.FullName,
		CreatedAt:           row.CreatedAt,
		DeletedAt:           row.DeletedAt,
		MemberType:          row.MemberType,
		AgentName:           row.AgentName,
		AgentHandle:         row.AgentHandle,
		UserAvatarKey:       row.UserAvatarKey,
		UserAvatarThumbKey:  row.UserAvatarThumbKey,
		AgentAvatarKey:      row.AgentAvatarKey,
		AgentAvatarThumbKey: row.AgentAvatarThumbKey,
		AgentType:           row.AgentType,
		AgentLLMProvider:    row.AgentLLMProvider,
		AgentACPProvider:    row.AgentACPProvider,
		AgentCLIProvider:    row.AgentCLIProvider,
		AgentDescription:    row.AgentDescription,
		Description:         row.Description,
	}
	m.AccountID, _ = uuid.Parse(row.AccountID)
	if row.UserID != nil {
		userID, _ := uuid.Parse(*row.UserID)
		m.UserID = userID
	}
	if row.AgentID != nil {
		agentID, _ := uuid.Parse(*row.AgentID)
		m.AgentID = &agentID
	}
	return m
}
