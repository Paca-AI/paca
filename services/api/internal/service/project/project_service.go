// Package projectsvc implements project management application services.
package projectsvc

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Paca-AI/api/internal/bootstrap/defaultroles"
	accountdom "github.com/Paca-AI/api/internal/domain/account"
	agentdom "github.com/Paca-AI/api/internal/domain/agent"
	attachmentdom "github.com/Paca-AI/api/internal/domain/attachment"
	projectdom "github.com/Paca-AI/api/internal/domain/project"
	taskdom "github.com/Paca-AI/api/internal/domain/task"
	"github.com/Paca-AI/api/internal/events"
	"github.com/Paca-AI/api/internal/platform/secret"
	activitysvc "github.com/Paca-AI/api/internal/service/activity"
)

// prefixRe validates that a task ID prefix contains only uppercase letters and digits.
var prefixRe = regexp.MustCompile(`^[A-Z0-9]{1,10}$`)

// validatePrefix returns ErrPrefixInvalid if the provided prefix is non-empty
// but does not match the allowed pattern.
func validatePrefix(p string) error {
	if p != "" && !prefixRe.MatchString(p) {
		return projectdom.ErrPrefixInvalid
	}
	return nil
}

// suggestPrefix derives an ASCII prefix using the same word boundaries as the
// create form. Non-ASCII names fall back to PROJ so automatic creation always
// produces a valid key. Create allocates a free suffix using the unique index.
func suggestPrefix(name string) string {
	clean := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
			return r
		}
		return ' '
	}, name)
	words := strings.Fields(clean)
	if len(words) == 0 {
		return "PROJ"
	}
	if len(words) == 1 {
		return strings.ToUpper(words[0][:min(4, len(words[0]))])
	}
	var prefix strings.Builder
	for _, word := range words[:min(4, len(words))] {
		prefix.WriteByte(word[0])
	}
	return strings.ToUpper(prefix.String())
}

// taskBootstrapper is the minimal persistence interface the project service
// needs to seed default task types and statuses at project creation time.
type taskBootstrapper interface {
	CreateTaskType(ctx context.Context, t *taskdom.TaskType) error
	CreateTaskStatus(ctx context.Context, s *taskdom.TaskStatus) error
}

// agentLookup is the minimal interface AddMember needs to validate and
// resolve an agent being invited into a project. Satisfied directly by
// *postgres.AgentRepository — this package depends only on the small
// agentdom domain type, not on the agentsvc service package, so there is no
// import cycle with agentsvc (which itself depends on projectsvc for member
// cache invalidation).
type agentLookup interface {
	FindAgentByID(ctx context.Context, id uuid.UUID) (*agentdom.Agent, error)
}

// Service is the concrete implementation of projectdom.Service.
type Service struct {
	repo     projectdom.Repository
	taskRepo taskBootstrapper
	agents   agentLookup
	// serviceAccounts resolves a service account being invited into a project.
	serviceAccounts serviceAccountLookup
	avatarSvc       attachmentdom.AvatarService
	encryptor       *secret.Encryptor
	activity        activitysvc.Recorder
	// roles is told which roles' attachments changed (see roleGrantsChanged).
	roles RoleInvalidator
	// onDelete runs after a project is deleted, to release what other services
	// hold for it (Git connections). Best effort: the project is gone either way.
	onDelete func(ctx context.Context, id uuid.UUID)
	// onMemberAdded runs after somebody became a member of a project, to settle
	// their access request.
	onMemberAdded memberAddedHook
}

// RoleInvalidator drops cached role policies; *iam.Authorizer implements it.
type RoleInvalidator interface {
	Invalidate(roleIDs ...string)
}

// WithRoleInvalidator wires in the policy cache invalidation called after
// role attachments change (a member or agent added to a project).
func (s *Service) WithRoleInvalidator(inv RoleInvalidator) *Service {
	s.roles = inv
	return s
}

// WithDeleteHook sets a callback run after a project is deleted.
func (s *Service) WithDeleteHook(fn func(ctx context.Context, id uuid.UUID)) *Service {
	s.onDelete = fn
	return s
}

// memberAddedHook is told that an account became a member of a project.
type memberAddedHook func(ctx context.Context, projectID, accountID uuid.UUID)

// WithMemberAddedHook sets a callback run after a person is added to a project,
// and for every member that comes with a group a project is put into.
func (s *Service) WithMemberAddedHook(fn memberAddedHook) *Service {
	s.onMemberAdded = fn
	return s
}

// roleGrantsChanged tells the policy cache which roles gained an attachment.
// Called after the transaction that wrote the attachments has committed.
func (s *Service) roleGrantsChanged(roleIDs []uuid.UUID) {
	if s.roles == nil || len(roleIDs) == 0 {
		return
	}
	ids := make([]string, 0, len(roleIDs))
	for _, id := range roleIDs {
		ids = append(ids, id.String())
	}
	s.roles.Invalidate(ids...)
}

// accessRevoked tells the policy cache that an account lost its project
// attachments (a removed member) or that a whole project is gone. Which roles it held does not matter to the subscribers (the
// announcement means "recheck everyone"), so no ids are passed. Called after
// the removal has committed.
func (s *Service) accessRevoked() {
	if s.roles == nil {
		return
	}
	s.roles.Invalidate()
}

// New returns a configured project service.
func New(repo projectdom.Repository, taskRepo taskBootstrapper, agents agentLookup) *Service {
	return &Service{repo: repo, taskRepo: taskRepo, agents: agents, activity: activitysvc.Discard}
}

// serviceAccountLookup is the part of the service account repository that
// inviting one into a project needs.
type serviceAccountLookup interface {
	FindByID(ctx context.Context, id uuid.UUID) (*accountdom.Account, error)
}

// WithServiceAccounts enables inviting service accounts into projects.
func (s *Service) WithServiceAccounts(lookup serviceAccountLookup) *Service {
	s.serviceAccounts = lookup
	return s
}

// WithAvatarService configures avatar upload support.
func (s *Service) WithAvatarService(svc attachmentdom.AvatarService) *Service {
	s.avatarSvc = svc
	return s
}

// WithEncryptor configures at-rest encryption for a project's Jev API key
// (Project.JevAPIKeySecret) — the same *secret.Encryptor instance used for
// agents.llm_api_key_secret, reused verbatim (see bootstrap/app.go).
func (s *Service) WithEncryptor(enc *secret.Encryptor) *Service {
	s.encryptor = enc
	return s
}

// encryptJevKey mirrors agentsvc.Service.encryptKey: an empty key stays empty,
// and without an encryptor a key is refused (secret.ErrNotConfigured). A key
// stored before that is still read — see platform/jev.ClientForProject.
func (s *Service) encryptJevKey(plaintext string) (string, error) {
	return s.encryptor.Protect(plaintext)
}

// UpdateJevConfig sets a project's Jev credentials. Each of apiKey/baseURL/
// model is independently optional (nil = leave unchanged); apiKey's zero
// value is the empty string, so passing a non-nil empty string explicitly
// clears/disables Jev for this project, mirroring agentsvc.Service's
// UpdateAgent semantics for LLMAPIKey.
func (s *Service) UpdateJevConfig(ctx context.Context, projectID uuid.UUID, apiKey, baseURL, model *string) (*projectdom.Project, error) {
	p, err := s.repo.FindByID(ctx, projectID)
	if err != nil {
		return nil, err
	}

	newKeySecret := p.JevAPIKeySecret
	if apiKey != nil {
		encrypted, err := s.encryptJevKey(strings.TrimSpace(*apiKey))
		if err != nil {
			return nil, fmt.Errorf("project svc: encrypt jev api key: %w", err)
		}
		newKeySecret = encrypted
	}
	newBaseURL := p.JevBaseURL
	if baseURL != nil {
		newBaseURL = strings.TrimSpace(*baseURL)
	}
	if apiKey == nil && p.JevAPIKeySecret != "" && newBaseURL != p.JevBaseURL {
		return nil, projectdom.ErrJevAPIKeyReentryRequired
	}
	newModel := p.JevModel
	if model != nil {
		newModel = strings.TrimSpace(*model)
	}

	if err := s.repo.UpdateJevConfig(ctx, projectID, newKeySecret, newBaseURL, newModel); err != nil {
		return nil, err
	}
	p.JevAPIKeySecret = newKeySecret
	p.JevBaseURL = newBaseURL
	p.JevModel = newModel
	// Names the change only — never the key or its ciphertext.
	s.record(ctx, p.ID, events.EntityProject, p.ID, TopicProjectUpdated, map[string]any{
		"name":    p.Name,
		"changes": []string{"jev_config"},
	})
	return p, nil
}

// ErrAvatarServiceRequired indicates a missing AvatarService dependency when
// an avatar-upload path is invoked.
var ErrAvatarServiceRequired = errors.New("project svc: avatar service required")

// List returns a page of projects and the total count.
func (s *Service) List(ctx context.Context, page, pageSize int) ([]*projectdom.Project, int64, error) {
	if page < 1 {
		page = 1
	}
	if pageSize < 1 {
		pageSize = 20
	}
	offset := (page - 1) * pageSize
	return s.repo.List(ctx, offset, pageSize)
}

// ListAccessible returns only the projects the given user is a member of.
func (s *Service) ListAccessible(ctx context.Context, accountID uuid.UUID, page, pageSize int) ([]*projectdom.Project, int64, error) {
	if page < 1 {
		page = 1
	}
	if pageSize < 1 {
		pageSize = 20
	}
	offset := (page - 1) * pageSize
	return s.repo.ListAccessible(ctx, accountID, offset, pageSize)
}

// ListByGroup is List, or ListAccessible when accountID is set, ordered by group
// name and then project name.
func (s *Service) ListByGroup(ctx context.Context, accountID *uuid.UUID, page, pageSize int) ([]*projectdom.Project, int64, error) {
	if page < 1 {
		page = 1
	}
	if pageSize < 1 {
		pageSize = 20
	}
	offset := (page - 1) * pageSize
	return s.repo.ListByGroup(ctx, accountID, offset, pageSize)
}

// GetByID returns the project with the given ID.
func (s *Service) GetByID(ctx context.Context, id uuid.UUID) (*projectdom.Project, error) {
	return s.repo.FindByID(ctx, id)
}

// Create defines and persists a new project. In the same transaction the
// project gets its default roles (the embedded templates Admin, Analyst,
// Editor and Viewer, instantiated as roles owned by the project, with the
// project's id in their policies) and the creator becomes a member holding
// the Admin role inside the project.
func (s *Service) Create(ctx context.Context, in projectdom.CreateProjectInput) (*projectdom.Project, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, projectdom.ErrNameInvalid
	}

	prefix := strings.ToUpper(strings.TrimSpace(in.TaskIDPrefix))
	autoPrefix := prefix == ""
	if autoPrefix {
		prefix = suggestPrefix(name)
	}
	if err := validatePrefix(prefix); err != nil {
		return nil, err
	}
	if err := projectdom.ValidatePagesSettings(in.Settings); err != nil {
		return nil, err
	}

	now := time.Now()
	p := &projectdom.Project{
		ID:             uuid.New(),
		Name:           name,
		Description:    strings.TrimSpace(in.Description),
		TaskIDPrefix:   prefix,
		Settings:       cloneSettings(in.Settings),
		CreatedBy:      in.CreatedBy,
		CreatedAt:      now,
		ProjectGroupID: in.ProjectGroupID,
	}

	setup := projectdom.ProjectSetup{Creator: in.CreatedBy, CreatorRole: defaultroles.ProjectAdmin}
	for _, r := range defaultroles.Instantiate(p.ID) {
		setup.Roles = append(setup.Roles, projectdom.SetupRole{
			Name: r.Name, Description: r.Description, Policy: r.Policy, System: r.System,
		})
	}
	// The index is the arbiter: a preflight availability check alone races.
	// Each failed Create rolls its transaction back, including role/member setup.
	for suffix := int64(2); ; suffix++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		err := s.repo.Create(ctx, p, setup)
		if err == nil {
			break
		}
		if !autoPrefix || !errors.Is(err, projectdom.ErrPrefixTaken) {
			return nil, err
		}
		digits := strconv.FormatInt(suffix, 10)
		if len(digits) > 10 {
			return nil, projectdom.ErrPrefixTaken
		}
		base := prefix
		if len(base)+len(digits) > 10 {
			base = base[:10-len(digits)]
		}
		p.TaskIDPrefix = base + digits
	}

	if p.ProjectGroupID != nil {
		s.groupAccessChanged(context.WithoutCancel(ctx), p.ID, nil)
	}

	// Bootstrap default task types and statuses.
	if s.taskRepo != nil {
		if err := s.seedDefaultTaskTypes(ctx, p.ID, now); err != nil {
			return nil, err
		}
		if err := s.seedDefaultTaskStatuses(ctx, p.ID, now); err != nil {
			return nil, err
		}
	}

	return p, nil
}

func ptr[T any](v T) *T { return &v }

// seedDefaultTaskTypes creates the built-in task types for a new project.
// The "Task" type is the default. Epic is system-managed and read-only.
func (s *Service) seedDefaultTaskTypes(ctx context.Context, projectID uuid.UUID, now time.Time) error {
	defaults := []*taskdom.TaskType{
		{ID: uuid.New(), ProjectID: projectID, Name: "Task", Icon: ptr("CheckSquare"), Color: ptr("#3b82f6"), Description: ptr("A general work item that needs to be completed"), IsDefault: true, CreatedAt: now, UpdatedAt: now},
		{ID: uuid.New(), ProjectID: projectID, Name: "Bug", Icon: ptr("Bug"), Color: ptr("#ef4444"), Description: ptr("An issue or defect that needs to be fixed"), CreatedAt: now, UpdatedAt: now},
		{ID: uuid.New(), ProjectID: projectID, Name: "Story", Icon: ptr("BookOpen"), Color: ptr("#22c55e"), Description: ptr("A user-facing feature or requirement"), CreatedAt: now, UpdatedAt: now},
		{ID: uuid.New(), ProjectID: projectID, Name: "Epic", Icon: ptr("Layers"), Color: ptr("#a855f7"), Description: ptr("A large body of work that can be broken down into smaller tasks"), IsSystem: true, CreatedAt: now, UpdatedAt: now},
	}
	for _, tt := range defaults {
		if err := s.taskRepo.CreateTaskType(ctx, tt); err != nil {
			return err
		}
	}
	return nil
}

// seedDefaultTaskStatuses creates the five built-in task statuses for a new
// project. Refinement comes first: it holds draft tasks (see
// docs/ai-agent/pm-agent.md); Backlog stays the default status.
func (s *Service) seedDefaultTaskStatuses(ctx context.Context, projectID uuid.UUID, now time.Time) error {
	defaults := []*taskdom.TaskStatus{
		{ID: uuid.New(), ProjectID: projectID, Name: "Refinement", Color: ptr("#a855f7"), Position: 1, Category: taskdom.StatusCategoryRefinement, CreatedAt: now, UpdatedAt: now},
		{ID: uuid.New(), ProjectID: projectID, Name: "Backlog", Color: ptr("#64748b"), Position: 2, Category: taskdom.StatusCategoryBacklog, IsDefault: true, CreatedAt: now, UpdatedAt: now},
		{ID: uuid.New(), ProjectID: projectID, Name: "Todo", Color: ptr("#eab308"), Position: 3, Category: taskdom.StatusCategoryTodo, CreatedAt: now, UpdatedAt: now},
		{ID: uuid.New(), ProjectID: projectID, Name: "In Progress", Color: ptr("#3b82f6"), Position: 4, Category: taskdom.StatusCategoryInProgress, CreatedAt: now, UpdatedAt: now},
		{ID: uuid.New(), ProjectID: projectID, Name: "Done", Color: ptr("#22c55e"), Position: 5, Category: taskdom.StatusCategoryDone, CreatedAt: now, UpdatedAt: now},
	}
	for _, ts := range defaults {
		if err := s.taskRepo.CreateTaskStatus(ctx, ts); err != nil {
			return err
		}
	}
	return nil
}

// Update modifies an existing project's mutable fields.
func (s *Service) Update(ctx context.Context, id uuid.UUID, in projectdom.UpdateProjectInput) (*projectdom.Project, error) {
	p, err := s.repo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	// Checked before any field of p changes, so a rejected update leaves the
	// loaded project untouched.
	if err := projectdom.ValidatePagesSettings(in.Settings); err != nil {
		return nil, err
	}

	name := strings.TrimSpace(in.Name)
	if name != "" {
		p.Name = name
	}
	if in.Description != nil {
		p.Description = strings.TrimSpace(*in.Description)
	}
	if rawPrefix := strings.ToUpper(strings.TrimSpace(in.TaskIDPrefix)); rawPrefix != "" {
		if err := validatePrefix(rawPrefix); err != nil {
			return nil, err
		}
		p.TaskIDPrefix = rawPrefix
	}
	if in.Settings != nil {
		p.Settings = cloneSettings(in.Settings)
	}

	if err := s.repo.Update(ctx, p); err != nil {
		return nil, err
	}
	s.record(ctx, p.ID, events.EntityProject, p.ID, TopicProjectUpdated, map[string]any{
		"name":    p.Name,
		"changes": projectChangedFields(in),
	})
	return p, nil
}

// MoveToGroup puts the project into a group, or takes it out of its group when
// groupID is nil. The members of the groups gain and lose the project with it.
func (s *Service) MoveToGroup(ctx context.Context, id uuid.UUID, groupID *uuid.UUID) (*projectdom.Project, error) {
	// Everything that can fail comes before the move: a stored one has to be
	// announced.
	p, err := s.repo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	before, err := s.repo.ListAllMembers(ctx, id)
	if err != nil {
		return nil, err
	}
	moved, err := s.repo.MoveToGroup(ctx, id, groupID)
	if err != nil {
		return nil, err
	}
	p.ProjectGroupID = groupID
	if moved {
		// A request cancelled now must not skip this either.
		ctx = context.WithoutCancel(ctx)
		s.activity.Record(ctx, GroupChangedEntry(p.ID, p.Name))
		s.groupAccessChanged(ctx, p.ID, before)
	}
	return p, nil
}

// groupAccessChanged is called after a project was stored in another group than
// before: open connections are checked again, and the members that came and went
// with the groups are recorded.
func (s *Service) groupAccessChanged(ctx context.Context, projectID uuid.UUID, before []*projectdom.ProjectMember) {
	s.accessRevoked()
	after, err := s.repo.ListAllMembers(ctx, projectID)
	if err != nil {
		slog.WarnContext(ctx, "changes of project group access not recorded", "project_id", projectID, "error", err)
		return
	}
	recordGroupAccess(ctx, s.activity, s.onMemberAdded, before, after)
}

// projectChangedFields lists the fields an update touched, for the activity
// log. Settings are not diffed — the log only says they changed.
func projectChangedFields(in projectdom.UpdateProjectInput) []string {
	var out []string
	if strings.TrimSpace(in.Name) != "" {
		out = append(out, "name")
	}
	if in.Description != nil {
		out = append(out, "description")
	}
	if strings.TrimSpace(in.TaskIDPrefix) != "" {
		out = append(out, "task_id_prefix")
	}
	if in.Settings != nil {
		out = append(out, "settings")
	}
	return out
}

// Delete soft-deletes a project by setting deleted_at.
func (s *Service) Delete(ctx context.Context, id uuid.UUID) error {
	_, err := s.repo.FindByID(ctx, id)
	if err != nil {
		return err
	}
	if err := s.repo.Delete(ctx, id); err != nil {
		return err
	}
	if s.onDelete != nil {
		s.onDelete(ctx, id)
	}
	// Every member's sockets in the project must leave its rooms.
	s.accessRevoked()
	return nil
}

// InitiateAvatarUpload starts an avatar upload for the project.
func (s *Service) InitiateAvatarUpload(ctx context.Context, projectID uuid.UUID, fileName, contentType string, fileSize int64, uploadedBy uuid.UUID) (*attachmentdom.UploadSession, error) {
	if s.avatarSvc == nil {
		return nil, ErrAvatarServiceRequired
	}
	if _, err := s.repo.FindByID(ctx, projectID); err != nil {
		return nil, err
	}
	return s.avatarSvc.InitiateAvatarUpload(ctx, attachmentdom.AvatarUploadInput{
		OwnerKind:   attachmentdom.AvatarOwnerProject,
		OwnerID:     projectID,
		FileName:    fileName,
		ContentType: contentType,
		FileSize:    fileSize,
		UploadedBy:  uploadedBy,
	})
}

// CompleteAvatarUpload finishes an avatar upload, replacing any previous avatar.
func (s *Service) CompleteAvatarUpload(ctx context.Context, projectID, fileID uuid.UUID) (*projectdom.Project, error) {
	if s.avatarSvc == nil {
		return nil, ErrAvatarServiceRequired
	}
	p, err := s.repo.FindByID(ctx, projectID)
	if err != nil {
		return nil, err
	}

	keys, err := s.avatarSvc.CompleteAvatarUpload(ctx, attachmentdom.AvatarCompleteInput{
		OwnerKind: attachmentdom.AvatarOwnerProject,
		OwnerID:   projectID,
		FileID:    fileID,
	})
	if err != nil {
		return nil, err
	}

	oldKey, oldThumbKey := p.AvatarKey, p.AvatarThumbKey
	p.AvatarKey = &keys.Key
	p.AvatarThumbKey = &keys.ThumbKey
	if err := s.repo.Update(ctx, p); err != nil {
		return nil, err
	}

	s.avatarSvc.DeleteAvatarObjects(ctx, oldKey, oldThumbKey)
	return p, nil
}

// RemoveAvatar clears the project's avatar, deleting the underlying objects.
func (s *Service) RemoveAvatar(ctx context.Context, projectID uuid.UUID) (*projectdom.Project, error) {
	if s.avatarSvc == nil {
		return nil, ErrAvatarServiceRequired
	}
	p, err := s.repo.FindByID(ctx, projectID)
	if err != nil {
		return nil, err
	}

	oldKey, oldThumbKey := p.AvatarKey, p.AvatarThumbKey
	if oldKey == nil && oldThumbKey == nil {
		return p, nil
	}
	p.AvatarKey = nil
	p.AvatarThumbKey = nil
	if err := s.repo.Update(ctx, p); err != nil {
		return nil, err
	}

	s.avatarSvc.DeleteAvatarObjects(ctx, oldKey, oldThumbKey)
	return p, nil
}

func cloneSettings(in map[string]any) map[string]any {
	if in == nil {
		return map[string]any{}
	}
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}
