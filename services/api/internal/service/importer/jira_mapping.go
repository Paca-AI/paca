package importsvc

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"
	"time"

	importdom "github.com/Paca-AI/api/internal/domain/importer"
	sprintdom "github.com/Paca-AI/api/internal/domain/sprint"
	taskdom "github.com/Paca-AI/api/internal/domain/task"
	"github.com/Paca-AI/api/internal/platform/atlassian"
)

// issueNumber is the number in a Jira key: 12 for OPS-12. It is 0 for a key
// without one.
func issueNumber(key string) int64 {
	i := strings.LastIndexByte(key, '-')
	if i < 0 {
		return 0
	}
	n, err := strconv.ParseInt(key[i+1:], 10, 64)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// normalName is a name compared loosely: "To Do", "todo" and "TO-DO" match.
func normalName(name string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case ' ', '-', '_', '\t':
			return -1
		}
		return r
	}, strings.ToLower(strings.TrimSpace(name)))
}

// statusCategory is the Paca category of a Jira status. Jira has three: to
// do ("new"), in progress ("indeterminate") and done. A to-do status named as
// a backlog lands in Paca's backlog.
func statusCategory(s atlassian.Status) taskdom.StatusCategory {
	switch s.StatusCategory.Key {
	case "done":
		return taskdom.StatusCategoryDone
	case "indeterminate":
		return taskdom.StatusCategoryInProgress
	}
	if strings.Contains(normalName(s.Name), "backlog") {
		return taskdom.StatusCategoryBacklog
	}
	return taskdom.StatusCategoryTodo
}

// categoryColor is the color new statuses of a category get, the same as the
// statuses a new project starts with.
func categoryColor(c taskdom.StatusCategory) string {
	switch c {
	case taskdom.StatusCategoryBacklog:
		return "#64748b"
	case taskdom.StatusCategoryInProgress:
		return "#3b82f6"
	case taskdom.StatusCategoryDone:
		return "#22c55e"
	case taskdom.StatusCategoryRefinement, taskdom.StatusCategoryReady, taskdom.StatusCategoryTodo:
	}
	return "#eab308"
}

// importance levels, the middle of each band the web app shows (see
// apps/web/src/components/projects/interactions/priority.ts).
const (
	importanceLow      = 10
	importanceMedium   = 35
	importanceHigh     = 75
	importanceCritical = 150
)

var namedPriorities = map[string]int{
	"highest": importanceCritical, "blocker": importanceCritical, "critical": importanceCritical,
	"high": importanceHigh, "major": importanceHigh,
	"medium": importanceMedium,
	"low":    importanceLow, "minor": importanceLow, "lowest": importanceLow, "trivial": importanceLow,
}

// importanceByPriority maps Jira priorities to importance. Jira's own names
// map by name; others by their place in the list, which Jira orders from
// highest to lowest.
func importanceByPriority(priorities []atlassian.Priority) map[string]int {
	out := make(map[string]int, len(priorities))
	levels := []int{importanceCritical, importanceHigh, importanceMedium, importanceLow}
	for i, p := range priorities {
		if v, ok := namedPriorities[normalName(p.Name)]; ok {
			out[p.ID] = v
			continue
		}
		out[p.ID] = levels[min(i*len(levels)/max(len(priorities), 1), len(levels)-1)]
	}
	return out
}

// linkType is the Paca link for a Jira link type, and whether it is the same
// kind of link.
func linkType(t atlassian.LinkType) (taskdom.LinkType, bool) {
	switch normalName(t.Name) {
	case "blocks":
		return taskdom.LinkTypeBlocks, true
	case "duplicate", "duplicates":
		return taskdom.LinkTypeDuplicates, true
	case "relates", "relatesto":
		return taskdom.LinkTypeRelatesTo, true
	}
	return taskdom.LinkTypeRelatesTo, false
}

// sprintStatus is the Paca status of a Jira sprint state.
func sprintStatus(state string) sprintdom.SprintStatus {
	switch state {
	case "active":
		return sprintdom.SprintStatusActive
	case "closed":
		return sprintdom.SprintStatusCompleted
	}
	return sprintdom.SprintStatusPlanned
}

// currentSprint is the sprint a task belongs to in Paca, which has one where
// Jira keeps every sprint the issue was carried through: the active one, else
// the next planned one, else the last one closed.
func currentSprint(sprints []atlassian.Sprint) *atlassian.Sprint {
	var best *atlassian.Sprint
	rank := func(s *atlassian.Sprint) int {
		switch s.State {
		case "active":
			return 3
		case "future":
			return 2
		}
		return 1
	}
	for i := range sprints {
		s := &sprints[i]
		switch {
		case best == nil || rank(s) > rank(best):
			best = s
		case rank(s) < rank(best):
		case s.State == "future" && s.StartDate.Before(best.StartDate.Time):
			best = s
		case s.State != "future" && sprintEnd(s).After(sprintEnd(best)):
			best = s
		}
	}
	return best
}

func sprintEnd(s *atlassian.Sprint) time.Time {
	if !s.CompleteDate.IsZero() {
		return s.CompleteDate.Time
	}
	return s.EndDate.Time
}

// newSprint is the Paca sprint for a Jira sprint.
func newSprint(s atlassian.Sprint, now time.Time) *sprintdom.Sprint {
	sp := &sprintdom.Sprint{
		Name:      strings.TrimSpace(s.Name),
		Status:    sprintStatus(s.State),
		StartDate: datePtr(s.StartDate),
		EndDate:   datePtr(s.EndDate),
		CreatedAt: now,
		UpdatedAt: now,
	}
	if sp.Name == "" {
		sp.Name = "Sprint " + strconv.FormatInt(s.ID, 10)
	}
	if g := strings.TrimSpace(s.Goal); g != "" {
		sp.Goal = &g
	}
	return sp
}

// datePtr is t's calendar date in UTC, or nil for the zero time.
func datePtr(t atlassian.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	d := time.Date(t.UTC().Year(), t.UTC().Month(), t.UTC().Day(), 0, 0, 0, 0, time.UTC)
	return &d
}

// fieldIDs are the custom fields an import reads, by id.
type fieldIDs struct {
	storyPoints []string
	sprint      string
	startDate   string
}

// findFields picks the fields an import reads. Story points have a field per
// project style: "Story Points" for company-managed projects and "Story point
// estimate" for team-managed ones.
func findFields(fields []atlassian.Field) fieldIDs {
	var ids fieldIDs
	for _, f := range fields {
		if f.Schema == nil {
			continue
		}
		name := normalName(f.Name)
		switch {
		case f.Schema.Custom == atlassian.SprintFieldType:
			if ids.sprint == "" {
				ids.sprint = f.ID
			}
		case f.Schema.Type == "number" && (name == "storypoints" || name == "storypointestimate"):
			ids.storyPoints = append(ids.storyPoints, f.ID)
		case f.Schema.Type == "date" && name == "startdate" && ids.startDate == "":
			ids.startDate = f.ID
		}
	}
	return ids
}

// storyPoints reads the first story point field with a value. Paca keeps
// whole points, so a fraction is rounded.
func storyPoints(raw map[string]json.RawMessage, ids []string) (points *int, rounded bool) {
	for _, id := range ids {
		var v *float64
		if json.Unmarshal(raw[id], &v) != nil || v == nil || *v < 0 || *v > math.MaxInt32 {
			continue
		}
		n := int(math.Round(*v))
		return &n, float64(n) != *v
	}
	return nil, false
}

// dateField reads a date field.
func dateField(raw map[string]json.RawMessage, id string) *time.Time {
	if id == "" {
		return nil
	}
	var t atlassian.Time
	if json.Unmarshal(raw[id], &t) != nil {
		return nil
	}
	return datePtr(t)
}

// issueData is what PhaseRelations needs of an issue, kept on its item.
type issueData struct {
	// Missing: the issue could not be read, so no task was written.
	Missing bool        `json:"missing,omitempty"`
	Epic    bool        `json:"epic,omitempty"`
	Parent  string      `json:"parent,omitempty"`
	Links   []issueLink `json:"links,omitempty"`
}

type issueLink struct {
	Target string `json:"target"`
	// Name is the Jira link type's name.
	Name string `json:"name"`
}

// outwardLinks are the issue's links where it is the outward side. Jira
// lists a link on both issues; keeping one side writes each link once.
func outwardLinks(links []atlassian.IssueLink) []issueLink {
	var out []issueLink
	for _, l := range links {
		if l.OutwardIssue != nil && l.OutwardIssue.ID != "" {
			out = append(out, issueLink{Target: l.OutwardIssue.ID, Name: l.Type.Name})
		}
	}
	return out
}

// notes counts report notes by code and detail.
type notes struct {
	order []noteKey
	count map[noteKey]int
}

type noteKey struct {
	code   importdom.NoteCode
	detail string
}

func newNotes(from []importdom.Note) *notes {
	n := &notes{count: map[noteKey]int{}}
	for _, note := range from {
		n.add(note.Code, note.Detail, note.Count)
	}
	return n
}

func (n *notes) add(code importdom.NoteCode, detail string, count int) {
	if count <= 0 {
		return
	}
	k := noteKey{code, detail}
	if _, ok := n.count[k]; !ok {
		n.order = append(n.order, k)
	}
	n.count[k] += count
}

// drop forgets every note with one of the codes, for a phase about to count
// them again.
func (n *notes) drop(codes ...importdom.NoteCode) {
	kept := n.order[:0]
	for _, k := range n.order {
		drop := false
		for _, c := range codes {
			if k.code == c {
				drop = true
			}
		}
		if drop {
			delete(n.count, k)
		} else {
			kept = append(kept, k)
		}
	}
	n.order = kept
}

func (n *notes) list() []importdom.Note {
	out := make([]importdom.Note, 0, len(n.order))
	for _, k := range n.order {
		out = append(out, importdom.Note{Code: k.code, Detail: k.detail, Count: n.count[k]})
	}
	return out
}
