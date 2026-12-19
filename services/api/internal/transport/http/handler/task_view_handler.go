package handler

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/Paca-AI/api/internal/apierr"
	taskdom "github.com/Paca-AI/api/internal/domain/task"
	"github.com/Paca-AI/api/internal/platform/authz/iam"
	"github.com/Paca-AI/api/internal/transport/http/dto"
	"github.com/Paca-AI/api/internal/transport/http/presenter"
)

const (
	defaultViewLimit = 20
	maxViewLimit     = 200
	// A cell's limit may go past a page: it is what the caller has already
	// loaded into the cell, page by page.
	maxViewCellLimit  = 1000
	maxViewCellLimits = 500
)

type viewCellLimitParam struct {
	Column   string `json:"column"`
	Swimlane string `json:"swimlane"`
	Limit    int    `json:"limit"`
}

type viewColumnResponse struct {
	Key      string   `json:"key"`
	Label    string   `json:"label,omitempty"`
	Total    int64    `json:"total"`
	FieldSum *float64 `json:"field_sum"`
}

type viewLaneResponse struct {
	Key   string `json:"key"`
	Label string `json:"label"`
}

type viewCellResponse struct {
	Column     string             `json:"column"`
	Swimlane   string             `json:"swimlane"`
	Items      []dto.TaskResponse `json:"items"`
	Total      int64              `json:"total"`
	NextCursor *string            `json:"next_cursor"`
}

// hasDataColumns reports whether a dimension's groups come from the data, so
// only the server can list them.
func hasDataColumns(d taskdom.ViewDimension) bool {
	switch d.By {
	case taskdom.GroupByTags, taskdom.GroupByAssignee, taskdom.GroupByReporter:
		return true
	}
	switch d.FieldType {
	case "", "select", "multi_select", "boolean":
		return false
	}
	return true
}

// GetTaskView handles GET /projects/:projectId/tasks/view: a board or table
// view in one request. It returns the first tasks of every non-empty column ×
// swimlane cell; a cell's next page is ListTasks with group_by/group_key,
// swimlane_by/swimlane_key and the cell's next_cursor.
//
// It accepts ListTasks' filters, sort_by, view_id, sum_field and include, and:
//   - column_by=<dimension> (default status), swimlane_by=<dimension>
//   - limit=<1-200> (tasks per cell, default 20)
//   - cell_limits=<json> (array of {"column","swimlane","limit"}: the cells
//     to return more or fewer tasks of, so a refetch keeps their depth)
//   - column_keys=<json> (array: only these columns' cells; ignored when the
//     columns come from the data)
//   - column_keys=<json> (array: only these columns' cells; ignored when the
//     columns come from the data)
//
// "columns" counts and sums each column that has tasks, and labels and orders
// those of a dimension whose columns come from the data ("swimlanes" does the
// same for such a swimlane dimension). The "no value" group is never listed
// among those.
func (h *TaskHandler) GetTaskView(w http.ResponseWriter, r *http.Request) {
	projectID, err := parseProjectID(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}
	query := r.URL.Query()
	q := taskdom.ViewQuery{Limit: defaultViewLimit}
	if raw := query.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > maxViewLimit {
			presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, fmt.Sprintf("limit must be an integer between 1 and %d", maxViewLimit)))
			return
		}
		q.Limit = n
	}
	include, err := parseTaskInclude(r)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	q.Column.By = strings.TrimSpace(query.Get("column_by"))
	if q.Column.By == "" {
		q.Column.By = taskdom.GroupByStatus
	}
	if q.Column.FieldType, err = h.groupFieldType(r.Context(), projectID, q.Column.By); err != nil {
		presenter.Error(w, r, err)
		return
	}
	if by := strings.TrimSpace(query.Get("swimlane_by")); by != "" && by != "none" {
		lane := taskdom.ViewDimension{By: by}
		if lane.FieldType, err = h.groupFieldType(r.Context(), projectID, by); err != nil {
			presenter.Error(w, r, err)
			return
		}
		q.Swimlane = &lane
	}
	if raw := query.Get("cell_limits"); raw != "" {
		var limits []viewCellLimitParam
		if err := json.Unmarshal([]byte(raw), &limits); err != nil || len(limits) > maxViewCellLimits {
			presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "invalid cell_limits"))
			return
		}
		q.CellLimits = make(map[taskdom.ViewCellKey]int, len(limits))
		for _, l := range limits {
			if l.Limit < 1 {
				presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "invalid cell_limits"))
				return
			}
			q.CellLimits[taskdom.ViewCellKey{Column: l.Column, Swimlane: l.Swimlane}] = min(l.Limit, maxViewCellLimit)
		}
	}

	// The groups are chosen by the view, not filtered to by the caller.
	if q.Filter, err = h.parseTaskFilter(r, projectID); err != nil {
		presenter.Error(w, r, err)
		return
	}
	q.Filter.Group, q.Filter.Lane = nil, nil
	q.Sort = parseTaskSort(r.Context(), h.svc, projectID, query.Get("sort_by"))
	if field := strings.TrimSpace(query.Get("sum_field")); field != "count" {
		q.SumField = field
	}

	scopeCtx, err := scopedContext(r, h.listScoper, iam.ActionTasksRead, projectID, "task")
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	positions := map[uuid.UUID]*string{}
	if raw := query.Get("view_id"); raw != "" {
		viewID, err := uuid.Parse(raw)
		if err != nil {
			presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "invalid view_id"))
			return
		}
		saved, err := h.viewSvc.ListTaskPositions(scopeCtx, projectID, viewID)
		if err != nil {
			presenter.Error(w, r, err)
			return
		}
		for _, p := range saved {
			positions[p.TaskID] = p.GroupKey
		}
		if q.Sort.By == "" {
			q.Sort.By = "view_position"
			q.Sort.ViewID = &viewID
		}
	}

	// The caller may show only some of a fixed dimension's columns (the sprints
	// loaded so far).
	if raw := query.Get("column_keys"); raw != "" {
		if err := json.Unmarshal([]byte(raw), &q.ColumnKeys); err != nil || len(q.ColumnKeys) > maxViewCellLimits {
			presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "invalid column_keys"))
			return
		}
	}

	// The caller may show only some of a fixed dimension's columns (the sprints
	// loaded so far).
	if raw := query.Get("column_keys"); raw != "" {
		if err := json.Unmarshal([]byte(raw), &q.ColumnKeys); err != nil || len(q.ColumnKeys) > maxViewCellLimits {
			presenter.Error(w, r, apierr.New(apierr.CodeBadRequest, "invalid column_keys"))
			return
		}
	}

	truncated := false
	// listGroups lists a data dimension's groups, capped.
	listGroups := func(by string) ([]taskdom.GroupColumn, error) {
		groups, err := h.svc.ListGroupColumns(scopeCtx, projectID, q.Filter, by)
		if len(groups) > taskdom.MaxGroupColumns {
			groups, truncated = groups[:taskdom.MaxGroupColumns], true
		}
		return groups, err
	}

	var columnGroups []taskdom.GroupColumn
	if hasDataColumns(q.Column) {
		if columnGroups, err = listGroups(q.Column.By); err != nil {
			presenter.Error(w, r, err)
			return
		}
		// The cells of columns left off the list are of no use to the caller.
		q.ColumnKeys = []string{taskdom.GroupKeyNone}
		if q.Column.By == taskdom.GroupByAssignee {
			q.ColumnKeys = []string{taskdom.GroupKeyUnassigned}
		}
		for _, g := range columnGroups {
			q.ColumnKeys = append(q.ColumnKeys, g.Key)
		}
	}
	columnsTruncated := truncated
	lanes := []viewLaneResponse{}
	if q.Swimlane != nil && hasDataColumns(*q.Swimlane) {
		groups, err := listGroups(q.Swimlane.By)
		if err != nil {
			presenter.Error(w, r, err)
			return
		}
		for _, g := range groups {
			lanes = append(lanes, viewLaneResponse{Key: g.Key, Label: g.Label})
		}
	}

	cells, err := h.svc.ListTaskView(scopeCtx, projectID, q)
	if err != nil {
		presenter.Error(w, r, err)
		return
	}

	// Every task once, so people are resolved in one go.
	var tasks []*taskdom.Task
	index := map[uuid.UUID]int{}
	for _, c := range cells {
		for _, t := range c.Tasks {
			if _, ok := index[t.ID]; !ok {
				index[t.ID] = len(tasks)
				tasks = append(tasks, t)
			}
		}
	}
	items := make([]dto.TaskResponse, len(tasks))
	for i, t := range tasks {
		items[i] = dto.TaskFromEntity(t)
		if groupKey, ok := positions[t.ID]; ok {
			items[i].ViewPosition = t.ViewPosition
			items[i].ViewGroupKey = groupKey
		}
	}
	if include.people {
		if err := h.attachPeople(scopeCtx, tasks, items); err != nil {
			presenter.Error(w, r, err)
			return
		}
	}

	summed := q.SumField != ""
	columns := []*viewColumnResponse{}
	byKey := map[string]*viewColumnResponse{}
	addColumn := func(key, label string) *viewColumnResponse {
		c, ok := byKey[key]
		if !ok {
			c = &viewColumnResponse{Key: key, Label: label}
			if summed {
				c.FieldSum = new(float64)
			}
			byKey[key] = c
			columns = append(columns, c)
		}
		return c
	}
	for _, g := range columnGroups {
		addColumn(g.Key, g.Label)
	}
	out := make([]viewCellResponse, len(cells))
	for i, c := range cells {
		column := addColumn(c.Column, "")
		column.Total += c.Total
		if summed {
			*column.FieldSum += c.FieldSum
		}
		cell := viewCellResponse{Column: c.Column, Swimlane: c.Swimlane, Total: c.Total, Items: make([]dto.TaskResponse, len(c.Tasks))}
		for j, t := range c.Tasks {
			cell.Items[j] = items[index[t.ID]]
		}
		if c.Total > int64(len(c.Tasks)) && len(c.Tasks) > 0 {
			cursor := taskdom.EncodeTaskCursor(c.Tasks[len(c.Tasks)-1], q.Sort)
			cell.NextCursor = &cursor
		}
		out[i] = cell
	}

	presenter.OK(w, r, map[string]any{
		"columns":   columns,
		"swimlanes": lanes,
		"cells":     out,
		"truncated": columnsTruncated,
	})
}
