package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/Paca-AI/paca/apps/cli/internal/client"
)

// flag is one parsed entry of op.flags.
type flagSpec struct {
	name     string
	key      string
	kind     string
	query    bool
	required bool
}

// flagKinds are the value types a flag can have, with their help text. Kinds
// named after a resource accept its name or id.
var flagKinds = map[string]string{
	"s": "", "text": "text, or @file", "i": "number", "f": "number", "b": "true/false",
	"ss": "repeatable or comma-separated", "j": "JSON, or @file", "md": "Markdown, or @file",
	"date": "date (2006-01-02) or RFC 3339", "status": "status name or id", "tasktype": "type name or id",
	"sprint": "sprint name or id", "task": "task id, number or KEY-12", "member": "username, name or member id",
	"members": "usernames or member ids", "tasks": "task ids, numbers or keys", "statuses": "status names or ids",
	"role": "role name or id", "roles": "role names or ids", "projects": "project names, prefixes or ids",
	"tasktypes": "type names or ids", "sprints": "sprint names or ids", "agent": "handle, name or id",
	"user": "username or id", "account": "name or id", "environment": "environment name or id",
	"group": "project group name or id", "repo": "owner/name or id", "plugin": "plugin name or id",
}

func parseFlags(spec string) []flagSpec {
	var out []flagSpec
	for _, part := range strings.Split(spec, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		f := flagSpec{kind: "s"}
		part, f.query = strings.CutPrefix(part, "?")
		part, f.required = strings.CutSuffix(part, "!")
		if name, kind, ok := strings.Cut(part, ":"); ok {
			part, f.kind = name, kind
		}
		f.name, f.key, _ = strings.Cut(part, "=")
		if f.key == "" {
			f.key = strings.ReplaceAll(f.name, "-", "_")
		}
		out = append(out, f)
	}
	return out
}

var paramPattern = regexp.MustCompile(`\{([a-z]+)\}`)

// opArgs splits a route into its method, path, the names given as arguments,
// and whether the project is one of them (optional) or comes from --project.
func opArgs(o op) (method, path string, args []string, optionalProject bool) {
	method, path, _ = strings.Cut(o.route, " ")
	fromFlag := strings.HasPrefix(path, "/projects/{project}")
	optionalProject = fromFlag && (o.cmd == "project" || strings.HasPrefix(o.cmd, "project "))
	for _, m := range paramPattern.FindAllStringSubmatch(path, -1) {
		if m[1] == "project" && fromFlag {
			continue
		}
		args = append(args, m[1])
	}
	return method, path, args, optionalProject
}

func (a *App) addOps(root *cobra.Command) {
	for _, o := range ops {
		words := strings.Fields(o.cmd)
		parent := group(root, words[:len(words)-1]...)
		parent.AddCommand(a.opCommand(o, words[len(words)-1]))
	}
}

// opFlags are the values of one command's flags.
type opValues struct {
	specs  []flagSpec
	raw    map[string]*string
	lists  map[string]*[]string
	bools  map[string]*bool
	fields []string
	query  []string
	data   string
	all    bool
}

func (a *App) opCommand(o op, name string) *cobra.Command {
	method, path, args, optionalProject := opArgs(o)
	use := name
	for _, p := range args {
		use += " <" + p + ">"
	}
	if optionalProject {
		use += " [project]"
	}
	values := &opValues{specs: parseFlags(o.flags), raw: map[string]*string{}, lists: map[string]*[]string{}, bools: map[string]*bool{}}
	cmd := &cobra.Command{
		Use:   use,
		Short: o.short,
		Args: func(cmd *cobra.Command, got []string) error {
			limit := len(args)
			if optionalProject {
				limit++
			}
			if len(got) < len(args) || len(got) > limit {
				return fmt.Errorf("usage: %s", cmd.UseLine())
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, got []string) error {
			return a.runOp(cmd, o, values, got)
		},
	}
	f := cmd.Flags()
	for _, s := range values.specs {
		help := flagKinds[s.kind]
		if s.required {
			help = strings.TrimSpace(help + " (required)")
		}
		switch s.kind {
		case "ss", "members", "tasks", "statuses", "roles", "projects", "tasktypes", "sprints":
			values.lists[s.name] = f.StringSlice(s.name, nil, help)
		case "b":
			values.bools[s.name] = f.Bool(s.name, false, help)
		default:
			values.raw[s.name] = f.String(s.name, "", help)
		}
	}
	if method != http.MethodGet {
		f.StringArrayVarP(&values.fields, "field", "f", nil, "set any body field: key=value, or key:=json")
		f.StringVar(&values.data, "data", "", "the request body as JSON, or @file, or @- for stdin")
	}
	f.StringArrayVar(&values.query, "query", nil, "add a query parameter: key=value")
	if method == http.MethodGet && (pages(o, "cursor") || pages(o, "page") || pages(o, "offset")) {
		f.BoolVar(&values.all, "all", false, "read every page")
	}
	// gh says "edit"; other tools say "update". Both work.
	if name == "edit" {
		cmd.Aliases = []string{"update"}
	}
	_ = path
	return cmd
}

func (a *App) runOp(cmd *cobra.Command, o op, values *opValues, got []string) error {
	ctx := cmd.Context()
	method, path, args, _ := opArgs(o)
	c, err := a.client()
	if err != nil {
		return err
	}
	r := &resolver{ctx: ctx, c: c, project: a.projectRef(), workspace: !strings.Contains(path, "{project}"), agents: agentList(path)}

	// Positional arguments, {project} first as the others are looked up in it.
	params := map[string]string{}
	for i, name := range args {
		params[name] = got[i]
	}
	if ref, ok := params["project"]; ok {
		if params["project"], err = r.projectID(ref); err != nil {
			return err
		}
		r.project = params["project"]
	}
	if strings.Contains(path, "{project}") && params["project"] == "" {
		if len(got) > len(args) {
			r.project = got[len(args)]
		}
		// A task key names its project, so none has to be given.
		if ref, ok := params["task"]; ok && r.project == "" && taskKeyPattern.MatchString(ref) {
			if params["task"], err = r.taskID(ref); err != nil {
				return err
			}
		}
		if params["project"], err = r.projectID(r.project); err != nil {
			return err
		}
		r.project = params["project"]
	}
	for _, name := range args {
		if name == "project" {
			continue
		}
		if params[name], err = r.resolve(name, params[name]); err != nil {
			return err
		}
	}
	for name, v := range params {
		if v == "" {
			return fmt.Errorf("<%s> must not be empty", name)
		}
		path = strings.ReplaceAll(path, "{"+name+"}", url.PathEscape(v))
	}

	query := url.Values{}
	body := map[string]any{}
	if values.data != "" {
		raw, err := a.readValue(values.data)
		if err != nil {
			return err
		}
		if err := json.Unmarshal([]byte(raw), &body); err != nil {
			return fmt.Errorf("--data must be a JSON object: %w", err)
		}
	}
	for _, s := range values.specs {
		if !cmd.Flags().Changed(s.name) {
			if _, given := body[s.key]; s.required && !given && !hasField(values.fields, s.key) {
				return fmt.Errorf("--%s is required", s.name)
			}
			continue
		}
		v, err := a.flagValue(r, s, values)
		if err != nil {
			return fmt.Errorf("--%s: %w", s.name, err)
		}
		if !s.query {
			body[s.key] = v
			continue
		}
		switch list := v.(type) {
		case []string:
			if len(list) > 0 {
				query.Set(s.key, strings.Join(list, ","))
			}
		case json.RawMessage:
			query.Set(s.key, string(list))
		case nil:
		default:
			query.Set(s.key, fmt.Sprint(list))
		}
		ids, _ := v.([]string)
		if err := filterNone(query, s, saysNone(s, values), ids); err != nil {
			return fmt.Errorf("--%s: %w", s.name, err)
		}
	}
	for _, kv := range values.fields {
		k, v, err := parseField(kv)
		if err != nil {
			return err
		}
		body[k] = v
	}
	for _, kv := range values.query {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			return fmt.Errorf("--query takes key=value, got %q", kv)
		}
		query.Add(k, v)
	}
	if o.fill != nil {
		o.fill(query)
	}
	if o.current != nil {
		if err := keepCurrent(ctx, c, *o.current, params, body); err != nil {
			return err
		}
	}

	if method == http.MethodDelete || strings.HasSuffix(o.cmd, "bulk-delete") || strings.HasSuffix(o.cmd, " purge") {
		if err := a.confirm(o.cmd + " " + strings.Join(got, " ")); err != nil {
			return err
		}
	}

	req := client.Request{Method: method, Path: path, Query: query}
	// A write sends an object even when it sets nothing: some routes, such as
	// approving a pull request, refuse a request with no body.
	if len(body) > 0 || (method != http.MethodGet && method != http.MethodDelete) {
		req.Body = body
	}
	if values.all {
		return a.printAll(r, req, o)
	}
	res, err := c.Do(ctx, req)
	if err != nil {
		return err
	}
	return a.show(r, res, o)
}

// nullFilters are the filters that can ask for what has no such thing, with the
// query parameter that takes "null" for it. "none" is an error in the others:
// left out of the query, it would match everything.
var nullFilters = map[string]string{
	"sprint_id": "sprint_id", "sprint_ids": "sprint_id",
	"assignee_id": "assignee_id", "assignee_ids": "assignee_id",
	"task_type_ids": "task_type_id",
	"epic_id":       "epic_id",
}

// filterNone puts a filter's "none" in the query. The API matches either only
// for assignees: with names next to "none" it would drop one of the two.
func filterNone(query url.Values, s flagSpec, none bool, ids []string) error {
	key, ok := nullFilters[s.key]
	given := query.Get(key)
	either := s.key == "assignee_ids"
	switch {
	case none && !ok:
		return errors.New(`"none" is not supported in this filter`)
	case none && either && given != "" && given != "null":
		// "none" takes the parameter that --assignee is in, so the member joins the list.
		query.Set(s.key, strings.Join(append([]string{given}, ids...), ","))
		query.Set(key, "null")
	case none && given != "" && given != "null",
		none && len(ids) > 0 && !either,
		given == "null" && len(ids) > 0 && !either:
		return errors.New(`"none" does not combine with other values`)
	case none:
		query.Set(key, "null")
	}
	return nil
}

// saysNone reports whether a flag that names something was given "none".
func saysNone(s flagSpec, values *opValues) bool {
	if list, ok := values.lists[s.name]; ok {
		return s.kind != "ss" && slices.Contains(*list, "none")
	}
	return clearable[s.kind] && *values.raw[s.name] == "none"
}

// keepCurrent adds to body the fields that the command does not set, as the
// object has them now.
func keepCurrent(ctx context.Context, c *client.Client, cur current, params map[string]string, body map[string]any) error {
	unset := func(key string) bool {
		_, set := body[key]
		return !set
	}
	if !slices.ContainsFunc(cur.keep, unset) {
		return nil
	}
	path, pick := cur.from, cur.pick
	for name, v := range params {
		path = strings.ReplaceAll(path, "{"+name+"}", url.PathEscape(v))
		pick = strings.ReplaceAll(pick, "{"+name+"}", v)
	}
	res, err := c.Do(ctx, client.Request{Method: http.MethodGet, Path: path})
	if err != nil {
		return fmt.Errorf("reading what is there now: %w", err)
	}
	now := map[string]json.RawMessage{}
	if pick == "" {
		err = json.Unmarshal(res.Data, &now)
	} else {
		var items []map[string]json.RawMessage
		err = json.Unmarshal(res.Data, &items)
		field, want, _ := strings.Cut(pick, "=")
		found := slices.IndexFunc(items, func(item map[string]json.RawMessage) bool {
			var got string
			return json.Unmarshal(item[field], &got) == nil && strings.EqualFold(got, want)
		})
		if err == nil && found < 0 {
			return fmt.Errorf("there is nothing here with %s %q", field, want)
		}
		if found >= 0 {
			now = items[found]
		}
	}
	if err != nil {
		return fmt.Errorf("reading what is there now: %w", err)
	}
	for _, key := range cur.keep {
		// null and {} are how nothing is stored, and need not be sent.
		if v := string(now[key]); unset(key) && v != "" && v != "null" && v != "{}" {
			body[key] = now[key]
		}
	}
	return nil
}

// agentList is where the agents a workspace route means are listed.
func agentList(path string) string {
	if strings.HasPrefix(path, "/admin/") {
		return "/admin/agents"
	}
	return "/agents"
}

// show prints an operation's answer.
func (a *App) show(r *resolver, res *client.Response, o op) error {
	if !a.jsonOut && (o.text != "" || o.base64 != "") {
		if raw, ok := field(res.Data, o); ok {
			return a.print(&client.Response{Status: res.Status, Raw: raw}, "")
		}
	}
	var refs []idRef
	switch {
	case strings.HasPrefix(o.cmd, "task "):
		refs = taskRefs
	case strings.HasPrefix(o.cmd, "doc folder "):
		refs = folderRefs
	case strings.HasPrefix(o.cmd, "doc "):
		refs = docRefs
	}
	human := !a.jsonOut && a.outputFile == "" && res.Data != nil
	// Read the paging fields first: naming the ids keeps only the items.
	hint := ""
	if human {
		hint = more(o, res.Data)
		if refs != nil {
			res.Data = r.withNames(res.Data, refs)
		}
	}
	if err := a.print(res, o.cols); err != nil {
		return err
	}
	if hint != "" {
		_, _ = fmt.Fprintln(a.Err, hint)
	}
	return nil
}

// field is the text or file an answer holds, as bytes.
func field(data json.RawMessage, o op) ([]byte, bool) {
	var m map[string]json.RawMessage
	if json.Unmarshal(data, &m) != nil {
		return nil, false
	}
	if o.base64 != "" {
		var content []byte // encoding/json reads base64 into bytes
		err := json.Unmarshal(m[o.base64], &content)
		return content, err == nil
	}
	var text string
	err := json.Unmarshal(m[o.text], &text)
	return []byte(text), err == nil
}

// pages reports whether the command has the flag, to page its list with.
func pages(o op, flag string) bool {
	return slices.ContainsFunc(parseFlags(o.flags), func(s flagSpec) bool { return s.name == flag })
}

// totalOf is how many items a list has on all its pages, if the answer says.
func totalOf(meta map[string]any) (float64, bool) {
	if total, ok := meta["total"].(float64); ok {
		return total, true
	}
	total, ok := meta["total_count"].(float64)
	return total, ok
}

// more says how to read the rest of a list, in the command's own flags.
func more(o op, data json.RawMessage) string {
	items, meta, ok := listOf(data)
	if !ok {
		return ""
	}
	next, _ := meta["next_cursor"].(string)
	previous, _ := meta["prev_cursor"].(string)
	total, _ := totalOf(meta)
	page, _ := meta["page"].(float64)
	size, _ := meta["page_size"].(float64)
	offset, _ := meta["offset"].(float64)
	hasMore, _ := meta["has_more"].(bool)
	switch {
	case next != "" && pages(o, "cursor"):
		return "More: --cursor " + next + " (or --all)"
	// An events page is the newest one; what is left is older.
	case previous != "" && pages(o, "before") && int(total) > len(items):
		return fmt.Sprintf("Showing %d of %d. Older: --before %s", len(items), int(total), previous)
	case pages(o, "page") && int(total) > int((page-1)*size)+len(items):
		return fmt.Sprintf("More: --page %d (or --all)", int(page)+1)
	case pages(o, "offset") && hasMore:
		return fmt.Sprintf("More: --offset %d (or --all)", int(offset)+len(items))
	}
	return ""
}

// printAll follows the list's pages and prints them as one.
func (a *App) printAll(r *resolver, req client.Request, o op) error {
	const maxPages = 1000
	var all []any
	// The answer keeps the shape of one page: a list in "items", or a bare list.
	wrapped := false
	if req.Query.Get("page_size") == "" {
		req.Query.Set("page_size", "100")
	}
	for range maxPages {
		res, err := r.c.Do(r.ctx, req)
		if err != nil {
			return err
		}
		items, meta, ok := listOf(res.Data)
		if !ok {
			return a.show(r, res, o)
		}
		all = append(all, items...)
		_, wrapped = meta["items"]
		if next, _ := meta["next_cursor"].(string); next != "" {
			req.Query.Set("cursor", next)
			continue
		}
		if hasMore, _ := meta["has_more"].(bool); hasMore && len(items) > 0 && pages(o, "offset") {
			offset, _ := meta["offset"].(float64)
			req.Query.Set("offset", strconv.Itoa(int(offset)+len(items)))
			continue
		}
		size, _ := strconv.Atoi(fmt.Sprint(meta["page_size"]))
		total, hasTotal := totalOf(meta)
		// The pages before the first one asked for count towards the total too.
		if page, paged := meta["page"].(float64); paged && len(items) > 0 && (size == 0 || len(items) >= size) && (!hasTotal || max(len(all), int(page)*size) < int(total)) {
			req.Query.Set("page", strconv.Itoa(int(page)+1))
			continue
		}
		break
	}
	var answer any = all
	if wrapped {
		if all == nil {
			all = []any{}
		}
		answer = map[string]any{"items": all}
	}
	raw, err := json.Marshal(answer)
	if err != nil {
		return err
	}
	return a.show(r, &client.Response{Status: http.StatusOK, Data: raw}, o)
}

func (a *App) confirm(what string) error {
	if a.yes {
		return nil
	}
	if !a.Interactive {
		return errors.New("this deletes data; pass --yes to confirm")
	}
	_, _ = fmt.Fprintf(a.Err, "Run %q? This cannot be undone. [y/N] ", strings.TrimSpace(what))
	var answer string
	_, _ = fmt.Fscanln(a.In, &answer)
	if answer != "y" && answer != "Y" && answer != "yes" {
		return errors.New("cancelled")
	}
	return nil
}

// readValue reads a flag value: "@file" is that file, "@-" is stdin.
func (a *App) readValue(v string) (string, error) {
	name, ok := strings.CutPrefix(v, "@")
	if !ok {
		return v, nil
	}
	if name == "-" {
		raw, err := io.ReadAll(a.In)
		return string(raw), err
	}
	raw, err := os.ReadFile(name) // #nosec G304 -- a file the user named
	return string(raw), err
}

// clearable are the kinds of flag that "none" clears: a reference or a date.
var clearable = map[string]bool{
	"date": true, "status": true, "tasktype": true, "sprint": true, "task": true,
	"member": true, "environment": true, "group": true, "agent": true,
}

func (a *App) flagValue(r *resolver, s flagSpec, values *opValues) (any, error) {
	switch s.kind {
	case "ss":
		return *values.lists[s.name], nil
	case "members", "tasks", "statuses", "roles", "projects", "tasktypes", "sprints":
		kind := strings.TrimSuffix(s.kind, "s")
		if s.kind == "statuses" {
			kind = "status"
		}
		out := []string{}
		for _, ref := range *values.lists[s.name] {
			if ref == "" || ref == "none" {
				continue
			}
			id, err := r.resolve(kind, ref)
			if err != nil {
				return nil, err
			}
			out = append(out, id)
		}
		return out, nil
	case "b":
		return *values.bools[s.name], nil
	}

	v := *values.raw[s.name]
	if clearable[s.kind] && (v == "none" || v == "") {
		return nil, nil
	}
	switch s.kind {
	case "i":
		return strconv.Atoi(v)
	case "f":
		return strconv.ParseFloat(v, 64)
	case "text":
		return a.readValue(v)
	case "j":
		raw, err := a.readValue(v)
		if err != nil {
			return nil, err
		}
		if !json.Valid([]byte(raw)) {
			return nil, errors.New("not valid JSON")
		}
		return json.RawMessage(raw), nil
	case "md":
		raw, err := a.readValue(v)
		if err != nil {
			return nil, err
		}
		return r.blocks(raw)
	case "date":
		if t, err := time.Parse(time.DateOnly, v); err == nil {
			return t.Format(time.RFC3339), nil
		}
		if _, err := time.Parse(time.RFC3339, v); err != nil {
			return nil, errors.New("use 2006-01-02 or RFC 3339")
		}
		return v, nil
	case "status", "tasktype", "sprint", "task", "member", "role", "agent", "user", "account", "environment", "group", "repo", "plugin":
		return r.resolve(s.kind, v)
	}
	return v, nil
}

func hasField(fields []string, key string) bool {
	for _, kv := range fields {
		if k, _, err := parseField(kv); err == nil && k == key {
			return true
		}
	}
	return false
}

// parseField reads key=value (a string) or key:=json.
func parseField(kv string) (string, any, error) {
	k, v, ok := strings.Cut(kv, "=")
	if !ok || k == "" || k == ":" {
		return "", nil, fmt.Errorf("--field takes key=value or key:=json, got %q", kv)
	}
	name, raw := strings.CutSuffix(k, ":")
	if !raw {
		return name, v, nil
	}
	if !json.Valid([]byte(v)) {
		return "", nil, fmt.Errorf("--field %s: not valid JSON", name)
	}
	return name, json.RawMessage(v), nil
}
