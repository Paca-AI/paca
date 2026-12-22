package dto

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"

	initiativedom "github.com/Paca-AI/api/internal/domain/initiative"
)

// dayLayout is how initiative dates, which are calendar days, are written.
const dayLayout = "2006-01-02"

// OptionalDate is a settable calendar day, read from "YYYY-MM-DD" or an
// RFC 3339 timestamp (whose date is kept).
type OptionalDate struct {
	Set   bool
	Value *time.Time
}

// UnmarshalJSON implements json.Unmarshaler.
func (o *OptionalDate) UnmarshalJSON(data []byte) error {
	o.Set = true
	if string(data) == "null" {
		o.Value = nil
		return nil
	}
	var s string
	if err := json.Unmarshal(data, &s); err != nil {
		return fmt.Errorf("invalid date value: %w", err)
	}
	t, err := time.Parse(dayLayout, s)
	if err != nil {
		if t, err = time.Parse(time.RFC3339, s); err != nil {
			return fmt.Errorf("invalid date value %q", s)
		}
	}
	o.Value = &t
	return nil
}

// Ptr is nil when absent and points at nil when explicitly null.
func (o OptionalDate) Ptr() **time.Time {
	if !o.Set {
		return nil
	}
	return &o.Value
}

// OptionalFloat is a settable, nullable number.
type OptionalFloat struct {
	Set   bool
	Value *float64
}

// UnmarshalJSON implements json.Unmarshaler.
func (o *OptionalFloat) UnmarshalJSON(data []byte) error {
	o.Set = true
	if string(data) == "null" {
		o.Value = nil
		return nil
	}
	var f float64
	if err := json.Unmarshal(data, &f); err != nil {
		return fmt.Errorf("invalid number value: %w", err)
	}
	o.Value = &f
	return nil
}

// Ptr is nil when absent and points at nil when explicitly null.
func (o OptionalFloat) Ptr() **float64 {
	if !o.Set {
		return nil
	}
	return &o.Value
}

// InitiativeMetricRequest changes parts of the success metric.
type InitiativeMetricRequest struct {
	Name     OptionalString `json:"name"`
	Unit     OptionalString `json:"unit"`
	Baseline OptionalFloat  `json:"baseline"`
	Target   OptionalFloat  `json:"target"`
	Current  OptionalFloat  `json:"current"`
}

// OptionalMetric tells an absent "metric" from an explicit null.
type OptionalMetric struct {
	Set   bool
	Value *InitiativeMetricRequest
}

// UnmarshalJSON implements json.Unmarshaler.
func (o *OptionalMetric) UnmarshalJSON(data []byte) error {
	o.Set = true
	if string(data) == "null" {
		o.Value = nil
		return nil
	}
	o.Value = &InitiativeMetricRequest{}
	return json.Unmarshal(data, o.Value)
}

// Patch is the domain form of the parts that were sent.
func (o OptionalMetric) Patch() initiativedom.MetricPatch {
	if o.Value == nil {
		return initiativedom.MetricPatch{}
	}
	m := o.Value
	return initiativedom.MetricPatch{
		Name: m.Name.Ptr(), Unit: m.Unit.Ptr(), Baseline: m.Baseline.Ptr(),
		Target: m.Target.Ptr(), Current: m.Current.Ptr(),
	}
}

// CreateInitiativeRequest is the body of POST /initiatives.
type CreateInitiativeRequest struct {
	Title       string               `json:"title"`
	Description OptionalJSON         `json:"description"`
	Status      initiativedom.Status `json:"status"`
	Importance  int                  `json:"importance"`
	OwnerID     *uuid.UUID           `json:"owner_id"`
	StartDate   OptionalDate         `json:"start_date"`
	TargetDate  OptionalDate         `json:"target_date"`
	Metric      OptionalMetric       `json:"metric"`
}

// UpdateInitiativeRequest is the body of PATCH /initiatives/{initiativeId}.
// Only the fields sent are changed; null clears.
type UpdateInitiativeRequest struct {
	Title       *string               `json:"title"`
	Description OptionalJSON          `json:"description"`
	Status      *initiativedom.Status `json:"status"`
	Importance  *int                  `json:"importance"`
	OwnerID     OptionalUUID          `json:"owner_id"`
	StartDate   OptionalDate          `json:"start_date"`
	TargetDate  OptionalDate          `json:"target_date"`
	Metric      OptionalMetric        `json:"metric"`
}

// InitiativeOwnerResponse names the owner.
type InitiativeOwnerResponse struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

// InitiativeMetricResponse is the success metric and its progress.
type InitiativeMetricResponse struct {
	Name      *string    `json:"name"`
	Unit      *string    `json:"unit"`
	Baseline  *float64   `json:"baseline"`
	Target    *float64   `json:"target"`
	Current   *float64   `json:"current"`
	UpdatedAt *time.Time `json:"updated_at"`
	// Progress is the raw ratio, which can be below 0 or above 1.
	Progress *float64 `json:"progress"`
}

// InitiativeProjectWorkResponse is one participating project's share.
type InitiativeProjectWorkResponse struct {
	ProjectID    uuid.UUID `json:"project_id"`
	Name         string    `json:"name"`
	TaskIDPrefix string    `json:"task_id_prefix"`
	Total        int       `json:"total"`
	Done         int       `json:"done"`
}

// InitiativeWorkResponse is the progress of the readable linked work.
type InitiativeWorkResponse struct {
	Total    int                             `json:"total"`
	Done     int                             `json:"done"`
	Partial  bool                            `json:"partial"`
	Projects []InitiativeProjectWorkResponse `json:"projects"`
}

// InitiativeResponse is the public representation of an initiative.
type InitiativeResponse struct {
	ID          uuid.UUID                `json:"id"`
	Title       string                   `json:"title"`
	Description json.RawMessage          `json:"description,omitempty"`
	Status      initiativedom.Status     `json:"status"`
	Importance  int                      `json:"importance"`
	OwnerID     *uuid.UUID               `json:"owner_id"`
	Owner       *InitiativeOwnerResponse `json:"owner"`
	StartDate   *string                  `json:"start_date"`
	TargetDate  *string                  `json:"target_date"`
	Metric      InitiativeMetricResponse `json:"metric"`
	Work        InitiativeWorkResponse   `json:"work"`
	CreatedAt   time.Time                `json:"created_at"`
	UpdatedAt   time.Time                `json:"updated_at"`
}

func formatDay(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := t.UTC().Format(dayLayout)
	return &s
}

// InitiativeFromEntity maps an initiative and its work to the response.
func InitiativeFromEntity(in *initiativedom.Initiative, work initiativedom.Work) InitiativeResponse {
	projects := make([]InitiativeProjectWorkResponse, 0, len(work.Projects))
	for _, p := range work.Projects {
		projects = append(projects, InitiativeProjectWorkResponse(p))
	}
	out := InitiativeResponse{
		ID:          in.ID,
		Title:       in.Title,
		Description: in.Description,
		Status:      in.Status,
		Importance:  in.Importance,
		StartDate:   formatDay(in.StartDate),
		TargetDate:  formatDay(in.TargetDate),
		Metric: InitiativeMetricResponse{
			Name: in.Metric.Name, Unit: in.Metric.Unit, Baseline: in.Metric.Baseline,
			Target: in.Metric.Target, Current: in.Metric.Current, UpdatedAt: in.Metric.UpdatedAt,
			Progress: in.Metric.Progress(),
		},
		Work:      InitiativeWorkResponse{Total: work.Total, Done: work.Done, Partial: work.Partial, Projects: projects},
		CreatedAt: in.CreatedAt,
		UpdatedAt: in.UpdatedAt,
	}
	if in.Owner != nil {
		out.OwnerID = &in.Owner.ID
		out.Owner = &InitiativeOwnerResponse{ID: in.Owner.ID, Name: in.Owner.Name}
	}
	return out
}

// TaskInitiativeResponse is a link on the task detail page.
type TaskInitiativeResponse struct {
	ID        uuid.UUID `json:"id"`
	Title     string    `json:"title"`
	Inherited bool      `json:"inherited"`
}

// InitiativeTaskResponse is a directly linked task: the full task, its key,
// and the progress of the leaf tasks under it.
type InitiativeTaskResponse struct {
	TaskResponse
	Key      string `json:"key"`
	Progress struct {
		Total int `json:"total"`
		Done  int `json:"done"`
	} `json:"progress"`
}

// InitiativeTaskFromEntity maps a linked task.
func InitiativeTaskFromEntity(lt *initiativedom.LinkedTask) InitiativeTaskResponse {
	out := InitiativeTaskResponse{TaskResponse: TaskFromEntity(lt.Task)}
	if lt.TaskIDPrefix != "" {
		out.Key = fmt.Sprintf("%s-%d", lt.TaskIDPrefix, lt.Task.TaskNumber)
	} else {
		out.Key = fmt.Sprintf("#%d", lt.Task.TaskNumber)
	}
	out.Progress.Total, out.Progress.Done = lt.Total, lt.Done
	return out
}
