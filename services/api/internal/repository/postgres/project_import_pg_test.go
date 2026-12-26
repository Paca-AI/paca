package postgres

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	importdom "github.com/Paca-AI/api/internal/domain/importer"
	sprintdom "github.com/Paca-AI/api/internal/domain/sprint"
	taskdom "github.com/Paca-AI/api/internal/domain/task"
	"github.com/Paca-AI/api/migrations"
)

// TestProjectImportRepository_PG writes a whole import through the real
// schema: the import row and its states, items, statuses and types, a batch
// of tasks with assignees, comments and a sprint, parents, links and the task
// counter, and checks that every write can run twice.
func TestProjectImportRepository_PG(t *testing.T) {
	db := newIAMPGTestDB(t)
	fx := newIAMFx(t, db)
	ctx := t.Context()
	repo := NewProjectImportRepository(db)

	project := fx.project()
	user := fx.user(false)
	member := fx.member(project, user, false)
	roleID := uuid.New()
	pgExec(t, db, `INSERT INTO roles (id, name, policy, project_id) VALUES ($1, 'Editor', '{"statements":[]}', $2)`, roleID, project)

	imp := &importdom.ProjectImport{
		ID: uuid.New(), ProjectID: project, RequestedBy: &user, Source: importdom.SourceJira,
		SourceSite: "acme.atlassian.net", SourceKey: "OPS", Status: importdom.StatusPending, Phase: importdom.PhaseSchema,
		Options:   importdom.Options{People: map[string]uuid.UUID{"acc-1": user}},
		CreatedAt: time.Now(),
	}
	if err := repo.Create(ctx, imp, "sealed"); err != nil {
		t.Fatal(err)
	}
	got, err := repo.FindByID(ctx, imp.ID)
	if err != nil || got.Options.People["acc-1"] != user || got.Status != importdom.StatusPending || *got.RequestedBy != user {
		t.Fatalf("FindByID = %+v, %v", got, err)
	}
	if creds, err := repo.Credentials(ctx, imp.ID); err != nil || creds != "sealed" {
		t.Fatalf("Credentials = %q, %v", creds, err)
	}

	// States.
	mustBool := func(ok bool, err error, want bool, what string) {
		t.Helper()
		if err != nil || ok != want {
			t.Fatalf("%s = %v, %v; want %v", what, ok, err, want)
		}
	}
	ok, err := repo.Touch(ctx, imp.ID)
	mustBool(ok, err, false, "Touch while pending")
	ok, err = repo.Claim(ctx, imp.ID)
	mustBool(ok, err, true, "Claim")
	ok, err = repo.Claim(ctx, imp.ID)
	mustBool(ok, err, false, "second Claim")
	ok, err = repo.Touch(ctx, imp.ID)
	mustBool(ok, err, true, "Touch while processing")
	ok, err = repo.Retry(ctx, imp.ID)
	mustBool(ok, err, false, "Retry while processing")
	if ids, err := repo.RequeueStale(ctx, time.Now().Add(-time.Hour)); err != nil || len(ids) != 0 {
		t.Fatalf("RequeueStale of a fresh import = %v, %v", ids, err)
	}
	if err := repo.Release(ctx, imp.ID); err != nil {
		t.Fatal(err)
	}
	ok, err = repo.Claim(ctx, imp.ID)
	mustBool(ok, err, true, "Claim after Release")
	if err := repo.MarkFailed(ctx, imp.ID, "boom"); err != nil {
		t.Fatal(err)
	}
	ok, err = repo.Retry(ctx, imp.ID)
	mustBool(ok, err, true, "Retry after failure")
	if ids, err := repo.RequeueStale(ctx, time.Now().Add(time.Hour)); err != nil || len(ids) != 1 || ids[0] != imp.ID {
		t.Fatalf("RequeueStale = %v, %v", ids, err)
	}
	ok, err = repo.Claim(ctx, imp.ID)
	mustBool(ok, err, true, "Claim after requeue")

	// Schema.
	now := time.Now().UTC().Truncate(time.Second)
	color := "#3b82f6"
	status := &taskdom.TaskStatus{ID: uuid.New(), ProjectID: project, Name: "In Review", Color: &color, Position: 6, Category: taskdom.StatusCategoryInProgress, CreatedAt: now, UpdatedAt: now}
	if err := repo.CreateStatus(ctx, imp.ID, status, importdom.Item{Kind: importdom.ItemStatus, SourceID: "12", TargetID: &status.ID, Done: true}); err != nil {
		t.Fatal(err)
	}
	tt := &taskdom.TaskType{ID: uuid.New(), ProjectID: project, Name: "Spike", CreatedAt: now, UpdatedAt: now}
	if err := repo.CreateType(ctx, imp.ID, tt, importdom.Item{Kind: importdom.ItemType, SourceID: "5", TargetID: &tt.ID, Done: true}); err != nil {
		t.Fatal(err)
	}
	if id, err := repo.ProjectRoleID(ctx, project, "Editor"); err != nil || id != roleID {
		t.Fatalf("ProjectRoleID = %v, %v", id, err)
	}

	// Listing, twice.
	ids := []uuid.UUID{uuid.New(), uuid.New(), uuid.New()}
	listed := []importdom.Item{
		{Kind: importdom.ItemIssue, SourceID: "103", SourceKey: "OPS-3", TargetID: &ids[2], Position: 3},
		{Kind: importdom.ItemIssue, SourceID: "101", SourceKey: "OPS-1", TargetID: &ids[0], Position: 1},
		{Kind: importdom.ItemIssue, SourceID: "102", SourceKey: "OPS-2", TargetID: &ids[1], Position: 2},
	}
	for range 2 {
		if err := repo.PutItems(ctx, imp.ID, listed); err != nil {
			t.Fatal(err)
		}
	}
	pending, err := repo.PendingIssues(ctx, imp.ID, 2)
	if err != nil || len(pending) != 2 || pending[0].SourceKey != "OPS-1" || pending[1].SourceKey != "OPS-2" || *pending[0].TargetID != ids[0] {
		t.Fatalf("PendingIssues = %+v, %v", pending, err)
	}

	// A batch.
	sprint := &sprintdom.Sprint{ID: uuid.New(), Name: "Sprint 2", Status: sprintdom.SprintStatusActive, CreatedAt: now, UpdatedAt: now}
	points := 3
	due := time.Date(2025, 2, 1, 0, 0, 0, 0, time.UTC)
	created := time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC)
	data, _ := json.Marshal(map[string]any{"parent": "101"})
	batch := &importdom.Batch{
		Sprints:     []*sprintdom.Sprint{sprint},
		SprintItems: []importdom.Item{{Kind: importdom.ItemSprint, SourceID: "2", TargetID: &sprint.ID, Done: true}},
		Tasks: []*taskdom.Task{
			{ID: ids[0], TaskNumber: 1, Title: "Epic", CreatedAt: created, UpdatedAt: created},
			{ID: ids[1], TaskNumber: 2, Title: "Story", TaskTypeID: &tt.ID, StatusID: &status.ID, SprintID: &sprint.ID,
				Description: json.RawMessage(`[{"type":"paragraph","content":[{"type":"text","text":"hi","styles":{}}]}]`),
				Importance:  75, StoryPoints: &points, ReporterID: &member, AssigneeIDs: []uuid.UUID{member},
				Tags: []string{"infra"}, DueDate: &due, CreatedAt: created, UpdatedAt: created.Add(time.Hour)},
		},
		Comments: []importdom.Comment{{ID: uuid.New(), TaskID: ids[1], ActorID: &member,
			Content: json.RawMessage(`[{"type":"paragraph","content":[]}]`), CreatedAt: created, UpdatedAt: created}},
		Issues: []importdom.Item{
			{Kind: importdom.ItemIssue, SourceID: "101", SourceKey: "OPS-1", TargetID: &ids[0], Position: 1, Done: true, Data: json.RawMessage(`{}`)},
			{Kind: importdom.ItemIssue, SourceID: "102", SourceKey: "OPS-2", TargetID: &ids[1], Position: 2, Done: true, Data: data},
		},
		Progress: importdom.Progress{IssuesTotal: 3, IssuesDone: 2, Comments: 1, Sprints: 1},
		Report:   importdom.Report{Notes: []importdom.Note{{Code: importdom.NoteRestrictedComment, Count: 1}}},
	}
	fileID := uuid.New()
	attachment := importdom.Attachment{
		ID: uuid.New(), FileID: fileID, TaskID: ids[1], StorageKey: "tasks/" + ids[1].String() + "/" + fileID.String() + "/a.png",
		Bucket: "bucket", FileName: "a.png", ContentType: "image/png", Size: 42, AddedBy: &user, CreatedAt: created,
	}
	batch.Attachments = []importdom.Attachment{attachment}
	severity := &taskdom.CustomFieldDefinition{
		ID: uuid.New(), FieldKey: "severity", DisplayName: "Severity", FieldType: taskdom.FieldTypeSelect,
		Options: []taskdom.CustomFieldOption{{Value: "High"}}, Rows: taskdom.DefaultLongTextRows, CreatedAt: now, UpdatedAt: now,
	}
	batch.Fields = []*taskdom.CustomFieldDefinition{severity}
	batch.FieldItems = []importdom.Item{{Kind: importdom.ItemField, SourceID: "cf_7", TargetID: &severity.ID, SourceKey: "Severity", Done: true}}
	batch.Tasks[1].CustomFields = map[string]any{"severity": "High"}
	if err := repo.WriteBatch(ctx, imp.ID, project, batch); err != nil {
		t.Fatalf("WriteBatch: %v", err)
	}
	if total, done, err := repo.CountIssues(ctx, imp.ID); err != nil || total != 3 || done != 2 {
		t.Fatalf("CountIssues = %d, %d, %v", total, done, err)
	}
	issues, err := repo.Items(ctx, imp.ID, importdom.ItemIssue)
	var parentData map[string]string
	if err == nil {
		err = json.Unmarshal(issues["102"].Data, &parentData)
	}
	if err != nil || parentData["parent"] != "101" || !issues["102"].Done || issues["103"].Done {
		t.Fatalf("issue items = %+v, %v", issues, err)
	}

	var row struct {
		Title      string    `db:"title"`
		Number     int64     `db:"task_number"`
		Points     *int      `db:"story_points"`
		Importance int       `db:"importance"`
		Sprint     *string   `db:"sprint_id"`
		Created    time.Time `db:"created_at"`
		Updated    time.Time `db:"updated_at"`
		Tags       string    `db:"tags"`
		Assignees  int       `db:"assignees"`
		Comments   int       `db:"comments"`
		Outbox     int       `db:"outbox"`
	}
	if err := db.GetContext(ctx, &row, `
		SELECT t.title, t.task_number, t.story_points, t.importance, t.sprint_id, t.created_at, t.updated_at, t.tags::text AS tags,
		       (SELECT COUNT(*) FROM task_assignees a WHERE a.task_id = t.id) AS assignees,
		       (SELECT COUNT(*) FROM activities c WHERE c.entity_id = t.id AND c.activity_type = 'comment' AND c.entity_type = 'task') AS comments,
		       (SELECT COUNT(*) FROM change_outbox o WHERE o.entity_id = t.id) AS outbox
		FROM tasks t WHERE t.id = $1`, ids[1]); err != nil {
		t.Fatal(err)
	}
	if row.Title != "Story" || row.Number != 2 || *row.Points != 3 || row.Importance != 75 || *row.Sprint != sprint.ID.String() ||
		!row.Created.Equal(created) || !row.Updated.Equal(created.Add(time.Hour)) || row.Tags != `["infra"]` ||
		row.Assignees != 1 || row.Comments != 1 || row.Outbox != 1 {
		t.Errorf("story row = %+v", row)
	}
	progress, err := repo.FindByID(ctx, imp.ID)
	if err != nil || progress.Phase != importdom.PhaseIssues || progress.Progress.IssuesDone != 2 || len(progress.Report.Notes) != 1 {
		t.Fatalf("progress = %+v, %v", progress, err)
	}

	// Writing the same batch again, as a rerun would, changes nothing.
	batch.Comments = nil
	if err := repo.WriteBatch(ctx, imp.ID, project, batch); err != nil {
		t.Fatalf("WriteBatch again: %v", err)
	}
	var tasks int
	if err := db.GetContext(ctx, &tasks, `SELECT COUNT(*) FROM tasks WHERE project_id = $1`, project); err != nil || tasks != 2 {
		t.Fatalf("%d tasks after a rerun, %v", tasks, err)
	}

	// The custom field, written once, gets the options a later batch adds,
	// next to one added by hand and without repeating any.
	taskRepo := NewTaskRepository(db)
	byHand, red := *severity, "#ff0000"
	byHand.Options = append(slices.Clone(severity.Options), taskdom.CustomFieldOption{Value: "Medium", Color: &red})
	if err := taskRepo.UpdateCustomFieldDefinition(ctx, &byHand); err != nil {
		t.Fatal(err)
	}
	more := &importdom.Batch{Progress: batch.Progress, Report: batch.Report, FieldOptions: map[uuid.UUID][]taskdom.CustomFieldOption{
		severity.ID: {{Value: "Medium"}, {Value: "Low"}},
	}}
	for range 2 {
		if err := repo.WriteBatch(ctx, imp.ID, project, more); err != nil {
			t.Fatalf("WriteBatch with options: %v", err)
		}
	}
	defs, err := taskRepo.ListCustomFieldDefinitions(ctx, project)
	if err != nil || len(defs) != 1 {
		t.Fatalf("custom fields = %+v, %v", defs, err)
	}
	wantOptions := []taskdom.CustomFieldOption{{Value: "High"}, {Value: "Medium", Color: &red}, {Value: "Low"}}
	if d := defs[0]; d.ID != severity.ID || d.FieldKey != "severity" || d.DisplayName != "Severity" ||
		d.FieldType != taskdom.FieldTypeSelect || !reflect.DeepEqual(d.Options, wantOptions) {
		t.Errorf("custom field = %+v", d)
	}
	fieldItems, err := repo.Items(ctx, imp.ID, importdom.ItemField)
	if err != nil || len(fieldItems) != 1 || *fieldItems["cf_7"].TargetID != severity.ID {
		t.Errorf("field items = %+v, %v", fieldItems, err)
	}
	story, err := taskRepo.FindTaskByID(ctx, ids[1])
	if err != nil || story.CustomFields["severity"] != "High" {
		t.Errorf("story custom fields = %+v, %v", story, err)
	}

	// The attachment, written once, reads back as an uploaded one and is in
	// the task's folder of the file manager.
	atts, _, _, err := NewAttachmentRepository(db).ListTaskAttachments(ctx, ids[1], nil, 10)
	if err != nil || len(atts) != 1 {
		t.Fatalf("attachments = %+v, %v", atts, err)
	}
	if a := atts[0]; a.ID != attachment.ID || a.CreatedBy == nil || *a.CreatedBy != user || !a.CreatedAt.Equal(created) ||
		a.File == nil || a.File.StorageKey != attachment.StorageKey || a.File.FileSize != 42 || a.File.UploadStatus != "uploaded" {
		t.Errorf("attachment = %+v, file %+v", a, a.File)
	}
	var placed struct {
		Source  string `db:"source"`
		Project string `db:"project_id"`
		Folder  string `db:"system_key"`
	}
	if err := db.GetContext(ctx, &placed, `SELECT f.source, f.project_id, d.system_key FROM files f JOIN file_folders d ON d.id = f.folder_id WHERE f.id = $1`, fileID); err != nil ||
		placed.Source != "task_attachment" || placed.Project != project.String() || placed.Folder != "task" {
		t.Errorf("file placed at %+v, %v", placed, err)
	}

	// Relations.
	for range 2 {
		if err := repo.SetParents(ctx, project, map[uuid.UUID]uuid.UUID{ids[1]: ids[0]}); err != nil {
			t.Fatal(err)
		}
		if err := repo.WriteLinks(ctx, []importdom.Link{{SourceTaskID: ids[1], TargetTaskID: ids[0], Type: taskdom.LinkTypeBlocks, CreatedAt: now}}); err != nil {
			t.Fatal(err)
		}
	}
	var parent string
	if err := db.GetContext(ctx, &parent, `SELECT parent_task_id FROM tasks WHERE id = $1`, ids[1]); err != nil || parent != ids[0].String() {
		t.Fatalf("parent = %q, %v", parent, err)
	}
	var links int
	if err := db.GetContext(ctx, &links, `SELECT COUNT(*) FROM task_links WHERE source_task_id = $1`, ids[1]); err != nil || links != 1 {
		t.Fatalf("%d links, %v", links, err)
	}

	// Numbers: a task made here took OPS-3's, so that issue gets a new one,
	// and new tasks are numbered after it. Running it again changes nothing.
	pgExec(t, db, `INSERT INTO tasks (id, project_id, task_number, title) VALUES ($1, $2, 3, 'Made here')`, uuid.New(), project)
	pgExec(t, db, `INSERT INTO task_counters (project_id, last_value) VALUES ($1, 1)`, project)
	for range 2 {
		if err := repo.ReserveNumbers(ctx, imp.ID, project); err != nil {
			t.Fatal(err)
		}
	}
	numbers := func(want map[string]int64, wantCounter int64) {
		t.Helper()
		items, err := repo.Items(ctx, imp.ID, importdom.ItemIssue)
		if err != nil {
			t.Fatal(err)
		}
		for id, n := range want {
			if items[id].Position != n {
				t.Errorf("issue %s has number %d, want %d", id, items[id].Position, n)
			}
		}
		var counter int64
		if err := db.GetContext(ctx, &counter, `SELECT last_value FROM task_counters WHERE project_id = $1`, project); err != nil || counter != wantCounter {
			t.Errorf("counter = %d, %v, want %d", counter, err, wantCounter)
		}
	}
	numbers(map[string]int64{"101": 1, "102": 2, "103": 4}, 4)
	// OPS-4 comes up in Jira later: its number is OPS-3's by now.
	ops4 := uuid.New()
	if err := repo.PutItems(ctx, imp.ID, []importdom.Item{{Kind: importdom.ItemIssue, SourceID: "104", SourceKey: "OPS-4", TargetID: &ops4, Position: 4}}); err != nil {
		t.Fatal(err)
	}
	if err := repo.ReserveNumbers(ctx, imp.ID, project); err != nil {
		t.Fatal(err)
	}
	numbers(map[string]int64{"103": 4, "104": 5}, 5)

	// Sprints, until one is deleted.
	if got, err := repo.Sprints(ctx, imp.ID); err != nil || len(got) != 1 || got["2"] != sprint.ID {
		t.Errorf("Sprints = %v, %v", got, err)
	}
	pgExec(t, db, `DELETE FROM sprints WHERE id = $1`, sprint.ID)
	if got, err := repo.Sprints(ctx, imp.ID); err != nil || len(got) != 0 {
		t.Errorf("Sprints after deleting it = %v, %v", got, err)
	}

	// A service account can run an import too.
	service := uuid.New()
	pgExec(t, db, `INSERT INTO accounts (id, kind, name) VALUES ($1, 'service_account', 'CI')`, service)
	byService := *imp
	byService.ID, byService.RequestedBy = uuid.New(), &service
	if err := repo.Create(ctx, &byService, "sealed"); err != nil {
		t.Errorf("Create by a service account: %v", err)
	}
	pgExec(t, db, `DELETE FROM project_imports WHERE id = $1`, byService.ID)

	if err := repo.MarkCompleted(ctx, imp.ID, importdom.Progress{IssuesDone: 3}, importdom.Report{}); err != nil {
		t.Fatal(err)
	}
	final, err := repo.FindByID(ctx, imp.ID)
	if err != nil || final.Status != importdom.StatusCompleted || final.Phase != importdom.PhaseDone || final.CompletedAt == nil {
		t.Fatalf("completed import = %+v, %v", final, err)
	}
	if creds, err := repo.Credentials(ctx, imp.ID); err != nil || creds != "" {
		t.Fatalf("credentials after completion = %q, %v", creds, err)
	}
	if err := repo.MarkFailed(ctx, imp.ID, "late"); err != nil {
		t.Fatal(err)
	}
	if after, _ := repo.FindByID(ctx, imp.ID); after.Status != importdom.StatusCompleted {
		t.Errorf("a completed import was marked failed")
	}
	list, err := repo.ListByProject(ctx, project)
	if err != nil || len(list) != 1 {
		t.Fatalf("ListByProject = %v, %v", list, err)
	}

	// Deleting the project removes its imports.
	pgExec(t, db, `DELETE FROM projects WHERE id = $1`, project)
	if _, err := repo.FindByID(ctx, imp.ID); err != importdom.ErrNotFound {
		t.Errorf("import after project delete: %v", err)
	}
}

// TestProjectsImportGrant_PG runs migration 000120's grant over custom roles:
// a statement that names projects:create gains projects:import, once, and
// nothing else changes. One about project groups only does not: an import
// creates its project outside any group.
func TestProjectsImportGrant_PG(t *testing.T) {
	db := newIAMPGTestDB(t)
	raw, err := migrations.FS.ReadFile("000120_add_project_imports.sql")
	if err != nil {
		t.Fatal(err)
	}
	grant := string(raw[strings.Index(string(raw), "UPDATE roles"):])

	creator, other, wildcard, inGroups := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	pgExec(t, db, `INSERT INTO roles (id, name, policy) VALUES
		($1, 'Creators', '{"statements":[{"effect":"Allow","actions":["projects:read","projects:create"],"resources":["project"]},{"effect":"Deny","actions":["projects:create"],"resources":["project/x"],"conditions":{"a":"b"}}]}'),
		($2, 'Readers',  '{"statements":[{"effect":"Allow","actions":["projects:read"],"resources":["project"]}]}'),
		($3, 'Wild',     '{"statements":[{"effect":"Allow","actions":"*","resources":["*"]}]}'),
		($4, 'In groups', '{"statements":[{"effect":"Allow","actions":["projects:create"],"resources":["project_group/*"]}]}')`, creator, other, wildcard, inGroups)
	before := map[uuid.UUID]string{}
	for _, id := range []uuid.UUID{other, wildcard, inGroups} {
		var p string
		if err := db.GetContext(t.Context(), &p, `SELECT policy::text FROM roles WHERE id = $1`, id); err != nil {
			t.Fatal(err)
		}
		before[id] = p
	}
	for range 2 {
		pgExec(t, db, grant)
	}
	var policy struct {
		Statements []struct {
			Effect     string            `json:"effect"`
			Actions    []string          `json:"actions"`
			Conditions map[string]string `json:"conditions"`
		} `json:"statements"`
	}
	var p string
	if err := db.GetContext(t.Context(), &p, `SELECT policy::text FROM roles WHERE id = $1`, creator); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(p), &policy); err != nil {
		t.Fatal(err)
	}
	if len(policy.Statements) != 2 ||
		!slices.Equal(policy.Statements[0].Actions, []string{"projects:read", "projects:create", "projects:import"}) ||
		!slices.Equal(policy.Statements[1].Actions, []string{"projects:create", "projects:import"}) ||
		policy.Statements[1].Effect != "Deny" || policy.Statements[1].Conditions["a"] != "b" {
		t.Errorf("creator policy = %s", p)
	}
	for id, want := range before {
		if err := db.GetContext(t.Context(), &p, `SELECT policy::text FROM roles WHERE id = $1`, id); err != nil || p != want {
			t.Errorf("role %s changed: %s -> %s (%v)", id, want, p, err)
		}
	}
}
