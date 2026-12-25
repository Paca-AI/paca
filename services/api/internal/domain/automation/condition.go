package automationdom

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	sprintdom "github.com/Paca-AI/api/internal/domain/sprint"
	taskdom "github.com/Paca-AI/api/internal/domain/task"
)

// Operator is a leaf comparison operator.
type Operator string

// Built-in comparison operators.
const (
	OpEquals      Operator = "equals"
	OpNotEquals   Operator = "not_equals"
	OpContains    Operator = "contains"
	OpGreaterThan Operator = "greater_than"
	OpLessThan    Operator = "less_than"
	OpIsEmpty     Operator = "is_empty"
	OpIsNotEmpty  Operator = "is_not_empty"
)

// Field is a leaf's comparison target on the task.
type Field string

// Built-in comparison targets. A plugin-contributed condition is its own
// standalone condition node type (see ConditionNodeType's doc comment and
// the plugin automation bridge) — never one of these Field values — so no
// "plugin" sentinel exists here.
const (
	FieldStatus      Field = "status_id"
	FieldTaskType    Field = "task_type_id"
	FieldPriority    Field = "importance"
	FieldAssignee    Field = "assignee_ids"
	FieldTag         Field = "tags"
	FieldCustomField Field = "custom_field"
	FieldTitle       Field = "title"
	FieldStoryPoints Field = "story_points"
	FieldSprint      Field = "sprint_id"
	FieldParentTask  Field = "parent_task_id"
	FieldReporter    Field = "reporter_id"
	FieldStartDate   Field = "start_date"
	FieldDueDate     Field = "due_date"
	// FieldChildCount is the number of subtasks the task has. It is computed
	// by the worker (the leaf alone cannot see children), so Evaluate on it
	// is always false — see the worker's evaluateChildCount.
	FieldChildCount Field = "child_count"

	// The five sprint-scoped fields below evaluate against the walk's
	// current sprint (see the worker's walker.sprint/resolveSprint) rather
	// than the task — distinct from FieldSprint ("sprint_id" above, which
	// stays meaning "this task's sprint ID"). Reachable from either a
	// Sprint-triggered walk (w.sprint set directly) or a Task-triggered one
	// resolving through task.SprintID.
	FieldSprintName      Field = "sprint_name"
	FieldSprintStatus    Field = "sprint_status"
	FieldSprintGoal      Field = "sprint_goal"
	FieldSprintStartDate Field = "sprint_start_date"
	FieldSprintEndDate   Field = "sprint_end_date"
)

// IsSprintField reports whether f evaluates against a Sprint (via Evaluate's
// sprint parameter) rather than a Task.
func IsSprintField(f Field) bool {
	switch f {
	case FieldSprintName, FieldSprintStatus, FieldSprintGoal, FieldSprintStartDate, FieldSprintEndDate:
		return true
	default:
		return false
	}
}

// ConditionLeaf compares one field of a task or sprint.
type ConditionLeaf struct {
	Field Field `json:"field"`
	// FieldKey names the custom-field definition key when Field is
	// FieldCustomField; unused otherwise.
	FieldKey string   `json:"field_key,omitempty"`
	Operator Operator `json:"operator,omitempty"`
	Value    any      `json:"value,omitempty"`
	// Target retargets this leaf onto a task other than the walk's own
	// bound task (nil/self = today's behavior, evaluated via Evaluate
	// directly). See TaskTarget.
	Target *TaskTarget `json:"target,omitempty"`
	// MatchMode controls how a MultiValued Target's resolved tasks combine
	// into one true/false: "all" requires every resolved task to satisfy
	// the leaf; anything else (including "" and "any") requires only one.
	// Ignored when Target isn't set or isn't MultiValued.
	MatchMode string `json:"match_mode,omitempty"`
}

// Evaluate reports whether the leaf is satisfied by task (or, for the five
// sprint-scoped fields, by sprint). A nil leaf evaluates to true (an empty
// condition matches everything), matching the old rule engine's
// WrapLegacyFilter behavior for "no filter". A sprint field with sprint nil,
// or a task field with task nil, evaluates false rather than panicking —
// either can legitimately be nil depending on whether the walk that reached
// this leaf was Task- or Sprint-triggered.
func (l *ConditionLeaf) Evaluate(task *taskdom.Task, sprint *sprintdom.Sprint) bool {
	if l == nil {
		return true
	}
	if IsSprintField(l.Field) {
		if sprint == nil {
			return false
		}
		switch l.Field {
		case FieldSprintName:
			return compareAny(sprint.Name, l.Operator, l.Value)
		case FieldSprintStatus:
			return compareAny(string(sprint.Status), l.Operator, l.Value)
		case FieldSprintGoal:
			var goal string
			if sprint.Goal != nil {
				goal = *sprint.Goal
			}
			return compareAny(goal, l.Operator, l.Value)
		case FieldSprintStartDate:
			return compareTimePtr(sprint.StartDate, l.Operator, l.Value)
		case FieldSprintEndDate:
			return compareTimePtr(sprint.EndDate, l.Operator, l.Value)
		default:
			return false
		}
	}
	if task == nil {
		return false
	}
	switch l.Field {
	case FieldStatus:
		return compareUUIDPtr(task.StatusID, l.Operator, l.Value)
	case FieldTaskType:
		return compareUUIDPtr(task.TaskTypeID, l.Operator, l.Value)
	case FieldPriority:
		return compareInt(task.Importance, l.Operator, l.Value)
	case FieldAssignee:
		ids := make([]string, len(task.AssigneeIDs))
		for i, id := range task.AssigneeIDs {
			ids[i] = id.String()
		}
		return compareStringSlice(ids, l.Operator, l.Value)
	case FieldTag:
		return compareStringSlice(task.Tags, l.Operator, l.Value)
	case FieldCustomField:
		v, ok := task.CustomFields[l.FieldKey]
		if !ok {
			return l.Operator == OpIsEmpty
		}
		return compareAny(v, l.Operator, l.Value)
	case FieldTitle:
		return compareAny(task.Title, l.Operator, l.Value)
	case FieldStoryPoints:
		switch {
		case l.Operator == OpIsEmpty:
			return task.StoryPoints == nil
		case l.Operator == OpIsNotEmpty:
			return task.StoryPoints != nil
		case task.StoryPoints == nil:
			return false
		}
		return compareInt(*task.StoryPoints, l.Operator, l.Value)
	case FieldSprint:
		return compareUUIDPtr(task.SprintID, l.Operator, l.Value)
	case FieldParentTask:
		return compareUUIDPtr(task.ParentTaskID, l.Operator, l.Value)
	case FieldReporter:
		return compareUUIDPtr(task.ReporterID, l.Operator, l.Value)
	case FieldStartDate:
		return compareTimePtr(task.StartDate, l.Operator, l.Value)
	case FieldDueDate:
		return compareTimePtr(task.DueDate, l.Operator, l.Value)
	default:
		return false
	}
}

// EvaluateAgainstTasks combines Evaluate across every task in tasks
// according to matchMode: "all" requires every task to satisfy the leaf;
// anything else (including "" and "any") requires only one. An empty tasks
// slice is always false regardless of matchMode — there's nothing to
// check, so the condition can't be considered satisfied either way (a
// vacuous "all blocking tasks are Done" reading true when there ARE no
// blocking tasks would be surprising, not what an author configuring this
// expects).
func (l *ConditionLeaf) EvaluateAgainstTasks(tasks []*taskdom.Task, matchMode string) bool {
	if len(tasks) == 0 {
		return false
	}
	if matchMode == "all" {
		for _, t := range tasks {
			if !l.Evaluate(t, nil) {
				return false
			}
		}
		return true
	}
	for _, t := range tasks {
		if l.Evaluate(t, nil) {
			return true
		}
	}
	return false
}

// validOperatorsByField is the set of operators each field's compare
// function (below) actually implements. Kept in sync with compareUUIDPtr,
// compareInt, compareStringSlice, compareAny, and compareTimePtr — an
// operator not listed here for a given field falls to that function's
// `default: return false` case, silently and permanently evaluating false
// rather than erroring, so Validate rejects the combination up front
// instead of letting it through to a defense-in-depth-only runtime no-op.
var validOperatorsByField = map[Field]map[Operator]bool{
	FieldStatus:      {OpEquals: true, OpNotEquals: true, OpIsEmpty: true, OpIsNotEmpty: true},
	FieldTaskType:    {OpEquals: true, OpNotEquals: true, OpIsEmpty: true, OpIsNotEmpty: true},
	FieldPriority:    {OpEquals: true, OpNotEquals: true, OpGreaterThan: true, OpLessThan: true},
	FieldAssignee:    {OpContains: true, OpNotEquals: true, OpIsEmpty: true, OpIsNotEmpty: true},
	FieldTag:         {OpContains: true, OpNotEquals: true, OpIsEmpty: true, OpIsNotEmpty: true},
	FieldCustomField: {OpEquals: true, OpNotEquals: true, OpIsEmpty: true, OpIsNotEmpty: true, OpGreaterThan: true, OpLessThan: true},
	FieldTitle:       {OpEquals: true, OpNotEquals: true, OpContains: true, OpIsEmpty: true, OpIsNotEmpty: true},
	FieldStoryPoints: {OpEquals: true, OpNotEquals: true, OpGreaterThan: true, OpLessThan: true, OpIsEmpty: true, OpIsNotEmpty: true},
	FieldSprint:      {OpEquals: true, OpNotEquals: true, OpIsEmpty: true, OpIsNotEmpty: true},
	FieldParentTask:  {OpEquals: true, OpNotEquals: true, OpIsEmpty: true, OpIsNotEmpty: true},
	FieldReporter:    {OpEquals: true, OpNotEquals: true, OpIsEmpty: true, OpIsNotEmpty: true},
	FieldStartDate:   {OpEquals: true, OpNotEquals: true, OpGreaterThan: true, OpLessThan: true, OpIsEmpty: true, OpIsNotEmpty: true},
	FieldDueDate:     {OpEquals: true, OpNotEquals: true, OpGreaterThan: true, OpLessThan: true, OpIsEmpty: true, OpIsNotEmpty: true},
	FieldChildCount:  {OpEquals: true, OpNotEquals: true, OpGreaterThan: true, OpLessThan: true},

	FieldSprintName:      {OpEquals: true, OpNotEquals: true, OpContains: true, OpIsEmpty: true, OpIsNotEmpty: true},
	FieldSprintStatus:    {OpEquals: true, OpNotEquals: true},
	FieldSprintGoal:      {OpEquals: true, OpNotEquals: true, OpContains: true, OpIsEmpty: true, OpIsNotEmpty: true},
	FieldSprintStartDate: {OpEquals: true, OpNotEquals: true, OpGreaterThan: true, OpLessThan: true, OpIsEmpty: true, OpIsNotEmpty: true},
	FieldSprintEndDate:   {OpEquals: true, OpNotEquals: true, OpGreaterThan: true, OpLessThan: true, OpIsEmpty: true, OpIsNotEmpty: true},
}

// Validate reports whether the leaf is well-formed: it has a recognized
// field, a field_key when the field is custom_field, a recognized operator,
// and that operator is actually implemented for that field (see
// validOperatorsByField).
func (l *ConditionLeaf) Validate() error {
	if l == nil {
		return nil
	}
	if l.Field == "" {
		return fmt.Errorf("automation: condition leaf requires a field")
	}
	if l.Field == FieldCustomField && strings.TrimSpace(l.FieldKey) == "" {
		return fmt.Errorf("automation: custom_field leaf requires field_key")
	}
	switch l.Operator {
	case OpEquals, OpNotEquals, OpContains, OpGreaterThan, OpLessThan, OpIsEmpty, OpIsNotEmpty:
	default:
		return fmt.Errorf("automation: unknown condition operator %q", l.Operator)
	}
	allowed, ok := validOperatorsByField[l.Field]
	if !ok {
		return fmt.Errorf("automation: unknown condition field %q", l.Field)
	}
	if !allowed[l.Operator] {
		return fmt.Errorf("automation: operator %q is not valid for field %q", l.Operator, l.Field)
	}
	return nil
}

// CompareChildCount compares a subtask count against a condition value
// (a JSON number, or the numeric string the UI stores).
func CompareChildCount(count int, op Operator, value any) bool {
	return compareInt(count, op, value)
}

func compareUUIDPtr(field *uuid.UUID, op Operator, value any) bool {
	s := ""
	if field != nil {
		s = field.String()
	}
	switch op {
	case OpIsEmpty:
		return s == ""
	case OpIsNotEmpty:
		return s != ""
	case OpEquals:
		return s != "" && s == fmt.Sprintf("%v", value)
	case OpNotEquals:
		return s != fmt.Sprintf("%v", value)
	default:
		return false
	}
}

func compareInt(field int, op Operator, value any) bool {
	var target float64
	switch v := value.(type) {
	case float64:
		target = v
	case int:
		target = float64(v)
	case string:
		// The web form stores a number input's value as text.
		n, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		if err != nil {
			return false
		}
		target = n
	default:
		return false
	}
	f := float64(field)
	switch op {
	case OpEquals:
		return f == target
	case OpNotEquals:
		return f != target
	case OpGreaterThan:
		return f > target
	case OpLessThan:
		return f < target
	default:
		return false
	}
}

func compareStringSlice(field []string, op Operator, value any) bool {
	switch op {
	case OpIsEmpty:
		return len(field) == 0
	case OpIsNotEmpty:
		return len(field) != 0
	case OpContains:
		want := fmt.Sprintf("%v", value)
		for _, s := range field {
			if s == want {
				return true
			}
		}
		return false
	case OpNotEquals:
		want := fmt.Sprintf("%v", value)
		for _, s := range field {
			if s == want {
				return false
			}
		}
		return true
	default:
		return false
	}
}

func compareAny(field any, op Operator, value any) bool {
	switch op {
	case OpIsEmpty:
		return isUnsetValue(field)
	case OpIsNotEmpty:
		return !isUnsetValue(field)
	case OpEquals:
		return equalsOrHas(field, value)
	case OpNotEquals:
		return !equalsOrHas(field, value)
	case OpContains:
		// Substring containment — what "contains" clearly means for a
		// free-text field (title, sprint_name, sprint_goal). Fixes a
		// latent bug: FieldTitle has always declared contains valid in
		// validOperatorsByField, but this function had no case for it,
		// silently falling to the default-false below on every use.
		return strings.Contains(fmt.Sprintf("%v", field), fmt.Sprintf("%v", value))
	case OpGreaterThan, OpLessThan:
		ff, fok := toFloat(field)
		tf, tok := toFloat(value)
		if !fok || !tok {
			return compareDateText(field, op, value)
		}
		if op == OpGreaterThan {
			return ff > tf
		}
		return ff < tf
	default:
		return false
	}
}

// equalsOrHas reports whether a field value is the condition's value or, for a
// list (a multi-select custom field), has it as one of its options. The editor
// saves a single option, which never equals a whole list. This matches the task
// list filter, and not_equals on tags and assignees (compareStringSlice).
func equalsOrHas(field, value any) bool {
	want := fmt.Sprintf("%v", value)
	isWant := func(option any) bool { return fmt.Sprintf("%v", option) == want }
	if isWant(field) || compareDateText(field, OpEquals, value) {
		return true
	}
	switch options := field.(type) {
	case []any:
		return slices.ContainsFunc(options, isWant)
	case []string:
		return slices.Contains(options, want)
	default:
		return false
	}
}

// compareDateText compares a date custom field with a condition value, as
// compareTimePtr does for the built-in dates. The task page stores a picked date
// as "2026-11-24T00:00:00Z", while the condition editor saves the text typed,
// usually "2026-11-24". It is false when either side is not a date.
func compareDateText(field any, op Operator, value any) bool {
	stored, _ := field.(string)
	wanted, _ := value.(string)
	date, err := time.Parse(time.RFC3339, dayToRFC3339(stored))
	if err != nil {
		return false
	}
	return compareTimePtr(&date, op, dayToRFC3339(wanted))
}

// dayToRFC3339 turns a bare "YYYY-MM-DD" into UTC midnight of that day and
// returns any other text unchanged.
func dayToRFC3339(s string) string {
	s = strings.TrimSpace(s)
	if _, err := time.Parse(time.DateOnly, s); err != nil {
		return s
	}
	return s + "T00:00:00Z"
}

// isUnsetValue reports whether a field value holds nothing: nil, an empty
// string, or an empty list (a multi-select custom field with every option
// cleared is stored as []). This matches customFieldUnsetSQL, which the task
// list filter uses for the same question.
func isUnsetValue(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case string:
		return x == ""
	case []any:
		return len(x) == 0
	case []string:
		return len(x) == 0
	default:
		return false
	}
}

func toFloat(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case int:
		return float64(n), true
	case string:
		// The web form stores a number input's value as text, as in compareInt.
		f, err := strconv.ParseFloat(strings.TrimSpace(n), 64)
		return f, err == nil
	default:
		return 0, false
	}
}

// ParseTimeValue parses a date condition value: an RFC 3339 timestamp, or a
// value relative to now — "now", "now+3d", "now-1d" (whole days; "now" alone
// is the current instant). Relative values let a condition say "due date is
// before now" (overdue) or "due within 3 days" without a fixed date.
func ParseTimeValue(s string, now time.Time) (time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "now" {
		return now, nil
	}
	if rest, ok := strings.CutPrefix(s, "now"); ok && len(rest) > 2 && (rest[0] == '+' || rest[0] == '-') && rest[len(rest)-1] == 'd' {
		days, err := strconv.Atoi(rest[:len(rest)-1])
		if err != nil {
			return time.Time{}, fmt.Errorf("automation: bad relative date %q", s)
		}
		return now.AddDate(0, 0, days), nil
	}
	return time.Parse(time.RFC3339, s)
}

// compareTimePtr compares field (nil = unset) against value, which must be
// an RFC 3339 string (matching how dates travel over JSON everywhere else
// in this API) — anything else fails every comparator except is_empty/
// is_not_empty, same defensive-false-not-panic posture as compareInt for a
// mistyped numeric value.
func compareTimePtr(field *time.Time, op Operator, value any) bool {
	switch op {
	case OpIsEmpty:
		return field == nil
	case OpIsNotEmpty:
		return field != nil
	default:
		// Handled below: OpEquals/OpNotEquals/OpGreaterThan/OpLessThan all
		// need the parsed target time first.
	}
	if field == nil {
		return false
	}
	s, ok := value.(string)
	if !ok {
		return false
	}
	target, err := ParseTimeValue(s, time.Now())
	if err != nil {
		return false
	}
	if strings.HasPrefix(strings.TrimSpace(s), "now") && (op == OpEquals || op == OpNotEquals) {
		// A relative value has the current time of day, while a picked date is
		// UTC midnight, so "is in 3 days" can only compare the UTC days.
		sameDay := field.UTC().Format(time.DateOnly) == target.UTC().Format(time.DateOnly)
		return sameDay == (op == OpEquals)
	}
	switch op {
	case OpEquals:
		return field.Equal(target)
	case OpNotEquals:
		return !field.Equal(target)
	case OpGreaterThan:
		return field.After(target)
	case OpLessThan:
		return field.Before(target)
	default:
		return false
	}
}
