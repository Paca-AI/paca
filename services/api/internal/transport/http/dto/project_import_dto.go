package dto

import (
	"time"

	"github.com/google/uuid"

	importdom "github.com/Paca-AI/api/internal/domain/importer"
)

// JiraConnectionRequest is how to reach a Jira Cloud site: its address, and
// the email address and API token of an account that can read the project.
type JiraConnectionRequest struct {
	Site     string `json:"site"`
	Email    string `json:"email"`
	APIToken string `json:"api_token"`
}

// JiraPreviewRequest is the body of POST /imports/jira/preview.
type JiraPreviewRequest struct {
	JiraConnectionRequest
	ProjectKey string `json:"project_key"`
}

// JiraPreviewResponse describes a Jira project before it is imported.
type JiraPreviewResponse struct {
	Site            string   `json:"site"`
	Key             string   `json:"key"`
	Name            string   `json:"name"`
	Description     string   `json:"description"`
	IssueTypes      []string `json:"issue_types"`
	Statuses        []string `json:"statuses"`
	SuggestedPrefix string   `json:"suggested_prefix"`
	// People are who can be assigned issues in the Jira project; user_id is
	// the user the import would match by email. people_unavailable is set
	// when Jira would not list them, people_truncated when it listed only
	// the first ones.
	People            []JiraPersonResponse `json:"people"`
	PeopleUnavailable bool                 `json:"people_unavailable"`
	PeopleTruncated   bool                 `json:"people_truncated"`
}

// JiraPersonResponse is a Jira account in a preview.
type JiraPersonResponse struct {
	AccountID string     `json:"account_id"`
	Name      string     `json:"name"`
	Email     string     `json:"email,omitempty"`
	UserID    *uuid.UUID `json:"user_id,omitempty"`
	UserName  string     `json:"user_name,omitempty"`
}

// JiraPreviewFromDomain maps a preview to its response.
func JiraPreviewFromDomain(p *importdom.JiraPreview) JiraPreviewResponse {
	out := JiraPreviewResponse{
		Site: p.Site, Key: p.Key, Name: p.Name, Description: p.Description,
		IssueTypes: nonNil(p.IssueTypes), Statuses: nonNil(p.Statuses), SuggestedPrefix: p.SuggestedPrefix,
		People: make([]JiraPersonResponse, 0, len(p.People)), PeopleUnavailable: p.PeopleUnavailable, PeopleTruncated: p.PeopleTruncated,
	}
	for _, person := range p.People {
		out.People = append(out.People, JiraPersonResponse{AccountID: person.AccountID, Name: person.Name, Email: person.Email, UserID: person.UserID, UserName: person.UserName})
	}
	return out
}

// StartJiraImportRequest is the body of POST /imports/jira.
type StartJiraImportRequest struct {
	JiraConnectionRequest
	ProjectKey string `json:"project_key"`
	// Name and TaskIDPrefix of the new project; empty means the Jira
	// project's name and key.
	Name         string `json:"name"`
	TaskIDPrefix string `json:"task_id_prefix"`
	// People maps Jira account ids to Paca user ids. Accounts not listed are
	// matched by email address where Jira shows it.
	People map[string]uuid.UUID `json:"people"`
}

// ProjectImportResponse is one import, its progress and its report. The
// source credentials are never returned.
type ProjectImportResponse struct {
	ID           uuid.UUID          `json:"id"`
	ProjectID    uuid.UUID          `json:"project_id"`
	RequestedBy  *uuid.UUID         `json:"requested_by,omitempty"`
	Source       string             `json:"source"`
	SourceSite   string             `json:"source_site"`
	SourceKey    string             `json:"source_key"`
	Status       string             `json:"status"`
	Phase        string             `json:"phase"`
	Progress     importdom.Progress `json:"progress"`
	Report       importdom.Report   `json:"report"`
	ErrorMessage *string            `json:"error_message,omitempty"`
	CreatedAt    time.Time          `json:"created_at"`
	UpdatedAt    time.Time          `json:"updated_at"`
	CompletedAt  *time.Time         `json:"completed_at,omitempty"`
}

// ProjectImportFromEntity maps an import to its response.
func ProjectImportFromEntity(i *importdom.ProjectImport) ProjectImportResponse {
	return ProjectImportResponse{
		ID: i.ID, ProjectID: i.ProjectID, RequestedBy: i.RequestedBy, Source: string(i.Source),
		SourceSite: i.SourceSite, SourceKey: i.SourceKey, Status: string(i.Status), Phase: string(i.Phase),
		Progress: i.Progress, Report: i.Report, ErrorMessage: i.ErrorMessage,
		CreatedAt: i.CreatedAt, UpdatedAt: i.UpdatedAt, CompletedAt: i.CompletedAt,
	}
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
