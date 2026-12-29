package importsvc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Paca-AI/api/internal/apierr"
	importdom "github.com/Paca-AI/api/internal/domain/importer"
	projectdom "github.com/Paca-AI/api/internal/domain/project"
	sprintdom "github.com/Paca-AI/api/internal/domain/sprint"
	taskdom "github.com/Paca-AI/api/internal/domain/task"
	"github.com/Paca-AI/api/internal/events"
	"github.com/Paca-AI/api/internal/platform/atlassian"
)

func doc(content ...string) json.RawMessage {
	return json.RawMessage(`{"type":"doc","version":1,"content":[` + strings.Join(content, ",") + `]}`)
}

func para(inline ...string) string {
	return `{"type":"paragraph","content":[` + strings.Join(inline, ",") + `]}`
}

func text(s string) string { return fmt.Sprintf(`{"type":"text","text":%q}`, s) }

func jiraTime(s string) atlassian.Time {
	var t atlassian.Time
	if err := json.Unmarshal([]byte(`"`+s+`"`), &t); err != nil {
		panic(err)
	}
	return t
}

var (
	ana = atlassian.User{AccountID: "acc-ana", DisplayName: "Ana Pop", EmailAddress: "ANA@example.com"}
	bo  = atlassian.User{AccountID: "acc-bo", DisplayName: "Bo Li"} // email hidden
	cy  = atlassian.User{AccountID: "acc-cy", DisplayName: "Cy Twombly", EmailAddress: "cy@example.com"}
	bot = atlassian.User{AccountID: "acc-bot", DisplayName: "Automation for Jira", AccountType: "app", EmailAddress: "admin@example.com"}
)

func issue(id, key, typ, status string, f func(*atlassian.IssueFields, map[string]json.RawMessage)) atlassian.Issue {
	types := map[string]atlassian.IssueType{
		"1": {ID: "1", Name: "Epic", HierarchyLevel: 1}, "2": {ID: "2", Name: "Story"}, "3": {ID: "3", Name: "Task"},
		"4": {ID: "4", Name: "Subtask", Subtask: true, HierarchyLevel: -1}, "5": {ID: "5", Name: "Spike"},
	}
	statuses := map[string]atlassian.Status{
		"10": {ID: "10", Name: "To Do", StatusCategory: atlassian.StatusCategory{Key: "new"}},
		"11": {ID: "11", Name: "In Progress", StatusCategory: atlassian.StatusCategory{Key: "indeterminate"}},
		"12": {ID: "12", Name: "In Review", StatusCategory: atlassian.StatusCategory{Key: "indeterminate"}},
		"13": {ID: "13", Name: "Done", StatusCategory: atlassian.StatusCategory{Key: "done"}},
	}
	it, st := types[typ], statuses[status]
	iss := atlassian.Issue{ID: id, Key: key, Raw: map[string]json.RawMessage{}, Fields: atlassian.IssueFields{
		Summary: "Issue " + key, IssueType: &it, Status: &st,
		Created: jiraTime("2025-01-02T03:04:05.000+0000"), Updated: jiraTime("2025-01-03T03:04:05.000+0000"),
	}}
	if f != nil {
		f(&iss.Fields, iss.Raw)
	}
	return iss
}

// opsProject is a Jira project with one issue of every case the import
// handles.
func (h *harness) opsProject() {
	j := h.jira
	j.project = atlassian.Project{ID: "10000", Key: "OPS", Name: "Operations", Description: "Ops work", IssueTypes: []atlassian.IssueType{
		{ID: "1", Name: "Epic", HierarchyLevel: 1}, {ID: "2", Name: "Story"}, {ID: "3", Name: "Task"},
		{ID: "4", Name: "Subtask", Subtask: true, HierarchyLevel: -1}, {ID: "5", Name: "Spike"},
	}}
	j.statuses = []atlassian.IssueTypeStatuses{{ID: "3", Name: "Task", Statuses: []atlassian.Status{
		{ID: "10", Name: "To Do", StatusCategory: atlassian.StatusCategory{Key: "new"}},
		{ID: "11", Name: "In Progress", StatusCategory: atlassian.StatusCategory{Key: "indeterminate"}},
		{ID: "12", Name: "In Review", StatusCategory: atlassian.StatusCategory{Key: "indeterminate"}},
		{ID: "13", Name: "Done", StatusCategory: atlassian.StatusCategory{Key: "done"}},
	}}, {ID: "2", Name: "Story", Statuses: []atlassian.Status{
		{ID: "13", Name: "Done", StatusCategory: atlassian.StatusCategory{Key: "done"}},
	}}}
	j.prio = []atlassian.Priority{{ID: "1", Name: "Highest"}, {ID: "2", Name: "High"}, {ID: "3", Name: "Medium"}, {ID: "4", Name: "Low"}}
	j.fields = []atlassian.Field{
		{ID: "summary", Name: "Summary"},
		{ID: "customfield_10020", Name: "Sprint", Custom: true, Schema: &atlassian.FieldSchema{Type: "array", Custom: atlassian.SprintFieldType}},
		{ID: "customfield_10016", Name: "Story point estimate", Custom: true, Schema: &atlassian.FieldSchema{Type: "number"}},
		{ID: "customfield_10015", Name: "Start date", Custom: true, Schema: &atlassian.FieldSchema{Type: "date"}},
	}
	j.users = map[string]atlassian.User{cy.AccountID: cy}
	visible := atlassian.Comment{ID: "c1", Author: &ana, Body: doc(para(text("Looks good"))), Created: jiraTime("2025-01-05T10:00:00.000+0000")}
	restricted := atlassian.Comment{ID: "c2", Author: &ana, Body: doc(para(text("internal"))), Visibility: &atlassian.Visibility{Type: "role", Value: "Developers"}}
	byCy := atlassian.Comment{ID: "c3", Author: &cy, Body: doc(para(text("From Cy"))), Created: jiraTime("2025-01-06T10:00:00.000+0000")}
	j.comments["103"] = []atlassian.Comment{visible, restricted, byCy}

	j.issues = []atlassian.Issue{
		issue("101", "OPS-1", "1", "13", nil),
		issue("102", "OPS-2", "2", "11", func(f *atlassian.IssueFields, raw map[string]json.RawMessage) {
			f.Parent = &atlassian.IssueRef{ID: "101", Key: "OPS-1"}
			f.Assignee, f.Reporter = &ana, &bo
			f.Priority = &atlassian.Priority{ID: "2", Name: "High"}
			f.Labels = []string{"infra", "q1"}
			f.DueDate = jiraTime("2025-02-01")
			f.Description = doc(para(
				text("Ask "), `{"type":"mention","attrs":{"id":"acc-cy","text":"@Cy"}}`,
				text(" and "), `{"type":"mention","attrs":{"id":"acc-ana","text":"@Ana"}}`,
				text(", see "), `{"type":"inlineCard","attrs":{"url":"https://acme.atlassian.net/browse/OPS-3"}}`,
			))
			f.IssueLinks = []atlassian.IssueLink{
				{Type: atlassian.LinkType{Name: "Blocks"}, OutwardIssue: &atlassian.IssueRef{ID: "103", Key: "OPS-3"}},
				{Type: atlassian.LinkType{Name: "Relates"}, OutwardIssue: &atlassian.IssueRef{ID: "9999", Key: "OTHER-9"}},
				{Type: atlassian.LinkType{Name: "Cloners"}, OutwardIssue: &atlassian.IssueRef{ID: "108", Key: "OPS-8"}},
				{Type: atlassian.LinkType{Name: "Blocks"}, InwardIssue: &atlassian.IssueRef{ID: "104", Key: "OPS-4"}},
			}
			raw["customfield_10020"] = json.RawMessage(`[
				{"id":1,"name":"Sprint 1","state":"closed","startDate":"2025-01-01T09:00:00.000Z","endDate":"2025-01-14T17:00:00.000Z"},
				{"id":2,"name":"Sprint 2","state":"active","goal":"Ship it","startDate":"2025-01-15T09:00:00.000Z","endDate":"2025-01-28T17:00:00.000Z"}]`)
			raw["customfield_10016"] = json.RawMessage(`3.4`)
			raw["customfield_10015"] = json.RawMessage(`"2025-01-10"`)
		}),
		issue("103", "OPS-3", "3", "10", func(f *atlassian.IssueFields, raw map[string]json.RawMessage) {
			f.Comment = &atlassian.CommentPage{Comments: []atlassian.Comment{visible}, Total: 3}
			f.Attachments = []atlassian.Attachment{{ID: "a1", Filename: "log.txt"}, {ID: "a2", Filename: "shot.png"}}
			raw["customfield_10020"] = json.RawMessage(`[{"id":2,"name":"Sprint 2","state":"active"}]`)
		}),
		issue("104", "OPS-4", "4", "10", func(f *atlassian.IssueFields, _ map[string]json.RawMessage) {
			f.Parent = &atlassian.IssueRef{ID: "103", Key: "OPS-3"}
			f.Assignee, f.Reporter = &cy, &bot
			f.IssueLinks = []atlassian.IssueLink{{Type: atlassian.LinkType{Name: "Blocks"}, OutwardIssue: &atlassian.IssueRef{ID: "102", Key: "OPS-2"}}}
		}),
		issue("105", "OPS-5", "1", "10", func(f *atlassian.IssueFields, _ map[string]json.RawMessage) {
			f.Parent = &atlassian.IssueRef{ID: "999", Key: "INIT-1"}
		}),
		issue("106", "OPS-6", "1", "10", func(f *atlassian.IssueFields, _ map[string]json.RawMessage) {
			f.Parent = &atlassian.IssueRef{ID: "103", Key: "OPS-3"}
		}),
		issue("107", "OPS-7", "3", "10", nil),
		issue("108", "OPS-8", "5", "12", func(f *atlassian.IssueFields, _ map[string]json.RawMessage) {
			f.Summary = "  "
		}),
	}
	j.gone["107"] = true
}

func (h *harness) start(t *testing.T, opts importdom.Options) *importdom.ProjectImport {
	t.Helper()
	imp, err := h.svc.StartJira(context.Background(), importdom.StartJiraInput{
		Connection: h.conn(), ProjectKey: " ops ", Options: opts, RequestedBy: h.admin,
	})
	if err != nil {
		t.Fatalf("StartJira: %v", err)
	}
	return imp
}

func (h *harness) mustGet(t *testing.T, id uuid.UUID) *importdom.ProjectImport {
	t.Helper()
	imp, err := h.store.FindByID(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return imp
}

func (h *harness) taskByNumber(t *testing.T, n int64) *taskdom.Task {
	t.Helper()
	for _, task := range h.store.tasks {
		if task.TaskNumber == n {
			return task
		}
	}
	t.Fatalf("no task #%d", n)
	return nil
}

func (h *harness) statusName(id *uuid.UUID) string {
	for _, s := range h.store.statuses {
		if id != nil && s.ID == *id {
			return s.Name
		}
	}
	return ""
}

func (h *harness) typeName(id *uuid.UUID) string {
	for _, s := range h.store.types {
		if id != nil && s.ID == *id {
			return s.Name
		}
	}
	return ""
}

func TestImportJira(t *testing.T) {
	h := newHarness()
	h.opsProject()
	anaUser := h.store.addUser("Ana", "ana@example.com")
	boUser := h.store.addUser("Bo", "")

	imp := h.start(t, importdom.Options{People: map[string]uuid.UUID{"acc-bo": boUser}})
	if imp.Status != importdom.StatusPending || imp.SourceSite != "acme.atlassian.net" || imp.SourceKey != "OPS" {
		t.Fatalf("started import = %+v", imp)
	}
	project := h.store.projects[imp.ProjectID]
	if project == nil || project.Name != "Operations" || project.TaskIDPrefix != "OPS" || project.Description != "Ops work" {
		t.Fatalf("project = %+v", project)
	}
	if want := []string{events.StreamProjectImports + " " + events.TopicProjectImportRequested + " " + imp.ID.String()}; !slices.Equal(h.pub.queued, want) {
		t.Fatalf("queued = %v", h.pub.queued)
	}
	if creds := h.store.creds[imp.ID]; creds == "" || strings.Contains(creds, "tok") {
		t.Fatalf("credentials are not stored encrypted: %q", creds)
	}

	if err := h.svc.Execute(context.Background(), imp.ID); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	done := h.mustGet(t, imp.ID)
	if done.Status != importdom.StatusCompleted || done.Phase != importdom.PhaseDone || h.store.creds[imp.ID] != "" {
		t.Fatalf("import = %+v, credentials kept: %v", done, h.store.creds[imp.ID] != "")
	}
	wantProgress := importdom.Progress{IssuesTotal: 8, IssuesDone: 8, Comments: 2, Sprints: 1, Links: 3, Members: 2}
	if done.Progress != wantProgress {
		t.Errorf("progress = %+v, want %+v", done.Progress, wantProgress)
	}
	if len(h.store.tasks) != 7 {
		t.Fatalf("%d tasks, want 7 (OPS-7 was deleted)", len(h.store.tasks))
	}
	if got := h.store.counter[imp.ProjectID]; got != 8 {
		t.Errorf("task counter = %d, want 8", got)
	}

	anaMember := h.store.memberOf(imp.ProjectID, anaUser)
	boMember := h.store.memberOf(imp.ProjectID, boUser)
	if anaMember == uuid.Nil || boMember == uuid.Nil {
		t.Fatalf("Ana and Bo were not added to the project: %v", h.store.members[imp.ProjectID])
	}
	adminMember := h.store.memberOf(imp.ProjectID, h.admin)
	if len(h.store.members[imp.ProjectID]) != 3 {
		t.Errorf("members = %v; the app account must not match the admin by email", h.store.members[imp.ProjectID])
	}

	story := h.taskByNumber(t, 2)
	if story.Title != "Issue OPS-2" || h.typeName(story.TaskTypeID) != "Story" || h.statusName(story.StatusID) != "In Progress" {
		t.Errorf("story = %+v", story)
	}
	if story.Importance != importanceHigh || *story.StoryPoints != 3 || !slices.Equal(story.Tags, []string{"infra", "q1"}) {
		t.Errorf("story importance/points/tags = %d %v %v", story.Importance, *story.StoryPoints, story.Tags)
	}
	if story.DueDate.Format(time.DateOnly) != "2025-02-01" || story.StartDate.Format(time.DateOnly) != "2025-01-10" {
		t.Errorf("story dates = %v %v", story.DueDate, story.StartDate)
	}
	if !story.CreatedAt.Equal(time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC)) || !story.UpdatedAt.Equal(time.Date(2025, 1, 3, 3, 4, 5, 0, time.UTC)) {
		t.Errorf("story times = %v %v", story.CreatedAt, story.UpdatedAt)
	}
	if !slices.Equal(story.AssigneeIDs, []uuid.UUID{anaMember}) || story.ReporterID == nil || *story.ReporterID != boMember {
		t.Errorf("story people = %v %v", story.AssigneeIDs, story.ReporterID)
	}
	epic := h.taskByNumber(t, 1)
	if story.ParentTaskID == nil || *story.ParentTaskID != epic.ID || h.typeName(epic.TaskTypeID) != "Epic" {
		t.Errorf("story parent = %v, epic = %+v", story.ParentTaskID, epic)
	}
	desc := string(story.Description)
	task3 := h.taskByNumber(t, 3)
	for _, want := range []string{
		`"text":"Ask @Cy and "`, // Cy has no Paca user
		`{"props":{"id":"` + anaUser.String() + `","name":"Ana Pop"},"type":"teamMention"}`, // a mention is a user id
		`{"props":{"id":"` + task3.ID.String() + `","title":"OPS-3"},"type":"taskReference"}`,
	} {
		if !strings.Contains(desc, want) {
			t.Errorf("description lacks %s:\n%s", want, desc)
		}
	}

	var sprint *sprintdom.Sprint
	for _, s := range h.store.sprints {
		sprint = s
	}
	if len(h.store.sprints) != 1 || sprint.Name != "Sprint 2" || sprint.Status != sprintdom.SprintStatusActive || *sprint.Goal != "Ship it" ||
		story.SprintID == nil || *story.SprintID != sprint.ID || task3.SprintID == nil || *task3.SprintID != sprint.ID {
		t.Errorf("sprints = %+v; story in %v, OPS-3 in %v", h.store.sprints, story.SprintID, task3.SprintID)
	}

	sub := h.taskByNumber(t, 4)
	if sub.ParentTaskID == nil || *sub.ParentTaskID != task3.ID || h.typeName(sub.TaskTypeID) != "Subtask" || len(sub.AssigneeIDs) != 0 || sub.ReporterID != nil {
		t.Errorf("subtask = %+v (Cy and the app account have no Paca user)", sub)
	}
	if h.taskByNumber(t, 5).ParentTaskID != nil || h.taskByNumber(t, 6).ParentTaskID != nil {
		t.Error("an epic got a parent")
	}
	spike := h.taskByNumber(t, 8)
	if spike.Title != "OPS-8" || h.typeName(spike.TaskTypeID) != "Spike" || h.statusName(spike.StatusID) != "In Review" {
		t.Errorf("spike = %+v", spike)
	}
	for _, s := range h.store.statuses {
		if s.Name == "In Review" && s.Category != taskdom.StatusCategoryInProgress {
			t.Errorf("In Review category = %s", s.Category)
		}
	}
	var statusNames []string
	for _, s := range h.store.statuses {
		statusNames = append(statusNames, s.Name)
	}
	if want := []string{"Refinement", "Backlog", "Todo", "In Progress", "Done", "In Review"}; !slices.Equal(statusNames, want) {
		t.Errorf("statuses = %v, want %v: To Do is the existing Todo", statusNames, want)
	}

	var links []string
	for _, l := range h.store.links {
		links = append(links, fmt.Sprintf("%d %s %d", h.taskOf(l.SourceTaskID), l.Type, h.taskOf(l.TargetTaskID)))
	}
	slices.Sort(links)
	if want := []string{"2 blocks 3", "2 relates_to 8", "4 blocks 2"}; !slices.Equal(links, want) {
		t.Errorf("links = %v, want %v", links, want)
	}

	if len(h.store.comments) != 2 {
		t.Fatalf("comments = %+v", h.store.comments)
	}
	first, second := h.store.comments[0], h.store.comments[1]
	if first.TaskID != task3.ID || *first.ActorID != anaMember || !first.CreatedAt.Equal(time.Date(2025, 1, 5, 10, 0, 0, 0, time.UTC)) {
		t.Errorf("first comment = %+v", first)
	}
	if *second.ActorID != adminMember || !strings.HasPrefix(string(second.Content), `[{"content":[{"styles":{"bold":true},"text":"Cy Twombly wrote:","type":"text"}],"type":"paragraph"}`) {
		t.Errorf("second comment = %+v %s", second, second.Content)
	}

	notes := map[string]int{}
	for _, n := range done.Report.Notes {
		notes[string(n.Code)+"/"+n.Detail] = n.Count
	}
	for key, want := range map[string]int{
		"issue_unavailable/":           1,
		"restricted_comment/":          1,
		"attachments_skipped/":         2,
		"link_outside_project/Relates": 1,
		"link_type_mapped/Cloners":     1,
		"parent_outside_project/":      1,
		"epic_parent_dropped/":         1,
		"content_unresolved/mention":   1,
		"earlier_sprints/":             1,
		"story_points_rounded/":        1,
	} {
		if notes[key] != want {
			t.Errorf("note %s = %d, want %d (all: %v)", key, notes[key], want, notes)
		}
	}
	var unmatched []string
	for _, p := range done.Report.UnmatchedPeople {
		unmatched = append(unmatched, p.Name)
	}
	slices.Sort(unmatched)
	if want := []string{"Automation for Jira", "Cy Twombly"}; !slices.Equal(unmatched, want) {
		t.Errorf("unmatched = %v, want %v", unmatched, want)
	}

	// A redelivered message does nothing.
	if err := h.svc.Execute(context.Background(), imp.ID); err != nil || len(h.store.tasks) != 7 {
		t.Errorf("second Execute = %v, %d tasks", err, len(h.store.tasks))
	}
}

func (h *harness) taskOf(id uuid.UUID) int64 {
	return h.store.tasks[id].TaskNumber
}

// bigProject is a Jira project of n plain tasks with one comment each.
func (h *harness) bigProject(n int) {
	h.opsProject()
	h.jira.issues, h.jira.gone = nil, map[string]bool{}
	for i := 1; i <= n; i++ {
		id := fmt.Sprint(1000 + i)
		h.jira.issues = append(h.jira.issues, issue(id, fmt.Sprintf("OPS-%d", i), "3", "10", func(f *atlassian.IssueFields, _ map[string]json.RawMessage) {
			f.Comment = &atlassian.CommentPage{Total: 1, Comments: []atlassian.Comment{{ID: "c" + id, Author: &ana, Body: doc(para(text("hi")))}}}
		}))
	}
	h.jira.pageSize = 40
}

func TestImportJira_ResumesAfterFailure(t *testing.T) {
	for name, setup := range map[string]func(h *harness){
		"Jira fails":     func(h *harness) { h.jira.failFetch = 2 },
		"database fails": func(h *harness) { h.store.failBatch = 3 },
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness()
			h.bigProject(250)
			setup(h)
			imp := h.start(t, importdom.Options{})
			if err := h.svc.Execute(context.Background(), imp.ID); err == nil {
				t.Fatal("Execute succeeded, want a failure")
			}
			failed := h.mustGet(t, imp.ID)
			if failed.Status != importdom.StatusFailed || failed.ErrorMessage == nil || h.store.creds[imp.ID] == "" {
				t.Fatalf("import = %+v", failed)
			}
			before := len(h.store.tasks)
			if before == 0 || before >= 250 {
				t.Fatalf("%d tasks written before the failure", before)
			}
			if name == "Jira fails" && *failed.ErrorMessage != messageUnavailable {
				t.Errorf("message = %q", *failed.ErrorMessage)
			}

			retried, err := h.svc.Retry(context.Background(), imp.ProjectID, imp.ID)
			if err != nil || retried.Status != importdom.StatusPending || retried.ErrorMessage != nil {
				t.Fatalf("Retry = %+v, %v", retried, err)
			}
			if err := h.svc.Execute(context.Background(), imp.ID); err != nil {
				t.Fatalf("Execute after retry: %v", err)
			}
			done := h.mustGet(t, imp.ID)
			if done.Status != importdom.StatusCompleted || done.Progress.IssuesDone != 250 || done.Progress.Comments != 250 {
				t.Fatalf("import = %+v", done)
			}
			if len(h.store.tasks) != 250 || len(h.store.comments) != 250 {
				t.Errorf("%d tasks and %d comments, want 250 each", len(h.store.tasks), len(h.store.comments))
			}
			if n := len(h.store.members[imp.ProjectID]); n != 1 {
				t.Errorf("%d members; Ana has no Paca user here", n)
			}
		})
	}
}

func TestExecute_UnreadableCredentials(t *testing.T) {
	h := newHarness()
	h.opsProject()
	imp := h.start(t, importdom.Options{})
	h.store.creds[imp.ID] = "sealed with another key"
	if err := h.svc.Execute(context.Background(), imp.ID); err == nil {
		t.Fatal("Execute succeeded")
	}
	if got := h.mustGet(t, imp.ID); got.Status != importdom.StatusFailed || *got.ErrorMessage != messageCredentials {
		t.Errorf("import = %+v", got)
	}
}

func TestRetry_OnlyFailed(t *testing.T) {
	h := newHarness()
	h.opsProject()
	imp := h.start(t, importdom.Options{})
	_, err := h.svc.Retry(context.Background(), imp.ProjectID, imp.ID)
	if apiCode(err) != apierr.CodeProjectImportNotRetryable {
		t.Errorf("retrying a pending import: %v", err)
	}
	if _, err := h.svc.Retry(context.Background(), uuid.New(), imp.ID); apiCode(err) != apierr.CodeProjectImportNotFound {
		t.Errorf("retrying through another project: %v", err)
	}
}

func TestExecute_ReleasesOnShutdown(t *testing.T) {
	h := newHarness()
	h.bigProject(5)
	imp := h.start(t, importdom.Options{})
	h.jira.hang = true
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(20 * time.Millisecond)
		cancel()
	}()
	if err := h.svc.Execute(ctx, imp.ID); !errors.Is(err, context.Canceled) {
		t.Fatalf("Execute = %v", err)
	}
	if got := h.mustGet(t, imp.ID); got.Status != importdom.StatusPending || got.ErrorMessage != nil {
		t.Errorf("import = %+v, want it pending again", got)
	}
}

func TestExecute_StopsWhenNoLongerItsOwn(t *testing.T) {
	h := newHarness()
	h.bigProject(5)
	imp := h.start(t, importdom.Options{})
	h.jira.hang = true
	h.svc.heartbeatEvery = time.Millisecond
	h.store.onTouch = func(id uuid.UUID) (bool, error) {
		// The stale sweep queued it again meanwhile.
		h.store.setStatus(id, []importdom.Status{importdom.StatusProcessing}, importdom.StatusPending)
		return false, nil
	}
	if err := h.svc.Execute(context.Background(), imp.ID); !errors.Is(err, errLostClaim) {
		t.Fatalf("Execute = %v", err)
	}
	if got := h.mustGet(t, imp.ID); got.Status != importdom.StatusPending || got.ErrorMessage != nil {
		t.Errorf("import = %+v; it belongs to someone else and must be left alone", got)
	}
}

func TestRequeueStale(t *testing.T) {
	h := newHarness()
	h.opsProject()
	imp := h.start(t, importdom.Options{})
	h.pub.queued = nil
	if n, err := h.svc.RequeueStale(context.Background()); n != 0 || err != nil {
		t.Fatalf("fresh import requeued: %d, %v", n, err)
	}
	h.svc.now = func() time.Time { return time.Now().Add(importdom.StaleAfter + time.Minute) }
	if n, err := h.svc.RequeueStale(context.Background()); n != 1 || err != nil || len(h.pub.queued) != 1 || !strings.HasSuffix(h.pub.queued[0], imp.ID.String()) {
		t.Fatalf("RequeueStale = %d, %v; queued %v", n, err, h.pub.queued)
	}
}

func apiCode(err error) apierr.Code {
	var e *apierr.Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

func TestStartJira_Errors(t *testing.T) {
	ghost := uuid.New()
	for name, tc := range map[string]struct {
		in   func(*importdom.StartJiraInput)
		want apierr.Code
		err  error
	}{
		"wrong token":     {in: func(in *importdom.StartJiraInput) { in.Connection.Token = "nope" }, want: apierr.CodeImportSourceUnauthorized},
		"unknown project": {in: func(in *importdom.StartJiraInput) { in.ProjectKey = "HR" }, want: apierr.CodeImportSourceNotFound},
		"not a key":       {in: func(in *importdom.StartJiraInput) { in.ProjectKey = `OPS" OR x` }, want: apierr.CodeImportSourceNotFound},
		"other site":      {in: func(in *importdom.StartJiraInput) { in.Connection.Site = "jira.acme.com" }, want: apierr.CodeImportSourceInvalid},
		"no token":        {in: func(in *importdom.StartJiraInput) { in.Connection.Token = "" }, want: apierr.CodeImportSourceInvalid},
		"unknown user": {in: func(in *importdom.StartJiraInput) {
			// Checked before Jira is asked, so the wrong token is not what is reported.
			in.Connection.Token = "nope"
			in.Options.People = map[string]uuid.UUID{"acc-x": ghost}
		}, want: apierr.CodeBadRequest},
		"prefix taken":      {in: func(in *importdom.StartJiraInput) { in.TaskIDPrefix = "TAKEN" }, err: projectdom.ErrPrefixTaken},
		"no encryption key": {want: apierr.CodeProjectImportUnavailable},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness()
			h.opsProject()
			_, _ = h.store.createProject(context.Background(), projectdom.CreateProjectInput{Name: "x", TaskIDPrefix: "TAKEN", CreatedBy: &h.admin})
			projects := len(h.store.projects)
			if name == "no encryption key" {
				h.svc.enc = nil
			}
			in := importdom.StartJiraInput{Connection: h.conn(), ProjectKey: "OPS", RequestedBy: h.admin}
			if tc.in != nil {
				tc.in(&in)
			}
			_, err := h.svc.StartJira(context.Background(), in)
			if tc.err != nil {
				if !errors.Is(err, tc.err) {
					t.Errorf("err = %v, want %v", err, tc.err)
				}
			} else if apiCode(err) != tc.want {
				t.Errorf("err = %v, want %s", err, tc.want)
			}
			if len(h.store.projects) != projects || len(h.store.imports) != 0 || len(h.pub.queued) != 0 {
				t.Errorf("a refused import left a project, import or message behind")
			}
		})
	}
}

func TestStartJira_QueueFailure(t *testing.T) {
	h := newHarness()
	h.opsProject()
	h.pub.fail = true
	imp := h.start(t, importdom.Options{})
	if imp.Status != importdom.StatusFailed || imp.ErrorMessage == nil || *imp.ErrorMessage != messageQueueFailed {
		t.Fatalf("import = %+v, want it failed so it can be retried", imp)
	}
	h.pub.fail = false
	if retried, err := h.svc.Retry(context.Background(), imp.ProjectID, imp.ID); err != nil || retried.Status != importdom.StatusPending || len(h.pub.queued) != 1 {
		t.Errorf("Retry = %+v, %v", retried, err)
	}
}

func TestPreviewJira(t *testing.T) {
	h := newHarness()
	h.opsProject()
	h.jira.project.Key = "MY_OPS_TEAM_X"
	p, err := h.svc.PreviewJira(context.Background(), h.conn(), "my_ops_team_x")
	if err != nil {
		t.Fatal(err)
	}
	if p.Site != "acme.atlassian.net" || p.Name != "Operations" || p.SuggestedPrefix != "MYOPSTEAMX" ||
		!slices.Equal(p.IssueTypes, []string{"Epic", "Story", "Task", "Subtask", "Spike"}) ||
		!slices.Equal(p.Statuses, []string{"To Do", "In Progress", "In Review", "Done"}) {
		t.Errorf("preview = %+v", p)
	}
	if len(h.store.projects) != 0 {
		t.Error("a preview created a project")
	}
}

func TestPreviewJira_People(t *testing.T) {
	h := newHarness()
	h.opsProject()
	anaUser := h.store.addUser("Ana", "ana@example.com")
	h.jira.people = []atlassian.User{ana, bo, bot, {AccountID: "acc-x", EmailAddress: "x@example.com"}}
	p, err := h.svc.PreviewJira(context.Background(), h.conn(), "OPS")
	if err != nil {
		t.Fatal(err)
	}
	if p.PeopleUnavailable || p.PeopleTruncated || len(p.People) != 3 {
		t.Fatalf("people = %+v (the app account is left out)", p)
	}
	if got := p.People[0]; got.Name != "Ana Pop" || got.Email != "ANA@example.com" || got.UserID == nil || *got.UserID != anaUser || got.UserName != "Ana" {
		t.Errorf("Ana = %+v; she is matched by email, whatever its case", got)
	}
	if got := p.People[1]; got.Name != "Bo Li" || got.Email != "" || got.UserID != nil {
		t.Errorf("Bo = %+v", got)
	}
	if got := p.People[2]; got.Name != "acc-x" || got.UserID != nil {
		t.Errorf("a person with no name or user = %+v", got)
	}

	// Jira may refuse to list people to an account without Browse users.
	h.jira.peopleErr = atlassian.ErrForbidden
	if p, err = h.svc.PreviewJira(context.Background(), h.conn(), "OPS"); err != nil || !p.PeopleUnavailable || len(p.People) != 0 {
		t.Errorf("preview without people = %+v, %v", p, err)
	}
	h.jira.peopleErr = atlassian.ErrUnavailable
	if _, err = h.svc.PreviewJira(context.Background(), h.conn(), "OPS"); apiCode(err) != apierr.CodeImportSourceUnavailable {
		t.Errorf("preview when Jira fails = %v", err)
	}
}

func TestGetAndList(t *testing.T) {
	h := newHarness()
	h.opsProject()
	imp := h.start(t, importdom.Options{})
	if got, err := h.svc.Get(context.Background(), imp.ProjectID, imp.ID); err != nil || got.ID != imp.ID {
		t.Errorf("Get = %v, %v", got, err)
	}
	if _, err := h.svc.Get(context.Background(), uuid.New(), imp.ID); apiCode(err) != apierr.CodeProjectImportNotFound {
		t.Errorf("Get through another project: %v", err)
	}
	if list, err := h.svc.List(context.Background(), imp.ProjectID); err != nil || len(list) != 1 {
		t.Errorf("List = %v, %v", list, err)
	}
}
