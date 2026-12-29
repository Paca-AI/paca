// Package importsvc implements project imports from other tools, Jira Cloud
// first: the API-facing preview, start, list and retry, and the worker-side
// Execute that reads the source and writes the new project a batch at a time.
package importsvc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Paca-AI/api/internal/apierr"
	importdom "github.com/Paca-AI/api/internal/domain/importer"
	projectdom "github.com/Paca-AI/api/internal/domain/project"
	taskdom "github.com/Paca-AI/api/internal/domain/task"
	userdom "github.com/Paca-AI/api/internal/domain/user"
	"github.com/Paca-AI/api/internal/events"
	"github.com/Paca-AI/api/internal/platform/atlassian"
	"github.com/Paca-AI/api/internal/platform/secret"
)

// jiraSource is the atlassian.Client surface an import uses.
type jiraSource interface {
	Connect(ctx context.Context) (atlassian.User, error)
	Project(ctx context.Context, key string) (atlassian.Project, error)
	ProjectStatuses(ctx context.Context, key string) ([]atlassian.IssueTypeStatuses, error)
	Priorities(ctx context.Context, projectID string) ([]atlassian.Priority, error)
	Fields(ctx context.Context) ([]atlassian.Field, error)
	ProjectIssueIDs(ctx context.Context, key, next string) (atlassian.IssueIDPage, error)
	Issues(ctx context.Context, ids []string) ([]atlassian.Issue, []atlassian.IssueError, error)
	Comments(ctx context.Context, issueID string) ([]atlassian.Comment, error)
	User(ctx context.Context, accountID string) (atlassian.User, error)
	ProjectUsers(ctx context.Context, key string) ([]atlassian.User, error)
	AttachmentContent(ctx context.Context, id string) (io.ReadCloser, error)
	AttachmentMediaID(ctx context.Context, id string) (string, error)
}

// fileStore keeps copied attachments: storage.S3Client.
type fileStore interface {
	PutObjectStream(ctx context.Context, bucket, key, contentType string, body io.Reader) (int64, error)
	DeleteObject(ctx context.Context, bucket, key string) error
}

// dialJira makes a client for a connection; tests replace it.
type dialJira func(conn importdom.JiraConnection) (jiraSource, error)

func dialAtlassian(conn importdom.JiraConnection) (jiraSource, error) {
	return atlassian.New(atlassian.Credentials{Site: conn.Site, Email: conn.Email, Token: conn.Token})
}

// projectCreator creates and deletes projects: projectsvc.Service.
type projectCreator interface {
	Create(ctx context.Context, in projectdom.CreateProjectInput) (*projectdom.Project, error)
	Delete(ctx context.Context, id uuid.UUID) error
}

// memberAdder adds people to a project: the member service, so that role
// caches learn of them.
type memberAdder interface {
	AddMember(ctx context.Context, projectID uuid.UUID, in projectdom.AddMemberInput) (*projectdom.ProjectMember, error)
}

// memberFinder finds a project member by account.
type memberFinder interface {
	FindMember(ctx context.Context, projectID, accountID uuid.UUID) (*projectdom.ProjectMember, error)
}

// userFinder finds Paca users.
type userFinder interface {
	FindByID(ctx context.Context, id uuid.UUID) (*userdom.User, error)
	FindByEmail(ctx context.Context, email string) (*userdom.User, error)
}

// schemaReader reads a project's statuses and task types.
type schemaReader interface {
	ListTaskStatuses(ctx context.Context, projectID uuid.UUID) ([]*taskdom.TaskStatus, error)
	ListTaskTypes(ctx context.Context, projectID uuid.UUID) ([]*taskdom.TaskType, error)
	ListCustomFieldDefinitions(ctx context.Context, projectID uuid.UUID) ([]*taskdom.CustomFieldDefinition, error)
}

// schemaCache holds copies of projects' statuses, types and custom fields.
type schemaCache interface {
	// ForgetSchema drops the project's copies, after the import wrote
	// around them.
	ForgetSchema(ctx context.Context, projectID uuid.UUID)
}

// ErrClaim wraps a failure to claim an import (the database was
// unreachable). The row is untouched and still pending, so the caller should
// leave the queue message unacked to have it replayed.
var ErrClaim = errors.New("import: claim")

// MemberRole is the project role people found in the source are added with.
const MemberRole = "Editor"

// Service implements importdom.Service and runs queued imports.
type Service struct {
	repo      importdom.Repository
	projects  projectCreator
	members   memberAdder
	finder    memberFinder
	users     userFinder
	schema    schemaReader
	enc       *secret.Encryptor
	publisher events.Publisher
	log       *slog.Logger
	dial      dialJira
	files     fileStore
	bucket    string
	cache     schemaCache
	now       func() time.Time
	// heartbeatEvery is how often a run records that it is alive.
	heartbeatEvery time.Duration
	// batchBytes is how much a batch of issues copies before it is written.
	batchBytes int64
}

var _ importdom.Service = (*Service)(nil)

// New returns a Service. enc keeps the source credentials while an import
// runs; with a nil enc, imports are refused.
func New(
	repo importdom.Repository,
	projects projectCreator,
	members memberAdder,
	finder memberFinder,
	users userFinder,
	schema schemaReader,
	enc *secret.Encryptor,
	publisher events.Publisher,
	log *slog.Logger,
) *Service {
	return &Service{
		repo: repo, projects: projects, members: members, finder: finder, users: users, schema: schema,
		enc: enc, publisher: publisher, log: log, dial: dialAtlassian, now: time.Now,
		heartbeatEvery: heartbeatEvery, batchBytes: defaultBatchBytes,
	}
}

// WithFiles gives imports somewhere to copy attachments to. Without it,
// attachments are left out and the report says so.
func (s *Service) WithFiles(store fileStore, bucket string) *Service {
	s.files, s.bucket = store, bucket
	return s
}

// WithSchemaCache names the cache to clear when an import adds to a
// project's statuses, types or custom fields.
func (s *Service) WithSchemaCache(c schemaCache) *Service {
	s.cache = c
	return s
}

// schemaChanged clears the cached schema of a project.
func (s *Service) schemaChanged(ctx context.Context, projectID uuid.UUID) {
	if s.cache != nil {
		s.cache.ForgetSchema(ctx, projectID)
	}
}

// PreviewJira implements importdom.Service.
func (s *Service) PreviewJira(ctx context.Context, conn importdom.JiraConnection, projectKey string) (*importdom.JiraPreview, error) {
	key := strings.ToUpper(strings.TrimSpace(projectKey))
	client, project, err := s.openJira(ctx, conn, key)
	if err != nil {
		return nil, err
	}
	statuses, err := client.ProjectStatuses(ctx, key)
	if err != nil {
		return nil, sourceError(err)
	}
	site, _ := atlassian.NormalizeSite(conn.Site)
	p := &importdom.JiraPreview{
		Site: site, Key: project.Key, Name: project.Name, Description: project.Description,
		SuggestedPrefix: prefixFromKey(project.Key),
	}
	for _, it := range project.IssueTypes {
		p.IssueTypes = appendUnique(p.IssueTypes, it.Name)
	}
	for _, it := range statuses {
		for _, st := range it.Statuses {
			p.Statuses = appendUnique(p.Statuses, st.Name)
		}
	}
	if err := s.previewPeople(ctx, client, key, p); err != nil {
		return nil, err
	}
	return p, nil
}

// previewPeople lists who can be assigned issues in the project, each with
// the user the import would match by email. An account that may not browse
// users gets an empty list, not an error: the import still matches by email.
func (s *Service) previewPeople(ctx context.Context, client jiraSource, key string, p *importdom.JiraPreview) error {
	users, err := client.ProjectUsers(ctx, key)
	if errors.Is(err, atlassian.ErrForbidden) || errors.Is(err, atlassian.ErrNotFound) {
		p.PeopleUnavailable = true
		return nil
	}
	if err != nil {
		return sourceError(err)
	}
	p.PeopleTruncated = len(users) >= atlassian.MaxProjectUsers
	p.People = []importdom.JiraPerson{}
	for _, u := range users {
		if u.AccountType == "app" {
			continue
		}
		person := importdom.JiraPerson{AccountID: u.AccountID, Name: strings.TrimSpace(u.DisplayName), Email: strings.TrimSpace(u.EmailAddress)}
		if person.Name == "" {
			person.Name = u.AccountID
		}
		found, err := s.matchByEmail(ctx, u)
		if err != nil {
			return err
		}
		if found != nil {
			person.UserID = &found.ID
			person.UserName = found.FullName
			if person.UserName == "" {
				person.UserName = found.Username
			}
		}
		p.People = append(p.People, person)
	}
	return nil
}

// matchByEmail is the user with a Jira account's email address, if Jira
// shows it and the account is a person's. Imports match people this way when
// no user was chosen for them.
func (s *Service) matchByEmail(ctx context.Context, u atlassian.User) (*userdom.User, error) {
	email := strings.TrimSpace(u.EmailAddress)
	if u.AccountType == "app" || email == "" {
		return nil, nil
	}
	found, err := s.users.FindByEmail(ctx, email)
	if errors.Is(err, userdom.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return found, nil
}

// StartJira implements importdom.Service.
func (s *Service) StartJira(ctx context.Context, in importdom.StartJiraInput) (*importdom.ProjectImport, error) {
	if s.enc == nil {
		return nil, apierr.New(apierr.CodeProjectImportUnavailable,
			"imports need an encryption key (ENCRYPTION_KEY) to keep the source credentials while they run")
	}
	// What can be checked here is, before anything is asked of Jira.
	for account, userID := range in.Options.People {
		if _, err := s.users.FindByID(ctx, userID); err != nil {
			if errors.Is(err, userdom.ErrNotFound) {
				return nil, apierr.New(apierr.CodeBadRequest, fmt.Sprintf("the user chosen for Jira account %s does not exist", account))
			}
			return nil, err
		}
	}
	key := strings.ToUpper(strings.TrimSpace(in.ProjectKey))
	_, project, err := s.openJira(ctx, in.Connection, key)
	if err != nil {
		return nil, err
	}
	site, _ := atlassian.NormalizeSite(in.Connection.Site)
	creds, err := s.sealCredentials(importdom.JiraConnection{Site: site, Email: in.Connection.Email, Token: in.Connection.Token})
	if err != nil {
		return nil, err
	}

	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = project.Name
	}
	prefix := strings.TrimSpace(in.TaskIDPrefix)
	if prefix == "" {
		prefix = prefixFromKey(project.Key)
	}
	requestedBy := in.RequestedBy
	created, err := s.projects.Create(ctx, projectdom.CreateProjectInput{
		Name: name, Description: project.Description, TaskIDPrefix: prefix, CreatedBy: &requestedBy,
	})
	if err != nil {
		return nil, err
	}

	now := s.now()
	imp := &importdom.ProjectImport{
		ID:          uuid.New(),
		ProjectID:   created.ID,
		RequestedBy: &requestedBy,
		Source:      importdom.SourceJira,
		SourceSite:  site,
		SourceKey:   project.Key,
		Status:      importdom.StatusPending,
		Phase:       importdom.PhaseSchema,
		Options:     in.Options,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if err := s.repo.Create(ctx, imp, creds); err != nil {
		// Without its import the new project is an empty shell.
		if derr := s.projects.Delete(context.WithoutCancel(ctx), created.ID); derr != nil {
			s.log.Error("project import: could not remove the project of an import that was not recorded",
				"project_id", created.ID, "err", derr)
		}
		return nil, err
	}
	if err := s.queue(ctx, imp.ID); err != nil {
		s.log.Error("project import: queue failed", "import_id", imp.ID, "err", err)
		if ferr := s.repo.MarkFailed(context.WithoutCancel(ctx), imp.ID, messageQueueFailed); ferr != nil {
			s.log.Error("project import: mark failed after queue error", "import_id", imp.ID, "err", ferr)
		}
		return s.repo.FindByID(context.WithoutCancel(ctx), imp.ID)
	}
	return imp, nil
}

// openJira connects and reads the project, turning the source's failures
// into API errors.
func (s *Service) openJira(ctx context.Context, conn importdom.JiraConnection, key string) (jiraSource, atlassian.Project, error) {
	if !atlassian.ValidProjectKey(key) {
		return nil, atlassian.Project{}, apierr.New(apierr.CodeImportSourceNotFound, "this is not a Jira project key, such as OPS")
	}
	client, err := s.dial(conn)
	if err != nil {
		return nil, atlassian.Project{}, sourceError(err)
	}
	if _, err := client.Connect(ctx); err != nil {
		return nil, atlassian.Project{}, sourceError(err)
	}
	project, err := client.Project(ctx, key)
	if err != nil {
		return nil, atlassian.Project{}, sourceError(err)
	}
	return client, project, nil
}

// List implements importdom.Service.
func (s *Service) List(ctx context.Context, projectID uuid.UUID) ([]*importdom.ProjectImport, error) {
	return s.repo.ListByProject(ctx, projectID)
}

// Get implements importdom.Service. An import of another project reads as
// not found, so ids cannot be probed across projects.
func (s *Service) Get(ctx context.Context, projectID, importID uuid.UUID) (*importdom.ProjectImport, error) {
	imp, err := s.repo.FindByID(ctx, importID)
	if errors.Is(err, importdom.ErrNotFound) || (err == nil && imp.ProjectID != projectID) {
		return nil, apierr.New(apierr.CodeProjectImportNotFound, "import not found")
	}
	return imp, err
}

// Retry implements importdom.Service.
func (s *Service) Retry(ctx context.Context, projectID, importID uuid.UUID) (*importdom.ProjectImport, error) {
	if _, err := s.Get(ctx, projectID, importID); err != nil {
		return nil, err
	}
	ok, err := s.repo.Retry(ctx, importID)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, apierr.New(apierr.CodeProjectImportNotRetryable, "only a failed import can be retried")
	}
	if err := s.queue(ctx, importID); err != nil {
		s.log.Error("project import: queue failed", "import_id", importID, "err", err)
		if ferr := s.repo.MarkFailed(context.WithoutCancel(ctx), importID, messageQueueFailed); ferr != nil {
			s.log.Error("project import: mark failed after queue error", "import_id", importID, "err", ferr)
		}
	}
	return s.repo.FindByID(context.WithoutCancel(ctx), importID)
}

func (s *Service) queue(ctx context.Context, id uuid.UUID) error {
	return s.publisher.Append(ctx, events.StreamProjectImports, events.TopicProjectImportRequested,
		map[string]string{"import_id": id.String()})
}

// RequeueStale queues again the imports whose worker stopped without
// finishing or releasing them, and returns how many there were.
func (s *Service) RequeueStale(ctx context.Context) (int, error) {
	ids, err := s.repo.RequeueStale(ctx, s.now().Add(-importdom.StaleAfter))
	if err != nil {
		return 0, err
	}
	for _, id := range ids {
		if err := s.queue(ctx, id); err != nil {
			// It stays pending and is found stale again next time.
			s.log.Warn("project import: requeue failed", "import_id", id, "err", err)
		}
	}
	return len(ids), nil
}

// credentials is what is kept, encrypted, while an import can run.
type credentials struct {
	Site  string `json:"site"`
	Email string `json:"email"`
	Token string `json:"token"`
}

func (s *Service) sealCredentials(conn importdom.JiraConnection) (string, error) {
	raw, err := json.Marshal(credentials(conn))
	if err != nil {
		return "", fmt.Errorf("import: encode credentials: %w", err)
	}
	sealed, err := s.enc.Encrypt(string(raw))
	if err != nil {
		return "", fmt.Errorf("import: encrypt credentials: %w", err)
	}
	return sealed, nil
}

// errCredentials is a stored credential this server cannot read, such as one
// sealed with an encryption key that has since changed. Retrying cannot help.
var errCredentials = errors.New("import: the stored credentials cannot be read")

func (s *Service) openCredentials(sealed string) (importdom.JiraConnection, error) {
	if s.enc == nil {
		return importdom.JiraConnection{}, fmt.Errorf("%w: no encryption key", errCredentials)
	}
	raw, err := s.enc.Decrypt(sealed)
	if err != nil {
		return importdom.JiraConnection{}, fmt.Errorf("%w: decrypt: %w", errCredentials, err)
	}
	var c credentials
	if err := json.Unmarshal([]byte(raw), &c); err != nil {
		return importdom.JiraConnection{}, fmt.Errorf("%w: decode: %w", errCredentials, err)
	}
	return importdom.JiraConnection(c), nil
}

// Messages recorded on a failed import. The cause itself is only logged: it
// can carry detail the person who started the import has no use for.
const (
	messageGeneric      = "The import stopped because of an error. Retry it to continue where it stopped."
	messageQueueFailed  = "The import could not be queued. Retry it to start it."
	messageUnauthorized = "Jira no longer accepts the email address and API token, or the account lost access to the project. Start a new import with a valid token."
	messageNotFound     = "The Jira project no longer exists, or the account can no longer see it."
	messageUnavailable  = "Jira could not be reached or answered with an error. Retry the import to continue where it stopped."
	messageCredentials  = "The saved Jira credentials can no longer be read, for example because the server's encryption key changed. Start a new import."
)

// sourceError turns a failure from Jira into an API error.
func sourceError(err error) error {
	switch {
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	case errors.Is(err, atlassian.ErrInvalidSite):
		return apierr.New(apierr.CodeImportSourceInvalid, "use the address of a Jira Cloud site, such as your-site.atlassian.net")
	case errors.Is(err, atlassian.ErrMissingCredentials):
		return apierr.New(apierr.CodeImportSourceInvalid, "an email address and an API token are required")
	case errors.Is(err, atlassian.ErrUnauthorized), errors.Is(err, atlassian.ErrForbidden):
		return apierr.New(apierr.CodeImportSourceUnauthorized, "Jira did not accept the email address and API token, or the account may not read this project")
	case errors.Is(err, atlassian.ErrNotFound):
		return apierr.New(apierr.CodeImportSourceNotFound, "Jira has no such project, or the account cannot see it")
	}
	return apierr.New(apierr.CodeImportSourceUnavailable, "Jira could not be reached or answered with an error; try again")
}

// failureMessage is what a failed import records for err.
func failureMessage(err error) string {
	switch {
	case errors.Is(err, atlassian.ErrUnauthorized), errors.Is(err, atlassian.ErrForbidden):
		return messageUnauthorized
	case errors.Is(err, atlassian.ErrNotFound):
		return messageNotFound
	case errors.Is(err, errCredentials):
		return messageCredentials
	}
	var jerr *atlassian.Error
	if errors.Is(err, atlassian.ErrUnavailable) || (errors.As(err, &jerr) && jerr.Status >= 500) {
		return messageUnavailable
	}
	return messageGeneric
}

var notPrefix = regexp.MustCompile(`[^A-Z0-9]`)

// prefixFromKey is the task prefix for a Jira key: Paca prefixes have no
// underscores and at most 10 characters.
func prefixFromKey(key string) string {
	p := notPrefix.ReplaceAllString(strings.ToUpper(key), "")
	if len(p) > 10 {
		p = p[:10]
	}
	if p == "" {
		return "PROJ"
	}
	return p
}

func appendUnique(list []string, s string) []string {
	if s == "" || slices.Contains(list, s) {
		return list
	}
	return append(list, s)
}
