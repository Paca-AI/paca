package importdom

import (
	"context"

	"github.com/google/uuid"
)

// JiraConnection is how to reach a Jira Cloud site.
type JiraConnection struct {
	Site  string
	Email string
	Token string
}

// JiraPreview describes a Jira project before it is imported.
type JiraPreview struct {
	Site        string
	Key         string
	Name        string
	Description string
	// IssueTypes and Statuses are the project's, by name.
	IssueTypes []string
	Statuses   []string
	// SuggestedPrefix is the task prefix the new project would get.
	SuggestedPrefix string
	// People are who can be assigned issues in the project, for choosing who
	// each one is here. PeopleUnavailable is set when Jira would not list
	// them to this account; PeopleTruncated when there were more than listed.
	People            []JiraPerson
	PeopleUnavailable bool
	PeopleTruncated   bool
}

// JiraPerson is a Jira account in a preview. Email is empty where Jira hides
// it. UserID and UserName are the user the import would match by email, if
// any.
type JiraPerson struct {
	AccountID string
	Name      string
	Email     string
	UserID    *uuid.UUID
	UserName  string
}

// StartJiraInput requests a Jira project import into a new project.
type StartJiraInput struct {
	Connection JiraConnection
	ProjectKey string
	// Name and TaskIDPrefix of the new project; empty means the Jira
	// project's name and key.
	Name         string
	TaskIDPrefix string
	Options      Options
	RequestedBy  uuid.UUID
}

// Service is the API-facing import contract. Running an import is the
// worker's job and not part of it.
type Service interface {
	// PreviewJira connects to Jira and describes the project.
	PreviewJira(ctx context.Context, conn JiraConnection, projectKey string) (*JiraPreview, error)
	// StartJira creates the project and queues the import into it.
	StartJira(ctx context.Context, in StartJiraInput) (*ProjectImport, error)
	// List returns the project's imports, newest first.
	List(ctx context.Context, projectID uuid.UUID) ([]*ProjectImport, error)
	// Get returns one of the project's imports.
	Get(ctx context.Context, projectID, importID uuid.UUID) (*ProjectImport, error)
	// Retry queues a failed import again; it continues where it stopped.
	Retry(ctx context.Context, projectID, importID uuid.UUID) (*ProjectImport, error)
}
