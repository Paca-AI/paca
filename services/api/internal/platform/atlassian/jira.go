package atlassian

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
)

// User is an Atlassian account. EmailAddress is empty unless the person's
// privacy settings show it.
type User struct {
	AccountID    string `json:"accountId"`
	AccountType  string `json:"accountType"` // "atlassian", "app" or "customer"
	DisplayName  string `json:"displayName"`
	EmailAddress string `json:"emailAddress"`
	Active       bool   `json:"active"`
}

// Project is a Jira project.
type Project struct {
	ID          string      `json:"id"`
	Key         string      `json:"key"`
	Name        string      `json:"name"`
	Description string      `json:"description"`
	Simplified  bool        `json:"simplified"` // team-managed
	IssueTypes  []IssueType `json:"issueTypes"`
}

// IssueType is a kind of issue. HierarchyLevel is 1 for an epic, 0 for a
// standard issue and -1 for a subtask.
type IssueType struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Subtask        bool   `json:"subtask"`
	HierarchyLevel int    `json:"hierarchyLevel"`
}

// Status is a workflow status.
type Status struct {
	ID             string         `json:"id"`
	Name           string         `json:"name"`
	StatusCategory StatusCategory `json:"statusCategory"`
}

// StatusCategory groups statuses. Key is "new", "indeterminate" or "done".
type StatusCategory struct {
	Key string `json:"key"`
}

// IssueTypeStatuses lists the statuses an issue type can be in.
type IssueTypeStatuses struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Subtask  bool     `json:"subtask"`
	Statuses []Status `json:"statuses"`
}

// Priority is an issue priority.
type Priority struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Field is a system or custom issue field.
type Field struct {
	ID     string       `json:"id"` // what Issue.Raw is keyed by
	Key    string       `json:"key"`
	Name   string       `json:"name"`
	Custom bool         `json:"custom"`
	Schema *FieldSchema `json:"schema"`
}

// FieldSchema describes a field's values. Custom names the type of a custom
// field, such as SprintFieldType.
type FieldSchema struct {
	Type   string `json:"type"`
	Items  string `json:"items"`
	Custom string `json:"custom"`
	System string `json:"system"`
}

// SprintFieldType is FieldSchema.Custom of the field that holds an issue's
// sprints; read its value with ParseSprints.
const SprintFieldType = "com.pyxis.greenhopper.jira:gh-sprint"

// Sprint is a sprint as an issue's sprint field holds it.
type Sprint struct {
	ID           int64  `json:"id"`
	BoardID      int64  `json:"boardId"`
	Name         string `json:"name"`
	State        string `json:"state"` // "future", "active" or "closed"
	Goal         string `json:"goal"`
	StartDate    Time   `json:"startDate"`
	EndDate      Time   `json:"endDate"`
	CompleteDate Time   `json:"completeDate"`
}

// ParseSprints reads the value of a sprint field (see SprintFieldType).
func ParseSprints(raw json.RawMessage) ([]Sprint, error) {
	var sprints []Sprint
	if len(raw) == 0 {
		return nil, nil
	}
	if err := json.Unmarshal(raw, &sprints); err != nil {
		return nil, fmt.Errorf("atlassian: sprint field: %w", err)
	}
	return sprints, nil
}

// Issue is a Jira issue. Fields holds the system fields the importer reads;
// Raw holds every field as Jira sent it, keyed by field id, for custom fields.
type Issue struct {
	ID     string
	Key    string
	Fields IssueFields
	Raw    map[string]json.RawMessage
}

// IssueFields are an issue's system fields.
type IssueFields struct {
	Summary string `json:"summary"`
	// Description is an Atlassian Document Format document, or null.
	Description json.RawMessage `json:"description"`
	IssueType   *IssueType      `json:"issuetype"`
	Status      *Status         `json:"status"`
	Priority    *Priority       `json:"priority"`
	Assignee    *User           `json:"assignee"`
	Reporter    *User           `json:"reporter"`
	Creator     *User           `json:"creator"`
	Parent      *IssueRef       `json:"parent"`
	Labels      []string        `json:"labels"`
	Created     Time            `json:"created"`
	Updated     Time            `json:"updated"`
	Resolved    Time            `json:"resolutiondate"`
	DueDate     Time            `json:"duedate"`
	IssueLinks  []IssueLink     `json:"issuelinks"`
	// Comment holds the first comments only; when Total is higher, read
	// them all with Comments.
	Comment     *CommentPage `json:"comment"`
	Attachments []Attachment `json:"attachment"`
}

// IssueRef points at another issue.
type IssueRef struct {
	ID  string `json:"id"`
	Key string `json:"key"`
}

// IssueLink relates the issue to another one, and exactly one of InwardIssue
// and OutwardIssue is set. With OutwardIssue, the issue Type.Outward it (for
// "Blocks": the issue blocks OutwardIssue). With InwardIssue, the issue
// Type.Inward it (the issue is blocked by InwardIssue).
type IssueLink struct {
	ID           string    `json:"id"`
	Type         LinkType  `json:"type"`
	InwardIssue  *IssueRef `json:"inwardIssue"`
	OutwardIssue *IssueRef `json:"outwardIssue"`
}

// LinkType is a kind of issue link, such as Name "Blocks", Outward "blocks",
// Inward "is blocked by".
type LinkType struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Inward  string `json:"inward"`
	Outward string `json:"outward"`
}

// CommentPage is a page of an issue's comments.
type CommentPage struct {
	Comments   []Comment `json:"comments"`
	StartAt    int       `json:"startAt"`
	MaxResults int       `json:"maxResults"`
	Total      int       `json:"total"`
}

// Comment is an issue comment.
type Comment struct {
	ID     string `json:"id"`
	Author *User  `json:"author"`
	// Body is an Atlassian Document Format document.
	Body    json.RawMessage `json:"body"`
	Created Time            `json:"created"`
	Updated Time            `json:"updated"`
	// Visibility restricts the comment to a group or project role; nil when
	// everyone who sees the issue sees it.
	Visibility *Visibility `json:"visibility"`
	// JSDPublic is false for an internal note on a service desk request.
	JSDPublic *bool `json:"jsdPublic"`
}

// Visibility restricts a comment. Type is "group" or "role".
type Visibility struct {
	Type  string `json:"type"`
	Value string `json:"value"`
}

// Attachment is a file attached to an issue.
type Attachment struct {
	ID       string `json:"id"`
	Filename string `json:"filename"`
	MimeType string `json:"mimeType"`
	Size     int64  `json:"size"`
	Created  Time   `json:"created"`
	Author   *User  `json:"author"`
}

// UnmarshalJSON decodes the fields twice: typed into Fields, as they are
// into Raw.
func (i *Issue) UnmarshalJSON(data []byte) error {
	var aux struct {
		ID     string          `json:"id"`
		Key    string          `json:"key"`
		Fields json.RawMessage `json:"fields"`
	}
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	*i = Issue{ID: aux.ID, Key: aux.Key}
	if len(aux.Fields) == 0 || string(aux.Fields) == "null" {
		return nil
	}
	if err := json.Unmarshal(aux.Fields, &i.Fields); err != nil {
		return fmt.Errorf("issue %s: %w", aux.Key, err)
	}
	return json.Unmarshal(aux.Fields, &i.Raw)
}

// IssueError is an issue that a bulk fetch could not return because of a
// temporary error or because the response would have been too large.
type IssueError struct {
	ID      string `json:"id"`
	Message string `json:"errorMessage"`
}

// Myself returns the account the client authenticates as.
func (c *Client) Myself(ctx context.Context) (User, error) {
	var u User
	err := c.get(ctx, "/rest/api/3/myself", nil, &u)
	return u, err
}

// User returns an account by id, for one seen only in a mention.
func (c *Client) User(ctx context.Context, accountID string) (User, error) {
	var u User
	err := c.get(ctx, "/rest/api/3/user", url.Values{"accountId": {accountID}}, &u)
	return u, err
}

// MaxProjectUsers is the most people ProjectUsers returns.
const MaxProjectUsers = 2000

// ProjectUsers returns the people who can be assigned issues in a project,
// at most MaxProjectUsers. Jira shows their email address only where their
// profile allows it.
func (c *Client) ProjectUsers(ctx context.Context, key string) ([]User, error) {
	if err := checkKey(key); err != nil {
		return nil, err
	}
	const pageSize = 100
	var out []User
	for len(out) < MaxProjectUsers {
		var page []User
		query := url.Values{
			"project":    {key},
			"startAt":    {strconv.Itoa(len(out))},
			"maxResults": {strconv.Itoa(pageSize)},
		}
		if err := c.get(ctx, "/rest/api/3/user/assignable/search", query, &page); err != nil {
			return nil, err
		}
		out = append(out, page...)
		// Jira may return fewer than asked for before the end, so only an
		// empty page ends the list.
		if len(page) == 0 {
			break
		}
	}
	if len(out) > MaxProjectUsers {
		out = out[:MaxProjectUsers]
	}
	return out, nil
}

// projectKey matches what Jira allows as a project key, which keeps a key
// safe to put in a path and a JQL string.
var projectKey = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,254}$`)

// ValidProjectKey reports whether key has the form of a Jira project key.
func ValidProjectKey(key string) bool { return projectKey.MatchString(key) }

func checkKey(key string) error {
	if !ValidProjectKey(key) {
		return fmt.Errorf("atlassian: %q is not a Jira project key", key)
	}
	return nil
}

// Project returns a project and its issue types.
func (c *Client) Project(ctx context.Context, key string) (Project, error) {
	var p Project
	if err := checkKey(key); err != nil {
		return p, err
	}
	err := c.get(ctx, "/rest/api/3/project/"+key, nil, &p)
	return p, err
}

// ProjectStatuses returns the statuses of each of the project's issue types.
func (c *Client) ProjectStatuses(ctx context.Context, key string) ([]IssueTypeStatuses, error) {
	var out []IssueTypeStatuses
	if err := checkKey(key); err != nil {
		return nil, err
	}
	err := c.get(ctx, "/rest/api/3/project/"+key+"/statuses", nil, &out)
	return out, err
}

// Priorities returns the priorities the project uses.
func (c *Client) Priorities(ctx context.Context, projectID string) ([]Priority, error) {
	var out []Priority
	for start := 0; ; {
		var page struct {
			Values []Priority `json:"values"`
			IsLast bool       `json:"isLast"`
		}
		query := url.Values{
			"projectId":  {projectID},
			"startAt":    {strconv.Itoa(start)},
			"maxResults": {"100"},
		}
		if err := c.get(ctx, "/rest/api/3/priority/search", query, &page); err != nil {
			return nil, err
		}
		out = append(out, page.Values...)
		if page.IsLast || len(page.Values) == 0 {
			return out, nil
		}
		start += len(page.Values)
	}
}

// Fields returns every issue field the account can see.
func (c *Client) Fields(ctx context.Context) ([]Field, error) {
	var out []Field
	err := c.get(ctx, "/rest/api/3/field", nil, &out)
	return out, err
}

// IssueIDPage is one page of a project's issues, by id and key.
type IssueIDPage struct {
	Issues []IssueRef
	// Next continues the listing; empty on the last page.
	Next string
}

// ProjectIssueIDs lists a project's issues by id and key, in key order, a page
// at a time: pass the previous page's Next, or "" to start.
func (c *Client) ProjectIssueIDs(ctx context.Context, key, next string) (IssueIDPage, error) {
	if err := checkKey(key); err != nil {
		return IssueIDPage{}, err
	}
	body := map[string]any{
		"jql":        fmt.Sprintf("project = %q ORDER BY key ASC", key),
		"fields":     []string{"id"},
		"maxResults": 5000, // Jira's limit for a listing of ids
	}
	if next != "" {
		body["nextPageToken"] = next
	}
	var page struct {
		Issues        []IssueRef `json:"issues"`
		NextPageToken string     `json:"nextPageToken"`
		IsLast        bool       `json:"isLast"`
	}
	if err := c.post(ctx, "/rest/api/3/search/jql", body, &page); err != nil {
		return IssueIDPage{}, err
	}
	out := IssueIDPage{Issues: page.Issues}
	if !page.IsLast {
		out.Next = page.NextPageToken
	}
	return out, nil
}

// issuesPerFetch is the most issues a bulk fetch of all fields returns.
const issuesPerFetch = 100

// issueAttempts is how many bulk fetches in a row may return none of the
// issues asked for before they are given up.
const issueAttempts = 3

// Issues returns the issues with the given ids, with all their fields. Those
// that Jira reports an error for are asked for again; the ones that keep
// failing come back as IssueErrors. Issues that don't exist or that the
// account can't see are in neither list: Jira leaves them out.
func (c *Client) Issues(ctx context.Context, ids []string) ([]Issue, []IssueError, error) {
	var (
		issues []Issue
		failed []IssueError
	)
	for start := 0; start < len(ids); start += issuesPerFetch {
		pending := ids[start:min(start+issuesPerFetch, len(ids))]
		for attempt := 1; len(pending) > 0; attempt++ {
			got, errs, err := c.bulkFetch(ctx, pending)
			if err != nil {
				return nil, nil, err
			}
			issues = append(issues, got...)
			if len(got) > 0 && len(errs) < len(pending) {
				attempt = 0 // fewer are left: ask for those right away
			} else if len(errs) > 0 {
				if attempt == issueAttempts {
					failed = append(failed, errs...)
					break
				}
				if err := c.sleep(ctx, backoff(attempt)); err != nil {
					return nil, nil, err
				}
			}
			pending = make([]string, len(errs))
			for i, e := range errs {
				pending[i] = e.ID
			}
		}
	}
	return issues, failed, nil
}

func (c *Client) bulkFetch(ctx context.Context, ids []string) ([]Issue, []IssueError, error) {
	var res struct {
		Issues      []Issue      `json:"issues"`
		IssueErrors []IssueError `json:"issueErrors"`
	}
	body := map[string]any{"issueIdsOrKeys": ids, "fields": []string{"*all"}}
	if err := c.post(ctx, "/rest/api/3/issue/bulkfetch", body, &res); err != nil {
		return nil, nil, err
	}
	return res.Issues, res.IssueErrors, nil
}

// Comments returns all of an issue's comments, oldest first.
func (c *Client) Comments(ctx context.Context, issueID string) ([]Comment, error) {
	var out []Comment
	for {
		var page CommentPage
		query := url.Values{
			"startAt":    {strconv.Itoa(len(out))},
			"maxResults": {"100"},
			"orderBy":    {"created"},
		}
		if err := c.get(ctx, "/rest/api/3/issue/"+url.PathEscape(issueID)+"/comment", query, &page); err != nil {
			return nil, err
		}
		out = append(out, page.Comments...)
		if len(page.Comments) == 0 || len(out) >= page.Total {
			return out, nil
		}
	}
}
