package importsvc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	importdom "github.com/Paca-AI/api/internal/domain/importer"
	projectdom "github.com/Paca-AI/api/internal/domain/project"
	sprintdom "github.com/Paca-AI/api/internal/domain/sprint"
	taskdom "github.com/Paca-AI/api/internal/domain/task"
	userdom "github.com/Paca-AI/api/internal/domain/user"
	"github.com/Paca-AI/api/internal/platform/atlassian"
	"github.com/Paca-AI/api/internal/platform/secret"
)

// fakeStore is an in-memory importdom.Repository and the project, member,
// user and schema stores around it.
type fakeStore struct {
	mu sync.Mutex

	imports map[uuid.UUID]*importdom.ProjectImport
	creds   map[uuid.UUID]string
	items   map[uuid.UUID]map[importdom.ItemKind]map[string]importdom.Item

	projects map[uuid.UUID]*projectdom.Project
	statuses []*taskdom.TaskStatus
	types    []*taskdom.TaskType
	fields   []*taskdom.CustomFieldDefinition
	tasks    map[uuid.UUID]*taskdom.Task
	comments []importdom.Comment
	sprints  map[uuid.UUID]*sprintdom.Sprint
	links    map[string]importdom.Link
	counter  map[uuid.UUID]int64
	members  map[uuid.UUID]map[uuid.UUID]uuid.UUID // project -> user -> member
	users    map[uuid.UUID]*userdom.User
	agents   map[uuid.UUID]bool

	batches     int
	forgotten   int
	attachments map[uuid.UUID]importdom.Attachment
	// failBatch makes WriteBatch fail on the batch with this number (from 1).
	failBatch int
	// onTouch overrides Touch.
	onTouch func(id uuid.UUID) (bool, error)
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		imports:  map[uuid.UUID]*importdom.ProjectImport{},
		creds:    map[uuid.UUID]string{},
		items:    map[uuid.UUID]map[importdom.ItemKind]map[string]importdom.Item{},
		projects: map[uuid.UUID]*projectdom.Project{},
		tasks:    map[uuid.UUID]*taskdom.Task{},
		sprints:  map[uuid.UUID]*sprintdom.Sprint{},
		links:    map[string]importdom.Link{},
		counter:  map[uuid.UUID]int64{},
		members:  map[uuid.UUID]map[uuid.UUID]uuid.UUID{},
		users:    map[uuid.UUID]*userdom.User{},
		agents:   map[uuid.UUID]bool{},

		attachments: map[uuid.UUID]importdom.Attachment{},
	}
}

func clone[T any](v *T) *T {
	c := *v
	return &c
}

// --- importdom.Repository ---

func (f *fakeStore) Create(_ context.Context, imp *importdom.ProjectImport, creds string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.imports[imp.ID] = clone(imp)
	f.creds[imp.ID] = creds
	return nil
}

func (f *fakeStore) FindByID(_ context.Context, id uuid.UUID) (*importdom.ProjectImport, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	imp, ok := f.imports[id]
	if !ok {
		return nil, importdom.ErrNotFound
	}
	return roundTrip(imp), nil
}

// roundTrip copies an import the way storing it does, so a test cannot
// share state with the store by accident.
func roundTrip(imp *importdom.ProjectImport) *importdom.ProjectImport {
	c := clone(imp)
	raw, _ := json.Marshal(imp.Report)
	c.Report = importdom.Report{}
	_ = json.Unmarshal(raw, &c.Report)
	return c
}

func (f *fakeStore) ListByProject(_ context.Context, projectID uuid.UUID) ([]*importdom.ProjectImport, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []*importdom.ProjectImport
	for _, imp := range f.imports {
		if imp.ProjectID == projectID {
			out = append(out, roundTrip(imp))
		}
	}
	return out, nil
}

func (f *fakeStore) setStatus(id uuid.UUID, from []importdom.Status, to importdom.Status) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	imp, ok := f.imports[id]
	if !ok || !slices.Contains(from, imp.Status) {
		return false
	}
	imp.Status = to
	imp.UpdatedAt = time.Now()
	return true
}

func (f *fakeStore) Claim(_ context.Context, id uuid.UUID) (bool, error) {
	return f.setStatus(id, []importdom.Status{importdom.StatusPending}, importdom.StatusProcessing), nil
}

func (f *fakeStore) Touch(_ context.Context, id uuid.UUID) (bool, error) {
	if f.onTouch != nil {
		return f.onTouch(id)
	}
	return f.setStatus(id, []importdom.Status{importdom.StatusProcessing}, importdom.StatusProcessing), nil
}

func (f *fakeStore) Release(_ context.Context, id uuid.UUID) error {
	f.setStatus(id, []importdom.Status{importdom.StatusProcessing}, importdom.StatusPending)
	return nil
}

func (f *fakeStore) Retry(_ context.Context, id uuid.UUID) (bool, error) {
	f.mu.Lock()
	hasCreds := f.creds[id] != ""
	f.mu.Unlock()
	if !hasCreds {
		return false, nil
	}
	ok := f.setStatus(id, []importdom.Status{importdom.StatusFailed}, importdom.StatusPending)
	if ok {
		f.mu.Lock()
		f.imports[id].ErrorMessage = nil
		f.mu.Unlock()
	}
	return ok, nil
}

func (f *fakeStore) Credentials(_ context.Context, id uuid.UUID) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.imports[id]; !ok {
		return "", importdom.ErrNotFound
	}
	return f.creds[id], nil
}

func (f *fakeStore) SaveProgress(_ context.Context, id uuid.UUID, phase importdom.Phase, p importdom.Progress, r importdom.Report) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	imp := f.imports[id]
	imp.Phase, imp.Progress, imp.Report = phase, p, r
	return nil
}

func (f *fakeStore) MarkCompleted(ctx context.Context, id uuid.UUID, p importdom.Progress, r importdom.Report) error {
	_ = f.SaveProgress(ctx, id, importdom.PhaseDone, p, r)
	f.mu.Lock()
	defer f.mu.Unlock()
	now := time.Now()
	f.imports[id].Status, f.imports[id].CompletedAt = importdom.StatusCompleted, &now
	f.creds[id] = ""
	return nil
}

func (f *fakeStore) MarkFailed(_ context.Context, id uuid.UUID, msg string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if imp, ok := f.imports[id]; ok && imp.Status != importdom.StatusCompleted {
		imp.Status, imp.ErrorMessage = importdom.StatusFailed, &msg
	}
	return nil
}

func (f *fakeStore) RequeueStale(_ context.Context, notAfter time.Time) ([]uuid.UUID, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []uuid.UUID
	for id, imp := range f.imports {
		if imp.Status.Active() && imp.UpdatedAt.Before(notAfter) {
			imp.Status = importdom.StatusPending
			out = append(out, id)
		}
	}
	return out, nil
}

func (f *fakeStore) Items(_ context.Context, importID uuid.UUID, kind importdom.ItemKind) (map[string]importdom.Item, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return maps.Clone(f.items[importID][kind]), nil
}

func (f *fakeStore) putItemsLocked(importID uuid.UUID, items []importdom.Item, overwrite bool) {
	if f.items[importID] == nil {
		f.items[importID] = map[importdom.ItemKind]map[string]importdom.Item{}
	}
	for _, it := range items {
		byKind := f.items[importID][it.Kind]
		if byKind == nil {
			byKind = map[string]importdom.Item{}
			f.items[importID][it.Kind] = byKind
		}
		if _, ok := byKind[it.SourceID]; ok && !overwrite {
			continue
		}
		byKind[it.SourceID] = it
	}
}

func (f *fakeStore) PutItems(_ context.Context, importID uuid.UUID, items []importdom.Item) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.putItemsLocked(importID, items, false)
	return nil
}

func (f *fakeStore) PendingIssues(_ context.Context, importID uuid.UUID, limit int) ([]importdom.Item, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []importdom.Item
	for _, it := range f.items[importID][importdom.ItemIssue] {
		if !it.Done {
			out = append(out, it)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Position < out[j].Position })
	return out[:min(limit, len(out))], nil
}

func (f *fakeStore) CountIssues(_ context.Context, importID uuid.UUID) (int, int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	total, done := 0, 0
	for _, it := range f.items[importID][importdom.ItemIssue] {
		total++
		if it.Done {
			done++
		}
	}
	return total, done, nil
}

func (f *fakeStore) CreateStatus(_ context.Context, importID uuid.UUID, s *taskdom.TaskStatus, item importdom.Item) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.statuses = append(f.statuses, clone(s))
	f.putItemsLocked(importID, []importdom.Item{item}, false)
	return nil
}

func (f *fakeStore) CreateType(_ context.Context, importID uuid.UUID, t *taskdom.TaskType, item importdom.Item) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.types = append(f.types, clone(t))
	f.putItemsLocked(importID, []importdom.Item{item}, false)
	return nil
}

func (f *fakeStore) WriteBatch(_ context.Context, importID, projectID uuid.UUID, b *importdom.Batch) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.batches++
	if f.batches == f.failBatch {
		return errors.New("database went away")
	}
	for _, s := range b.Sprints {
		if _, ok := f.sprints[s.ID]; !ok {
			c := clone(s)
			c.ProjectID = projectID
			f.sprints[s.ID] = c
		}
	}
	f.putItemsLocked(importID, b.SprintItems, true)
	for _, d := range b.Fields {
		c := clone(d)
		c.Options = slices.Clone(d.Options)
		f.fields = append(f.fields, c)
	}
	f.putItemsLocked(importID, b.FieldItems, true)
	for id, opts := range b.FieldOptions {
		for _, d := range f.fields {
			if d.ID == id {
				d.Options = append(d.Options, opts...)
			}
		}
	}
	for _, t := range b.Tasks {
		if _, ok := f.tasks[t.ID]; ok {
			continue
		}
		for _, other := range f.tasks {
			if other.ProjectID == projectID && other.TaskNumber == t.TaskNumber {
				return fmt.Errorf("duplicate task number %d", t.TaskNumber)
			}
		}
		f.tasks[t.ID] = clone(t)
	}
	f.comments = append(f.comments, b.Comments...)
	for _, a := range b.Attachments {
		if _, ok := f.tasks[a.TaskID]; !ok {
			return fmt.Errorf("attachment %s of an unknown task", a.FileName)
		}
		f.attachments[a.ID] = a
	}
	f.putItemsLocked(importID, b.Issues, true)
	imp := f.imports[importID]
	imp.Phase, imp.Progress, imp.Report = importdom.PhaseIssues, b.Progress, b.Report
	return nil
}

func (f *fakeStore) SetParents(_ context.Context, _ uuid.UUID, parents map[uuid.UUID]uuid.UUID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for child, parent := range parents {
		p := parent
		f.tasks[child].ParentTaskID = &p
	}
	return nil
}

func (f *fakeStore) WriteLinks(_ context.Context, links []importdom.Link) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, l := range links {
		f.links[l.SourceTaskID.String()+string(l.Type)+l.TargetTaskID.String()] = l
	}
	return nil
}

func (f *fakeStore) ReserveNumbers(_ context.Context, importID, projectID uuid.UUID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	last := f.counter[projectID]
	taken := map[int64]uuid.UUID{}
	for _, t := range f.tasks {
		if t.ProjectID == projectID {
			last, taken[t.TaskNumber] = max(last, t.TaskNumber), t.ID
		}
	}
	issues := f.items[importID][importdom.ItemIssue]
	for _, it := range issues {
		last = max(last, it.Position)
	}
	for _, id := range slices.Sorted(maps.Keys(issues)) {
		it := issues[id]
		if other, ok := taken[it.Position]; ok && !it.Done && other != *it.TargetID {
			last++
			it.Position = last
			issues[id] = it
		}
		taken[it.Position] = *it.TargetID
	}
	f.counter[projectID] = last
	return nil
}

func (f *fakeStore) Sprints(_ context.Context, importID uuid.UUID) (map[string]uuid.UUID, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := map[string]uuid.UUID{}
	for id, it := range f.items[importID][importdom.ItemSprint] {
		if _, ok := f.sprints[*it.TargetID]; ok {
			out[id] = *it.TargetID
		}
	}
	return out, nil
}

var editorRole = uuid.MustParse("00000000-0000-0000-0000-0000000000ed")

func (f *fakeStore) ProjectRoleID(_ context.Context, _ uuid.UUID, name string) (uuid.UUID, error) {
	if name != MemberRole {
		return uuid.Nil, fmt.Errorf("no role %q", name)
	}
	return editorRole, nil
}

// --- projects, members, users, schema ---

func (f *fakeStore) createProject(_ context.Context, in projectdom.CreateProjectInput) (*projectdom.Project, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, p := range f.projects {
		if p.TaskIDPrefix == in.TaskIDPrefix {
			return nil, projectdom.ErrPrefixTaken
		}
	}
	p := &projectdom.Project{ID: uuid.New(), Name: in.Name, Description: in.Description, TaskIDPrefix: in.TaskIDPrefix, CreatedBy: in.CreatedBy}
	f.projects[p.ID] = p
	f.members[p.ID] = map[uuid.UUID]uuid.UUID{*in.CreatedBy: uuid.New()}
	now := time.Now()
	for i, s := range []struct {
		name string
		cat  taskdom.StatusCategory
	}{{"Refinement", taskdom.StatusCategoryRefinement}, {"Backlog", taskdom.StatusCategoryBacklog}, {"Todo", taskdom.StatusCategoryTodo}, {"In Progress", taskdom.StatusCategoryInProgress}, {"Done", taskdom.StatusCategoryDone}} {
		f.statuses = append(f.statuses, &taskdom.TaskStatus{ID: uuid.New(), ProjectID: p.ID, Name: s.name, Position: i + 1, Category: s.cat, CreatedAt: now})
	}
	for _, t := range []string{"Task", "Bug", "Story", "Epic"} {
		f.types = append(f.types, &taskdom.TaskType{ID: uuid.New(), ProjectID: p.ID, Name: t, IsSystem: t == "Epic", IsDefault: t == "Task"})
	}
	return p, nil
}

type projectsFake struct{ *fakeStore }

func (p projectsFake) Create(ctx context.Context, in projectdom.CreateProjectInput) (*projectdom.Project, error) {
	return p.createProject(ctx, in)
}

func (p projectsFake) Delete(_ context.Context, id uuid.UUID) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.projects, id)
	return nil
}

func (f *fakeStore) AddMember(_ context.Context, projectID uuid.UUID, in projectdom.AddMemberInput) (*projectdom.ProjectMember, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.agents[in.UserID] {
		return nil, projectdom.ErrAgentNotInvitable
	}
	if _, ok := f.members[projectID][in.UserID]; ok {
		return nil, projectdom.ErrMemberAlreadyAdded
	}
	if !slices.Equal(in.RoleIDs, []uuid.UUID{editorRole}) {
		return nil, fmt.Errorf("unexpected roles %v", in.RoleIDs)
	}
	id := uuid.New()
	f.members[projectID][in.UserID] = id
	return &projectdom.ProjectMember{ID: id, ProjectID: projectID, AccountID: in.UserID, UserID: in.UserID}, nil
}

func (f *fakeStore) FindMember(_ context.Context, projectID, accountID uuid.UUID) (*projectdom.ProjectMember, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	id, ok := f.members[projectID][accountID]
	if !ok {
		return nil, projectdom.ErrMemberNotFound
	}
	return &projectdom.ProjectMember{ID: id, ProjectID: projectID, AccountID: accountID, UserID: accountID}, nil
}

func (f *fakeStore) memberOf(projectID, userID uuid.UUID) uuid.UUID {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.members[projectID][userID]
}

func (f *fakeStore) findUser(id uuid.UUID) (*userdom.User, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if u, ok := f.users[id]; ok {
		return u, nil
	}
	return nil, userdom.ErrNotFound
}

func (f *fakeStore) FindByEmail(_ context.Context, email string) (*userdom.User, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, u := range f.users {
		if u.Email != nil && strings.EqualFold(*u.Email, email) {
			return u, nil
		}
	}
	return nil, userdom.ErrNotFound
}

func (f *fakeStore) addUser(name, email string) uuid.UUID {
	f.mu.Lock()
	defer f.mu.Unlock()
	u := &userdom.User{ID: uuid.New(), Username: name, FullName: name}
	if email != "" {
		u.Email = &email
	}
	f.users[u.ID] = u
	return u.ID
}

func (f *fakeStore) ListTaskStatuses(_ context.Context, projectID uuid.UUID) ([]*taskdom.TaskStatus, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []*taskdom.TaskStatus
	for _, s := range f.statuses {
		if s.ProjectID == projectID {
			out = append(out, s)
		}
	}
	return out, nil
}

func (f *fakeStore) ListTaskTypes(_ context.Context, projectID uuid.UUID) ([]*taskdom.TaskType, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []*taskdom.TaskType
	for _, t := range f.types {
		if t.ProjectID == projectID {
			out = append(out, t)
		}
	}
	return out, nil
}

func (f *fakeStore) ListCustomFieldDefinitions(_ context.Context, projectID uuid.UUID) ([]*taskdom.CustomFieldDefinition, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []*taskdom.CustomFieldDefinition
	for _, d := range f.fields {
		if d.ProjectID == projectID {
			out = append(out, clone(d))
		}
	}
	return out, nil
}

// ForgetSchema counts how often the cached schema was cleared.
func (f *fakeStore) ForgetSchema(context.Context, uuid.UUID) { f.forgotten++ }

// userService splits the user lookups off the store, whose FindByID is the
// import's.
type userService struct{ *fakeStore }

func (u userService) FindByID(_ context.Context, id uuid.UUID) (*userdom.User, error) {
	return u.findUser(id)
}

// --- publisher ---

type fakePublisher struct {
	mu     sync.Mutex
	queued []string
	fail   bool
}

func (p *fakePublisher) Publish(context.Context, string, any) error { return nil }

func (p *fakePublisher) Append(_ context.Context, stream, eventType string, payload any) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.fail {
		return errors.New("valkey is down")
	}
	p.queued = append(p.queued, stream+" "+eventType+" "+payload.(map[string]string)["import_id"])
	return nil
}

// --- Jira ---

// fakeJira is an in-memory Jira project.
type fakeJira struct {
	mu       sync.Mutex
	email    string
	token    string
	project  atlassian.Project
	statuses []atlassian.IssueTypeStatuses
	prio     []atlassian.Priority
	fields   []atlassian.Field
	issues   []atlassian.Issue // in key order
	comments map[string][]atlassian.Comment
	users    map[string]atlassian.User
	// people are the assignable users; peopleErr fails listing them.
	people    []atlassian.User
	peopleErr error
	gone      map[string]bool // issues listed but deleted before they are read
	broken    map[string]bool // issues Jira keeps failing on
	userErr   error           // what looking a person up fails with
	pageSize  int
	fetches   int
	failFetch int // the Issues call (from 1) that fails
	// hang makes Issues wait until its context ends.
	hang bool
	// files are the attachments' contents by id; one not here is missing.
	files map[string]string
	// mediaIDs are the attachments' media ids, and mediaCalls counts the
	// lookups.
	mediaIDs   map[string]string
	mediaCalls int
}

func (j *fakeJira) dial(conn importdom.JiraConnection) (jiraSource, error) {
	if _, err := atlassian.NormalizeSite(conn.Site); err != nil {
		return nil, err
	}
	if conn.Email == "" || conn.Token == "" {
		return nil, atlassian.ErrMissingCredentials
	}
	return &jiraConn{j: j, ok: conn.Email == j.email && conn.Token == j.token}, nil
}

type jiraConn struct {
	j  *fakeJira
	ok bool
}

func (c *jiraConn) Connect(context.Context) (atlassian.User, error) {
	if !c.ok {
		return atlassian.User{}, &atlassian.Error{Status: 401}
	}
	return atlassian.User{AccountID: "importer"}, nil
}

func (c *jiraConn) Project(_ context.Context, key string) (atlassian.Project, error) {
	if key != c.j.project.Key {
		return atlassian.Project{}, &atlassian.Error{Status: 404}
	}
	return c.j.project, nil
}

func (c *jiraConn) ProjectStatuses(context.Context, string) ([]atlassian.IssueTypeStatuses, error) {
	return c.j.statuses, nil
}

func (c *jiraConn) Priorities(context.Context, string) ([]atlassian.Priority, error) {
	return c.j.prio, nil
}

func (c *jiraConn) Fields(context.Context) ([]atlassian.Field, error) { return c.j.fields, nil }

func (c *jiraConn) ProjectIssueIDs(_ context.Context, _ string, next string) (atlassian.IssueIDPage, error) {
	start := 0
	if next != "" {
		start, _ = strconv.Atoi(next)
	}
	size := max(c.j.pageSize, 1)
	end := min(start+size, len(c.j.issues))
	page := atlassian.IssueIDPage{}
	for _, iss := range c.j.issues[start:end] {
		page.Issues = append(page.Issues, atlassian.IssueRef{ID: iss.ID, Key: iss.Key})
	}
	if end < len(c.j.issues) {
		page.Next = strconv.Itoa(end)
	}
	return page, nil
}

func (c *jiraConn) Issues(ctx context.Context, ids []string) ([]atlassian.Issue, []atlassian.IssueError, error) {
	if c.j.hang {
		<-ctx.Done()
		return nil, nil, ctx.Err()
	}
	c.j.mu.Lock()
	c.j.fetches++
	n := c.j.fetches
	c.j.mu.Unlock()
	if n == c.j.failFetch {
		return nil, nil, &atlassian.Error{Status: 503}
	}
	if len(ids) > issuesPerBatch {
		return nil, nil, fmt.Errorf("asked for %d issues at once", len(ids))
	}
	// Like Jira, leave out the ones that are gone without an error.
	var (
		out    []atlassian.Issue
		failed []atlassian.IssueError
	)
	for _, id := range ids {
		if c.j.broken[id] {
			failed = append(failed, atlassian.IssueError{ID: id, Message: "too large"})
			continue
		}
		for _, iss := range c.j.issues {
			if iss.ID == id && !c.j.gone[id] {
				out = append(out, iss)
			}
		}
	}
	return out, failed, nil
}

func (c *jiraConn) Comments(_ context.Context, issueID string) ([]atlassian.Comment, error) {
	return c.j.comments[issueID], nil
}

func (c *jiraConn) User(_ context.Context, accountID string) (atlassian.User, error) {
	if c.j.userErr != nil {
		return atlassian.User{}, c.j.userErr
	}
	u, ok := c.j.users[accountID]
	if !ok {
		return atlassian.User{}, &atlassian.Error{Status: 404}
	}
	return u, nil
}

func (c *jiraConn) ProjectUsers(_ context.Context, key string) ([]atlassian.User, error) {
	if key != c.j.project.Key {
		return nil, atlassian.ErrNotFound
	}
	return c.j.people, c.j.peopleErr
}

func (c *jiraConn) AttachmentContent(_ context.Context, id string) (io.ReadCloser, error) {
	body, ok := c.j.files[id]
	if !ok {
		return nil, &atlassian.Error{Status: 404}
	}
	return io.NopCloser(strings.NewReader(body)), nil
}

func (c *jiraConn) AttachmentMediaID(_ context.Context, id string) (string, error) {
	c.j.mediaCalls++
	return c.j.mediaIDs[id], nil
}

// --- file storage ---

// fakeFiles is an in-memory object store.
type fakeFiles struct {
	objects map[string]string
	puts    int
	failPut int // the upload (from 1) that fails
}

func (f *fakeFiles) PutObjectStream(_ context.Context, bucket, key, _ string, body io.Reader) (int64, error) {
	f.puts++
	if f.puts == f.failPut {
		return 0, errors.New("storage is down")
	}
	b, err := io.ReadAll(body)
	if err != nil {
		return 0, err
	}
	f.objects[bucket+"/"+key] = string(b)
	return int64(len(b)), nil
}

func (f *fakeFiles) DeleteObject(_ context.Context, bucket, key string) error {
	delete(f.objects, bucket+"/"+key)
	return nil
}

// --- harness ---

type harness struct {
	store *fakeStore
	jira  *fakeJira
	pub   *fakePublisher
	svc   *Service
	admin uuid.UUID
}

func newHarness() *harness {
	store := newFakeStore()
	jira := &fakeJira{email: "ana@example.com", token: "tok", pageSize: 1000, comments: map[string][]atlassian.Comment{}, users: map[string]atlassian.User{}, gone: map[string]bool{}}
	pub := &fakePublisher{}
	key := make([]byte, 32)
	enc, err := secret.NewEncryptor(key)
	if err != nil {
		panic(err)
	}
	svc := New(store, projectsFake{store}, store, store, userService{store}, store, enc, pub,
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	svc.dial = jira.dial
	svc.WithSchemaCache(store)
	h := &harness{store: store, jira: jira, pub: pub, svc: svc}
	h.admin = store.addUser("Admin", "admin@example.com")
	return h
}

func (h *harness) conn() importdom.JiraConnection {
	return importdom.JiraConnection{Site: "acme", Email: "ana@example.com", Token: "tok"}
}
