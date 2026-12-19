package postgres

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"

	taskdom "github.com/Paca-AI/api/internal/domain/task"
)

// viewKeys builds the SQL that derives a task's keys in one view dimension,
// from the columns of the row aliased row. The keys are those the web app
// gives a task (see getTaskColumnKeys): multi is a set-returning query for
// the dimensions where a task may have several, one is the first of them.
func viewKeys(b *queryBuilder, d taskdom.ViewDimension, row string) (multi, one string) {
	single := func(expr string) (string, string) { return "SELECT " + expr, expr }
	// list reads a jsonb array of strings; a task with none is in "__none".
	list := func(arr string) (string, string) {
		elems := "jsonb_array_elements_text(CASE WHEN jsonb_typeof(" + arr + ") = 'array' THEN " + arr + " ELSE '[]'::jsonb END)"
		multi := "SELECT DISTINCT e.v FROM " + elems + " AS e(v) WHERE e.v <> '' " +
			"UNION ALL SELECT '__none' WHERE NOT EXISTS (SELECT 1 FROM " + elems + " AS e(v) WHERE e.v <> '')"
		one := "COALESCE((SELECT e.v FROM " + elems + " WITH ORDINALITY AS e(v, n) WHERE e.v <> '' ORDER BY e.n LIMIT 1), '__none')"
		return multi, one
	}
	id := func(col, none string) (string, string) {
		return single("COALESCE(" + row + "." + col + "::text, '" + none + "')")
	}

	switch d.By {
	case taskdom.GroupByStatus:
		return id("status_id", taskdom.GroupKeyNone)
	case taskdom.GroupBySprint:
		return id("sprint_id", taskdom.GroupKeyBacklog)
	case taskdom.GroupByType:
		return id("task_type_id", taskdom.GroupKeyNone)
	case taskdom.GroupByReporter:
		return id("reporter_id", taskdom.GroupKeyNone)
	case taskdom.GroupByAssignee:
		from := "FROM task_assignees ta WHERE ta.task_id = " + row + ".id"
		multi = "SELECT ta.member_id::text " + from +
			" UNION ALL SELECT '__unassigned' WHERE NOT EXISTS (SELECT 1 " + from + ")"
		one = "COALESCE((SELECT ta.member_id::text " + from + " ORDER BY ta.assigned_at, ta.member_id LIMIT 1), '__unassigned')"
		return multi, one
	case taskdom.GroupByImportance:
		var sql strings.Builder
		sql.WriteString("CASE")
		// Buckets 1..3; below them is 0 and above them 4.
		for bucket := 1; bucket <= 3; bucket++ {
			rg, _ := taskdom.ImportanceBucketRange(bucket)
			fmt.Fprintf(&sql, " WHEN %s.importance BETWEEN %d AND %d THEN '%d'", row, rg.Min, rg.Max, bucket)
		}
		fmt.Fprintf(&sql, " WHEN %s.importance <= 0 THEN '0' ELSE '4' END", row)
		return single(sql.String())
	case taskdom.GroupByTags:
		return list(row + ".tags")
	}

	keyP := b.placeholder() + "::text"
	b.args = append(b.args, d.By)
	value := row + ".custom_fields->>" + keyP
	switch d.FieldType {
	case "multi_select":
		return list(row + ".custom_fields->" + keyP)
	case "boolean":
		return single("CASE WHEN " + value + " = 'true' THEN 'true' ELSE 'false' END")
	case "number":
		return single("COALESCE(trim_scale(CASE WHEN " + value + " ~ '^-?[0-9]+(\\.[0-9]+)?$' THEN (" + value + ")::numeric END)::text, '__none')")
	default:
		return single("COALESCE(NULLIF(" + value + ", ''), '__none')")
	}
}

// applyTaskLane keeps the tasks of one swimlane.
func applyTaskLane(b *queryBuilder, lane *taskdom.TaskGroup) {
	if lane == nil {
		return
	}
	_, one := viewKeys(b, taskdom.ViewDimension{By: lane.By, FieldType: lane.FieldType}, "tasks")
	p := b.placeholder()
	b.args = append(b.args, lane.Key)
	b.whereClauses = append(b.whereClauses, one+" = "+p)
}

// ListTaskView returns the first tasks of every non-empty cell — see
// taskdom.Repository.ListTaskView. One query places and ranks the matching
// tasks; the tasks kept are then loaded together.
func (r *TaskRepository) ListTaskView(ctx context.Context, projectID uuid.UUID, q taskdom.ViewQuery) ([]taskdom.ViewCell, error) {
	b := newQueryBuilder()
	pidP := b.placeholder()
	b.args = append(b.args, projectID.String())
	where := "tasks.project_id = " + pidP + " AND tasks.deleted_at IS NULL"

	// The sort may join view positions, binding the view id.
	fromClause, orderBy, _ := applyTaskSort(q.Sort, b)
	position := "NULL::float8"
	if q.Sort.By == "view_position" && q.Sort.ViewID != nil {
		position = "vtp.position"
	}

	applyTaskFilter(b, q.Filter)
	if none, err := applyTaskScope(ctx, b); err != nil {
		return nil, err
	} else if none {
		return []taskdom.ViewCell{}, nil
	}
	if len(b.whereClauses) > 0 {
		where += " AND " + strings.Join(b.whereClauses, " AND ")
	}

	sum := "0"
	switch q.SumField {
	case "":
	case "story_points":
		sum = "tasks.story_points"
	default:
		keyP := b.placeholder() + "::text"
		b.args = append(b.args, q.SumField)
		sum = customFieldNumericExpr(keyP)
	}

	colKeys, _ := viewKeys(b, q.Column, "m")
	lane := "'" + taskdom.ViewNoSwimlane + "'"
	if q.Swimlane != nil {
		_, lane = viewKeys(b, *q.Swimlane, "m")
	}

	columnsOnly := ""
	if q.ColumnKeys != nil {
		if len(q.ColumnKeys) == 0 {
			return []taskdom.ViewCell{}, nil
		}
		in := make([]string, len(q.ColumnKeys))
		for i, k := range q.ColumnKeys {
			in[i] = b.placeholder()
			b.args = append(b.args, k)
		}
		columnsOnly = " WHERE c.k IN (" + strings.Join(in, ",") + ")"
	}

	// A cell's own limit, else the view's.
	limitP := b.placeholder() + "::int"
	b.args = append(b.args, q.Limit)
	limit := limitP
	if len(q.CellLimits) > 0 {
		var cases strings.Builder
		cases.WriteString("CASE")
		for cell, n := range q.CellLimits {
			colP := b.placeholder()
			b.args = append(b.args, cell.Column)
			laneP := b.placeholder()
			b.args = append(b.args, cell.Swimlane)
			nP := b.placeholder() + "::int"
			b.args = append(b.args, n)
			fmt.Fprintf(&cases, " WHEN col = %s AND lane = %s THEN %s", colP, laneP, nP)
		}
		cases.WriteString(" ELSE " + limitP + " END")
		limit = cases.String()
	}

	query := fmt.Sprintf(`WITH m AS (
			SELECT tasks.id, tasks.status_id, tasks.sprint_id, tasks.task_type_id, tasks.reporter_id,
				tasks.importance, tasks.tags, tasks.custom_fields,
				%s AS position, %s AS val, ROW_NUMBER() OVER (ORDER BY %s) AS ord
			%s WHERE %s
		), placed AS (
			SELECT m.id, m.position, m.val, m.ord, c.k AS col, %s AS lane
			FROM m CROSS JOIN LATERAL (%s) AS c(k)%s
		), ranked AS (
			SELECT id, position, col, lane,
				ROW_NUMBER() OVER (PARTITION BY col, lane ORDER BY ord) AS rn,
				COUNT(*) OVER (PARTITION BY col, lane) AS total,
				COALESCE(SUM(val) OVER (PARTITION BY col, lane), 0) AS field_sum
			FROM placed
		)
		SELECT id, position, col, lane, total, field_sum FROM ranked
		WHERE rn <= %s ORDER BY col, lane, rn`,
		position, sum, orderBy, fromClause, where, lane, colKeys, columnsOnly, limit)

	var rows []struct {
		ID       string   `db:"id"`
		Position *float64 `db:"position"`
		Col      string   `db:"col"`
		Lane     string   `db:"lane"`
		Total    int64    `db:"total"`
		FieldSum float64  `db:"field_sum"`
	}
	if err := r.db.SelectContext(ctx, &rows, query, b.args...); err != nil {
		return nil, fmt.Errorf("task repo: list view: %w", err)
	}

	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.ID)
	}
	byID, err := r.findViewTasks(ctx, ids)
	if err != nil {
		return nil, err
	}

	cells := []taskdom.ViewCell{}
	for _, row := range rows {
		t, ok := byID[row.ID]
		if !ok { // deleted since the first query
			continue
		}
		t.ViewPosition = row.Position
		if n := len(cells); n == 0 || cells[n-1].Column != row.Col || cells[n-1].Swimlane != row.Lane {
			cells = append(cells, taskdom.ViewCell{Column: row.Col, Swimlane: row.Lane, Total: row.Total, FieldSum: row.FieldSum})
		}
		cells[len(cells)-1].Tasks = append(cells[len(cells)-1].Tasks, t)
	}
	return cells, nil
}

// findViewTasks loads the tasks ListTaskView placed, keyed by id. A task may
// be in several cells: each id is loaded once.
func (r *TaskRepository) findViewTasks(ctx context.Context, ids []string) (map[string]*taskdom.Task, error) {
	byID := make(map[string]*taskdom.Task, len(ids))
	unique := make([]any, 0, len(ids))
	placeholders := make([]string, 0, len(ids))
	for _, id := range ids {
		if _, seen := byID[id]; seen {
			continue
		}
		byID[id] = nil
		unique = append(unique, id)
		placeholders = append(placeholders, fmt.Sprintf("$%d", len(unique)))
	}
	if len(unique) == 0 {
		return byID, nil
	}
	var records []taskRecord
	query := `SELECT ` + taskCols + ` FROM tasks WHERE deleted_at IS NULL AND id IN (` + strings.Join(placeholders, ",") + `)`
	if err := r.db.SelectContext(ctx, &records, query, unique...); err != nil {
		return nil, fmt.Errorf("task repo: list view tasks: %w", err)
	}
	tasks := make([]*taskdom.Task, 0, len(records))
	for i := range records {
		t, err := toTaskEntity(&records[i])
		if err != nil {
			return nil, err
		}
		tasks = append(tasks, t)
		byID[records[i].ID] = t
	}
	for id, t := range byID {
		if t == nil {
			delete(byID, id)
		}
	}
	if err := r.attachAssigneeIDs(ctx, tasks); err != nil {
		return nil, err
	}
	if err := r.attachSubtaskCounts(ctx, tasks); err != nil {
		return nil, err
	}
	return byID, nil
}
