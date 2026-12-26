package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/Paca-AI/paca/apps/cli/internal/blocknote"
	"github.com/Paca-AI/paca/apps/cli/internal/client"
)

var (
	uuidPattern    = regexp.MustCompile(`^[0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$`)
	taskKeyPattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]*-[0-9]+$`)
)

// resolver turns the names and numbers a person types into ids.
type resolver struct {
	// group is the project group a command names, to find its members by name.
	group string
	ctx   context.Context
	c     *client.Client
	// project is the project reference; an id once projectID has run.
	project string
	// workspace makes a role or agent name mean a workspace one, not a
	// project's.
	workspace bool
	// agents is the list that names a workspace agent: administrators' routes
	// read theirs, everyone else's the agents open to them.
	agents string
	lists  map[string][]map[string]any
}

// all reads every page of a list.
func (r *resolver) all(path string) ([]map[string]any, error) {
	if cached, ok := r.lists[path]; ok {
		return cached, nil
	}
	var out []map[string]any
	q := url.Values{"page_size": {"100"}}
	for page := 1; page <= 1000; page++ {
		res, err := r.c.Do(r.ctx, client.Request{Method: "GET", Path: path, Query: q})
		if err != nil {
			return nil, err
		}
		items, meta, ok := listOf(res.Data)
		if !ok {
			return nil, fmt.Errorf("%s did not answer with a list", path)
		}
		for _, it := range items {
			if m, ok := it.(map[string]any); ok {
				out = append(out, m)
			}
		}
		if next, _ := meta["next_cursor"].(string); next != "" {
			q.Set("cursor", next)
			continue
		}
		if total, ok := meta["total"].(float64); ok && len(items) > 0 && len(out) < int(total) {
			q.Set("page", strconv.Itoa(page+1))
			continue
		}
		break
	}
	if r.lists == nil {
		r.lists = map[string][]map[string]any{}
	}
	r.lists[path] = out
	return out, nil
}

// match returns the id of the one item whose field equals ref, ignoring case.
func match(items []map[string]any, kind, ref string, fields ...string) (string, error) {
	var ids []string
	for _, field := range fields {
		for _, it := range items {
			if v, _ := it[field].(string); v != "" && strings.EqualFold(v, ref) {
				id, _ := it["id"].(string)
				ids = append(ids, id)
			}
		}
		if len(ids) > 0 {
			break
		}
	}
	switch len(ids) {
	case 1:
		return ids[0], nil
	case 0:
		return "", fmt.Errorf("no %s called %q", kind, ref)
	}
	return "", fmt.Errorf("%d %ss are called %q; use the id: %s", len(ids), kind, ref, strings.Join(ids, ", "))
}

func (r *resolver) projectID(ref string) (string, error) {
	if ref == "" {
		return "", errNoProject
	}
	if uuidPattern.MatchString(ref) {
		return ref, nil
	}
	items, err := r.all("/projects")
	if err != nil {
		return "", err
	}
	return match(items, "project", ref, "task_id_prefix", "name")
}

// projectPath is the API path of the current project.
func (r *resolver) projectPath() (string, error) {
	id, err := r.projectID(r.project)
	if err != nil {
		return "", err
	}
	r.project = id
	return "/projects/" + id, nil
}

// taskID resolves an id, a task number or a key such as PACA-12. A key also
// sets the project, when none was given.
func (r *resolver) taskID(ref string) (string, error) {
	if uuidPattern.MatchString(ref) {
		return ref, nil
	}
	var task struct {
		ID        string `json:"id"`
		ProjectID string `json:"project_id"`
	}
	switch {
	case taskKeyPattern.MatchString(ref):
		if err := r.c.Get(r.ctx, "/tasks/by-key/"+url.PathEscape(ref), nil, &task); err != nil {
			return "", fmt.Errorf("task %s: %w", ref, err)
		}
	default:
		if _, err := strconv.Atoi(strings.TrimPrefix(ref, "#")); err != nil {
			return "", fmt.Errorf("%q is not a task id, number or key", ref)
		}
		base, err := r.projectPath()
		if err != nil {
			return "", err
		}
		if err := r.c.Get(r.ctx, base+"/tasks/by-number/"+strings.TrimPrefix(ref, "#"), nil, &task); err != nil {
			return "", fmt.Errorf("task %s: %w", ref, err)
		}
	}
	if r.project == "" {
		r.project = task.ProjectID
	}
	return task.ID, nil
}

// named resolves a name in one of the project's lists.
func (r *resolver) named(kind, list, ref string, fields ...string) (string, error) {
	if uuidPattern.MatchString(ref) {
		return ref, nil
	}
	base, err := r.projectPath()
	if err != nil {
		return "", err
	}
	items, err := r.all(base + list)
	if err != nil {
		return "", err
	}
	return match(items, kind, ref, fields...)
}

// resolve turns ref into the id a route parameter or field of that kind takes.
// Kinds it does not know pass through.
func (r *resolver) resolve(kind, ref string) (string, error) {
	switch kind {
	case "task":
		return r.taskID(ref)
	case "doc":
		return r.docID(ref)
	case "project":
		return r.projectID(ref)
	case "status":
		return r.named("status", "/task-statuses", ref, "name")
	case "tasktype":
		return r.named("task type", "/task-types", ref, "name")
	case "sprint":
		return r.named("sprint", "/sprints", ref, "name")
	case "environment":
		return r.named("environment", "/environments", ref, "name")
	case "automation":
		return r.named("automation", "/automations", ref, "name")
	case "repo":
		return r.named("repository", "/git/repositories", ref, "full_path")
	case "member":
		return r.named("member", "/members", strings.TrimPrefix(ref, "@"), "username", "agent_handle", "full_name", "agent_name")
	case "role":
		if r.workspace {
			return r.inWorkspace("role", "/admin/roles", ref, "name", "role_name")
		}
		return r.named("role", "/roles", ref, "name", "role_name")
	case "agent":
		if r.workspace {
			return r.inWorkspace("agent", r.agents, strings.TrimPrefix(ref, "@"), "handle", "name")
		}
		return r.named("agent", "/agents", strings.TrimPrefix(ref, "@"), "handle", "name")
	case "group":
		id, err := r.inWorkspace("project group", "/project-groups", ref, "name")
		r.group = id
		return id, err
	case "who":
		return r.groupAccount(strings.TrimPrefix(ref, "@"))
	case "plugin":
		return r.inWorkspace("plugin", "/plugins", ref, "name")
	case "initiative":
		return r.inWorkspace("initiative", "/initiatives", ref, "name", "title")
	case "account":
		return r.inWorkspace("service account", "/admin/service-accounts", ref, "username", "name")
	case "user":
		return r.inWorkspace("user", "/admin/users", strings.TrimPrefix(ref, "@"), "username", "email")
	}
	return ref, nil
}

// groupAccount finds the account somebody means: among the members of the group
// first, then among the users, agents and service accounts who could join it.
func (r *resolver) groupAccount(ref string) (string, error) {
	if uuidPattern.MatchString(ref) {
		return ref, nil
	}
	sources := []struct{ list, id string }{
		{"/project-groups/" + url.PathEscape(r.group) + "/members", "account_id"},
		{"/admin/users", "id"},
		{"/admin/agents", "id"},
		{"/admin/service-accounts", "id"},
	}
	var refused error
	for _, source := range sources {
		items, err := r.all(source.list)
		if err != nil {
			refused = err // a list the caller may not read
			continue
		}
		named := make([]map[string]any, len(items))
		for i, it := range items {
			named[i] = map[string]any{"id": it[source.id], "username": it["username"], "handle": it["handle"], "name": it["name"]}
		}
		for _, field := range []string{"username", "handle", "name"} {
			if slices.ContainsFunc(named, func(it map[string]any) bool {
				v, _ := it[field].(string)
				return v != "" && strings.EqualFold(v, ref)
			}) {
				return match(named, "account", ref, field)
			}
		}
	}
	if refused != nil {
		return "", fmt.Errorf("no account called %q that you can see; use its id (%w)", ref, refused)
	}
	return "", fmt.Errorf("no account called %q", ref)
}

// inWorkspace resolves a name in one of the workspace's lists.
func (r *resolver) inWorkspace(kind, list, ref string, fields ...string) (string, error) {
	if uuidPattern.MatchString(ref) {
		return ref, nil
	}
	items, err := r.all(list)
	if err != nil {
		return "", err
	}
	return match(items, kind, ref, fields...)
}

// idRef is an id in an answer and the project list that names it.
type idRef struct{ field, as, list string }

var (
	taskRefs = []idRef{
		{"status_id", "status", "/task-statuses"},
		{"task_type_id", "type", "/task-types"},
		{"sprint_id", "sprint", "/sprints"},
	}
	docRefs    = []idRef{{"folder_id", "folder", folderList}}
	folderRefs = []idRef{{"parent_id", "parent", folderList}}
)

// folderList is where document folders are listed, a level of the tree at a time.
const folderList = "/docs/folders"

// withNames shows the ids in an answer by name, for people to read. A folder is
// named by its path, which is what the other commands take. An id that cannot
// be named, for want of the right to list, stays.
func (r *resolver) withNames(data json.RawMessage, refs []idRef) json.RawMessage {
	var v any
	if json.Unmarshal(data, &v) != nil {
		return data
	}
	rows := []any{v}
	if items, _, ok := listOf(data); ok {
		rows = items
		v = items
	}
	for _, row := range rows {
		m, ok := row.(map[string]any)
		if !ok {
			continue
		}
		project, _ := m["project_id"].(string)
		if !uuidPattern.MatchString(project) {
			continue
		}
		for _, ref := range refs {
			id, ok := m[ref.field].(string)
			if !ok {
				continue
			}
			delete(m, ref.field)
			m[ref.as] = id
			if name := r.nameOf("/projects/"+project+ref.list, ref.list, id); name != "" {
				m[ref.as] = name
			}
		}
	}
	out, err := json.Marshal(v)
	if err != nil {
		return data
	}
	return out
}

// nameOf is what the item with id is called in the list at path, or "" when
// that cannot be read. A folder is named by its path: the list holds one level
// of the tree only, so the folder is asked for its own.
func (r *resolver) nameOf(path, list, id string) string {
	if list == folderList {
		path += "/" + url.PathEscape(id) + "/path"
	}
	items, err := r.all(path)
	if err != nil {
		return ""
	}
	var names []string
	for _, it := range items {
		if name, _ := it["name"].(string); name != "" && (list == folderList || it["id"] == id) {
			names = append(names, name)
		}
	}
	return strings.Join(names, "/")
}

// docID resolves a document's id or its path "Folder/Title".
func (r *resolver) docID(ref string) (string, error) {
	if uuidPattern.MatchString(ref) {
		return ref, nil
	}
	base, err := r.projectPath()
	if err != nil {
		return "", err
	}
	path, query := docPath(base, ref)
	var doc document
	if err := r.c.Get(r.ctx, path, query, &doc); err != nil {
		return "", fmt.Errorf("document %q: %w", ref, err)
	}
	return doc.ID, nil
}

// blocks converts Markdown to the BlockNote blocks the API stores, turning
// @mentions of project members into the chips that notify them.
func (r *resolver) blocks(markdown string) (json.RawMessage, error) {
	blocks := blocknote.Parse(markdown)
	if strings.Contains(markdown, "@") && r.project != "" {
		base, err := r.projectPath()
		if err != nil {
			return nil, err
		}
		members, err := r.all(base + "/members")
		if err != nil {
			return nil, err
		}
		blocknote.LinkMentions(blocks, mentionables(members))
	}
	return json.Marshal(blocks)
}

func mentionables(members []map[string]any) []blocknote.Member {
	str := func(m map[string]any, k string) string { s, _ := m[k].(string); return s }
	out := make([]blocknote.Member, 0, len(members))
	for _, m := range members {
		member := blocknote.Member{
			ID: str(m, "id"), UserID: str(m, "user_id"), AgentID: str(m, "agent_id"),
			Type: str(m, "member_type"), Username: str(m, "username"), FullName: str(m, "full_name"),
		}
		if member.Type == "agent" {
			if member.Username == "" {
				member.Username = str(m, "agent_handle")
			}
			if member.FullName == "" {
				member.FullName = str(m, "agent_name")
			}
		}
		out = append(out, member)
	}
	return out
}
