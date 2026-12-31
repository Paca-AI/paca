package defaultroles_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/Paca-AI/api/internal/bootstrap/defaultroles"
	"github.com/Paca-AI/api/internal/platform/authz/iam"
)

func parse(t *testing.T, r defaultroles.Role) *iam.Policy {
	t.Helper()
	p, err := iam.ParsePolicy(r.Policy)
	if err != nil {
		t.Fatalf("%s: parse: %v", r.Name, err)
	}
	return p
}

func validate(t *testing.T, name string, p *iam.Policy) {
	t.Helper()
	for _, is := range iam.Validate(p, iam.NewRegistry(), iam.NewAttributeSchema()) {
		t.Errorf("%s: %s: %s", name, is.Path, is.Message)
	}
}

func actionsOf(p *iam.Policy) []string {
	var out []string
	for _, s := range p.Statements {
		out = append(out, s.Actions...)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// allows reports whether the policy's Allow statements permit action on
// resource (the shipped policies have no Deny and no conditions).
func allows(p *iam.Policy, action, resource string) bool {
	for _, s := range p.Statements {
		if s.Effect != iam.EffectAllow {
			continue
		}
		if slices.ContainsFunc(s.Actions, func(a string) bool { return iam.MatchAction(a, action) }) &&
			slices.ContainsFunc(s.Resources, func(r string) bool { return iam.MatchResource(r, resource) }) {
			return true
		}
	}
	return false
}

func TestEveryShippedPolicyParsesAndValidates(t *testing.T) {
	platform := defaultroles.Platform()
	templates := defaultroles.ProjectTemplates()
	if len(platform) != 3 || len(templates) != 4 {
		t.Fatalf("platform=%d templates=%d, want 3 and 4", len(platform), len(templates))
	}
	for _, r := range platform {
		validate(t, r.Name, parse(t, r))
	}
	// Templates carry the token, which is not a valid project id but is a
	// valid resource segment; instantiate before validating anyway, as the
	// API does.
	for _, r := range defaultroles.Instantiate(uuid.New()) {
		validate(t, r.Name, parse(t, r))
	}
	for _, r := range templates {
		validate(t, r.Name+" (template)", parse(t, r))
	}
}

func TestPlatformRoles(t *testing.T) {
	byName := map[string]defaultroles.Role{}
	for _, r := range defaultroles.Platform() {
		byName[r.Name] = r
		if !r.System {
			t.Errorf("%s must be a system role", r.Name)
		}
		if r.Kind != defaultroles.KindPlatform {
			t.Errorf("%s kind = %s", r.Name, r.Kind)
		}
		if strings.Contains(string(r.Policy), defaultroles.ProjectIDToken) {
			t.Errorf("%s: platform policy mentions the project token", r.Name)
		}
	}

	sa := parse(t, byName[defaultroles.SuperAdmin])
	if len(sa.Statements) != 1 || !slices.Equal(sa.Statements[0].Actions, []string{"*"}) ||
		!slices.Equal(sa.Statements[0].Resources, []string{"*"}) || sa.Statements[0].Effect != iam.EffectAllow {
		t.Errorf("SUPER_ADMIN must be one Allow of * on *, got %+v", sa.Statements)
	}

	// USER never reaches a project, and holds "*" nowhere.
	user0 := parse(t, byName[defaultroles.User])
	for _, s := range user0.Statements {
		if slices.Contains(s.Actions, "*") {
			t.Error("USER holds *")
		}
		for _, res := range s.Resources {
			if res == "*" || strings.HasPrefix(res, "project/") {
				t.Errorf("USER names resource %q", res)
			}
		}
	}
	if allows(user0, "projects:read", "project/"+uuid.NewString()) {
		t.Error("USER reaches a project resource")
	}

	// ADMIN holds everything except managing users and workspace roles, and
	// except the root-equivalent workspace actions (SSO, security settings,
	// service-account writes), any of which would undo those two exclusions.
	// It is built from Allow statements only: a Deny would also bind someone
	// who holds ADMIN together with SUPER_ADMIN. A named action on a platform
	// root never opens a project (GHSA-hjcj-373w-vq8m): ADMIN reaches projects
	// only through the explicit AllProjects statement.
	type stmt struct {
		actions, resources []string
	}
	admin := parse(t, byName[defaultroles.Admin])
	got := map[string]stmt{}
	for _, s := range admin.Statements {
		if s.Effect != iam.EffectAllow || len(s.Conditions) != 0 {
			t.Errorf("ADMIN statement %s must be an unconditional Allow", s.Sid)
		}
		got[s.Sid] = stmt{s.Actions, s.Resources}
	}
	all := []string{"*"}
	want := map[string]stmt{
		"AllProjects":         {all, []string{"project", "project/*"}},
		"GlobalAgents":        {all, []string{"agent", "agent/*"}},
		"Plugins":             {all, []string{"plugin", "plugin/*"}},
		"WorkspaceSettings":   {all, []string{"settings"}},
		"GitIdentities":       {all, []string{"git_identity", "git_identity/*"}},
		"GeneralFiles":        {all, []string{"file", "file/*"}},
		"ReadUsers":           {[]string{"users:read"}, []string{"user", "user/*", "role", "role/*", "sso"}},
		"ReadServiceAccounts": {[]string{"service_accounts:read"}, []string{"service_account", "service_account/*"}},
		"ReadRoles":           {[]string{"roles:read"}, []string{"role", "role/*", "user/*", "agent/*", "service_account/*"}},
		"Initiatives":         {[]string{"initiatives:read", "initiatives:write"}, []string{"initiative/*"}},
		"ProjectGroups":       {all, []string{"project_group", "project_group/*"}},
	}
	if len(got) != len(want) {
		t.Errorf("ADMIN statements = %v, want %v", got, want)
	}
	for sid, w := range want {
		g, ok := got[sid]
		if !ok || !slices.Equal(g.actions, w.actions) || !slices.Equal(g.resources, w.resources) {
			t.Errorf("ADMIN %s = %+v, want %+v", sid, g, w)
		}
	}

	// Every workspace-level action is allowed on its platform resource except
	// these; nothing else is held back.
	withheld := []iam.Action{
		iam.ActionUsersWrite, iam.ActionUsersDelete,
		iam.ActionRolesWrite, iam.ActionRolesAssign,
		iam.ActionServiceAccountsWrite,
		iam.ActionSettingsSSOWrite, iam.ActionSettingsSecurityWrite,
	}
	for _, a := range iam.BuiltinActions() {
		if iam.PlatformRootFor(string(a)) == "" {
			continue
		}
		res := strings.Replace(iam.PlatformResource(a), "*", uuid.NewString(), 1)
		if got, want := allows(admin, string(a), res), !slices.Contains(withheld, a); got != want {
			t.Errorf("ADMIN %s on %s = %v, want %v", a, res, got, want)
		}
	}

	// Inside projects ADMIN is like each project's own Admin role, including
	// the project's roles and members.
	pid := "project/" + uuid.NewString()
	for _, c := range []struct{ action, resource string }{
		{"projects:write", pid},
		{"projects:delete", pid},
		{"project.members:write", pid},
		{"roles:write", pid + "/role/" + uuid.NewString()},
		{"roles:assign", pid + "/role/" + uuid.NewString()},
		{"tasks:write", pid + "/task/" + uuid.NewString()},
		{"environments:connect", pid + "/environment/" + uuid.NewString()},
		{"roles:read", "user/" + uuid.NewString()},
		{"roles:read", "agent/" + uuid.NewString()},
	} {
		if !allows(admin, c.action, c.resource) {
			t.Errorf("ADMIN must allow %s on %s", c.action, c.resource)
		}
	}

	user := parse(t, byName[defaultroles.User])
	if got, want := actionsOf(user), []string{"conversations:read", "conversations:write", "users:read"}; !slices.Equal(got, want) {
		t.Errorf("USER actions = %v, want %v", got, want)
	}
	// Global chat only: a statement of its own, on exactly the resources the
	// role editor's checkboxes and migration 000115 use.
	for _, s := range user.Statements {
		if slices.Contains(s.Actions, "conversations:read") &&
			(len(s.Actions) != 2 || !slices.Equal(s.Resources, []string{"agent", "agent/*"})) {
			t.Errorf("USER chat statement = %+v", s)
		}
	}
	for _, a := range []string{"conversations:read", "conversations:write"} {
		if !allows(user, a, "agent/"+uuid.NewString()) || allows(user, a, pid+"/agent/"+uuid.NewString()) {
			t.Errorf("USER must allow %s on global agents and on no project's", a)
		}
	}
	if !byName[defaultroles.User].Default {
		t.Error("USER must be the default role")
	}
	for _, name := range []string{defaultroles.SuperAdmin, defaultroles.Admin} {
		if byName[name].Default {
			t.Errorf("%s must not be the default role", name)
		}
	}
}

func TestProjectTemplates(t *testing.T) {
	want := []string{"Admin", "Analyst", "Editor", "Viewer"}
	var got []string
	for _, r := range defaultroles.ProjectTemplates() {
		got = append(got, r.Name)
		if r.Kind != defaultroles.KindProject {
			t.Errorf("%s kind = %s", r.Name, r.Kind)
		}
		if r.Default {
			t.Errorf("%s: a project template cannot be the platform default", r.Name)
		}
		p := parse(t, r)
		// Ruling E: membership implied projects:read, so every project role
		// grants it on the project itself.
		found := false
		for _, s := range p.Statements {
			if s.Effect == iam.EffectAllow && slices.Contains(s.Actions, "projects:read") &&
				slices.Contains(s.Resources, "project/"+defaultroles.ProjectIDToken) {
				found = true
			}
		}
		if !found {
			t.Errorf("%s: no projects:read on project/PROJECT_ID", r.Name)
		}
		// Every resource stays inside the project.
		for _, s := range p.Statements {
			for _, res := range s.Resources {
				if res != "project/"+defaultroles.ProjectIDToken && !strings.HasPrefix(res, "project/"+defaultroles.ProjectIDToken+"/") {
					t.Errorf("%s: resource %q leaves the project", r.Name, res)
				}
			}
		}
	}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("templates = %v, want %v", got, want)
	}
}

func TestInstantiateReplacesEveryToken(t *testing.T) {
	pid := uuid.New()
	roles := defaultroles.Instantiate(pid)
	if len(roles) != 4 {
		t.Fatalf("got %d roles", len(roles))
	}
	for _, r := range roles {
		if strings.Contains(string(r.Policy), defaultroles.ProjectIDToken) {
			t.Errorf("%s: token left in %s", r.Name, r.Policy)
		}
		if !strings.Contains(string(r.Policy), pid.String()) {
			t.Errorf("%s: project id missing", r.Name)
		}
	}
	// Instantiating must not mutate the templates.
	for _, r := range defaultroles.ProjectTemplates() {
		if !strings.Contains(string(r.Policy), defaultroles.ProjectIDToken) {
			t.Errorf("%s: template lost its token", r.Name)
		}
	}
	// Two projects never share ids.
	other := defaultroles.Instantiate(uuid.New())
	if string(other[0].Policy) == string(roles[0].Policy) {
		t.Error("policies of two projects are identical")
	}
}

// What each template grants, checked against real resources of a project.
func TestProjectTemplateBehaviour(t *testing.T) {
	pid := uuid.New()
	project := "project/" + pid.String()
	policies := map[string]*iam.Policy{}
	for _, r := range defaultroles.Instantiate(pid) {
		policies[r.Name] = parse(t, r)
	}

	type probe struct {
		action, resource string
		admin, editor    bool
		member, viewer   bool
	}
	probes := []probe{
		{"projects:read", project, true, true, true, true},
		{"projects:write", project, true, false, false, false},
		{"tasks:read", project + "/task/t1", true, true, true, true},
		{"tasks:write", project + "/task/t1", true, true, true, false},
		{"tasks:delete", project + "/task/t1", true, true, true, false},
		{"tasks:comment", project + "/task/t1", true, true, true, false},
		{"sprints:write", project + "/sprint/s1", true, true, false, false},
		{"sprints:read", project + "/sprint/s1", true, true, true, true},
		{"views:write", project + "/view/v", true, true, true, false},
		{"docs:write", project + "/doc/d", true, true, true, false},
		{"docs:delete", project + "/doc/d", true, false, false, false},
		{"agents:write", project + "/agent/a", true, true, true, false},
		{"environments:connect", project + "/environment/e", true, true, true, false},
		{"environments:read", project + "/environment/e", true, true, true, true},
		{"annotations:resolve", project + "/annotation/x", true, true, true, false},
		{"project.members:read", project, true, true, true, true},
		{"project.members:write", project, true, false, false, false},
		{"project.settings.task_types:write", project, true, false, false, false},
		{"roles:read", project + "/role/r1", true, true, true, true},
		{"roles:write", project + "/role/r1", true, false, false, false},
		// Assigning (iam:PassRole style): a project Admin may attach any role
		// inside its project; Editor and Viewer may attach none.
		{"roles:assign", project + "/role/r1", true, false, false, false},
		{"roles:assign", project + "/role/" + uuid.NewString(), true, false, false, false},
		{"roles:assign", "project/" + uuid.NewString() + "/role/r1", false, false, false, false},
		{"roles:assign", "role/r1", false, false, false, false},
		{"project.activities:read", project, true, false, false, false},
		{"project:export", project, true, false, false, false},
		// Nothing reaches another project or the platform.
		{"tasks:read", "project/" + uuid.NewString() + "/task/t1", false, false, false, false},
		{"projects:read", "project/" + uuid.NewString(), false, false, false, false},
		{"users:read", "user/x", false, false, false, false},
	}
	for _, pr := range probes {
		for name, want := range map[string]bool{"Admin": pr.admin, "Editor": pr.editor, "Viewer": pr.viewer} {
			if got := allows(policies[name], pr.action, pr.resource); got != want {
				t.Errorf("%s %s on %s = %v, want %v", name, pr.action, pr.resource, got, want)
			}
		}
	}
}

// The Analyst role edits tasks only while they are in a refinement-category
// status, and reads code without being able to push.
func TestAnalystTemplateBehaviour(t *testing.T) {
	pid := uuid.New()
	project := "project/" + pid.String()
	var grants []iam.Grant
	for _, r := range defaultroles.Instantiate(pid) {
		if r.Name == "Analyst" {
			grants = []iam.Grant{{RoleID: "analyst", ProjectID: pid.String(), Policy: parse(t, r)}}
		}
	}
	if grants == nil {
		t.Fatal("no Analyst template")
	}
	cat := func(c string) map[string][]string { return map[string][]string{"task.status_category": {c}} }
	with := func(m map[string][]string, k, v string) map[string][]string {
		m[k] = []string{v}
		return m
	}
	cases := []struct {
		name, action, resource string
		attrs                  map[string][]string
		want                   bool
	}{
		{"write refinement task", "tasks:write", project + "/task/t1", cat("refinement"), true},
		{"write assigned refinement task", "tasks:write", project + "/task/t1", with(cat("refinement"), "task.assignee_id", uuid.NewString()), false},
		{"write planned refinement task", "tasks:write", project + "/task/t1", with(cat("refinement"), "task.sprint_id", uuid.NewString()), false},
		{"write backlog task", "tasks:write", project + "/task/t1", cat("backlog"), false},
		{"write task without category", "tasks:write", project + "/task/t1", nil, false},
		{"task create gate", "tasks:write", project, nil, true},
		{"delete refinement task", "tasks:delete", project + "/task/t1", cat("refinement"), true},
		{"delete backlog task", "tasks:delete", project + "/task/t1", cat("backlog"), false},
		{"bulk delete gate", "tasks:delete", project, nil, true},
		{"comment on refinement task", "tasks:comment", project + "/task/t1", cat("refinement"), true},
		{"comment on backlog task", "tasks:comment", project + "/task/t1", cat("backlog"), false},
		{"read task", "tasks:read", project + "/task/t1", cat("done"), true},
		{"write doc", "docs:write", project + "/doc/d", nil, true},
		{"delete doc", "docs:delete", project + "/doc/d", nil, false},
		{"chat", "conversations:write", project + "/agent/a/conversation/c", nil, true},
		{"git read", "git:read", project, nil, true},
		{"git write", "git:write", project, nil, false},
		{"git merge", "git:merge", project, nil, false},
		{"sprints write", "sprints:write", project + "/sprint/s", nil, false},
		{"statuses write", "project.settings.task_statuses:write", project, nil, false},
		{"members write", "project.members:write", project, nil, false},
		{"other project", "tasks:write", "project/" + uuid.NewString() + "/task/t1", cat("refinement"), false},
	}
	for _, c := range cases {
		got := iam.Evaluate(grants, iam.Request{Action: c.action, Resource: c.resource, Attrs: c.attrs}).Allowed
		if got != c.want {
			t.Errorf("%s: %s on %s = %v, want %v", c.name, c.action, c.resource, got, c.want)
		}
	}
}

// Analyst has no Deny statements, so a member holding Editor and Analyst keeps
// Editor's write access to assigned and planned tasks, refinement ones included.
func TestAnalystDoesNotRestrictEditor(t *testing.T) {
	pid := uuid.New()
	var grants []iam.Grant
	for _, r := range defaultroles.Instantiate(pid) {
		if r.Name == "Analyst" || r.Name == "Editor" {
			grants = append(grants, iam.Grant{RoleID: r.Name, ProjectID: pid.String(), Policy: parse(t, r)})
		}
	}
	res := "project/" + pid.String() + "/task/t1"
	for _, category := range []string{"inprogress", "refinement"} {
		attrs := map[string][]string{
			"task.status_category": {category},
			"task.assignee_id":     {uuid.NewString()},
			"task.sprint_id":       {uuid.NewString()},
		}
		if !iam.Evaluate(grants, iam.Request{Action: "tasks:write", Resource: res, Attrs: attrs}).Allowed {
			t.Errorf("Editor+Analyst cannot write an assigned %s task in a sprint", category)
		}
	}
}

// ADMIN must cover the role every new account starts with, or an ADMIN could
// not create users or global agents, nor control the accounts holding it (see
// iam.Authorizer.Controls).
func TestAdminAllowsEverythingUserAllows(t *testing.T) {
	byName := map[string]*iam.Policy{}
	for _, r := range defaultroles.Platform() {
		byName[r.Name] = parse(t, r)
	}
	for _, s := range byName[defaultroles.User].Statements {
		for _, action := range s.Actions {
			for _, resource := range s.Resources {
				if !allows(byName["ADMIN"], action, resource) {
					t.Errorf("ADMIN does not allow %s on %s, which USER does", action, resource)
				}
			}
		}
	}
}
