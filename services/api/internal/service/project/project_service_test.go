package projectsvc

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Paca-AI/api/internal/bootstrap/defaultroles"
	attachmentdom "github.com/Paca-AI/api/internal/domain/attachment"
	projectdom "github.com/Paca-AI/api/internal/domain/project"
	taskdom "github.com/Paca-AI/api/internal/domain/task"
	"github.com/Paca-AI/api/internal/platform/authz/iam"
)

// ---------------------------------------------------------------------------
// Minimal fake avatar service
// ---------------------------------------------------------------------------

// fakeAvatarService is a bare-bones attachmentdom.AvatarService double —
// CompleteAvatarUpload always returns nextKeys, and DeleteAvatarObjects
// records what it was asked to delete so tests can assert the *previous*
// avatar's keys were cleaned up after a replace.
type fakeAvatarService struct {
	mu          sync.Mutex
	nextKeys    *attachmentdom.AvatarKeys
	completeErr error
	deletedKeys []string
}

func (f *fakeAvatarService) InitiateAvatarUpload(context.Context, attachmentdom.AvatarUploadInput) (*attachmentdom.UploadSession, error) {
	return &attachmentdom.UploadSession{FileID: uuid.New(), UploadURL: "https://fake/upload"}, nil
}

func (f *fakeAvatarService) CompleteAvatarUpload(context.Context, attachmentdom.AvatarCompleteInput) (*attachmentdom.AvatarKeys, error) {
	if f.completeErr != nil {
		return nil, f.completeErr
	}
	return f.nextKeys, nil
}

func (f *fakeAvatarService) ResolveAvatarURL(context.Context, *string) (*string, error) {
	return nil, nil
}

func (f *fakeAvatarService) DeleteAvatarObjects(_ context.Context, keys ...*string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, k := range keys {
		if k != nil && *k != "" {
			f.deletedKeys = append(f.deletedKeys, *k)
		}
	}
}

// ---------------------------------------------------------------------------
// Minimal fake project repository
// ---------------------------------------------------------------------------

type fakeProjectRepo struct {
	mu       sync.Mutex
	projects map[uuid.UUID]*projectdom.Project
	members  []projectdom.ProjectMember
	// setups records what Create was asked to write next to each project.
	setups map[uuid.UUID]projectdom.ProjectSetup
}

func newFakeProjectRepo() *fakeProjectRepo {
	return &fakeProjectRepo{
		projects: make(map[uuid.UUID]*projectdom.Project),
		setups:   make(map[uuid.UUID]projectdom.ProjectSetup),
	}
}

func (r *fakeProjectRepo) List(_ context.Context, _, _ int) ([]*projectdom.Project, int64, error) {
	return nil, 0, nil
}
func (r *fakeProjectRepo) ListAccessible(_ context.Context, _ uuid.UUID, _, _ int) ([]*projectdom.Project, int64, error) {
	return nil, 0, nil
}
func (r *fakeProjectRepo) ListByGroup(context.Context, *uuid.UUID, int, int) ([]*projectdom.Project, int64, error) {
	return nil, 0, nil
}
func (r *fakeProjectRepo) MoveToGroup(_ context.Context, id uuid.UUID, groupID *uuid.UUID) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, ok := r.projects[id]
	if !ok {
		return false, projectdom.ErrNotFound
	}
	if p.ProjectGroupID == groupID {
		return false, nil
	}
	p.ProjectGroupID = groupID
	return true, nil
}
func (r *fakeProjectRepo) FindByID(_ context.Context, id uuid.UUID) (*projectdom.Project, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, ok := r.projects[id]
	if !ok {
		return nil, projectdom.ErrNotFound
	}
	return p, nil
}
func (r *fakeProjectRepo) Create(_ context.Context, p *projectdom.Project, setup projectdom.ProjectSetup) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.projects[p.ID] = p
	r.setups[p.ID] = setup
	return nil
}
func (r *fakeProjectRepo) Update(_ context.Context, p *projectdom.Project) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.projects[p.ID] = p
	return nil
}
func (r *fakeProjectRepo) UpdateJevConfig(_ context.Context, projectID uuid.UUID, apiKeySecret, baseURL, model string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, ok := r.projects[projectID]
	if !ok {
		return projectdom.ErrNotFound
	}
	p.JevAPIKeySecret = apiKeySecret
	p.JevBaseURL = baseURL
	p.JevModel = model
	return nil
}
func (r *fakeProjectRepo) Delete(_ context.Context, id uuid.UUID) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.projects, id)
	return nil
}
func (r *fakeProjectRepo) CountMembers(context.Context, uuid.UUID, projectdom.MemberFilter) (int64, error) {
	return 0, nil
}

func (r *fakeProjectRepo) ListMembers(context.Context, uuid.UUID, int, *string, projectdom.MemberFilter) ([]*projectdom.ProjectMember, bool, error) {
	return nil, false, nil
}

func (r *fakeProjectRepo) ListAllMembers(_ context.Context, _ uuid.UUID) ([]*projectdom.ProjectMember, error) {
	return nil, nil
}
func (r *fakeProjectRepo) CountDistinctAgentsByProjects(_ context.Context, _ []uuid.UUID) (int64, error) {
	return 0, nil
}
func (r *fakeProjectRepo) FindMember(_ context.Context, _ uuid.UUID, _ uuid.UUID) (*projectdom.ProjectMember, error) {
	return nil, projectdom.ErrMemberNotFound
}
func (r *fakeProjectRepo) AddMember(_ context.Context, m *projectdom.ProjectMember, _ []uuid.UUID, _ *uuid.UUID) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.members = append(r.members, *m)
	return nil
}
func (r *fakeProjectRepo) RemoveMember(_ context.Context, _, _ uuid.UUID) error { return nil }
func (r *fakeProjectRepo) FindMemberByID(_ context.Context, _ uuid.UUID) (*projectdom.ProjectMember, error) {
	return nil, projectdom.ErrMemberNotFound
}
func (r *fakeProjectRepo) AddAgentMember(_ context.Context, _, _, _ uuid.UUID, _ []uuid.UUID, _ *uuid.UUID) error {
	return nil
}
func (r *fakeProjectRepo) RemoveAgentMember(_ context.Context, _, _ uuid.UUID) error { return nil }
func (r *fakeProjectRepo) UpdateMemberDescription(_ context.Context, _ uuid.UUID, _ string) error {
	return nil
}
func (r *fakeProjectRepo) RemoveMemberByMemberID(_ context.Context, _ uuid.UUID) error { return nil }

var _ projectdom.Repository = (*fakeProjectRepo)(nil)

// ---------------------------------------------------------------------------
// Fake task bootstrapper
// ---------------------------------------------------------------------------

type fakeTaskBootstrapper struct {
	mu       sync.Mutex
	types    []*taskdom.TaskType
	statuses []*taskdom.TaskStatus
}

func (f *fakeTaskBootstrapper) CreateTaskType(_ context.Context, t *taskdom.TaskType) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	cp := *t
	f.types = append(f.types, &cp)
	return nil
}

func (f *fakeTaskBootstrapper) CreateTaskStatus(_ context.Context, s *taskdom.TaskStatus) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	cp := *s
	f.statuses = append(f.statuses, &cp)
	return nil
}

// ---------------------------------------------------------------------------
// Tests
// ---------------------------------------------------------------------------

func TestCreate_SeedsDefaultTaskTypesAndStatuses(t *testing.T) {
	ctx := context.Background()
	repo := newFakeProjectRepo()
	tb := &fakeTaskBootstrapper{}
	svc := New(repo, tb, nil)

	creatorID := uuid.New()
	p, err := svc.Create(ctx, projectdom.CreateProjectInput{
		Name:        "Seeding Test",
		Description: "desc",
		CreatedBy:   &creatorID,
	})
	if err != nil {
		t.Fatalf("Create returned unexpected error: %v", err)
	}
	if p == nil {
		t.Fatal("Create returned nil project")
	}

	// Verify 4 default task types are created (Task, Bug, Story + Epic system type).
	const wantTypes = 4
	if got := len(tb.types); got != wantTypes {
		t.Errorf("expected %d default task types, got %d", wantTypes, got)
	}
	typeNames := map[string]bool{}
	for _, tt := range tb.types {
		if tt.ProjectID != p.ID {
			t.Errorf("task type %q has wrong project id: want %s, got %s", tt.Name, p.ID, tt.ProjectID)
		}
		if tt.CreatedAt.IsZero() || tt.UpdatedAt.IsZero() {
			t.Errorf("task type %q has zero timestamp", tt.Name)
		}
		typeNames[tt.Name] = true
	}
	for _, name := range []string{"Task", "Bug", "Story", "Epic"} {
		if !typeNames[name] {
			t.Errorf("missing expected default task type %q", name)
		}
	}

	// Verify Epic is the only system type.
	for _, tt := range tb.types {
		if tt.Name == "Epic" {
			if !tt.IsSystem {
				t.Errorf("expected task type %q to have IsSystem=true", tt.Name)
			}
		} else {
			if tt.IsSystem {
				t.Errorf("expected task type %q to have IsSystem=false", tt.Name)
			}
		}
	}

	// Verify "Task" is the only default type.
	for _, tt := range tb.types {
		if tt.Name == "Task" {
			if !tt.IsDefault {
				t.Errorf("expected task type %q to have IsDefault=true", tt.Name)
			}
		} else {
			if tt.IsDefault {
				t.Errorf("expected task type %q to have IsDefault=false", tt.Name)
			}
		}
	}

	// Verify descriptions are set for default task types
	expectedDescriptions := map[string]string{
		"Task":    "A general work item that needs to be completed",
		"Bug":     "An issue or defect that needs to be fixed",
		"Story":   "A user-facing feature or requirement",
		"Epic":    "A large body of work that can be broken down into smaller tasks",
		"Subtask": "A smaller piece of work within a parent task",
	}
	for _, tt := range tb.types {
		if expectedDesc, ok := expectedDescriptions[tt.Name]; ok {
			if tt.Description == nil {
				t.Errorf("task type %q missing description", tt.Name)
			} else if *tt.Description != expectedDesc {
				t.Errorf("task type %q: expected description %q, got %q", tt.Name, expectedDesc, *tt.Description)
			}
		}
	}

	// Verify 5 default task statuses are created.
	const wantStatuses = 5
	if got := len(tb.statuses); got != wantStatuses {
		t.Errorf("expected %d default task statuses, got %d", wantStatuses, got)
	}
	statusNames := map[string]taskdom.StatusCategory{}
	for _, ts := range tb.statuses {
		if ts.ProjectID != p.ID {
			t.Errorf("task status %q has wrong project id: want %s, got %s", ts.Name, p.ID, ts.ProjectID)
		}
		if ts.Position <= 0 {
			t.Errorf("task status %q has non-positive position: %d", ts.Name, ts.Position)
		}
		if ts.CreatedAt.IsZero() || ts.UpdatedAt.IsZero() {
			t.Errorf("task status %q has zero timestamp", ts.Name)
		}
		statusNames[ts.Name] = ts.Category
	}
	expected := map[string]taskdom.StatusCategory{
		"Refinement":  taskdom.StatusCategoryRefinement,
		"Backlog":     taskdom.StatusCategoryBacklog,
		"Todo":        taskdom.StatusCategoryTodo,
		"In Progress": taskdom.StatusCategoryInProgress,
		"Done":        taskdom.StatusCategoryDone,
	}
	for name, wantCat := range expected {
		if gotCat, ok := statusNames[name]; !ok {
			t.Errorf("missing expected default task status %q", name)
		} else if gotCat != wantCat {
			t.Errorf("task status %q: expected category %q, got %q", name, wantCat, gotCat)
		}
	}
	// Refinement comes first on the board; Backlog stays the default status.
	var first *taskdom.TaskStatus
	for _, ts := range tb.statuses {
		if first == nil || ts.Position < first.Position {
			first = ts
		}
		if ts.IsDefault && ts.Name != "Backlog" {
			t.Errorf("default status = %q, want Backlog", ts.Name)
		}
	}
	if first == nil || first.Name != "Refinement" {
		t.Errorf("first status by position = %v, want Refinement", first)
	}
}

func TestCreate_SeedsWithCorrectTimestamps(t *testing.T) {
	ctx := context.Background()
	repo := newFakeProjectRepo()
	tb := &fakeTaskBootstrapper{}
	svc := New(repo, tb, nil)

	before := time.Now().Truncate(time.Second)
	_, err := svc.Create(ctx, projectdom.CreateProjectInput{Name: "Timestamp Test"})
	if err != nil {
		t.Fatalf("Create error: %v", err)
	}
	after := time.Now().Add(time.Second)

	for _, tt := range tb.types {
		if tt.CreatedAt.Before(before) || tt.CreatedAt.After(after) {
			t.Errorf("task type %q CreatedAt out of expected range: %v", tt.Name, tt.CreatedAt)
		}
	}
	for _, ts := range tb.statuses {
		if ts.CreatedAt.Before(before) || ts.CreatedAt.After(after) {
			t.Errorf("task status %q CreatedAt out of expected range: %v", ts.Name, ts.CreatedAt)
		}
	}
}

// TestCreate_InstantiatesRoleTemplatesForTheProject: a new project gets the
// Admin, Analyst, Editor and Viewer roles with the project's real id in their
// policies (no template token left), and the creator is set up as an Admin.
func TestCreate_InstantiatesRoleTemplatesForTheProject(t *testing.T) {
	ctx := context.Background()
	repo := newFakeProjectRepo()
	svc := New(repo, &fakeTaskBootstrapper{}, nil)

	creatorID := uuid.New()
	p, err := svc.Create(ctx, projectdom.CreateProjectInput{Name: "Templates", CreatedBy: &creatorID})
	if err != nil {
		t.Fatalf("Create returned unexpected error: %v", err)
	}
	setup := repo.setups[p.ID]
	if setup.Creator == nil || *setup.Creator != creatorID || setup.CreatorRole != "Admin" {
		t.Fatalf("creator setup = %+v, want the creator as Admin", setup)
	}
	byName := map[string]projectdom.SetupRole{}
	for _, r := range setup.Roles {
		byName[r.Name] = r
		if strings.Contains(string(r.Policy), defaultroles.ProjectIDToken) {
			t.Errorf("%s: template token left in %s", r.Name, r.Policy)
		}
		if !strings.Contains(string(r.Policy), p.ID.String()) {
			t.Errorf("%s: policy does not name the project", r.Name)
		}
		pol, err := iam.ParsePolicy(r.Policy)
		if err != nil {
			t.Fatalf("%s: %v", r.Name, err)
		}
		if issues := iam.Validate(pol, iam.NewRegistry(), iam.NewAttributeSchema()); len(issues) != 0 {
			t.Errorf("%s: invalid policy: %v", r.Name, issues)
		}
	}
	for _, n := range []string{"Admin", "Editor", "Viewer"} {
		if _, ok := byName[n]; !ok {
			t.Errorf("missing project role %q", n)
		}
	}
	// Editor must not redefine the project's task schema (an Admin-level action).
	editor, _ := iam.ParsePolicy(byName["Editor"].Policy)
	for _, st := range editor.Statements {
		for _, a := range st.Actions {
			if strings.HasPrefix(a, "project.settings") || a == "*" {
				t.Errorf("Editor grants %q", a)
			}
		}
	}
}

func TestCreate_NilTaskRepo_DoesNotPanic(t *testing.T) {
	ctx := context.Background()
	repo := newFakeProjectRepo()
	svc := New(repo, nil, nil) // nil task repo is allowed

	_, err := svc.Create(ctx, projectdom.CreateProjectInput{Name: "No Task Repo"})
	if err != nil {
		t.Fatalf("expected no error with nil task repo, got: %v", err)
	}
}

// ---------------------------------------------------------------------------
// Task ID prefix tests
// ---------------------------------------------------------------------------

func TestCreate_AutoGeneratesPrefix_SingleWord(t *testing.T) {
	ctx := context.Background()
	svc := New(newFakeProjectRepo(), nil, nil)

	p, err := svc.Create(ctx, projectdom.CreateProjectInput{Name: "paca"})
	if err != nil {
		t.Fatalf("Create error: %v", err)
	}
	if p.TaskIDPrefix != "PACA" {
		t.Errorf("expected prefix PACA, got %q", p.TaskIDPrefix)
	}
}

func TestCreate_AutoGeneratesPrefix_MultiWord(t *testing.T) {
	ctx := context.Background()
	svc := New(newFakeProjectRepo(), nil, nil)

	p, err := svc.Create(ctx, projectdom.CreateProjectInput{Name: "My Awesome Project"})
	if err != nil {
		t.Fatalf("Create error: %v", err)
	}
	if p.TaskIDPrefix != "MAP" {
		t.Errorf("expected prefix MAP, got %q", p.TaskIDPrefix)
	}
}

func TestCreate_ExplicitPrefixUsed(t *testing.T) {
	ctx := context.Background()
	svc := New(newFakeProjectRepo(), nil, nil)

	p, err := svc.Create(ctx, projectdom.CreateProjectInput{Name: "My Project", TaskIDPrefix: "MP2"})
	if err != nil {
		t.Fatalf("Create error: %v", err)
	}
	if p.TaskIDPrefix != "MP2" {
		t.Errorf("expected prefix MP2, got %q", p.TaskIDPrefix)
	}
}

func TestCreate_InvalidPrefixReturnsError(t *testing.T) {
	ctx := context.Background()
	svc := New(newFakeProjectRepo(), nil, nil)

	_, err := svc.Create(ctx, projectdom.CreateProjectInput{Name: "My Project", TaskIDPrefix: "my prefix!"})
	if err == nil {
		t.Fatal("expected error for invalid prefix, got nil")
	}
}

func TestUpdate_PrefixUpdated(t *testing.T) {
	ctx := context.Background()
	repo := newFakeProjectRepo()
	svc := New(repo, nil, nil)

	p, _ := svc.Create(ctx, projectdom.CreateProjectInput{Name: "MyProj"})

	updated, err := svc.Update(ctx, p.ID, projectdom.UpdateProjectInput{TaskIDPrefix: "XYZ"})
	if err != nil {
		t.Fatalf("Update error: %v", err)
	}
	if updated.TaskIDPrefix != "XYZ" {
		t.Errorf("expected prefix XYZ after update, got %q", updated.TaskIDPrefix)
	}
}

func TestUpdate_Description(t *testing.T) {
	text := func(s string) *string { return &s }
	for name, c := range map[string]struct {
		in   *string
		want string
	}{
		"omitted is unchanged": {nil, "Old text"},
		"empty clears it":      {text(""), ""},
		"blank clears it":      {text("  "), ""},
		"new text is trimmed":  {text(" New text "), "New text"},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			svc := New(newFakeProjectRepo(), nil, nil)
			p, _ := svc.Create(ctx, projectdom.CreateProjectInput{Name: "MyProj", Description: "Old text"})

			if _, err := svc.Update(ctx, p.ID, projectdom.UpdateProjectInput{Name: "MyProj", Description: c.in}); err != nil {
				t.Fatalf("Update error: %v", err)
			}
			stored, err := svc.GetByID(ctx, p.ID)
			if err != nil {
				t.Fatalf("GetByID error: %v", err)
			}
			if stored.Description != c.want {
				t.Errorf("description = %q, want %q", stored.Description, c.want)
			}
		})
	}
}

func TestUpdate_InvalidPrefixReturnsError(t *testing.T) {
	ctx := context.Background()
	repo := newFakeProjectRepo()
	svc := New(repo, nil, nil)

	p, _ := svc.Create(ctx, projectdom.CreateProjectInput{Name: "MyProj"})

	_, err := svc.Update(ctx, p.ID, projectdom.UpdateProjectInput{TaskIDPrefix: "bad prefix"})
	if err == nil {
		t.Fatal("expected error for invalid prefix on update, got nil")
	}
}

// ---------------------------------------------------------------------------
// Delete tests
// ---------------------------------------------------------------------------

func TestDelete_ExistingProject_Succeeds(t *testing.T) {
	ctx := context.Background()
	repo := newFakeProjectRepo()
	svc := New(repo, nil, nil)

	p, err := svc.Create(ctx, projectdom.CreateProjectInput{Name: "To Delete"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	if err := svc.Delete(ctx, p.ID); err != nil {
		t.Fatalf("Delete returned unexpected error: %v", err)
	}

	_, err = repo.FindByID(ctx, p.ID)
	if !errors.Is(err, projectdom.ErrNotFound) {
		t.Errorf("expected ErrNotFound after delete, got %v", err)
	}
}

func TestDelete_NonExistentProject_ReturnsNotFound(t *testing.T) {
	ctx := context.Background()
	svc := New(newFakeProjectRepo(), nil, nil)

	err := svc.Delete(ctx, uuid.New())
	if !errors.Is(err, projectdom.ErrNotFound) {
		t.Errorf("expected ErrNotFound for missing project, got %v", err)
	}
}

func TestDelete_AlreadyDeletedProject_ReturnsNotFound(t *testing.T) {
	ctx := context.Background()
	repo := newFakeProjectRepo()
	svc := New(repo, nil, nil)

	p, err := svc.Create(ctx, projectdom.CreateProjectInput{Name: "Double Delete"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	if err := svc.Delete(ctx, p.ID); err != nil {
		t.Fatalf("first Delete: %v", err)
	}

	// Second delete must return ErrNotFound because FindByID filters deleted projects.
	err = svc.Delete(ctx, p.ID)
	if !errors.Is(err, projectdom.ErrNotFound) {
		t.Errorf("expected ErrNotFound on re-delete, got %v", err)
	}
}

func TestSuggestPrefix_Cases(t *testing.T) {
	cases := []struct {
		name string
		want string
	}{
		{"PACA", "PACA"},
		{"Platform v3", "PV"},
		{"Payments-API", "PA"},
		{"프로젝트", "PROJ"},
		{"中文 Payments", "PAYM"},
		{"my project roadmap design", "MPRD"},
		{"", "PROJ"},
		{"  ", "PROJ"},
	}
	for _, tc := range cases {
		got := suggestPrefix(tc.name)
		if got != tc.want {
			t.Errorf("suggestPrefix(%q) = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// ---------------------------------------------------------------------------
// Avatar
// ---------------------------------------------------------------------------

func TestInitiateAvatarUpload_NoAvatarService_ReturnsError(t *testing.T) {
	svc := New(newFakeProjectRepo(), nil, nil) // WithAvatarService never called
	_, err := svc.InitiateAvatarUpload(context.Background(), uuid.New(), "me.png", "image/png", 1024, uuid.New())
	if !errors.Is(err, ErrAvatarServiceRequired) {
		t.Fatalf("expected ErrAvatarServiceRequired, got %v", err)
	}
}

func TestCompleteAvatarUpload_SwapsKeysAndDeletesOld(t *testing.T) {
	ctx := context.Background()
	repo := newFakeProjectRepo()
	oldKey, oldThumbKey := "avatars/projects/p1/old/full.png", "avatars/projects/p1/old/thumb.png"
	projectID := uuid.New()
	if err := repo.Create(ctx, &projectdom.Project{
		ID:             projectID,
		Name:           "Has Avatar",
		AvatarKey:      &oldKey,
		AvatarThumbKey: &oldThumbKey,
		CreatedAt:      time.Now(),
	}, projectdom.ProjectSetup{}); err != nil {
		t.Fatalf("seed project: %v", err)
	}

	avatarSvc := &fakeAvatarService{
		nextKeys: &attachmentdom.AvatarKeys{Key: "avatars/projects/p1/new/full.png", ThumbKey: "avatars/projects/p1/new/thumb.png"},
	}
	svc := New(repo, nil, nil).WithAvatarService(avatarSvc)

	p, err := svc.CompleteAvatarUpload(ctx, projectID, uuid.New())
	if err != nil {
		t.Fatalf("CompleteAvatarUpload: %v", err)
	}
	if p.AvatarKey == nil || *p.AvatarKey != avatarSvc.nextKeys.Key {
		t.Errorf("expected AvatarKey %q, got %v", avatarSvc.nextKeys.Key, p.AvatarKey)
	}
	if p.AvatarThumbKey == nil || *p.AvatarThumbKey != avatarSvc.nextKeys.ThumbKey {
		t.Errorf("expected AvatarThumbKey %q, got %v", avatarSvc.nextKeys.ThumbKey, p.AvatarThumbKey)
	}

	stored, err := repo.FindByID(ctx, projectID)
	if err != nil {
		t.Fatalf("FindByID after complete: %v", err)
	}
	if stored.AvatarKey == nil || *stored.AvatarKey != avatarSvc.nextKeys.Key {
		t.Errorf("persisted AvatarKey not updated, got %v", stored.AvatarKey)
	}

	avatarSvc.mu.Lock()
	defer avatarSvc.mu.Unlock()
	if len(avatarSvc.deletedKeys) != 2 {
		t.Fatalf("expected the two old keys to be deleted, got %v", avatarSvc.deletedKeys)
	}
	deleted := map[string]bool{avatarSvc.deletedKeys[0]: true, avatarSvc.deletedKeys[1]: true}
	if !deleted[oldKey] || !deleted[oldThumbKey] {
		t.Errorf("expected old keys %q/%q to be deleted, got %v", oldKey, oldThumbKey, avatarSvc.deletedKeys)
	}
}

func TestRemoveAvatar_NoExistingAvatar_NoOps(t *testing.T) {
	ctx := context.Background()
	repo := newFakeProjectRepo()
	projectID := uuid.New()
	if err := repo.Create(ctx, &projectdom.Project{ID: projectID, Name: "No Avatar", CreatedAt: time.Now()}, projectdom.ProjectSetup{}); err != nil {
		t.Fatalf("seed project: %v", err)
	}

	avatarSvc := &fakeAvatarService{}
	svc := New(repo, nil, nil).WithAvatarService(avatarSvc)

	if _, err := svc.RemoveAvatar(ctx, projectID); err != nil {
		t.Fatalf("RemoveAvatar: %v", err)
	}

	avatarSvc.mu.Lock()
	defer avatarSvc.mu.Unlock()
	if len(avatarSvc.deletedKeys) != 0 {
		t.Errorf("expected no delete calls when project has no avatar, got %v", avatarSvc.deletedKeys)
	}
}

func TestRemoveAvatar_ClearsKeysAndDeletesObjects(t *testing.T) {
	ctx := context.Background()
	repo := newFakeProjectRepo()
	key, thumbKey := "avatars/projects/p2/full.png", "avatars/projects/p2/thumb.png"
	projectID := uuid.New()
	if err := repo.Create(ctx, &projectdom.Project{
		ID: projectID, Name: "Has Avatar", AvatarKey: &key, AvatarThumbKey: &thumbKey, CreatedAt: time.Now(),
	}, projectdom.ProjectSetup{}); err != nil {
		t.Fatalf("seed project: %v", err)
	}

	avatarSvc := &fakeAvatarService{}
	svc := New(repo, nil, nil).WithAvatarService(avatarSvc)

	p, err := svc.RemoveAvatar(ctx, projectID)
	if err != nil {
		t.Fatalf("RemoveAvatar: %v", err)
	}
	if p.AvatarKey != nil || p.AvatarThumbKey != nil {
		t.Errorf("expected avatar keys cleared, got %v / %v", p.AvatarKey, p.AvatarThumbKey)
	}

	avatarSvc.mu.Lock()
	defer avatarSvc.mu.Unlock()
	if len(avatarSvc.deletedKeys) != 2 {
		t.Errorf("expected both keys deleted, got %v", avatarSvc.deletedKeys)
	}
}

// Simulate conflicts returned by the database, including a request that lost
// the race after another request claimed its generated candidate.
type prefixConflictRepo struct {
	projectdom.Repository
	attempts  []string
	conflicts int
	failure   error
}

func (r *prefixConflictRepo) Create(ctx context.Context, p *projectdom.Project, setup projectdom.ProjectSetup) error {
	r.attempts = append(r.attempts, p.TaskIDPrefix)
	if r.failure != nil {
		return r.failure
	}
	if len(r.attempts) <= r.conflicts {
		return projectdom.ErrPrefixTaken
	}
	return r.Repository.Create(ctx, p, setup)
}

func TestCreate_PrefixConflictRetries(t *testing.T) {
	repo := &prefixConflictRepo{Repository: newFakeProjectRepo(), conflicts: 2}
	tasks := &fakeTaskBootstrapper{}
	svc := New(repo, tasks, nil)
	p, err := svc.Create(t.Context(), projectdom.CreateProjectInput{Name: "Pay"})
	if err != nil || p.TaskIDPrefix != "PAY3" {
		t.Fatalf("result=%v err=%v", p, err)
	}
	if got := strings.Join(repo.attempts, ","); got != "PAY,PAY2,PAY3" {
		t.Fatalf("attempts=%s", got)
	}
	if len(tasks.types) != 4 || len(tasks.statuses) != 5 {
		t.Fatalf("bootstrap ran more than once: %d %d", len(tasks.types), len(tasks.statuses))
	}
}

func TestCreate_PrefixRetryStops(t *testing.T) {
	for _, tc := range []struct {
		name, prefix string
		err          error
	}{
		{"explicit conflict", "PAY", projectdom.ErrPrefixTaken},
		{"name conflict", "", projectdom.ErrNameTaken},
		{"database error", "", errors.New("database unavailable")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := &prefixConflictRepo{Repository: newFakeProjectRepo(), failure: tc.err}
			_, err := New(repo, nil, nil).Create(t.Context(), projectdom.CreateProjectInput{Name: "Pay", TaskIDPrefix: tc.prefix})
			if !errors.Is(err, tc.err) || len(repo.attempts) != 1 {
				t.Fatalf("err=%v attempts=%v", err, repo.attempts)
			}
		})
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	repo := &prefixConflictRepo{Repository: newFakeProjectRepo()}
	_, err := New(repo, nil, nil).Create(ctx, projectdom.CreateProjectInput{Name: "Pay"})
	if !errors.Is(err, context.Canceled) || len(repo.attempts) != 0 {
		t.Fatalf("canceled: %v attempts=%v", err, repo.attempts)
	}
}

// ---------------------------------------------------------------------------
// Pages setting validation
// ---------------------------------------------------------------------------

func TestCreate_ValidPagesSettingIsStored(t *testing.T) {
	svc := New(newFakeProjectRepo(), nil, nil)

	p, err := svc.Create(context.Background(), projectdom.CreateProjectInput{
		Name:     "My Project",
		Settings: map[string]any{"pages": map[string]any{"hidden": []any{"timeline", "sprints"}}, "theme": "dark"},
	})
	if err != nil {
		t.Fatalf("Create error: %v", err)
	}
	pages, ok := p.Settings["pages"].(map[string]any)
	if !ok {
		t.Fatalf("expected pages to be stored, got %#v", p.Settings)
	}
	if hidden, _ := pages["hidden"].([]any); len(hidden) != 2 {
		t.Errorf("expected two hidden pages, got %#v", pages["hidden"])
	}
	if p.Settings["theme"] != "dark" {
		t.Errorf("expected other settings keys to be kept, got %#v", p.Settings)
	}
}

func TestCreate_InvalidPagesSettingReturnsError(t *testing.T) {
	repo := newFakeProjectRepo()
	svc := New(repo, nil, nil)

	_, err := svc.Create(context.Background(), projectdom.CreateProjectInput{
		Name:     "My Project",
		Settings: map[string]any{"pages": map[string]any{"hidden": []any{"board"}}},
	})
	if !errors.Is(err, projectdom.ErrSettingsInvalid) {
		t.Fatalf("expected ErrSettingsInvalid, got %v", err)
	}
	if len(repo.projects) != 0 {
		t.Errorf("expected no project to be created, got %d", len(repo.projects))
	}
}

func TestUpdate_ValidPagesSettingIsStored(t *testing.T) {
	ctx := context.Background()
	svc := New(newFakeProjectRepo(), nil, nil)
	p, _ := svc.Create(ctx, projectdom.CreateProjectInput{Name: "MyProj"})

	updated, err := svc.Update(ctx, p.ID, projectdom.UpdateProjectInput{
		Settings: map[string]any{"pages": map[string]any{"hidden": []any{}}},
	})
	if err != nil {
		t.Fatalf("Update error: %v", err)
	}
	if _, ok := updated.Settings["pages"]; !ok {
		t.Errorf("expected pages to be stored, got %#v", updated.Settings)
	}
}

func TestUpdate_InvalidPagesSettingLeavesProjectUnchanged(t *testing.T) {
	ctx := context.Background()
	repo := newFakeProjectRepo()
	svc := New(repo, nil, nil)
	p, _ := svc.Create(ctx, projectdom.CreateProjectInput{
		Name:     "MyProj",
		Settings: map[string]any{"pages": map[string]any{"hidden": []any{"docs"}}},
	})

	_, err := svc.Update(ctx, p.ID, projectdom.UpdateProjectInput{
		Name:     "Renamed",
		Settings: map[string]any{"pages": map[string]any{"hidden": []any{"docs", "docs"}}},
	})
	if !errors.Is(err, projectdom.ErrSettingsInvalid) {
		t.Fatalf("expected ErrSettingsInvalid, got %v", err)
	}
	stored, _ := repo.FindByID(ctx, p.ID)
	if stored.Name != "MyProj" {
		t.Errorf("expected name unchanged, got %q", stored.Name)
	}
	hidden := stored.Settings["pages"].(map[string]any)["hidden"].([]any)
	if len(hidden) != 1 {
		t.Errorf("expected stored settings unchanged, got %#v", stored.Settings)
	}
}
