package importsvc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	importdom "github.com/Paca-AI/api/internal/domain/importer"
	projectdom "github.com/Paca-AI/api/internal/domain/project"
	taskdom "github.com/Paca-AI/api/internal/domain/task"
	"github.com/Paca-AI/api/internal/pkg/adf"
	"github.com/Paca-AI/api/internal/platform/atlassian"
)

// heartbeatEvery is how often a running import records that it is alive,
// well inside importdom.StaleAfter.
const heartbeatEvery = time.Minute

// errLostClaim: the import stopped being this run's, because it was found
// stale and queued again, retried, or deleted.
var errLostClaim = errors.New("import: no longer processing this import")

// issuesPerBatch is how many issues one batch reads and writes: the most
// Jira returns at once with all their fields.
const issuesPerBatch = 100

// Execute runs a queued import, continuing from where it stopped if it ran
// before. A redelivered message for an import that is not pending does
// nothing. When ctx ends first, the import is released for the next worker;
// when it fails, it is recorded as failed and can be retried.
func (s *Service) Execute(ctx context.Context, id uuid.UUID) error {
	claimed, err := s.repo.Claim(ctx, id)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrClaim, err)
	}
	if !claimed {
		return nil
	}
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	var lost atomic.Bool
	go s.heartbeat(runCtx, id, func() { lost.Store(true); cancel() })

	err = s.execute(runCtx, id)
	if lost.Load() {
		// Someone else owns it now: leave the row to them.
		return errLostClaim
	}
	if err == nil {
		return nil
	}
	if ctx.Err() != nil {
		if rerr := s.repo.Release(context.WithoutCancel(ctx), id); rerr != nil {
			s.log.Error("project import: release failed", "import_id", id, "err", rerr)
		}
		return err
	}
	if ferr := s.repo.MarkFailed(context.WithoutCancel(ctx), id, failureMessage(err)); ferr != nil {
		s.log.Error("project import: mark failed", "import_id", id, "err", ferr)
	}
	return err
}

// heartbeat touches the import until ctx ends, and calls lost when the
// import is no longer processing.
func (s *Service) heartbeat(ctx context.Context, id uuid.UUID, lost func()) {
	t := time.NewTicker(s.heartbeatEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			ok, err := s.repo.Touch(ctx, id)
			if err != nil {
				if ctx.Err() == nil {
					s.log.Warn("project import: heartbeat failed", "import_id", id, "err", err)
				}
				continue
			}
			if !ok {
				s.log.Warn("project import: no longer processing, stopping", "import_id", id)
				lost()
				return
			}
		}
	}
}

func (s *Service) execute(ctx context.Context, id uuid.UUID) error {
	imp, err := s.repo.FindByID(ctx, id)
	if err != nil {
		return err
	}
	sealed, err := s.repo.Credentials(ctx, id)
	if err != nil {
		return err
	}
	if sealed == "" {
		return errors.New("import: the credentials are gone")
	}
	conn, err := s.openCredentials(sealed)
	if err != nil {
		return err
	}
	client, err := s.dial(conn)
	if err != nil {
		return err
	}
	if _, err := client.Connect(ctx); err != nil {
		return err
	}
	r := &run{
		s:          s,
		imp:        imp,
		jira:       client,
		site:       strings.ToLower(conn.Site),
		statuses:   map[string]uuid.UUID{},
		types:      map[string]typeTarget{},
		sprints:    map[string]uuid.UUID{},
		people:     map[string]person{},
		keys:       map[string]uuid.UUID{},
		progress:   imp.Progress,
		notes:      newNotes(imp.Report.Notes),
		unmatched:  imp.Report.UnmatchedPeople,
		memberRole: uuid.Nil,
	}
	return r.run(ctx)
}

// run is one execution of an import.
type run struct {
	s    *Service
	imp  *importdom.ProjectImport
	jira jiraSource
	site string

	fields     fieldIDs
	custom     customFields
	statuses   map[string]uuid.UUID  // Jira status id -> status
	types      map[string]typeTarget // Jira issue type id -> task type
	importance map[string]int        // Jira priority id -> importance
	keys       map[string]uuid.UUID  // Jira issue key -> task
	sprints    map[string]uuid.UUID  // Jira sprint id -> sprint
	people     map[string]person     // Jira account id -> who they are here
	requester  *uuid.UUID            // the member who started the import
	memberRole uuid.UUID

	progress importdom.Progress
	// copied is how many bytes of attachments the current batch copied.
	copied    int64
	notes     *notes
	unmatched []importdom.Person
	// err is the first error from a converter callback, which cannot return
	// one.
	err error
}

type typeTarget struct {
	id   uuid.UUID
	epic bool
}

// person is a Jira account as the import found it: the member and user it
// is, or neither.
type person struct {
	member *uuid.UUID
	user   *uuid.UUID
	name   string
}

// personData is what an ItemPerson keeps.
type personData struct {
	UserID *uuid.UUID `json:"user_id,omitempty"`
	Name   string     `json:"name"`
	// Added: the import added them to the project.
	Added bool `json:"added,omitempty"`
}

func (r *run) run(ctx context.Context) error {
	switch r.imp.Phase {
	case importdom.PhaseSchema, importdom.PhaseListing, importdom.PhaseIssues:
		if err := r.loadPeople(ctx); err != nil {
			return err
		}
		if err := r.loadSchema(ctx); err != nil {
			return err
		}
		if err := r.list(ctx); err != nil {
			return err
		}
		if err := r.importIssues(ctx); err != nil {
			return err
		}
		fallthrough
	case importdom.PhaseRelations:
		if err := r.relations(ctx); err != nil {
			return err
		}
	case importdom.PhaseDone:
		// Only the completion was left.
	}
	return r.s.repo.MarkCompleted(ctx, r.imp.ID, r.progress, r.report())
}

func (r *run) report() importdom.Report {
	return importdom.Report{Notes: r.notes.list(), UnmatchedPeople: r.unmatched}
}

// loadPeople reads the people earlier runs found, and who started the import.
// People are recorded one by one, but the report only with each batch, so a
// run that failed in between left the report without them.
func (r *run) loadPeople(ctx context.Context) error {
	items, err := r.s.repo.Items(ctx, r.imp.ID, importdom.ItemPerson)
	if err != nil {
		return err
	}
	r.progress.Members = 0
	var missing []importdom.Person
	for id, it := range items {
		var d personData
		if len(it.Data) > 0 {
			if err := json.Unmarshal(it.Data, &d); err != nil {
				return fmt.Errorf("import: person %s: %w", id, err)
			}
		}
		r.people[id] = person{member: it.TargetID, user: d.UserID, name: d.Name}
		if d.Added {
			r.progress.Members++
		}
		if it.TargetID == nil && !slices.ContainsFunc(r.unmatched, func(p importdom.Person) bool { return p.AccountID == id }) {
			missing = append(missing, importdom.Person{AccountID: id, Name: d.Name})
		}
	}
	slices.SortFunc(missing, func(a, b importdom.Person) int { return strings.Compare(a.Name, b.Name) })
	r.unmatched = append(r.unmatched, missing...)
	if r.imp.RequestedBy != nil {
		m, err := r.s.finder.FindMember(ctx, r.imp.ProjectID, *r.imp.RequestedBy)
		switch {
		case err == nil:
			r.requester = &m.ID
		case !errors.Is(err, projectdom.ErrMemberNotFound):
			return err
		}
	}
	return nil
}

// loadSchema maps Jira's statuses, issue types and priorities, creating the
// statuses and types the project does not have yet.
func (r *run) loadSchema(ctx context.Context) error {
	key := r.imp.SourceKey
	project, err := r.jira.Project(ctx, key)
	if err != nil {
		return err
	}
	jiraStatuses, err := r.jira.ProjectStatuses(ctx, key)
	if err != nil {
		return err
	}
	priorities, err := r.jira.Priorities(ctx, project.ID)
	if err != nil {
		return err
	}
	fields, err := r.jira.Fields(ctx)
	if err != nil {
		return err
	}
	r.fields = findFields(fields)
	r.importance = importanceByPriority(priorities)
	if err := r.mapStatuses(ctx, jiraStatuses); err != nil {
		return err
	}
	if err := r.mapTypes(ctx, project.IssueTypes); err != nil {
		return err
	}
	r.s.schemaChanged(ctx, r.imp.ProjectID)
	return r.loadFields(ctx, fields)
}

func (r *run) mapStatuses(ctx context.Context, jira []atlassian.IssueTypeStatuses) error {
	existing, err := r.s.schema.ListTaskStatuses(ctx, r.imp.ProjectID)
	if err != nil {
		return err
	}
	mapped, err := r.s.repo.Items(ctx, r.imp.ID, importdom.ItemStatus)
	if err != nil {
		return err
	}
	byName := map[string]uuid.UUID{}
	position := 0
	for _, st := range existing {
		byName[normalName(st.Name)] = st.ID
		position = max(position, st.Position)
	}
	var matched []importdom.Item
	for _, it := range jira {
		for _, st := range it.Statuses {
			if _, done := r.statuses[st.ID]; done {
				continue
			}
			if item, ok := mapped[st.ID]; ok && item.TargetID != nil {
				r.statuses[st.ID] = *item.TargetID
				continue
			}
			if id, ok := byName[normalName(st.Name)]; ok {
				r.statuses[st.ID] = id
				matched = append(matched, importdom.Item{Kind: importdom.ItemStatus, SourceID: st.ID, TargetID: &id, SourceKey: st.Name, Done: true})
				continue
			}
			position++
			now := r.s.now()
			category := statusCategory(st)
			color := categoryColor(category)
			status := &taskdom.TaskStatus{
				ID: uuid.New(), ProjectID: r.imp.ProjectID, Name: strings.TrimSpace(st.Name), Color: &color,
				Position: position, Category: category, CreatedAt: now, UpdatedAt: now,
			}
			if err := r.s.repo.CreateStatus(ctx, r.imp.ID, status, importdom.Item{
				Kind: importdom.ItemStatus, SourceID: st.ID, TargetID: &status.ID, SourceKey: st.Name, Done: true,
			}); err != nil {
				return err
			}
			r.statuses[st.ID] = status.ID
			byName[normalName(st.Name)] = status.ID
		}
	}
	return r.s.repo.PutItems(ctx, r.imp.ID, matched)
}

func (r *run) mapTypes(ctx context.Context, jira []atlassian.IssueType) error {
	existing, err := r.s.schema.ListTaskTypes(ctx, r.imp.ProjectID)
	if err != nil {
		return err
	}
	mapped, err := r.s.repo.Items(ctx, r.imp.ID, importdom.ItemType)
	if err != nil {
		return err
	}
	type known struct {
		id     uuid.UUID
		system bool
	}
	byName := map[string]known{}
	var epic *known
	for _, t := range existing {
		k := known{t.ID, t.IsSystem}
		byName[normalName(t.Name)] = k
		if t.IsSystem && normalName(t.Name) == "epic" {
			epic = &k
		}
	}
	var matched []importdom.Item
	for _, it := range jira {
		isEpic := it.HierarchyLevel == 1
		if item, ok := mapped[it.ID]; ok && item.TargetID != nil {
			r.types[it.ID] = typeTarget{*item.TargetID, isEpic && epic != nil && *item.TargetID == epic.id}
			continue
		}
		var target *known
		switch {
		case isEpic && epic != nil:
			target = epic
		default:
			if k, ok := byName[normalName(it.Name)]; ok && !k.system {
				target = &k
			}
		}
		if target != nil {
			id := target.id
			r.types[it.ID] = typeTarget{id, epic != nil && id == epic.id}
			matched = append(matched, importdom.Item{Kind: importdom.ItemType, SourceID: it.ID, TargetID: &id, SourceKey: it.Name, Done: true})
			continue
		}
		now := r.s.now()
		tt := &taskdom.TaskType{
			ID: uuid.New(), ProjectID: r.imp.ProjectID, Name: strings.TrimSpace(it.Name), CreatedAt: now, UpdatedAt: now,
		}
		if err := r.s.repo.CreateType(ctx, r.imp.ID, tt, importdom.Item{
			Kind: importdom.ItemType, SourceID: it.ID, TargetID: &tt.ID, SourceKey: it.Name, Done: true,
		}); err != nil {
			return err
		}
		r.types[it.ID] = typeTarget{id: tt.ID}
		byName[normalName(it.Name)] = known{id: tt.ID}
	}
	return r.s.repo.PutItems(ctx, r.imp.ID, matched)
}

// list records every issue of the project, giving each its task id ahead of
// time so that references between issues resolve in any order. Running it
// again only adds issues created since.
func (r *run) list(ctx context.Context) error {
	issues, err := r.s.repo.Items(ctx, r.imp.ID, importdom.ItemIssue)
	if err != nil {
		return err
	}
	if issues == nil {
		issues = map[string]importdom.Item{}
	}
	for next := ""; ; {
		page, err := r.jira.ProjectIssueIDs(ctx, r.imp.SourceKey, next)
		if err != nil {
			return err
		}
		var added []importdom.Item
		for _, ref := range page.Issues {
			if _, ok := issues[ref.ID]; ok {
				continue
			}
			id := uuid.New()
			it := importdom.Item{Kind: importdom.ItemIssue, SourceID: ref.ID, SourceKey: ref.Key, TargetID: &id, Position: issueNumber(ref.Key)}
			issues[ref.ID] = it
			added = append(added, it)
		}
		if err := r.s.repo.PutItems(ctx, r.imp.ID, added); err != nil {
			return err
		}
		if page.Next == "" {
			break
		}
		next = page.Next
	}
	if err := r.s.repo.ReserveNumbers(ctx, r.imp.ID, r.imp.ProjectID); err != nil {
		return err
	}
	if issues, err = r.s.repo.Items(ctx, r.imp.ID, importdom.ItemIssue); err != nil {
		return err
	}
	var renumbered []string
	for _, it := range issues {
		if it.SourceKey != "" && it.TargetID != nil {
			r.keys[it.SourceKey] = *it.TargetID
		}
		if it.Position != issueNumber(it.SourceKey) {
			renumbered = append(renumbered, it.SourceKey)
		}
	}
	r.notes.drop(importdom.NoteIssueRenumbered)
	slices.Sort(renumbered)
	for _, key := range renumbered {
		r.notes.add(importdom.NoteIssueRenumbered, key, 1)
	}
	if r.sprints, err = r.s.repo.Sprints(ctx, r.imp.ID); err != nil {
		return err
	}
	total, done, err := r.s.repo.CountIssues(ctx, r.imp.ID)
	if err != nil {
		return err
	}
	r.progress.IssuesTotal, r.progress.IssuesDone = total, done
	return r.s.repo.SaveProgress(ctx, r.imp.ID, importdom.PhaseIssues, r.progress, r.report())
}

func (r *run) importIssues(ctx context.Context) error {
	for {
		items, err := r.s.repo.PendingIssues(ctx, r.imp.ID, issuesPerBatch)
		if err != nil {
			return err
		}
		if len(items) == 0 {
			return nil
		}
		if err := r.importBatch(ctx, items); err != nil {
			return err
		}
	}
}

func (r *run) importBatch(ctx context.Context, items []importdom.Item) error {
	ids := make([]string, len(items))
	for i, it := range items {
		ids[i] = it.SourceID
	}
	issues, errs, err := r.jira.Issues(ctx, ids)
	if err != nil {
		return err
	}
	failed := make(map[string]bool, len(errs))
	for _, e := range errs {
		failed[e.ID] = true
		r.s.log.Warn("project import: Jira could not send an issue", "import_id", r.imp.ID, "issue_id", e.ID, "err", e.Message)
	}
	byID := make(map[string]*atlassian.Issue, len(issues))
	for i := range issues {
		byID[issues[i].ID] = &issues[i]
	}
	b := &importdom.Batch{}
	r.copied = 0
	done := 0
	for _, it := range items {
		if r.copied >= r.s.batchBytes {
			// Write what is copied; the rest is the next batch's.
			break
		}
		done++
		var data issueData
		if iss := byID[it.SourceID]; iss == nil || it.TargetID == nil {
			data.Missing = true
			if failed[it.SourceID] {
				r.notes.add(importdom.NoteIssueFailed, it.SourceKey, 1)
			} else {
				r.notes.add(importdom.NoteIssueUnavailable, "", 1)
			}
		} else if data, err = r.addIssue(ctx, b, it, iss); err != nil {
			return fmt.Errorf("import: issue %s: %w", it.SourceKey, err)
		}
		raw, err := json.Marshal(data)
		if err != nil {
			return err
		}
		it.Done, it.Data = true, raw
		b.Issues = append(b.Issues, it)
	}
	r.progress.IssuesDone += done
	r.progress.Comments += len(b.Comments)
	b.Progress, b.Report = r.progress, r.report()
	if err := r.s.repo.WriteBatch(ctx, r.imp.ID, r.imp.ProjectID, b); err != nil {
		return err
	}
	if len(b.Fields) > 0 || len(b.FieldOptions) > 0 {
		r.s.schemaChanged(ctx, r.imp.ProjectID)
	}
	return nil
}

// addIssue adds an issue's task, comments and new sprint to the batch, and
// returns what PhaseRelations needs of it.
func (r *run) addIssue(ctx context.Context, b *importdom.Batch, it importdom.Item, iss *atlassian.Issue) (issueData, error) {
	f := iss.Fields
	now := r.s.now()
	t := &taskdom.Task{
		ID:           *it.TargetID,
		ProjectID:    r.imp.ProjectID,
		TaskNumber:   it.Position,
		Title:        strings.TrimSpace(f.Summary),
		CustomFields: map[string]any{},
		Tags:         append([]string(nil), f.Labels...),
		StartDate:    dateField(iss.Raw, r.fields.startDate),
		DueDate:      datePtr(f.DueDate),
		CreatedAt:    f.Created.Time,
		UpdatedAt:    f.Updated.Time,
	}
	if t.Title == "" {
		t.Title = iss.Key
	}
	points, rounded := storyPoints(iss.Raw, r.fields.storyPoints)
	if t.StoryPoints = points; rounded {
		r.notes.add(importdom.NoteStoryPointsRounded, "", 1)
	}
	if t.CreatedAt.IsZero() {
		t.CreatedAt = now
	}
	if t.UpdatedAt.Before(t.CreatedAt) {
		t.UpdatedAt = t.CreatedAt
	}
	var data issueData
	if f.IssueType != nil {
		if tt, ok := r.types[f.IssueType.ID]; ok {
			t.TaskTypeID, data.Epic = &tt.id, tt.epic
		}
	}
	if f.Status != nil {
		if id, ok := r.statuses[f.Status.ID]; ok {
			t.StatusID = &id
		}
	}
	if f.Priority != nil {
		t.Importance = r.importance[f.Priority.ID]
	}
	if f.Assignee != nil {
		p, err := r.person(ctx, *f.Assignee)
		if err != nil {
			return data, err
		}
		if p.member != nil {
			t.AssigneeIDs = []uuid.UUID{*p.member}
		}
	}
	if f.Reporter != nil {
		p, err := r.person(ctx, *f.Reporter)
		if err != nil {
			return data, err
		}
		t.ReporterID = p.member
	}
	if r.fields.sprint != "" {
		sprints, err := atlassian.ParseSprints(iss.Raw[r.fields.sprint])
		if err != nil {
			r.notes.add(importdom.NoteContentUnsupported, "sprint field", 1)
		} else if cur := currentSprint(sprints); cur != nil {
			t.SprintID = r.sprint(b, *cur)
			if len(sprints) > 1 {
				r.notes.add(importdom.NoteEarlierSprints, "", 1)
			}
		}
	}
	if err := r.addCustomFields(b, t, iss); err != nil {
		return data, err
	}
	r.noteLeftOut(iss)
	files, err := r.copyAttachments(ctx, b, t, f.Attachments)
	if err != nil {
		return data, err
	}
	description, err := r.convert(ctx, f.Description, iss.Key, files)
	if err != nil {
		return data, err
	}
	t.Description = description
	b.Tasks = append(b.Tasks, t)

	if err := r.addComments(ctx, b, t.ID, iss, files); err != nil {
		return data, err
	}
	if f.Parent != nil {
		data.Parent = f.Parent.ID
	}
	data.Links = outwardLinks(f.IssueLinks)
	return data, nil
}

func (r *run) addComments(ctx context.Context, b *importdom.Batch, taskID uuid.UUID, iss *atlassian.Issue, files *issueFiles) error {
	page := iss.Fields.Comment
	if page == nil {
		return nil
	}
	comments := page.Comments
	if page.Total > len(comments) {
		var err error
		if comments, err = r.jira.Comments(ctx, iss.ID); err != nil {
			return err
		}
	}
	for _, c := range comments {
		if c.Visibility != nil || (c.JSDPublic != nil && !*c.JSDPublic) {
			r.notes.add(importdom.NoteRestrictedComment, "", 1)
			continue
		}
		content, err := r.convert(ctx, c.Body, iss.Key, files)
		if err != nil {
			return err
		}
		actor := r.requester
		author := person{name: "Unknown"}
		if c.Author != nil {
			if author, err = r.person(ctx, *c.Author); err != nil {
				return err
			}
		}
		if author.member != nil {
			actor = author.member
		} else if content, err = withAuthor(content, author.name); err != nil {
			return err
		}
		if content == nil {
			continue
		}
		created := c.Created.Time
		if created.IsZero() {
			created = r.s.now()
		}
		updated := c.Updated.Time
		if updated.Before(created) {
			updated = created
		}
		b.Comments = append(b.Comments, importdom.Comment{
			ID: uuid.New(), TaskID: taskID, ActorID: actor, Content: content, CreatedAt: created, UpdatedAt: updated,
		})
	}
	return nil
}

// withAuthor starts a comment by someone with no Paca user with their name:
// it is posted by whoever started the import.
func withAuthor(content json.RawMessage, name string) (json.RawMessage, error) {
	var blocks []json.RawMessage
	if len(content) > 0 {
		if err := json.Unmarshal(content, &blocks); err != nil {
			return nil, err
		}
	}
	head, err := json.Marshal(map[string]any{
		"type": "paragraph",
		"content": []map[string]any{
			{"type": "text", "text": name + " wrote:", "styles": map[string]any{"bold": true}},
		},
	})
	if err != nil {
		return nil, err
	}
	return json.Marshal(append([]json.RawMessage{head}, blocks...))
}

// convert turns rich text into blocks, nil when there is nothing.
func (r *run) convert(ctx context.Context, raw json.RawMessage, key string, files *issueFiles) (json.RawMessage, error) {
	res, err := adf.Convert(raw, adf.Options{
		SourceURL: "https://" + r.site + "/browse/" + key,
		Mention:   r.mention(ctx),
		Media:     r.media(ctx, files),
		Link:      r.link,
	})
	if r.err != nil {
		return nil, r.err
	}
	if errors.Is(err, adf.ErrNotDocument) {
		r.notes.add(importdom.NoteContentUnsupported, "not a document", 1)
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	for _, is := range res.Issues {
		code := importdom.NoteContentSimplified
		switch is.Kind {
		case adf.IssueUnsupported:
			code = importdom.NoteContentUnsupported
		case adf.IssueUnresolved:
			code = importdom.NoteContentUnresolved
		case adf.IssueSimplified:
		}
		r.notes.add(code, is.Node, is.Count)
	}
	if len(res.Blocks) == 0 || string(res.Blocks) == "[]" || string(res.Blocks) == "null" {
		return nil, nil
	}
	return res.Blocks, nil
}

func (r *run) mention(ctx context.Context) func(string) (adf.Member, bool) {
	return func(accountID string) (adf.Member, bool) {
		if r.err != nil {
			return adf.Member{}, false
		}
		p, err := r.personByID(ctx, accountID)
		if err != nil {
			r.err = err
			return adf.Member{}, false
		}
		if p.user == nil {
			return adf.Member{}, false
		}
		return adf.Member{ID: p.user.String(), Name: p.name}, true
	}
}

// link turns a link to an issue of the import into a task reference.
func (r *run) link(raw string) (adf.Reference, bool) {
	u, err := url.Parse(raw)
	if err != nil || !strings.EqualFold(u.Hostname(), r.site) {
		return adf.Reference{}, false
	}
	key, ok := strings.CutPrefix(strings.TrimSuffix(u.Path, "/"), "/browse/")
	if !ok {
		return adf.Reference{}, false
	}
	id, ok := r.keys[key]
	if !ok {
		return adf.Reference{}, false
	}
	return adf.Reference{Kind: adf.ReferenceTask, ID: id.String(), Title: key}, true
}

// sprint returns the sprint for a Jira sprint, adding it to the batch the
// first time it is seen.
func (r *run) sprint(b *importdom.Batch, s atlassian.Sprint) *uuid.UUID {
	key := strconv.FormatInt(s.ID, 10)
	if id, ok := r.sprints[key]; ok {
		return &id
	}
	sp := newSprint(s, r.s.now())
	sp.ID, sp.ProjectID = uuid.New(), r.imp.ProjectID
	b.Sprints = append(b.Sprints, sp)
	b.SprintItems = append(b.SprintItems, importdom.Item{Kind: importdom.ItemSprint, SourceID: key, TargetID: &sp.ID, SourceKey: s.Name, Done: true})
	r.sprints[key] = sp.ID
	r.progress.Sprints++
	return &sp.ID
}

// personByID resolves an account known only by id, as in a mention.
func (r *run) personByID(ctx context.Context, accountID string) (person, error) {
	if p, ok := r.people[accountID]; ok {
		return p, nil
	}
	u, err := r.jira.User(ctx, accountID)
	if atlassian.IsMissing(err) {
		// Deleted, or this account may not look people up.
		u, err = atlassian.User{AccountID: accountID, DisplayName: accountID}, nil
	}
	if err != nil {
		return person{}, err
	}
	u.AccountID = accountID
	return r.person(ctx, u)
}

// person finds who a Jira account is here: the user chosen for it when the
// import was requested, else the user with its email address. A user found
// is added to the project if needed. Each account is resolved once and
// recorded, so a resumed import finds the same people.
func (r *run) person(ctx context.Context, u atlassian.User) (person, error) {
	if p, ok := r.people[u.AccountID]; ok {
		return p, nil
	}
	name := strings.TrimSpace(u.DisplayName)
	if name == "" {
		name = u.AccountID
	}
	p, added := person{name: name}, false
	if id, ok := r.imp.Options.People[u.AccountID]; ok {
		p.user = &id
	} else {
		found, err := r.s.matchByEmail(ctx, u)
		if err != nil {
			return person{}, err
		}
		if found != nil {
			p.user = &found.ID
		}
	}
	if p.user != nil {
		var (
			member *uuid.UUID
			err    error
		)
		if member, added, err = r.member(ctx, *p.user); err != nil {
			return person{}, err
		}
		if member == nil {
			p.user = nil
		}
		p.member = member
	}
	data, err := json.Marshal(personData{UserID: p.user, Name: name, Added: added})
	if err != nil {
		return person{}, err
	}
	if err := r.s.repo.PutItems(ctx, r.imp.ID, []importdom.Item{{
		Kind: importdom.ItemPerson, SourceID: u.AccountID, TargetID: p.member, SourceKey: name, Done: true, Data: data,
	}}); err != nil {
		return person{}, err
	}
	if added {
		r.progress.Members++
	}
	if p.member == nil {
		r.unmatched = append(r.unmatched, importdom.Person{AccountID: u.AccountID, Name: name})
	}
	r.people[u.AccountID] = p
	return p, nil
}

// member returns the user's membership of the project, adding them as an
// editor when they are not a member yet. It returns nil for an account that
// cannot be a member, such as an agent's. added is whether they were added.
func (r *run) member(ctx context.Context, userID uuid.UUID) (id *uuid.UUID, added bool, err error) {
	m, err := r.s.finder.FindMember(ctx, r.imp.ProjectID, userID)
	if err == nil {
		return &m.ID, false, nil
	}
	if !errors.Is(err, projectdom.ErrMemberNotFound) {
		return nil, false, err
	}
	if r.memberRole == uuid.Nil {
		if r.memberRole, err = r.s.repo.ProjectRoleID(ctx, r.imp.ProjectID, MemberRole); err != nil {
			return nil, false, err
		}
	}
	m, err = r.s.members.AddMember(ctx, r.imp.ProjectID, projectdom.AddMemberInput{
		UserID: userID, RoleIDs: []uuid.UUID{r.memberRole}, CreatedBy: r.imp.RequestedBy,
	})
	switch {
	case err == nil:
		return &m.ID, true, nil
	case errors.Is(err, projectdom.ErrMemberAlreadyAdded):
		if m, err = r.s.finder.FindMember(ctx, r.imp.ProjectID, userID); err != nil {
			return nil, false, err
		}
		return &m.ID, false, nil
	case errors.Is(err, projectdom.ErrAgentNotInvitable):
		return nil, false, nil
	}
	return nil, false, err
}

// relations sets parents and writes links once every issue is in. It reads
// only what the issues phase recorded, so it can run again as it is.
func (r *run) relations(ctx context.Context) error {
	r.notes.drop(importdom.NoteParentOutside, importdom.NoteEpicParent, importdom.NoteLinkOutside, importdom.NoteLinkTypeMapped)
	items, err := r.s.repo.Items(ctx, r.imp.ID, importdom.ItemIssue)
	if err != nil {
		return err
	}
	data := make(map[string]issueData, len(items))
	for id, it := range items {
		var d issueData
		if len(it.Data) > 0 {
			if err := json.Unmarshal(it.Data, &d); err != nil {
				return fmt.Errorf("import: issue %s: %w", it.SourceKey, err)
			}
		}
		if !it.Done || it.TargetID == nil {
			d.Missing = true
		}
		data[id] = d
	}
	target := func(sourceID string) (uuid.UUID, bool) {
		it, ok := items[sourceID]
		if !ok || data[sourceID].Missing {
			return uuid.Nil, false
		}
		return *it.TargetID, true
	}

	parents := map[uuid.UUID]uuid.UUID{}
	var links []importdom.Link
	now := r.s.now()
	for id, d := range data {
		if d.Missing {
			continue
		}
		self := *items[id].TargetID
		if d.Parent != "" {
			parent, ok := target(d.Parent)
			switch {
			case !ok:
				r.notes.add(importdom.NoteParentOutside, "", 1)
			case d.Epic:
				r.notes.add(importdom.NoteEpicParent, "", 1)
			default:
				parents[self] = parent
			}
		}
		for _, l := range d.Links {
			other, ok := target(l.Target)
			if !ok {
				r.notes.add(importdom.NoteLinkOutside, l.Name, 1)
				continue
			}
			if other == self {
				continue
			}
			typ, same := linkType(atlassian.LinkType{Name: l.Name})
			if !same {
				r.notes.add(importdom.NoteLinkTypeMapped, l.Name, 1)
			}
			links = append(links, importdom.Link{SourceTaskID: self, TargetTaskID: other, Type: typ, CreatedAt: now})
		}
	}
	if err := r.s.repo.SetParents(ctx, r.imp.ProjectID, parents); err != nil {
		return err
	}
	if err := r.s.repo.WriteLinks(ctx, links); err != nil {
		return err
	}
	r.progress.Links = len(links)
	return r.s.repo.SaveProgress(ctx, r.imp.ID, importdom.PhaseRelations, r.progress, r.report())
}
