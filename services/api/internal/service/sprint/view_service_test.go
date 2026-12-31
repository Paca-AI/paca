// Package sprintsvc_test contains unit tests for the view service.
package sprintsvc_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	sprintdom "github.com/Paca-AI/api/internal/domain/sprint"
	taskdom "github.com/Paca-AI/api/internal/domain/task"
	sprintsvc "github.com/Paca-AI/api/internal/service/sprint"
)

// ---------------------------------------------------------------------------
// Permissive sprint/task repos
//
// Most tests in this file exercise view behavior (plugin config validation,
// deletion counting, rename semantics, ...) that has nothing to do with
// cross-project ownership, and construct their fixture views with a bare
// uuid.New() SprintID and no ProjectID at all. These stand-ins always
// resolve any ID successfully so that ViewService's sprint/task ownership
// checks (see sprintInProject in view_service.go) never reject those
// fixtures. Tests that specifically verify the ownership check itself (see
// the "Cross-project isolation" section below) use the real fakeSprintRepo/
// fakeTaskRepo from sprint_service_test.go instead, seeded with matching or
// mismatched project IDs as needed.
// ---------------------------------------------------------------------------

type permissiveSprintRepo struct{}

func (permissiveSprintRepo) ListSprints(context.Context, uuid.UUID, sprintdom.SprintFilter, *string, int) ([]*sprintdom.Sprint, bool, int, error) {
	return nil, false, 0, nil
}
func (permissiveSprintRepo) ListAllSprints(context.Context, uuid.UUID) ([]*sprintdom.Sprint, error) {
	return nil, nil
}
func (permissiveSprintRepo) FindSprintByID(_ context.Context, id uuid.UUID) (*sprintdom.Sprint, error) {
	return &sprintdom.Sprint{ID: id}, nil
}
func (permissiveSprintRepo) CreateSprint(context.Context, *sprintdom.Sprint) error { return nil }
func (permissiveSprintRepo) UpdateSprint(context.Context, *sprintdom.Sprint) error { return nil }
func (permissiveSprintRepo) UpdateSprintAtomic(_ context.Context, id uuid.UUID, decide func(*sprintdom.Sprint) error) (*sprintdom.Sprint, error) {
	sp := &sprintdom.Sprint{ID: id}
	return sp, decide(sp)
}
func (permissiveSprintRepo) DeleteSprint(context.Context, uuid.UUID) ([]*taskdom.Task, error) {
	return nil, nil
}

var _ sprintdom.SprintRepository = permissiveSprintRepo{}

type permissiveTaskRepo struct{}

func (permissiveTaskRepo) ListTasks(context.Context, uuid.UUID, taskdom.TaskFilter, int, taskdom.TaskSort) ([]*taskdom.Task, bool, error) {
	return nil, false, nil
}
func (permissiveTaskRepo) CountTasks(context.Context, uuid.UUID, taskdom.TaskFilter) (int64, error) {
	return 0, nil
}
func (permissiveTaskRepo) SumTaskField(context.Context, uuid.UUID, taskdom.TaskFilter, string) (float64, error) {
	return 0, nil
}
func (permissiveTaskRepo) FindTaskByID(_ context.Context, id uuid.UUID) (*taskdom.Task, error) {
	return &taskdom.Task{ID: id}, nil
}
func (permissiveTaskRepo) FindTaskByNumber(context.Context, uuid.UUID, int64) (*taskdom.Task, error) {
	return nil, taskdom.ErrTaskNotFound
}
func (permissiveTaskRepo) FindTaskByKey(context.Context, string, int64) (*taskdom.Task, error) {
	return nil, taskdom.ErrTaskNotFound
}
func (permissiveTaskRepo) CreateTask(context.Context, *taskdom.Task) error { return nil }
func (permissiveTaskRepo) UpdateTaskFields(context.Context, *taskdom.Task, []taskdom.TaskField, map[string]any) error {
	return nil
}
func (permissiveTaskRepo) UpdateTask(context.Context, *taskdom.Task) error { return nil }
func (permissiveTaskRepo) UpdateTaskAtomic(_ context.Context, id uuid.UUID, decide func(current *taskdom.Task) (*taskdom.Task, error)) (*taskdom.Task, error) {
	next, err := decide(&taskdom.Task{ID: id})
	if err != nil {
		return nil, err
	}
	if next == nil {
		return &taskdom.Task{ID: id}, nil
	}
	return next, nil
}
func (permissiveTaskRepo) DeleteTask(context.Context, uuid.UUID) error { return nil }
func (permissiveTaskRepo) BulkMoveSprintTasks(context.Context, uuid.UUID, uuid.UUID, *uuid.UUID) ([]*taskdom.Task, error) {
	return nil, nil
}
func (permissiveTaskRepo) ListAssignedTasks(context.Context, []uuid.UUID, int, *string) ([]*taskdom.Task, bool, error) {
	return nil, false, nil
}
func (permissiveTaskRepo) ListWaitingTasks(context.Context, []uuid.UUID, int) ([]*taskdom.Task, bool, error) {
	return nil, false, nil
}
func (permissiveTaskRepo) CountOpenTasksByProjects(context.Context, []uuid.UUID) (int64, error) {
	return 0, nil
}
func (permissiveTaskRepo) ListDistinctTags(context.Context, uuid.UUID) ([]string, error) {
	return nil, nil
}

var _ taskdom.TaskRepository = permissiveTaskRepo{}

// ---------------------------------------------------------------------------
// Fake ViewRepository
// ---------------------------------------------------------------------------

type fakeViewRepo struct {
	mu          sync.RWMutex
	views       map[uuid.UUID]*sprintdom.SprintView
	positions   map[string]*sprintdom.ViewTaskPosition // key: viewID+":"+taskID
	userConfigs map[string]sprintdom.ViewConfig        // key: viewID+":"+userID
}

func newFakeViewRepo() *fakeViewRepo {
	return &fakeViewRepo{
		views:       make(map[uuid.UUID]*sprintdom.SprintView),
		positions:   make(map[string]*sprintdom.ViewTaskPosition),
		userConfigs: make(map[string]sprintdom.ViewConfig),
	}
}

func userCfgKey(viewID, userID uuid.UUID) string {
	return viewID.String() + ":" + userID.String()
}

func (r *fakeViewRepo) GetUserViewConfigs(_ context.Context, userID uuid.UUID, viewIDs []uuid.UUID) (map[uuid.UUID]sprintdom.ViewConfig, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make(map[uuid.UUID]sprintdom.ViewConfig)
	for _, vid := range viewIDs {
		if cfg, ok := r.userConfigs[userCfgKey(vid, userID)]; ok {
			out[vid] = cfg
		}
	}
	return out, nil
}

func (r *fakeViewRepo) UpsertUserViewConfig(_ context.Context, viewID, userID uuid.UUID, cfg sprintdom.ViewConfig) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.userConfigs[userCfgKey(viewID, userID)] = cfg
	return nil
}

func (r *fakeViewRepo) DeleteUserViewConfig(_ context.Context, viewID, userID uuid.UUID) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.userConfigs, userCfgKey(viewID, userID))
	return nil
}

func posKey(viewID, taskID uuid.UUID) string {
	return viewID.String() + ":" + taskID.String()
}

// uuidPtr returns a pointer to the given uuid value.
func uuidPtr(id uuid.UUID) *uuid.UUID { return &id }

func (r *fakeViewRepo) ListViews(_ context.Context, sprintID uuid.UUID) ([]*sprintdom.SprintView, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	var out []*sprintdom.SprintView
	for _, v := range r.views {
		if v.SprintID != nil && *v.SprintID == sprintID {
			cp := *v
			out = append(out, &cp)
		}
	}
	return out, nil
}

func (r *fakeViewRepo) ListProjectViews(_ context.Context, projectID uuid.UUID, viewCtx sprintdom.ViewContext) ([]*sprintdom.SprintView, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	var out []*sprintdom.SprintView
	for _, v := range r.views {
		if v.ViewContext == viewCtx && v.ProjectID == projectID {
			cp := *v
			out = append(out, &cp)
		}
	}
	return out, nil
}

func (r *fakeViewRepo) FindViewByID(_ context.Context, id uuid.UUID) (*sprintdom.SprintView, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	v, ok := r.views[id]
	if !ok {
		return nil, sprintdom.ErrViewNotFound
	}
	cp := *v
	return &cp, nil
}

func (r *fakeViewRepo) CreateView(_ context.Context, v *sprintdom.SprintView) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := *v
	r.views[v.ID] = &cp
	return nil
}

func (r *fakeViewRepo) UpdateView(_ context.Context, v *sprintdom.SprintView) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.views[v.ID]; !ok {
		return sprintdom.ErrViewNotFound
	}
	cp := *v
	r.views[v.ID] = &cp
	return nil
}

func (r *fakeViewRepo) UpdateViewAtomic(ctx context.Context, id uuid.UUID, decide func(*sprintdom.SprintView) error) (*sprintdom.SprintView, error) {
	cur, err := r.FindViewByID(ctx, id)
	if err != nil {
		return nil, err
	}
	cp := *cur
	if err := decide(&cp); err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	st := cp
	r.views[id] = &st
	return &cp, nil
}

func (r *fakeViewRepo) DeleteView(_ context.Context, id uuid.UUID) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.views, id)
	return nil
}

func (r *fakeViewRepo) CountViews(_ context.Context, sprintID uuid.UUID) (int, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	count := 0
	for _, v := range r.views {
		if v.SprintID != nil && *v.SprintID == sprintID {
			count++
		}
	}
	return count, nil
}

func (r *fakeViewRepo) CountProjectViews(_ context.Context, projectID uuid.UUID, viewCtx sprintdom.ViewContext) (int, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	count := 0
	for _, v := range r.views {
		if v.ViewContext == viewCtx && v.ProjectID == projectID {
			count++
		}
	}
	return count, nil
}

func (r *fakeViewRepo) UpsertTaskPosition(_ context.Context, pos *sprintdom.ViewTaskPosition) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := *pos
	r.positions[posKey(pos.ViewID, pos.TaskID)] = &cp
	return nil
}

func (r *fakeViewRepo) BulkUpsertTaskPositions(_ context.Context, positions []*sprintdom.ViewTaskPosition) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, pos := range positions {
		cp := *pos
		r.positions[posKey(pos.ViewID, pos.TaskID)] = &cp
	}
	return nil
}

func (r *fakeViewRepo) ListTaskPositions(_ context.Context, viewID uuid.UUID) ([]*sprintdom.ViewTaskPosition, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	var out []*sprintdom.ViewTaskPosition
	for _, p := range r.positions {
		if p.ViewID == viewID {
			cp := *p
			out = append(out, &cp)
		}
	}
	return out, nil
}

func (r *fakeViewRepo) ReorderViews(_ context.Context, items []sprintdom.ViewReorderItem) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, item := range items {
		if v, ok := r.views[item.ID]; ok {
			cp := *v
			cp.Position = item.Position
			r.views[item.ID] = &cp
		}
	}
	return nil
}

// ---------------------------------------------------------------------------
// Tests
// ---------------------------------------------------------------------------

func TestViewService_CreateView_OK(t *testing.T) {
	ctx := context.Background()
	repo := newFakeViewRepo()
	svc := sprintsvc.NewViewService(repo, permissiveSprintRepo{}, permissiveTaskRepo{}, nil)

	sprintID := uuid.New()
	v, err := svc.CreateView(ctx, sprintdom.CreateViewInput{
		SprintID:    &sprintID,
		Name:        "Backlog",
		ViewType:    sprintdom.ViewTypeTable,
		ViewContext: sprintdom.ViewContextSprint,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if v.Name != "Backlog" {
		t.Errorf("expected name=Backlog, got %q", v.Name)
	}
	if v.ViewType != sprintdom.ViewTypeTable {
		t.Errorf("expected view_type=table, got %q", v.ViewType)
	}
	if v.SprintID == nil || *v.SprintID != sprintID {
		t.Errorf("sprint_id mismatch")
	}
}

func TestViewService_CreateView_DefaultTypeIsTable(t *testing.T) {
	ctx := context.Background()
	svc := sprintsvc.NewViewService(newFakeViewRepo(), permissiveSprintRepo{}, permissiveTaskRepo{}, nil)

	v, err := svc.CreateView(ctx, sprintdom.CreateViewInput{
		SprintID:    uuidPtr(uuid.New()),
		Name:        "My View",
		ViewContext: sprintdom.ViewContextSprint,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if v.ViewType != sprintdom.ViewTypeTable {
		t.Errorf("expected default type=table, got %q", v.ViewType)
	}
}

func TestViewService_CreateView_EmptyNameReturnsError(t *testing.T) {
	ctx := context.Background()
	svc := sprintsvc.NewViewService(newFakeViewRepo(), permissiveSprintRepo{}, permissiveTaskRepo{}, nil)

	_, err := svc.CreateView(ctx, sprintdom.CreateViewInput{
		SprintID:    uuidPtr(uuid.New()),
		Name:        "   ",
		ViewType:    sprintdom.ViewTypeBoard,
		ViewContext: sprintdom.ViewContextSprint,
	})
	if err != sprintdom.ErrViewNameInvalid {
		t.Errorf("expected ErrViewNameInvalid, got %v", err)
	}
}

func TestViewService_CreateView_InvalidTypeReturnsError(t *testing.T) {
	ctx := context.Background()
	svc := sprintsvc.NewViewService(newFakeViewRepo(), permissiveSprintRepo{}, permissiveTaskRepo{}, nil)

	_, err := svc.CreateView(ctx, sprintdom.CreateViewInput{
		SprintID:    uuidPtr(uuid.New()),
		Name:        "Bad",
		ViewType:    "spreadsheet",
		ViewContext: sprintdom.ViewContextSprint,
	})
	if err != sprintdom.ErrViewTypeInvalid {
		t.Errorf("expected ErrViewTypeInvalid, got %v", err)
	}
}

func TestViewService_CreateView_PluginWithoutConfigReturnsError(t *testing.T) {
	ctx := context.Background()
	svc := sprintsvc.NewViewService(newFakeViewRepo(), permissiveSprintRepo{}, permissiveTaskRepo{}, nil)

	_, err := svc.CreateView(ctx, sprintdom.CreateViewInput{
		SprintID:    uuidPtr(uuid.New()),
		Name:        "Dashboard",
		ViewType:    sprintdom.ViewTypePlugin,
		ViewContext: sprintdom.ViewContextSprint,
	})
	if err != sprintdom.ErrViewPluginConfigRequired {
		t.Errorf("expected ErrViewPluginConfigRequired, got %v", err)
	}
}

func TestViewService_CreateView_PluginWithPartialConfigReturnsError(t *testing.T) {
	ctx := context.Background()
	svc := sprintsvc.NewViewService(newFakeViewRepo(), permissiveSprintRepo{}, permissiveTaskRepo{}, nil)

	_, err := svc.CreateView(ctx, sprintdom.CreateViewInput{
		SprintID:    uuidPtr(uuid.New()),
		Name:        "Dashboard",
		ViewType:    sprintdom.ViewTypePlugin,
		Config:      sprintdom.ViewConfig{PluginID: "com.paca.dashboard"}, // missing PluginComponent
		ViewContext: sprintdom.ViewContextSprint,
	})
	if err != sprintdom.ErrViewPluginConfigRequired {
		t.Errorf("expected ErrViewPluginConfigRequired, got %v", err)
	}
}

func TestViewService_CreateView_PluginWithWhitespaceOnlyConfigReturnsError(t *testing.T) {
	ctx := context.Background()
	svc := sprintsvc.NewViewService(newFakeViewRepo(), permissiveSprintRepo{}, permissiveTaskRepo{}, nil)

	_, err := svc.CreateView(ctx, sprintdom.CreateViewInput{
		SprintID: uuidPtr(uuid.New()),
		Name:     "Dashboard",
		ViewType: sprintdom.ViewTypePlugin,
		Config: sprintdom.ViewConfig{
			PluginID:        "  ",
			PluginComponent: "  ",
		},
		ViewContext: sprintdom.ViewContextSprint,
	})
	if err != sprintdom.ErrViewPluginConfigRequired {
		t.Errorf("expected ErrViewPluginConfigRequired, got %v", err)
	}
}

func TestViewService_CreateView_PluginWithConfig_OK(t *testing.T) {
	ctx := context.Background()
	svc := sprintsvc.NewViewService(newFakeViewRepo(), permissiveSprintRepo{}, permissiveTaskRepo{}, nil)

	v, err := svc.CreateView(ctx, sprintdom.CreateViewInput{
		SprintID: uuidPtr(uuid.New()),
		Name:     "Dashboard",
		ViewType: sprintdom.ViewTypePlugin,
		Config: sprintdom.ViewConfig{
			PluginID:        "com.paca.dashboard",
			PluginComponent: "DashboardIntegrationView",
		},
		ViewContext: sprintdom.ViewContextSprint,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if v.Config.PluginID != "com.paca.dashboard" || v.Config.PluginComponent != "DashboardIntegrationView" {
		t.Errorf("plugin config not persisted: %+v", v.Config)
	}
}

func TestViewService_UpdateView_ChangeToPluginWithoutConfigReturnsError(t *testing.T) {
	ctx := context.Background()
	repo := newFakeViewRepo()
	svc := sprintsvc.NewViewService(repo, permissiveSprintRepo{}, permissiveTaskRepo{}, nil)

	created, _ := svc.CreateView(ctx, sprintdom.CreateViewInput{
		SprintID:    uuidPtr(uuid.New()),
		Name:        "Table",
		ViewType:    sprintdom.ViewTypeTable,
		ViewContext: sprintdom.ViewContextSprint,
	})

	newType := sprintdom.ViewTypePlugin
	_, err := svc.UpdateView(ctx, created.ProjectID, created.ID, sprintdom.UpdateViewInput{ViewType: &newType})
	if err != sprintdom.ErrViewPluginConfigRequired {
		t.Errorf("expected ErrViewPluginConfigRequired, got %v", err)
	}
}

func TestViewService_UpdateView_ClearingPluginConfigWithoutTypeChangeReturnsError(t *testing.T) {
	ctx := context.Background()
	repo := newFakeViewRepo()
	svc := sprintsvc.NewViewService(repo, permissiveSprintRepo{}, permissiveTaskRepo{}, nil)

	created, _ := svc.CreateView(ctx, sprintdom.CreateViewInput{
		SprintID: uuidPtr(uuid.New()),
		Name:     "Dashboard",
		ViewType: sprintdom.ViewTypePlugin,
		Config: sprintdom.ViewConfig{
			PluginID:        "com.paca.dashboard",
			PluginComponent: "DashboardIntegrationView",
		},
		ViewContext: sprintdom.ViewContextSprint,
	})

	emptyCfg := sprintdom.ViewConfig{}
	_, err := svc.UpdateView(ctx, created.ProjectID, created.ID, sprintdom.UpdateViewInput{Config: &emptyCfg})
	if err != sprintdom.ErrViewPluginConfigRequired {
		t.Errorf("expected ErrViewPluginConfigRequired, got %v", err)
	}
}

func TestViewService_UpdateView_RenameKeepsExistingPluginConfig(t *testing.T) {
	ctx := context.Background()
	repo := newFakeViewRepo()
	svc := sprintsvc.NewViewService(repo, permissiveSprintRepo{}, permissiveTaskRepo{}, nil)

	created, err := svc.CreateView(ctx, sprintdom.CreateViewInput{
		SprintID: uuidPtr(uuid.New()),
		Name:     "Dashboard",
		ViewType: sprintdom.ViewTypePlugin,
		Config: sprintdom.ViewConfig{
			PluginID:        "com.paca.dashboard",
			PluginComponent: "DashboardIntegrationView",
		},
		ViewContext: sprintdom.ViewContextSprint,
	})
	if err != nil {
		t.Fatalf("unexpected error creating view: %v", err)
	}

	newName := "Dashboard (renamed)"
	updated, err := svc.UpdateView(ctx, created.ProjectID, created.ID, sprintdom.UpdateViewInput{Name: &newName})
	if err != nil {
		t.Fatalf("unexpected error updating unrelated field on valid plugin view: %v", err)
	}
	if updated.Name != newName {
		t.Errorf("Name: want %q, got %q", newName, updated.Name)
	}
	if updated.Config.PluginID != "com.paca.dashboard" || updated.Config.PluginComponent != "DashboardIntegrationView" {
		t.Errorf("plugin config should be preserved untouched, got %+v", updated.Config)
	}
}

func TestViewService_GetView_OK(t *testing.T) {
	ctx := context.Background()
	repo := newFakeViewRepo()
	svc := sprintsvc.NewViewService(repo, permissiveSprintRepo{}, permissiveTaskRepo{}, nil)

	created, _ := svc.CreateView(ctx, sprintdom.CreateViewInput{
		SprintID:    uuidPtr(uuid.New()),
		Name:        "Sprint View",
		ViewType:    sprintdom.ViewTypeBoard,
		ViewContext: sprintdom.ViewContextSprint,
	})

	got, err := svc.GetView(ctx, created.ProjectID, created.ID)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.ID != created.ID {
		t.Errorf("id mismatch")
	}
}

func TestViewService_GetView_NotFound(t *testing.T) {
	ctx := context.Background()
	svc := sprintsvc.NewViewService(newFakeViewRepo(), permissiveSprintRepo{}, permissiveTaskRepo{}, nil)

	_, err := svc.GetView(ctx, uuid.New(), uuid.New())
	if err != sprintdom.ErrViewNotFound {
		t.Errorf("expected ErrViewNotFound, got %v", err)
	}
}

func TestViewService_UpdateView_Name(t *testing.T) {
	ctx := context.Background()
	repo := newFakeViewRepo()
	svc := sprintsvc.NewViewService(repo, permissiveSprintRepo{}, permissiveTaskRepo{}, nil)

	created, _ := svc.CreateView(ctx, sprintdom.CreateViewInput{
		SprintID:    uuidPtr(uuid.New()),
		Name:        "Old Name",
		ViewType:    sprintdom.ViewTypeTable,
		ViewContext: sprintdom.ViewContextSprint,
	})

	newName := "New Name"
	updated, err := svc.UpdateView(ctx, created.ProjectID, created.ID, sprintdom.UpdateViewInput{Name: &newName})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if updated.Name != "New Name" {
		t.Errorf("expected name=New Name, got %q", updated.Name)
	}
}

func TestViewService_UpdateView_Config(t *testing.T) {
	ctx := context.Background()
	repo := newFakeViewRepo()
	svc := sprintsvc.NewViewService(repo, permissiveSprintRepo{}, permissiveTaskRepo{}, nil)

	created, _ := svc.CreateView(ctx, sprintdom.CreateViewInput{
		SprintID:    uuidPtr(uuid.New()),
		Name:        "Board View",
		ViewType:    sprintdom.ViewTypeBoard,
		ViewContext: sprintdom.ViewContextSprint,
	})

	cfg := sprintdom.ViewConfig{ColumnBy: "status", Swimlanes: "assignee"}
	updated, err := svc.UpdateView(ctx, created.ProjectID, created.ID, sprintdom.UpdateViewInput{Config: &cfg})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if updated.Config.ColumnBy != "status" {
		t.Errorf("expected column_by=status, got %q", updated.Config.ColumnBy)
	}
}

func TestViewService_UpdateView_Config_PageSize(t *testing.T) {
	ctx := context.Background()
	repo := newFakeViewRepo()
	svc := sprintsvc.NewViewService(repo, permissiveSprintRepo{}, permissiveTaskRepo{}, nil)

	created, _ := svc.CreateView(ctx, sprintdom.CreateViewInput{
		SprintID:    uuidPtr(uuid.New()),
		Name:        "Table View",
		ViewType:    sprintdom.ViewTypeTable,
		ViewContext: sprintdom.ViewContextSprint,
	})

	cfg := sprintdom.ViewConfig{PageSize: 50, InitialPageSize: 10}
	updated, err := svc.UpdateView(ctx, created.ProjectID, created.ID, sprintdom.UpdateViewInput{Config: &cfg})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if updated.Config.PageSize != 50 {
		t.Errorf("expected page_size=50, got %d", updated.Config.PageSize)
	}
	if updated.Config.InitialPageSize != 10 {
		t.Errorf("expected initial_page_size=10, got %d", updated.Config.InitialPageSize)
	}
}

func TestViewService_UpdateView_NotFound(t *testing.T) {
	ctx := context.Background()
	svc := sprintsvc.NewViewService(newFakeViewRepo(), permissiveSprintRepo{}, permissiveTaskRepo{}, nil)

	name := "Does not matter"
	_, err := svc.UpdateView(ctx, uuid.New(), uuid.New(), sprintdom.UpdateViewInput{Name: &name})
	if err != sprintdom.ErrViewNotFound {
		t.Errorf("expected ErrViewNotFound, got %v", err)
	}
}

func TestViewService_DeleteView_OK(t *testing.T) {
	ctx := context.Background()
	repo := newFakeViewRepo()
	svc := sprintsvc.NewViewService(repo, permissiveSprintRepo{}, permissiveTaskRepo{}, nil)

	sprintID := uuid.New()
	v1, _ := svc.CreateView(ctx, sprintdom.CreateViewInput{SprintID: &sprintID, Name: "V1", ViewType: sprintdom.ViewTypeTable, ViewContext: sprintdom.ViewContextSprint})
	_, _ = svc.CreateView(ctx, sprintdom.CreateViewInput{SprintID: &sprintID, Name: "V2", ViewType: sprintdom.ViewTypeBoard, ViewContext: sprintdom.ViewContextSprint})

	if err := svc.DeleteView(ctx, v1.ProjectID, v1.ID); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	_, err := svc.GetView(ctx, v1.ProjectID, v1.ID)
	if err != sprintdom.ErrViewNotFound {
		t.Errorf("expected ErrViewNotFound after deletion, got %v", err)
	}
}

func TestViewService_DeleteView_LastViewRejected(t *testing.T) {
	ctx := context.Background()
	repo := newFakeViewRepo()
	svc := sprintsvc.NewViewService(repo, permissiveSprintRepo{}, permissiveTaskRepo{}, nil)

	v, _ := svc.CreateView(ctx, sprintdom.CreateViewInput{
		SprintID:    uuidPtr(uuid.New()),
		Name:        "Only View",
		ViewType:    sprintdom.ViewTypeTable,
		ViewContext: sprintdom.ViewContextSprint,
	})

	err := svc.DeleteView(ctx, v.ProjectID, v.ID)
	if err != sprintdom.ErrViewIsLastView {
		t.Errorf("expected ErrViewIsLastView, got %v", err)
	}
}

func TestViewService_DeleteView_NotFound(t *testing.T) {
	ctx := context.Background()
	svc := sprintsvc.NewViewService(newFakeViewRepo(), permissiveSprintRepo{}, permissiveTaskRepo{}, nil)

	err := svc.DeleteView(ctx, uuid.New(), uuid.New())
	if err != sprintdom.ErrViewNotFound {
		t.Errorf("expected ErrViewNotFound, got %v", err)
	}
}

func TestViewService_MoveTask_OK(t *testing.T) {
	ctx := context.Background()
	repo := newFakeViewRepo()
	svc := sprintsvc.NewViewService(repo, permissiveSprintRepo{}, permissiveTaskRepo{}, nil)

	v, _ := svc.CreateView(ctx, sprintdom.CreateViewInput{
		SprintID:    uuidPtr(uuid.New()),
		Name:        "V",
		ViewType:    sprintdom.ViewTypeTable,
		ViewContext: sprintdom.ViewContextSprint,
	})

	taskID := uuid.New()
	grp := "todo"
	if err := svc.MoveTask(ctx, v.ProjectID, v.ID, sprintdom.MoveTaskInput{
		TaskID:   taskID,
		Position: 3,
		GroupKey: &grp,
	}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	positions, err := svc.ListTaskPositions(ctx, v.ProjectID, v.ID)
	if err != nil {
		t.Fatalf("list positions: %v", err)
	}
	if len(positions) != 1 {
		t.Fatalf("expected 1 position, got %d", len(positions))
	}
	if positions[0].TaskID != taskID {
		t.Errorf("task_id mismatch")
	}
	if positions[0].Position != 3 {
		t.Errorf("expected position=3, got %g", positions[0].Position)
	}
}

func TestViewService_MoveTask_ViewNotFound(t *testing.T) {
	ctx := context.Background()
	svc := sprintsvc.NewViewService(newFakeViewRepo(), permissiveSprintRepo{}, permissiveTaskRepo{}, nil)

	err := svc.MoveTask(ctx, uuid.New(), uuid.New(), sprintdom.MoveTaskInput{
		TaskID:   uuid.New(),
		Position: 0,
	})
	if err != sprintdom.ErrViewNotFound {
		t.Errorf("expected ErrViewNotFound, got %v", err)
	}
}

func TestViewService_ListViews_OK(t *testing.T) {
	ctx := context.Background()
	repo := newFakeViewRepo()
	svc := sprintsvc.NewViewService(repo, permissiveSprintRepo{}, permissiveTaskRepo{}, nil)

	sprintID := uuid.New()
	_, _ = svc.CreateView(ctx, sprintdom.CreateViewInput{SprintID: &sprintID, Name: "A", ViewType: sprintdom.ViewTypeTable, ViewContext: sprintdom.ViewContextSprint})
	_, _ = svc.CreateView(ctx, sprintdom.CreateViewInput{SprintID: &sprintID, Name: "B", ViewType: sprintdom.ViewTypeGantt, ViewContext: sprintdom.ViewContextSprint})

	views, err := svc.ListViews(ctx, uuid.Nil, sprintID)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(views) != 2 {
		t.Errorf("expected 2 views, got %d", len(views))
	}
}

// ---------------------------------------------------------------------------
// Product-backlog view tests
// ---------------------------------------------------------------------------

func TestViewService_ListBacklogViews_Empty(t *testing.T) {
	ctx := context.Background()
	svc := sprintsvc.NewViewService(newFakeViewRepo(), permissiveSprintRepo{}, permissiveTaskRepo{}, nil)

	views, err := svc.ListProjectViews(ctx, uuid.New(), sprintdom.ViewContextBacklog)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(views) != 0 {
		t.Errorf("expected 0 views, got %d", len(views))
	}
}

func TestViewService_ListBacklogViews_ReturnsOnlyBacklogViews(t *testing.T) {
	ctx := context.Background()
	repo := newFakeViewRepo()
	projectID := uuid.New()
	otherProjectID := uuid.New()
	sprintID := uuid.New()
	sprintRepo := newFakeSprintRepo()
	sprintRepo.sprints[sprintID] = &sprintdom.Sprint{ID: sprintID, ProjectID: projectID}
	svc := sprintsvc.NewViewService(repo, sprintRepo, permissiveTaskRepo{}, nil)

	// backlog view for our project
	_, _ = svc.CreateView(ctx, sprintdom.CreateViewInput{ProjectID: projectID, Name: "Backlog Table", ViewType: sprintdom.ViewTypeTable, ViewContext: sprintdom.ViewContextBacklog})
	_, _ = svc.CreateView(ctx, sprintdom.CreateViewInput{ProjectID: projectID, Name: "Backlog Board", ViewType: sprintdom.ViewTypeBoard, ViewContext: sprintdom.ViewContextBacklog})
	// sprint view for same project — should NOT appear in backlog list
	_, _ = svc.CreateView(ctx, sprintdom.CreateViewInput{SprintID: &sprintID, ProjectID: projectID, Name: "Sprint View", ViewType: sprintdom.ViewTypeTable, ViewContext: sprintdom.ViewContextSprint})
	// backlog view for a different project — should NOT appear
	_, _ = svc.CreateView(ctx, sprintdom.CreateViewInput{ProjectID: otherProjectID, Name: "Other Backlog", ViewType: sprintdom.ViewTypeTable, ViewContext: sprintdom.ViewContextBacklog})

	views, err := svc.ListProjectViews(ctx, projectID, sprintdom.ViewContextBacklog)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(views) != 2 {
		t.Errorf("expected 2 backlog views, got %d", len(views))
	}
	for _, v := range views {
		if v.SprintID != nil {
			t.Errorf("backlog view should have nil SprintID, got %v", v.SprintID)
		}
		if v.ProjectID != projectID {
			t.Errorf("backlog view has wrong project_id: %v", v.ProjectID)
		}
	}
}

func TestViewService_CreateBacklogView_NilSprintID(t *testing.T) {
	ctx := context.Background()
	svc := sprintsvc.NewViewService(newFakeViewRepo(), permissiveSprintRepo{}, permissiveTaskRepo{}, nil)

	projectID := uuid.New()
	v, err := svc.CreateView(ctx, sprintdom.CreateViewInput{
		ProjectID:   projectID,
		Name:        "My Backlog",
		ViewType:    sprintdom.ViewTypeBoard,
		ViewContext: sprintdom.ViewContextBacklog,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if v.SprintID != nil {
		t.Errorf("expected SprintID=nil for backlog view, got %v", v.SprintID)
	}
	if v.ProjectID != projectID {
		t.Errorf("expected project_id=%s, got %s", projectID, v.ProjectID)
	}
}

func TestViewService_DeleteBacklogView_LastViewRejected(t *testing.T) {
	ctx := context.Background()
	repo := newFakeViewRepo()
	svc := sprintsvc.NewViewService(repo, permissiveSprintRepo{}, permissiveTaskRepo{}, nil)

	projectID := uuid.New()
	v, _ := svc.CreateView(ctx, sprintdom.CreateViewInput{
		ProjectID:   projectID,
		Name:        "Only Backlog View",
		ViewType:    sprintdom.ViewTypeTable,
		ViewContext: sprintdom.ViewContextBacklog,
	})

	err := svc.DeleteView(ctx, v.ProjectID, v.ID)
	if err != sprintdom.ErrViewIsLastView {
		t.Errorf("expected ErrViewIsLastView, got %v", err)
	}
}

func TestViewService_DeleteBacklogView_OK(t *testing.T) {
	ctx := context.Background()
	repo := newFakeViewRepo()
	svc := sprintsvc.NewViewService(repo, permissiveSprintRepo{}, permissiveTaskRepo{}, nil)

	projectID := uuid.New()
	v1, _ := svc.CreateView(ctx, sprintdom.CreateViewInput{ProjectID: projectID, Name: "BL1", ViewType: sprintdom.ViewTypeTable, ViewContext: sprintdom.ViewContextBacklog})
	_, _ = svc.CreateView(ctx, sprintdom.CreateViewInput{ProjectID: projectID, Name: "BL2", ViewType: sprintdom.ViewTypeBoard, ViewContext: sprintdom.ViewContextBacklog})

	if err := svc.DeleteView(ctx, v1.ProjectID, v1.ID); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	_, err := svc.GetView(ctx, v1.ProjectID, v1.ID)
	if err != sprintdom.ErrViewNotFound {
		t.Errorf("expected ErrViewNotFound after deletion, got %v", err)
	}
}

func TestViewService_BacklogAndSprintViewsDontInterfere(t *testing.T) {
	ctx := context.Background()
	repo := newFakeViewRepo()
	projectID := uuid.New()
	sprintID := uuid.New()
	sprintRepo := newFakeSprintRepo()
	sprintRepo.sprints[sprintID] = &sprintdom.Sprint{ID: sprintID, ProjectID: projectID}
	svc := sprintsvc.NewViewService(repo, sprintRepo, permissiveTaskRepo{}, nil)

	// Create one sprint view and one backlog view for the same project
	sv, _ := svc.CreateView(ctx, sprintdom.CreateViewInput{SprintID: &sprintID, ProjectID: projectID, Name: "Sprint Board", ViewType: sprintdom.ViewTypeBoard, ViewContext: sprintdom.ViewContextSprint})
	bv, _ := svc.CreateView(ctx, sprintdom.CreateViewInput{ProjectID: projectID, Name: "Backlog Table", ViewType: sprintdom.ViewTypeTable, ViewContext: sprintdom.ViewContextBacklog})

	// ListViews should only return sprint view
	sprintViews, _ := svc.ListViews(ctx, projectID, sprintID)
	if len(sprintViews) != 1 || sprintViews[0].ID != sv.ID {
		t.Errorf("ListViews returned wrong results: %v", sprintViews)
	}

	// ListProjectViews(backlog) should only return backlog view
	backlogViews, _ := svc.ListProjectViews(ctx, projectID, sprintdom.ViewContextBacklog)
	if len(backlogViews) != 1 || backlogViews[0].ID != bv.ID {
		t.Errorf("ListBacklogViews returned wrong results: %v", backlogViews)
	}

	// Deleting the sprint view should use sprint-scoped count; backlog view is not counted
	// so deleting sv (1 sprint view) → ErrViewIsLastView
	if err := svc.DeleteView(ctx, sv.ProjectID, sv.ID); err != sprintdom.ErrViewIsLastView {
		t.Errorf("expected ErrViewIsLastView for sole sprint view, got %v", err)
	}

	// Deleting backlog view (1 backlog view) → ErrViewIsLastView
	if err := svc.DeleteView(ctx, bv.ProjectID, bv.ID); err != sprintdom.ErrViewIsLastView {
		t.Errorf("expected ErrViewIsLastView for sole backlog view, got %v", err)
	}
}

// ---------------------------------------------------------------------------
// ReorderViews tests
// ---------------------------------------------------------------------------

func TestViewService_ReorderViews_OK(t *testing.T) {
	ctx := context.Background()
	repo := newFakeViewRepo()
	svc := sprintsvc.NewViewService(repo, permissiveSprintRepo{}, permissiveTaskRepo{}, nil)

	sprintID := uuid.New()
	v1, _ := svc.CreateView(ctx, sprintdom.CreateViewInput{SprintID: uuidPtr(sprintID), Name: "A", ViewType: sprintdom.ViewTypeTable, ViewContext: sprintdom.ViewContextSprint})
	v2, _ := svc.CreateView(ctx, sprintdom.CreateViewInput{SprintID: uuidPtr(sprintID), Name: "B", ViewType: sprintdom.ViewTypeBoard, ViewContext: sprintdom.ViewContextSprint})
	v3, _ := svc.CreateView(ctx, sprintdom.CreateViewInput{SprintID: uuidPtr(sprintID), Name: "C", ViewType: sprintdom.ViewTypeGantt, ViewContext: sprintdom.ViewContextSprint})

	// Reorder: C, A, B
	if err := svc.ReorderViews(ctx, uuid.Nil, sprintID, []uuid.UUID{v3.ID, v1.ID, v2.ID}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	updated1, _ := svc.GetView(ctx, v1.ProjectID, v1.ID)
	updated2, _ := svc.GetView(ctx, v2.ProjectID, v2.ID)
	updated3, _ := svc.GetView(ctx, v3.ProjectID, v3.ID)

	if updated3.Position != 0 {
		t.Errorf("C: expected position=0, got %g", updated3.Position)
	}
	if updated1.Position != 1 {
		t.Errorf("A: expected position=1, got %g", updated1.Position)
	}
	if updated2.Position != 2 {
		t.Errorf("B: expected position=2, got %g", updated2.Position)
	}
}

func TestViewService_ReorderViews_CountMismatch(t *testing.T) {
	ctx := context.Background()
	svc := sprintsvc.NewViewService(newFakeViewRepo(), permissiveSprintRepo{}, permissiveTaskRepo{}, nil)

	sprintID := uuid.New()
	v1, _ := svc.CreateView(ctx, sprintdom.CreateViewInput{SprintID: uuidPtr(sprintID), Name: "A", ViewType: sprintdom.ViewTypeTable, ViewContext: sprintdom.ViewContextSprint})
	_, _ = svc.CreateView(ctx, sprintdom.CreateViewInput{SprintID: uuidPtr(sprintID), Name: "B", ViewType: sprintdom.ViewTypeBoard, ViewContext: sprintdom.ViewContextSprint})

	// Only one ID provided for two views
	err := svc.ReorderViews(ctx, uuid.Nil, sprintID, []uuid.UUID{v1.ID})
	if err != sprintdom.ErrViewReorderInvalid {
		t.Errorf("expected ErrViewReorderInvalid, got %v", err)
	}
}

func TestViewService_ReorderViews_UnknownID(t *testing.T) {
	ctx := context.Background()
	svc := sprintsvc.NewViewService(newFakeViewRepo(), permissiveSprintRepo{}, permissiveTaskRepo{}, nil)

	sprintID := uuid.New()
	v1, _ := svc.CreateView(ctx, sprintdom.CreateViewInput{SprintID: uuidPtr(sprintID), Name: "A", ViewType: sprintdom.ViewTypeTable, ViewContext: sprintdom.ViewContextSprint})

	err := svc.ReorderViews(ctx, uuid.Nil, sprintID, []uuid.UUID{v1.ID, uuid.New()})
	if err != sprintdom.ErrViewReorderInvalid {
		t.Errorf("expected ErrViewReorderInvalid, got %v", err)
	}
}

// TestViewService_ReorderViews_DuplicateID: [A, A] has the right length and
// only known IDs, but leaves B out, so B would keep a stale position.
func TestViewService_ReorderViews_DuplicateID(t *testing.T) {
	ctx := context.Background()
	svc := sprintsvc.NewViewService(newFakeViewRepo(), permissiveSprintRepo{}, permissiveTaskRepo{}, nil)

	sprintID := uuid.New()
	v1, _ := svc.CreateView(ctx, sprintdom.CreateViewInput{SprintID: uuidPtr(sprintID), Name: "A", ViewType: sprintdom.ViewTypeTable, ViewContext: sprintdom.ViewContextSprint})
	_, _ = svc.CreateView(ctx, sprintdom.CreateViewInput{SprintID: uuidPtr(sprintID), Name: "B", ViewType: sprintdom.ViewTypeTable, ViewContext: sprintdom.ViewContextSprint})

	err := svc.ReorderViews(ctx, uuid.Nil, sprintID, []uuid.UUID{v1.ID, v1.ID})
	if err != sprintdom.ErrViewReorderInvalid {
		t.Errorf("expected ErrViewReorderInvalid, got %v", err)
	}
}

func TestViewService_ReorderViews_EmptyList(t *testing.T) {
	ctx := context.Background()
	svc := sprintsvc.NewViewService(newFakeViewRepo(), permissiveSprintRepo{}, permissiveTaskRepo{}, nil)

	sprintID := uuid.New()
	// No views exist; empty list should succeed (0 == 0)
	if err := svc.ReorderViews(ctx, uuid.Nil, sprintID, []uuid.UUID{}); err != nil {
		t.Errorf("expected nil for empty+empty, got %v", err)
	}
}

func TestViewService_ReorderBacklogViews_OK(t *testing.T) {
	ctx := context.Background()
	repo := newFakeViewRepo()
	svc := sprintsvc.NewViewService(repo, permissiveSprintRepo{}, permissiveTaskRepo{}, nil)

	projectID := uuid.New()
	b1, _ := svc.CreateView(ctx, sprintdom.CreateViewInput{ProjectID: projectID, Name: "X", ViewType: sprintdom.ViewTypeTable, ViewContext: sprintdom.ViewContextBacklog})
	b2, _ := svc.CreateView(ctx, sprintdom.CreateViewInput{ProjectID: projectID, Name: "Y", ViewType: sprintdom.ViewTypeBoard, ViewContext: sprintdom.ViewContextBacklog})

	if err := svc.ReorderProjectViews(ctx, projectID, sprintdom.ViewContextBacklog, []uuid.UUID{b2.ID, b1.ID}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	updB1, _ := svc.GetView(ctx, b1.ProjectID, b1.ID)
	updB2, _ := svc.GetView(ctx, b2.ProjectID, b2.ID)
	if updB2.Position != 0 {
		t.Errorf("Y: expected position=0, got %g", updB2.Position)
	}
	if updB1.Position != 1 {
		t.Errorf("X: expected position=1, got %g", updB1.Position)
	}
}

// ---------------------------------------------------------------------------
// Timeline view tests
// ---------------------------------------------------------------------------

func TestViewService_ListTimelineViews_Empty(t *testing.T) {
	ctx := context.Background()
	svc := sprintsvc.NewViewService(newFakeViewRepo(), permissiveSprintRepo{}, permissiveTaskRepo{}, nil)

	views, err := svc.ListProjectViews(ctx, uuid.New(), sprintdom.ViewContextTimeline)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(views) != 0 {
		t.Errorf("expected 0 views, got %d", len(views))
	}
}

func TestViewService_ListTimelineViews_ReturnsOnlyTimelineViews(t *testing.T) {
	ctx := context.Background()
	repo := newFakeViewRepo()
	projectID := uuid.New()
	otherID := uuid.New()
	sprintID := uuid.New()
	sprintRepo := newFakeSprintRepo()
	sprintRepo.sprints[sprintID] = &sprintdom.Sprint{ID: sprintID, ProjectID: projectID}
	svc := sprintsvc.NewViewService(repo, sprintRepo, permissiveTaskRepo{}, nil)

	// Two timeline views for our project.
	tv1, _ := svc.CreateView(ctx, sprintdom.CreateViewInput{ProjectID: projectID, Name: "Gantt", ViewType: sprintdom.ViewTypeGantt, ViewContext: sprintdom.ViewContextTimeline})
	tv2, _ := svc.CreateView(ctx, sprintdom.CreateViewInput{ProjectID: projectID, Name: "Timeline Table", ViewType: sprintdom.ViewTypeTable, ViewContext: sprintdom.ViewContextTimeline})
	// A backlog view for the same project — must NOT appear.
	_, _ = svc.CreateView(ctx, sprintdom.CreateViewInput{ProjectID: projectID, Name: "Backlog", ViewType: sprintdom.ViewTypeTable, ViewContext: sprintdom.ViewContextBacklog})
	// A sprint view for the same project — must NOT appear.
	_, _ = svc.CreateView(ctx, sprintdom.CreateViewInput{SprintID: &sprintID, ProjectID: projectID, Name: "Sprint", ViewType: sprintdom.ViewTypeBoard, ViewContext: sprintdom.ViewContextSprint})
	// A timeline view for a different project — must NOT appear.
	_, _ = svc.CreateView(ctx, sprintdom.CreateViewInput{ProjectID: otherID, Name: "Other TL", ViewType: sprintdom.ViewTypeGantt, ViewContext: sprintdom.ViewContextTimeline})

	views, err := svc.ListProjectViews(ctx, projectID, sprintdom.ViewContextTimeline)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(views) != 2 {
		t.Errorf("expected 2 timeline views, got %d", len(views))
	}
	ids := map[uuid.UUID]bool{tv1.ID: true, tv2.ID: true}
	for _, v := range views {
		if !ids[v.ID] {
			t.Errorf("unexpected view id in result: %v", v.ID)
		}
		if v.ViewContext != sprintdom.ViewContextTimeline {
			t.Errorf("expected ViewContext=timeline, got %q", v.ViewContext)
		}
	}
}

func TestViewService_CreateTimelineView_HasCorrectContext(t *testing.T) {
	ctx := context.Background()
	svc := sprintsvc.NewViewService(newFakeViewRepo(), permissiveSprintRepo{}, permissiveTaskRepo{}, nil)

	projectID := uuid.New()
	v, err := svc.CreateView(ctx, sprintdom.CreateViewInput{
		ProjectID:   projectID,
		Name:        "Gantt",
		ViewType:    sprintdom.ViewTypeGantt,
		ViewContext: sprintdom.ViewContextTimeline,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if v.ViewContext != sprintdom.ViewContextTimeline {
		t.Errorf("expected ViewContext=timeline, got %q", v.ViewContext)
	}
	if v.SprintID != nil {
		t.Errorf("expected SprintID=nil for timeline view, got %v", v.SprintID)
	}
}

func TestViewService_DeleteTimelineView_LastViewRejected(t *testing.T) {
	ctx := context.Background()
	repo := newFakeViewRepo()
	svc := sprintsvc.NewViewService(repo, permissiveSprintRepo{}, permissiveTaskRepo{}, nil)

	projectID := uuid.New()
	v, _ := svc.CreateView(ctx, sprintdom.CreateViewInput{
		ProjectID:   projectID,
		Name:        "Only Timeline",
		ViewType:    sprintdom.ViewTypeGantt,
		ViewContext: sprintdom.ViewContextTimeline,
	})

	if err := svc.DeleteView(ctx, v.ProjectID, v.ID); err != sprintdom.ErrViewIsLastView {
		t.Errorf("expected ErrViewIsLastView, got %v", err)
	}
}

func TestViewService_DeleteTimelineView_OK(t *testing.T) {
	ctx := context.Background()
	repo := newFakeViewRepo()
	svc := sprintsvc.NewViewService(repo, permissiveSprintRepo{}, permissiveTaskRepo{}, nil)

	projectID := uuid.New()
	v1, _ := svc.CreateView(ctx, sprintdom.CreateViewInput{ProjectID: projectID, Name: "TL1", ViewType: sprintdom.ViewTypeGantt, ViewContext: sprintdom.ViewContextTimeline})
	_, _ = svc.CreateView(ctx, sprintdom.CreateViewInput{ProjectID: projectID, Name: "TL2", ViewType: sprintdom.ViewTypeTable, ViewContext: sprintdom.ViewContextTimeline})

	if err := svc.DeleteView(ctx, v1.ProjectID, v1.ID); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, err := svc.GetView(ctx, v1.ProjectID, v1.ID); err != sprintdom.ErrViewNotFound {
		t.Errorf("expected ErrViewNotFound after deletion, got %v", err)
	}
}

func TestViewService_TimelineAndBacklogViewsDontInterfere(t *testing.T) {
	// A timeline view and a backlog view for the same project should be
	// counted independently; deleting the "last" one of each context is
	// correctly blocked.
	ctx := context.Background()
	repo := newFakeViewRepo()
	svc := sprintsvc.NewViewService(repo, permissiveSprintRepo{}, permissiveTaskRepo{}, nil)

	projectID := uuid.New()
	tv, _ := svc.CreateView(ctx, sprintdom.CreateViewInput{ProjectID: projectID, Name: "Gantt", ViewType: sprintdom.ViewTypeGantt, ViewContext: sprintdom.ViewContextTimeline})
	bv, _ := svc.CreateView(ctx, sprintdom.CreateViewInput{ProjectID: projectID, Name: "Backlog", ViewType: sprintdom.ViewTypeTable, ViewContext: sprintdom.ViewContextBacklog})

	// ListProjectViews(timeline) only returns timeline view.
	tlViews, _ := svc.ListProjectViews(ctx, projectID, sprintdom.ViewContextTimeline)
	if len(tlViews) != 1 || tlViews[0].ID != tv.ID {
		t.Errorf("ListProjectViews(timeline) wrong: %v", tlViews)
	}
	// ListProjectViews(backlog) only returns backlog view.
	blViews, _ := svc.ListProjectViews(ctx, projectID, sprintdom.ViewContextBacklog)
	if len(blViews) != 1 || blViews[0].ID != bv.ID {
		t.Errorf("ListBacklogViews wrong: %v", blViews)
	}
	// Deleting the only timeline view is blocked.
	if err := svc.DeleteView(ctx, tv.ProjectID, tv.ID); err != sprintdom.ErrViewIsLastView {
		t.Errorf("expected ErrViewIsLastView for sole timeline view, got %v", err)
	}
	// Deleting the only backlog view is also blocked.
	if err := svc.DeleteView(ctx, bv.ProjectID, bv.ID); err != sprintdom.ErrViewIsLastView {
		t.Errorf("expected ErrViewIsLastView for sole backlog view, got %v", err)
	}
}

func TestViewService_ReorderTimelineViews_OK(t *testing.T) {
	ctx := context.Background()
	repo := newFakeViewRepo()
	svc := sprintsvc.NewViewService(repo, permissiveSprintRepo{}, permissiveTaskRepo{}, nil)

	projectID := uuid.New()
	t1, _ := svc.CreateView(ctx, sprintdom.CreateViewInput{ProjectID: projectID, Name: "A", ViewType: sprintdom.ViewTypeGantt, ViewContext: sprintdom.ViewContextTimeline})
	t2, _ := svc.CreateView(ctx, sprintdom.CreateViewInput{ProjectID: projectID, Name: "B", ViewType: sprintdom.ViewTypeTable, ViewContext: sprintdom.ViewContextTimeline})

	// Swap order: B, A
	if err := svc.ReorderProjectViews(ctx, projectID, sprintdom.ViewContextTimeline, []uuid.UUID{t2.ID, t1.ID}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	updT1, _ := svc.GetView(ctx, t1.ProjectID, t1.ID)
	updT2, _ := svc.GetView(ctx, t2.ProjectID, t2.ID)
	if updT2.Position != 0 {
		t.Errorf("B: expected position=0, got %g", updT2.Position)
	}
	if updT1.Position != 1 {
		t.Errorf("A: expected position=1, got %g", updT1.Position)
	}
}

func TestViewService_ViewContextPreservedAfterUpdate(t *testing.T) {
	ctx := context.Background()
	repo := newFakeViewRepo()
	svc := sprintsvc.NewViewService(repo, permissiveSprintRepo{}, permissiveTaskRepo{}, nil)

	projectID := uuid.New()
	v, _ := svc.CreateView(ctx, sprintdom.CreateViewInput{
		ProjectID:   projectID,
		Name:        "Gantt",
		ViewType:    sprintdom.ViewTypeGantt,
		ViewContext: sprintdom.ViewContextTimeline,
	})

	newName := "Renamed Gantt"
	updated, err := svc.UpdateView(ctx, v.ProjectID, v.ID, sprintdom.UpdateViewInput{Name: &newName})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	// ViewContext must survive an update since UpdateView only touches name/type/config/position.
	if updated.ViewContext != sprintdom.ViewContextTimeline {
		t.Errorf("ViewContext changed after update: got %q", updated.ViewContext)
	}
}

// ---------------------------------------------------------------------------
// Per-user view config (settings/filters must not leak across users)
// ---------------------------------------------------------------------------

// seedProjectView creates a project-scoped view with the given shared config and
// returns it. Fails the test on error.
func seedProjectView(t *testing.T, svc *sprintsvc.ViewService, projectID uuid.UUID, shared sprintdom.ViewConfig) *sprintdom.SprintView {
	t.Helper()
	v, err := svc.CreateView(context.Background(), sprintdom.CreateViewInput{
		ProjectID:   projectID,
		Name:        "Table",
		ViewType:    sprintdom.ViewTypeTable,
		Config:      shared,
		ViewContext: sprintdom.ViewContextBacklog,
	})
	if err != nil {
		t.Fatalf("seed view: %v", err)
	}
	return v
}

// ---------------------------------------------------------------------------
// Gantt: the deprecated "roadmap" alias and the Gantt config fields.
// ---------------------------------------------------------------------------

func TestViewService_RoadmapAliasIsStoredAsGantt(t *testing.T) {
	ctx := context.Background()
	svc := sprintsvc.NewViewService(newFakeViewRepo(), permissiveSprintRepo{}, permissiveTaskRepo{}, nil)
	projectID := uuid.New()

	created, err := svc.CreateView(ctx, sprintdom.CreateViewInput{
		ProjectID:   projectID,
		Name:        "Old client",
		ViewType:    "roadmap",
		ViewContext: sprintdom.ViewContextTimeline,
	})
	if err != nil {
		t.Fatalf("create with the roadmap alias: %v", err)
	}
	if created.ViewType != sprintdom.ViewTypeGantt {
		t.Fatalf("created view_type = %q, want %q", created.ViewType, sprintdom.ViewTypeGantt)
	}

	table := seedProjectView(t, svc, projectID, sprintdom.ViewConfig{})
	alias := sprintdom.ViewType("roadmap")
	updated, err := svc.UpdateView(ctx, projectID, table.ID, sprintdom.UpdateViewInput{ViewType: &alias})
	if err != nil {
		t.Fatalf("update with the roadmap alias: %v", err)
	}
	if updated.ViewType != sprintdom.ViewTypeGantt {
		t.Fatalf("updated view_type = %q, want %q", updated.ViewType, sprintdom.ViewTypeGantt)
	}

	if sprintdom.ValidViewTypes["roadmap"] {
		t.Fatal("roadmap must only be accepted through NormalizeViewType, never stored")
	}
}

func TestViewService_GanttConfig_DropsUnknownValues(t *testing.T) {
	ctx := context.Background()
	svc := sprintsvc.NewViewService(newFakeViewRepo(), permissiveSprintRepo{}, permissiveTaskRepo{}, nil)
	projectID := uuid.New()

	for _, tc := range []struct {
		zoom, deps         string
		wantZoom, wantDeps string
	}{
		{"day", "hidden", "day", "hidden"},
		{"quarter", "shown", "quarter", "shown"},
		{"", "", "", ""},
		{"fortnight", "sometimes", "", ""},
		{"Week", "HIDDEN", "", ""},
	} {
		v, err := svc.CreateView(ctx, sprintdom.CreateViewInput{
			ProjectID:   projectID,
			Name:        "Gantt",
			ViewType:    sprintdom.ViewTypeGantt,
			ViewContext: sprintdom.ViewContextTimeline,
			Config:      sprintdom.ViewConfig{GanttZoom: tc.zoom, GanttDependencies: tc.deps},
		})
		if err != nil {
			t.Fatalf("create (%q, %q): %v", tc.zoom, tc.deps, err)
		}
		if v.Config.GanttZoom != tc.wantZoom || v.Config.GanttDependencies != tc.wantDeps {
			t.Errorf("create (%q, %q) stored (%q, %q), want (%q, %q)",
				tc.zoom, tc.deps, v.Config.GanttZoom, v.Config.GanttDependencies, tc.wantZoom, tc.wantDeps)
		}
	}
}

func TestViewService_GanttConfig_IsPersonal(t *testing.T) {
	ctx := context.Background()
	repo := newFakeViewRepo()
	svc := sprintsvc.NewViewService(repo, permissiveSprintRepo{}, permissiveTaskRepo{}, nil)
	projectID := uuid.New()
	shared := sprintdom.ViewConfig{GanttZoom: "month"}
	view := seedProjectView(t, svc, projectID, shared)
	userA, userB := uuid.New(), uuid.New()

	// userA zooms in and hides the arrows; only what differs is stored.
	if _, err := svc.SetUserViewConfig(ctx, projectID, view.ID, userA, sprintdom.ViewConfig{GanttZoom: "day", GanttDependencies: "hidden"}); err != nil {
		t.Fatalf("SetUserViewConfig: %v", err)
	}
	overrides, err := repo.GetUserViewConfigs(ctx, userA, []uuid.UUID{view.ID})
	if err != nil {
		t.Fatalf("GetUserViewConfigs: %v", err)
	}
	if got := overrides[view.ID]; got.GanttZoom != "day" || got.GanttDependencies != "hidden" {
		t.Fatalf("stored override = %+v, want zoom day and hidden dependencies", got)
	}

	views := []*sprintdom.SprintView{
		{ID: view.ID, ProjectID: projectID, Config: shared},
	}
	if err := svc.OverlayUserConfigs(ctx, userA, views); err != nil {
		t.Fatalf("OverlayUserConfigs(userA): %v", err)
	}
	if views[0].Config.GanttZoom != "day" || views[0].Config.GanttDependencies != "hidden" {
		t.Errorf("userA sees %+v, want their own zoom and dependency choice", views[0].Config)
	}

	others := []*sprintdom.SprintView{
		{ID: view.ID, ProjectID: projectID, Config: shared},
	}
	if err := svc.OverlayUserConfigs(ctx, userB, others); err != nil {
		t.Fatalf("OverlayUserConfigs(userB): %v", err)
	}
	if others[0].Config.GanttZoom != "month" || others[0].Config.GanttDependencies != "" {
		t.Errorf("userB sees %+v, want the shared zoom", others[0].Config)
	}
}

// ---------------------------------------------------------------------------
// Calendar: the view type and its config fields.
// ---------------------------------------------------------------------------

func TestViewService_CalendarViewIsCreatedInEveryContext(t *testing.T) {
	ctx := context.Background()
	svc := sprintsvc.NewViewService(newFakeViewRepo(), permissiveSprintRepo{}, permissiveTaskRepo{}, nil)
	projectID := uuid.New()

	for _, in := range []sprintdom.CreateViewInput{
		// permissiveSprintRepo's sprints have no project.
		{SprintID: uuidPtr(uuid.New()), ViewContext: sprintdom.ViewContextSprint},
		{ProjectID: projectID, ViewContext: sprintdom.ViewContextBacklog},
		{ProjectID: projectID, ViewContext: sprintdom.ViewContextTimeline},
	} {
		in.Name, in.ViewType = "Calendar", sprintdom.ViewTypeCalendar
		v, err := svc.CreateView(ctx, in)
		if err != nil {
			t.Fatalf("create a %s calendar view: %v", in.ViewContext, err)
		}
		if v.ViewType != sprintdom.ViewTypeCalendar {
			t.Fatalf("%s view_type = %q, want calendar", in.ViewContext, v.ViewType)
		}
	}
}

func TestViewService_UpdateView_TableBecomesCalendar(t *testing.T) {
	ctx := context.Background()
	svc := sprintsvc.NewViewService(newFakeViewRepo(), permissiveSprintRepo{}, permissiveTaskRepo{}, nil)
	projectID := uuid.New()
	table := seedProjectView(t, svc, projectID, sprintdom.ViewConfig{})

	calendar := sprintdom.ViewTypeCalendar
	updated, err := svc.UpdateView(ctx, projectID, table.ID, sprintdom.UpdateViewInput{ViewType: &calendar})
	if err != nil {
		t.Fatalf("UpdateView: %v", err)
	}
	if updated.ViewType != sprintdom.ViewTypeCalendar {
		t.Fatalf("view_type = %q, want calendar", updated.ViewType)
	}
}

func TestViewService_CalendarConfig_DropsUnknownValues(t *testing.T) {
	ctx := context.Background()
	svc := sprintsvc.NewViewService(newFakeViewRepo(), permissiveSprintRepo{}, permissiveTaskRepo{}, nil)
	projectID := uuid.New()

	for _, tc := range []struct {
		mode, field         string
		wantMode, wantField string
	}{
		{"week", "due_date", "week", "due_date"},
		{"day", "start_date", "day", "start_date"},
		{"month", "start_and_due", "month", "start_and_due"},
		{"", "", "", ""},
		{"fortnight", "created_at", "", ""},
		{"Month", "DUE_DATE", "", ""},
	} {
		v, err := svc.CreateView(ctx, sprintdom.CreateViewInput{
			ProjectID:   projectID,
			Name:        "Calendar",
			ViewType:    sprintdom.ViewTypeCalendar,
			ViewContext: sprintdom.ViewContextBacklog,
			Config:      sprintdom.ViewConfig{CalendarMode: tc.mode, CalendarDateField: tc.field},
		})
		if err != nil {
			t.Fatalf("create (%q, %q): %v", tc.mode, tc.field, err)
		}
		if v.Config.CalendarMode != tc.wantMode || v.Config.CalendarDateField != tc.wantField {
			t.Errorf("create (%q, %q) stored (%q, %q), want (%q, %q)",
				tc.mode, tc.field, v.Config.CalendarMode, v.Config.CalendarDateField, tc.wantMode, tc.wantField)
		}
	}
}

func TestViewService_CalendarConfig_IsPersonal(t *testing.T) {
	ctx := context.Background()
	repo := newFakeViewRepo()
	svc := sprintsvc.NewViewService(repo, permissiveSprintRepo{}, permissiveTaskRepo{}, nil)
	projectID := uuid.New()
	shared := sprintdom.ViewConfig{CalendarMode: "month", CalendarDateField: "due_date"}
	view := seedProjectView(t, svc, projectID, shared)
	userA, userB := uuid.New(), uuid.New()

	// userA switches to the week grid and keeps the shared date field; only
	// what differs is stored.
	if _, err := svc.SetUserViewConfig(ctx, projectID, view.ID, userA, sprintdom.ViewConfig{CalendarMode: "week", CalendarDateField: "due_date"}); err != nil {
		t.Fatalf("SetUserViewConfig: %v", err)
	}
	overrides, err := repo.GetUserViewConfigs(ctx, userA, []uuid.UUID{view.ID})
	if err != nil {
		t.Fatalf("GetUserViewConfigs: %v", err)
	}
	if got := overrides[view.ID]; got.CalendarMode != "week" || got.CalendarDateField != "" {
		t.Fatalf("stored override = %+v, want only the week mode", got)
	}

	views := []*sprintdom.SprintView{
		{ID: view.ID, ProjectID: projectID, Config: shared},
	}
	if err := svc.OverlayUserConfigs(ctx, userA, views); err != nil {
		t.Fatalf("OverlayUserConfigs(userA): %v", err)
	}
	if views[0].Config.CalendarMode != "week" || views[0].Config.CalendarDateField != "due_date" {
		t.Errorf("userA sees %+v, want their week mode and the shared date field", views[0].Config)
	}

	others := []*sprintdom.SprintView{
		{ID: view.ID, ProjectID: projectID, Config: shared},
	}
	if err := svc.OverlayUserConfigs(ctx, userB, others); err != nil {
		t.Fatalf("OverlayUserConfigs(userB): %v", err)
	}
	if others[0].Config.CalendarMode != "month" || others[0].Config.CalendarDateField != "due_date" {
		t.Errorf("userB sees %+v, want the shared calendar settings", others[0].Config)
	}
}

func TestViewService_SetUserViewConfig_StoresPerUserAndReturnsIt(t *testing.T) {
	ctx := context.Background()
	repo := newFakeViewRepo()
	svc := sprintsvc.NewViewService(repo, permissiveSprintRepo{}, permissiveTaskRepo{}, nil)

	projectID := uuid.New()
	view := seedProjectView(t, svc, projectID, sprintdom.ViewConfig{SortBy: "created"})
	userA := uuid.New()

	personal := sprintdom.ViewConfig{SortBy: "importance"}
	got, err := svc.SetUserViewConfig(ctx, projectID, view.ID, userA, personal)
	if err != nil {
		t.Fatalf("SetUserViewConfig: %v", err)
	}
	if got.Config.SortBy != "importance" {
		t.Errorf("returned view config = %q, want %q", got.Config.SortBy, "importance")
	}

	// The shared row must be untouched.
	shared, err := repo.FindViewByID(ctx, view.ID)
	if err != nil {
		t.Fatalf("FindViewByID: %v", err)
	}
	if shared.Config.SortBy != "created" {
		t.Errorf("shared view config leaked: got %q, want %q", shared.Config.SortBy, "created")
	}

	// Stored under (view, userA); a different user has no override.
	forA, _ := repo.GetUserViewConfigs(ctx, userA, []uuid.UUID{view.ID})
	if cfg, ok := forA[view.ID]; !ok || cfg.SortBy != "importance" {
		t.Errorf("userA override not stored: %+v (ok=%v)", cfg, ok)
	}
	forB, _ := repo.GetUserViewConfigs(ctx, uuid.New(), []uuid.UUID{view.ID})
	if _, ok := forB[view.ID]; ok {
		t.Errorf("another user unexpectedly has an override")
	}
}

func TestViewService_SetUserViewConfig_WrongProjectReturnsNotFound(t *testing.T) {
	ctx := context.Background()
	repo := newFakeViewRepo()
	svc := sprintsvc.NewViewService(repo, permissiveSprintRepo{}, permissiveTaskRepo{}, nil)

	view := seedProjectView(t, svc, uuid.New(), sprintdom.ViewConfig{})
	_, err := svc.SetUserViewConfig(ctx, uuid.New() /* wrong project */, view.ID, uuid.New(), sprintdom.ViewConfig{})
	if err != sprintdom.ErrViewNotFound {
		t.Errorf("expected ErrViewNotFound, got %v", err)
	}
}

func TestViewService_OverlayUserConfigs_AppliesOverrideAndKeepsSharedElsewhere(t *testing.T) {
	ctx := context.Background()
	repo := newFakeViewRepo()
	svc := sprintsvc.NewViewService(repo, permissiveSprintRepo{}, permissiveTaskRepo{}, nil)

	projectID := uuid.New()
	v1 := seedProjectView(t, svc, projectID, sprintdom.ViewConfig{SortBy: "created"})
	v2 := seedProjectView(t, svc, projectID, sprintdom.ViewConfig{SortBy: "created"})
	userA := uuid.New()

	if _, err := svc.SetUserViewConfig(ctx, projectID, v1.ID, userA, sprintdom.ViewConfig{SortBy: "importance"}); err != nil {
		t.Fatalf("SetUserViewConfig: %v", err)
	}

	// Simulate the shared views coming back from the (shared) cache/list.
	views := []*sprintdom.SprintView{
		{ID: v1.ID, ProjectID: projectID, Config: sprintdom.ViewConfig{SortBy: "created"}},
		{ID: v2.ID, ProjectID: projectID, Config: sprintdom.ViewConfig{SortBy: "created"}},
	}
	if err := svc.OverlayUserConfigs(ctx, userA, views); err != nil {
		t.Fatalf("OverlayUserConfigs: %v", err)
	}
	if views[0].Config.SortBy != "importance" {
		t.Errorf("v1 not overlaid with personal config: got %q", views[0].Config.SortBy)
	}
	if views[1].Config.SortBy != "created" {
		t.Errorf("v2 shared config changed: got %q, want %q", views[1].Config.SortBy, "created")
	}
}

func TestViewService_OverlayUserConfigs_OtherUserSeesSharedNotYours(t *testing.T) {
	ctx := context.Background()
	repo := newFakeViewRepo()
	svc := sprintsvc.NewViewService(repo, permissiveSprintRepo{}, permissiveTaskRepo{}, nil)

	projectID := uuid.New()
	v := seedProjectView(t, svc, projectID, sprintdom.ViewConfig{SortBy: "created"})
	userA, userB := uuid.New(), uuid.New()

	if _, err := svc.SetUserViewConfig(ctx, projectID, v.ID, userA, sprintdom.ViewConfig{SortBy: "importance"}); err != nil {
		t.Fatalf("SetUserViewConfig: %v", err)
	}

	// userB must still see the shared default — this is the bug being fixed.
	views := []*sprintdom.SprintView{{ID: v.ID, ProjectID: projectID, Config: sprintdom.ViewConfig{SortBy: "created"}}}
	if err := svc.OverlayUserConfigs(ctx, userB, views); err != nil {
		t.Fatalf("OverlayUserConfigs: %v", err)
	}
	if views[0].Config.SortBy != "created" {
		t.Errorf("userA's personal config leaked to userB: got %q, want %q", views[0].Config.SortBy, "created")
	}
}

func TestViewService_OverlayUserConfigs_NilUserIsNoop(t *testing.T) {
	ctx := context.Background()
	svc := sprintsvc.NewViewService(newFakeViewRepo(), permissiveSprintRepo{}, permissiveTaskRepo{}, nil)

	views := []*sprintdom.SprintView{{ID: uuid.New(), Config: sprintdom.ViewConfig{SortBy: "created"}}}
	if err := svc.OverlayUserConfigs(ctx, uuid.Nil, views); err != nil {
		t.Fatalf("OverlayUserConfigs: %v", err)
	}
	if views[0].Config.SortBy != "created" {
		t.Errorf("nil user should be a no-op, got %q", views[0].Config.SortBy)
	}
}

// ---------------------------------------------------------------------------
// Field-level merge: personalizing one field must not freeze every other
// field away from later shared-default changes (the bug this redesign fixes).
// ---------------------------------------------------------------------------

func TestViewService_OverlayUserConfigs_UnsetFieldsTrackLaterSharedChanges(t *testing.T) {
	ctx := context.Background()
	repo := newFakeViewRepo()
	svc := sprintsvc.NewViewService(repo, permissiveSprintRepo{}, permissiveTaskRepo{}, nil)

	projectID := uuid.New()
	view := seedProjectView(t, svc, projectID, sprintdom.ViewConfig{SortBy: "created", PageSize: 25})
	userA := uuid.New()

	// User personalizes only SortBy; PageSize in their save matches shared,
	// so it must not be captured in the stored override.
	if _, err := svc.SetUserViewConfig(ctx, projectID, view.ID, userA, sprintdom.ViewConfig{SortBy: "importance", PageSize: 25}); err != nil {
		t.Fatalf("SetUserViewConfig: %v", err)
	}

	// The shared default's PageSize changes later (e.g. an admin edit, or
	// "set as team default" from another member).
	shared, err := repo.FindViewByID(ctx, view.ID)
	if err != nil {
		t.Fatalf("FindViewByID: %v", err)
	}
	shared.Config.PageSize = 50
	if err := repo.UpdateView(ctx, shared); err != nil {
		t.Fatalf("UpdateView: %v", err)
	}

	// Simulate the shared view coming back from a fresh list/cache read.
	views := []*sprintdom.SprintView{{ID: view.ID, ProjectID: projectID, Config: shared.Config}}
	if err := svc.OverlayUserConfigs(ctx, userA, views); err != nil {
		t.Fatalf("OverlayUserConfigs: %v", err)
	}
	if views[0].Config.SortBy != "importance" {
		t.Errorf("personalized field lost: got %q, want %q", views[0].Config.SortBy, "importance")
	}
	if views[0].Config.PageSize != 50 {
		t.Errorf("un-personalized field frozen: got %d, want 50 (should track the new shared default)", views[0].Config.PageSize)
	}
}

func TestViewService_SetUserViewConfig_RevertingToSharedValuesClearsOverride(t *testing.T) {
	ctx := context.Background()
	repo := newFakeViewRepo()
	svc := sprintsvc.NewViewService(repo, permissiveSprintRepo{}, permissiveTaskRepo{}, nil)

	projectID := uuid.New()
	view := seedProjectView(t, svc, projectID, sprintdom.ViewConfig{SortBy: "created"})
	userA := uuid.New()

	if _, err := svc.SetUserViewConfig(ctx, projectID, view.ID, userA, sprintdom.ViewConfig{SortBy: "importance"}); err != nil {
		t.Fatalf("SetUserViewConfig (personalize): %v", err)
	}
	got, err := svc.SetUserViewConfig(ctx, projectID, view.ID, userA, sprintdom.ViewConfig{SortBy: "created"})
	if err != nil {
		t.Fatalf("SetUserViewConfig (revert): %v", err)
	}
	if got.HasPersonalConfig {
		t.Errorf("expected HasPersonalConfig=false after reverting to shared values")
	}

	overrides, err := repo.GetUserViewConfigs(ctx, userA, []uuid.UUID{view.ID})
	if err != nil {
		t.Fatalf("GetUserViewConfigs: %v", err)
	}
	if _, ok := overrides[view.ID]; ok {
		t.Errorf("expected override row to be removed once every field matches shared")
	}
}

func TestViewService_SetUserViewConfig_EmptySlicesDoNotStoreNoopOverride(t *testing.T) {
	ctx := context.Background()
	repo := newFakeViewRepo()
	svc := sprintsvc.NewViewService(repo, permissiveSprintRepo{}, permissiveTaskRepo{}, nil)

	projectID := uuid.New()
	view := seedProjectView(t, svc, projectID, sprintdom.ViewConfig{SortBy: "created"})
	userA := uuid.New()

	// JSON payloads commonly decode absent/empty arrays as non-nil empty slices.
	got, err := svc.SetUserViewConfig(ctx, projectID, view.ID, userA, sprintdom.ViewConfig{
		SortBy:           "created",
		Fields:           []string{},
		CollapsedColumns: []string{},
	})
	if err != nil {
		t.Fatalf("SetUserViewConfig: %v", err)
	}
	if got.HasPersonalConfig {
		t.Errorf("expected HasPersonalConfig=false when only empty slices differ from nil")
	}
	overrides, err := repo.GetUserViewConfigs(ctx, userA, []uuid.UUID{view.ID})
	if err != nil {
		t.Fatalf("GetUserViewConfigs: %v", err)
	}
	if cfg, ok := overrides[view.ID]; ok {
		t.Errorf("expected no override row stored for empty slices, got %+v", cfg)
	}
}

func TestViewService_ClearUserViewConfig_RemovesOverride(t *testing.T) {
	ctx := context.Background()
	repo := newFakeViewRepo()
	svc := sprintsvc.NewViewService(repo, permissiveSprintRepo{}, permissiveTaskRepo{}, nil)

	projectID := uuid.New()
	view := seedProjectView(t, svc, projectID, sprintdom.ViewConfig{SortBy: "created"})
	userA := uuid.New()

	if _, err := svc.SetUserViewConfig(ctx, projectID, view.ID, userA, sprintdom.ViewConfig{SortBy: "importance"}); err != nil {
		t.Fatalf("SetUserViewConfig: %v", err)
	}
	got, err := svc.ClearUserViewConfig(ctx, projectID, view.ID, userA)
	if err != nil {
		t.Fatalf("ClearUserViewConfig: %v", err)
	}
	if got.Config.SortBy != "created" {
		t.Errorf("expected shared default after clearing, got %q", got.Config.SortBy)
	}

	overrides, err := repo.GetUserViewConfigs(ctx, userA, []uuid.UUID{view.ID})
	if err != nil {
		t.Fatalf("GetUserViewConfigs: %v", err)
	}
	if _, ok := overrides[view.ID]; ok {
		t.Errorf("expected override row to be gone after ClearUserViewConfig")
	}
}

func TestViewService_ClearUserViewConfig_WrongProjectReturnsNotFound(t *testing.T) {
	ctx := context.Background()
	svc := sprintsvc.NewViewService(newFakeViewRepo(), permissiveSprintRepo{}, permissiveTaskRepo{}, nil)

	view := seedProjectView(t, svc, uuid.New(), sprintdom.ViewConfig{})
	_, err := svc.ClearUserViewConfig(ctx, uuid.New() /* wrong project */, view.ID, uuid.New())
	if err != sprintdom.ErrViewNotFound {
		t.Errorf("expected ErrViewNotFound, got %v", err)
	}
}

func TestViewService_OverlayUserConfigs_SetsHasPersonalConfigFlag(t *testing.T) {
	ctx := context.Background()
	repo := newFakeViewRepo()
	svc := sprintsvc.NewViewService(repo, permissiveSprintRepo{}, permissiveTaskRepo{}, nil)

	projectID := uuid.New()
	v1 := seedProjectView(t, svc, projectID, sprintdom.ViewConfig{SortBy: "created"})
	v2 := seedProjectView(t, svc, projectID, sprintdom.ViewConfig{SortBy: "created"})
	userA := uuid.New()

	if _, err := svc.SetUserViewConfig(ctx, projectID, v1.ID, userA, sprintdom.ViewConfig{SortBy: "importance"}); err != nil {
		t.Fatalf("SetUserViewConfig: %v", err)
	}

	views := []*sprintdom.SprintView{
		{ID: v1.ID, ProjectID: projectID, Config: sprintdom.ViewConfig{SortBy: "created"}},
		{ID: v2.ID, ProjectID: projectID, Config: sprintdom.ViewConfig{SortBy: "created"}},
	}
	if err := svc.OverlayUserConfigs(ctx, userA, views); err != nil {
		t.Fatalf("OverlayUserConfigs: %v", err)
	}
	if !views[0].HasPersonalConfig {
		t.Errorf("v1: expected HasPersonalConfig=true")
	}
	if views[1].HasPersonalConfig {
		t.Errorf("v2: expected HasPersonalConfig=false")
	}
}

// TestViewService_SharedConfig_SurvivesPersonalization verifies that a
// personalized view still exposes the original shared value (not the merged
// effective one) via SharedConfig, both right after SetUserViewConfig and on
// a later OverlayUserConfigs read — this is what the frontend's "reset to
// team default" reads.
func TestViewService_SharedConfig_SurvivesPersonalization(t *testing.T) {
	ctx := context.Background()
	repo := newFakeViewRepo()
	svc := sprintsvc.NewViewService(repo, permissiveSprintRepo{}, permissiveTaskRepo{}, nil)

	projectID := uuid.New()
	view := seedProjectView(t, svc, projectID, sprintdom.ViewConfig{SortBy: "created", PageSize: 25})
	userA := uuid.New()

	got, err := svc.SetUserViewConfig(ctx, projectID, view.ID, userA, sprintdom.ViewConfig{SortBy: "importance", PageSize: 25})
	if err != nil {
		t.Fatalf("SetUserViewConfig: %v", err)
	}
	if got.Config.SortBy != "importance" {
		t.Errorf("effective SortBy = %q, want %q", got.Config.SortBy, "importance")
	}
	if got.SharedConfig.SortBy != "created" || got.SharedConfig.PageSize != 25 {
		t.Errorf("SharedConfig after SetUserViewConfig = %+v, want shared row {created 25}", got.SharedConfig)
	}

	views := []*sprintdom.SprintView{{ID: view.ID, ProjectID: projectID, Config: sprintdom.ViewConfig{SortBy: "created", PageSize: 25}}}
	if err := svc.OverlayUserConfigs(ctx, userA, views); err != nil {
		t.Fatalf("OverlayUserConfigs: %v", err)
	}
	if views[0].Config.SortBy != "importance" {
		t.Errorf("effective SortBy after overlay = %q, want %q", views[0].Config.SortBy, "importance")
	}
	if views[0].SharedConfig.SortBy != "created" {
		t.Errorf("SharedConfig after overlay = %+v, want SortBy=created", views[0].SharedConfig)
	}
}

// ---------------------------------------------------------------------------
// Cross-project isolation tests (same bug class as GHSA-xwmv-9c7h-g947)
//
// Sprint-context view routes are authorized against the URL project, but
// sprint_id (ListViews/CreateView/ReorderViews) and task_id (MoveTask/
// BulkMoveTasks) are caller-supplied. A member of project A must not be
// able to read or write project B's sprint views, or plant/move task
// positions, by supplying B's sprint/task UUID.
// ---------------------------------------------------------------------------

func TestViewService_ListViews_WrongProject_ReturnsNotFound(t *testing.T) {
	ctx := context.Background()
	sprintID := uuid.New()
	ownerProjectID := uuid.New()
	attackerProjectID := uuid.New()
	sprintRepo := newFakeSprintRepo()
	sprintRepo.sprints[sprintID] = &sprintdom.Sprint{ID: sprintID, ProjectID: ownerProjectID}
	svc := sprintsvc.NewViewService(newFakeViewRepo(), sprintRepo, permissiveTaskRepo{}, nil)

	_, err := svc.ListViews(ctx, attackerProjectID, sprintID)
	if err != sprintdom.ErrSprintNotFound {
		t.Fatalf("expected ErrSprintNotFound for cross-project ListViews, got %v", err)
	}
}

func TestViewService_CreateView_WrongProject_ReturnsNotFound(t *testing.T) {
	ctx := context.Background()
	sprintID := uuid.New()
	ownerProjectID := uuid.New()
	attackerProjectID := uuid.New()
	sprintRepo := newFakeSprintRepo()
	sprintRepo.sprints[sprintID] = &sprintdom.Sprint{ID: sprintID, ProjectID: ownerProjectID}
	repo := newFakeViewRepo()
	svc := sprintsvc.NewViewService(repo, sprintRepo, permissiveTaskRepo{}, nil)

	// attackerProjectID legitimately has views.write permission on itself,
	// but sprintID belongs to a different project.
	_, err := svc.CreateView(ctx, sprintdom.CreateViewInput{
		SprintID:    &sprintID,
		ProjectID:   attackerProjectID,
		Name:        "Injected",
		ViewType:    sprintdom.ViewTypeTable,
		ViewContext: sprintdom.ViewContextSprint,
	})
	if err != sprintdom.ErrSprintNotFound {
		t.Fatalf("expected ErrSprintNotFound for cross-project CreateView, got %v", err)
	}
	if len(repo.views) != 0 {
		t.Errorf("no view should have been persisted, found %d", len(repo.views))
	}
}

func TestViewService_ReorderViews_WrongProject_ReturnsNotFound(t *testing.T) {
	ctx := context.Background()
	sprintID := uuid.New()
	ownerProjectID := uuid.New()
	attackerProjectID := uuid.New()
	sprintRepo := newFakeSprintRepo()
	sprintRepo.sprints[sprintID] = &sprintdom.Sprint{ID: sprintID, ProjectID: ownerProjectID}
	repo := newFakeViewRepo()
	svc := sprintsvc.NewViewService(repo, sprintRepo, permissiveTaskRepo{}, nil)

	v, err := svc.CreateView(ctx, sprintdom.CreateViewInput{
		SprintID:    &sprintID,
		ProjectID:   ownerProjectID,
		Name:        "Victim View",
		ViewType:    sprintdom.ViewTypeTable,
		ViewContext: sprintdom.ViewContextSprint,
	})
	if err != nil {
		t.Fatalf("setup: unexpected error creating victim view: %v", err)
	}

	err = svc.ReorderViews(ctx, attackerProjectID, sprintID, []uuid.UUID{v.ID})
	if err != sprintdom.ErrSprintNotFound {
		t.Fatalf("expected ErrSprintNotFound for cross-project ReorderViews, got %v", err)
	}
}

func TestViewService_MoveTask_WrongProject_ReturnsNotFound(t *testing.T) {
	ctx := context.Background()
	repo := newFakeViewRepo()
	taskID := uuid.New()
	ownerProjectID := uuid.New()
	attackerProjectID := uuid.New()
	taskRepo := newFakeTaskRepo()
	taskRepo.tasks[taskID] = &taskdom.Task{ID: taskID, ProjectID: ownerProjectID}
	svc := sprintsvc.NewViewService(repo, permissiveSprintRepo{}, taskRepo, nil)

	v, err := svc.CreateView(ctx, sprintdom.CreateViewInput{
		ProjectID:   attackerProjectID,
		Name:        "Attacker View",
		ViewType:    sprintdom.ViewTypeBoard,
		ViewContext: sprintdom.ViewContextBacklog,
	})
	if err != nil {
		t.Fatalf("setup: unexpected error creating attacker's own view: %v", err)
	}

	// v belongs to attackerProjectID (the view check passes); taskID belongs
	// to a different project — the position write must still be rejected.
	err = svc.MoveTask(ctx, attackerProjectID, v.ID, sprintdom.MoveTaskInput{TaskID: taskID, Position: 0})
	if err != taskdom.ErrTaskNotFound {
		t.Fatalf("expected ErrTaskNotFound for cross-project MoveTask, got %v", err)
	}
	if len(repo.positions) != 0 {
		t.Errorf("no task position should have been persisted, found %d", len(repo.positions))
	}
}

func TestViewService_BulkMoveTasks_WrongProject_ReturnsNotFound(t *testing.T) {
	ctx := context.Background()
	repo := newFakeViewRepo()
	ownTaskID := uuid.New()
	foreignTaskID := uuid.New()
	ownerProjectID := uuid.New()
	attackerProjectID := uuid.New()
	taskRepo := newFakeTaskRepo()
	taskRepo.tasks[ownTaskID] = &taskdom.Task{ID: ownTaskID, ProjectID: attackerProjectID}
	taskRepo.tasks[foreignTaskID] = &taskdom.Task{ID: foreignTaskID, ProjectID: ownerProjectID}
	svc := sprintsvc.NewViewService(repo, permissiveSprintRepo{}, taskRepo, nil)

	v, err := svc.CreateView(ctx, sprintdom.CreateViewInput{
		ProjectID:   attackerProjectID,
		Name:        "Attacker View",
		ViewType:    sprintdom.ViewTypeBoard,
		ViewContext: sprintdom.ViewContextBacklog,
	})
	if err != nil {
		t.Fatalf("setup: unexpected error creating attacker's own view: %v", err)
	}

	// One legitimate task and one foreign-project task in the same batch —
	// the whole batch must be rejected and nothing written.
	err = svc.BulkMoveTasks(ctx, attackerProjectID, v.ID, []sprintdom.MoveTaskInput{
		{TaskID: ownTaskID, Position: 0},
		{TaskID: foreignTaskID, Position: 1},
	})
	if err != taskdom.ErrTaskNotFound {
		t.Fatalf("expected ErrTaskNotFound for cross-project BulkMoveTasks, got %v", err)
	}
	if len(repo.positions) != 0 {
		t.Errorf("no task position should have been persisted, found %d", len(repo.positions))
	}
}

func (permissiveTaskRepo) ListTaskView(_ context.Context, _ uuid.UUID, _ taskdom.ViewQuery) ([]taskdom.ViewCell, error) {
	return nil, nil
}

func (permissiveTaskRepo) ListGroupColumns(_ context.Context, _ uuid.UUID, _ taskdom.TaskFilter, _, _ string) ([]taskdom.GroupColumn, error) {
	return nil, nil
}

// ---------------------------------------------------------------------------
// Note views: a view of documents, which keeps its type.
// ---------------------------------------------------------------------------

func TestViewService_NoteViewIsCreatedInEveryContext(t *testing.T) {
	ctx := context.Background()
	svc := sprintsvc.NewViewService(newFakeViewRepo(), permissiveSprintRepo{}, permissiveTaskRepo{}, nil)
	projectID := uuid.New()

	for _, in := range []sprintdom.CreateViewInput{
		// permissiveSprintRepo's sprints have no project.
		{SprintID: uuidPtr(uuid.New()), ViewContext: sprintdom.ViewContextSprint},
		{ProjectID: projectID, ViewContext: sprintdom.ViewContextBacklog},
		{ProjectID: projectID, ViewContext: sprintdom.ViewContextTimeline},
	} {
		in.Name, in.ViewType = "Notes", sprintdom.ViewTypeNote
		v, err := svc.CreateView(ctx, in)
		if err != nil {
			t.Fatalf("create a %s note view: %v", in.ViewContext, err)
		}
		if v.ViewType != sprintdom.ViewTypeNote {
			t.Fatalf("%s view_type = %q, want note", in.ViewContext, v.ViewType)
		}
	}
}

func TestViewService_UpdateView_NoteTypeCannotChange(t *testing.T) {
	ctx := context.Background()
	svc := sprintsvc.NewViewService(newFakeViewRepo(), permissiveSprintRepo{}, permissiveTaskRepo{}, nil)
	projectID := uuid.New()

	notes, err := svc.CreateView(ctx, sprintdom.CreateViewInput{
		ProjectID: projectID, Name: "Notes", ViewType: sprintdom.ViewTypeNote, ViewContext: sprintdom.ViewContextBacklog,
	})
	if err != nil {
		t.Fatal(err)
	}
	table := seedProjectView(t, svc, projectID, sprintdom.ViewConfig{})

	board, note := sprintdom.ViewTypeBoard, sprintdom.ViewTypeNote
	if _, err := svc.UpdateView(ctx, projectID, notes.ID, sprintdom.UpdateViewInput{ViewType: &board}); !errors.Is(err, sprintdom.ErrViewNoteTypeChange) {
		t.Fatalf("note view -> board: err = %v, want ErrViewNoteTypeChange", err)
	}
	if _, err := svc.UpdateView(ctx, projectID, table.ID, sprintdom.UpdateViewInput{ViewType: &note}); !errors.Is(err, sprintdom.ErrViewNoteTypeChange) {
		t.Fatalf("table -> note view: err = %v, want ErrViewNoteTypeChange", err)
	}

	// Naming the type it already has is not a change: a rename still works.
	name := "Meeting notes"
	got, err := svc.UpdateView(ctx, projectID, notes.ID, sprintdom.UpdateViewInput{Name: &name, ViewType: &note})
	if err != nil {
		t.Fatalf("rename a note view: %v", err)
	}
	if got.Name != name || got.ViewType != sprintdom.ViewTypeNote {
		t.Fatalf("renamed view = %q/%q, want %q/note", got.Name, got.ViewType, name)
	}
}

func TestViewService_QuickFilters_Normalized(t *testing.T) {
	ctx := context.Background()
	svc := sprintsvc.NewViewService(newFakeViewRepo(), permissiveSprintRepo{}, permissiveTaskRepo{}, nil)
	projectID := uuid.New()

	for _, tc := range []struct {
		name     string
		in, want []string
	}{
		{"keeps order", []string{"status", "cf:team", "assignee"}, []string{"status", "cf:team", "assignee"}},
		{"drops blanks and repeats", []string{" status ", "", "status", "epic"}, []string{"status", "epic"}},
		{"drops over-long keys", []string{strings.Repeat("x", 101), "type"}, []string{"type"}},
		{"unset stays unset", nil, nil},
	} {
		v, err := svc.CreateView(ctx, sprintdom.CreateViewInput{
			ProjectID:   projectID,
			Name:        tc.name,
			ViewType:    sprintdom.ViewTypeTable,
			ViewContext: sprintdom.ViewContextBacklog,
			Config:      sprintdom.ViewConfig{QuickFilters: tc.in},
		})
		if err != nil {
			t.Fatalf("%s: create: %v", tc.name, err)
		}
		if !reflect.DeepEqual(v.Config.QuickFilters, tc.want) {
			t.Errorf("%s: stored %v, want %v", tc.name, v.Config.QuickFilters, tc.want)
		}
	}
}

func TestViewService_QuickFilters_IsPersonal(t *testing.T) {
	ctx := context.Background()
	repo := newFakeViewRepo()
	svc := sprintsvc.NewViewService(repo, permissiveSprintRepo{}, permissiveTaskRepo{}, nil)
	projectID := uuid.New()
	shared := sprintdom.ViewConfig{QuickFilters: []string{"status", "type"}}
	view := seedProjectView(t, svc, projectID, shared)
	userA, userB := uuid.New(), uuid.New()

	// Saving exactly the shared list stores no override.
	if _, err := svc.SetUserViewConfig(ctx, projectID, view.ID, userA, shared); err != nil {
		t.Fatalf("SetUserViewConfig(shared): %v", err)
	}
	overrides, err := repo.GetUserViewConfigs(ctx, userA, []uuid.UUID{view.ID})
	if err != nil {
		t.Fatalf("GetUserViewConfigs: %v", err)
	}
	if got, ok := overrides[view.ID]; ok && len(got.QuickFilters) > 0 {
		t.Fatalf("unchanged quick filters stored an override: %+v", got)
	}

	// A different list is personal: userA sees it, userB keeps the shared one.
	want := []string{"cf:team", "status"}
	if _, err := svc.SetUserViewConfig(ctx, projectID, view.ID, userA, sprintdom.ViewConfig{QuickFilters: want}); err != nil {
		t.Fatalf("SetUserViewConfig: %v", err)
	}
	mine := []*sprintdom.SprintView{{ID: view.ID, ProjectID: projectID, Config: shared}}
	if err := svc.OverlayUserConfigs(ctx, userA, mine); err != nil {
		t.Fatalf("OverlayUserConfigs(userA): %v", err)
	}
	if !reflect.DeepEqual(mine[0].Config.QuickFilters, want) {
		t.Errorf("userA sees %v, want %v", mine[0].Config.QuickFilters, want)
	}
	theirs := []*sprintdom.SprintView{{ID: view.ID, ProjectID: projectID, Config: shared}}
	if err := svc.OverlayUserConfigs(ctx, userB, theirs); err != nil {
		t.Fatalf("OverlayUserConfigs(userB): %v", err)
	}
	if !reflect.DeepEqual(theirs[0].Config.QuickFilters, shared.QuickFilters) {
		t.Errorf("userB sees %v, want the shared %v", theirs[0].Config.QuickFilters, shared.QuickFilters)
	}
}

func (r permissiveTaskRepo) DeleteTasks(ctx context.Context, projectID uuid.UUID, ids []uuid.UUID) ([]uuid.UUID, error) {
	var deleted []uuid.UUID
	for _, id := range ids {
		if t, err := r.FindTaskByID(ctx, id); err != nil || t.ProjectID != projectID {
			continue
		}
		if err := r.DeleteTask(ctx, id); err != nil {
			return nil, err
		}
		deleted = append(deleted, id)
	}
	return deleted, nil
}

func (r permissiveTaskRepo) UpdateTasksAtomic(ctx context.Context, ids []uuid.UUID, decide func(current *taskdom.Task) (*taskdom.Task, error)) (map[uuid.UUID]error, error) {
	failed := map[uuid.UUID]error{}
	for _, id := range ids {
		if _, err := r.UpdateTaskAtomic(ctx, id, decide); err != nil {
			failed[id] = err
		}
	}
	return failed, nil
}

func (r permissiveTaskRepo) FindTaskProjectIDs(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]uuid.UUID, error) {
	out := map[uuid.UUID]uuid.UUID{}
	for _, id := range ids {
		if t, err := r.FindTaskByID(ctx, id); err == nil {
			out[id] = t.ProjectID
		}
	}
	return out, nil
}

func (r permissiveTaskRepo) ListOpenBlockerNumbersByTask(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID][]int64, error) {
	out := map[uuid.UUID][]int64{}
	for _, id := range ids {
		numbers, err := r.ListOpenBlockerNumbers(ctx, id)
		if err != nil {
			return nil, err
		}
		out[id] = numbers
	}
	return out, nil
}

func (r permissiveTaskRepo) ListOpenBlockerNumbers(context.Context, uuid.UUID) ([]int64, error) {
	return nil, nil
}
