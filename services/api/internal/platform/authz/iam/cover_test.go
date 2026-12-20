package iam

import "testing"

func TestCovers(t *testing.T) {
	cond := Conditions{"StringEquals": {"task.sprint_id": {"s1"}}}
	tests := []struct {
		name   string
		grants []Grant
		cand   *Policy
		want   bool
	}{
		{"star on star grants anything",
			[]Grant{grantOf("", allowStmt([]string{"*"}, []string{"*"}, nil))},
			candidate(allowStmt([]string{"users:write", "tasks:*"}, []string{"project/P/task/*", "user/*"}, cond)), true},
		{"domain wildcard covers verb",
			[]Grant{grantOf("", allowStmt([]string{"tasks:*"}, []string{"*"}, nil))},
			candidate(allowStmt([]string{"tasks:read"}, []string{"project/P/*"}, nil)), true},
		{"domain wildcard covers itself",
			[]Grant{grantOf("", allowStmt([]string{"tasks:*"}, []string{"*"}, nil))},
			candidate(allowStmt([]string{"tasks:*"}, []string{"project/P/*"}, nil)), true},
		{"verb does not cover domain wildcard",
			[]Grant{grantOf("", allowStmt([]string{"tasks:read"}, []string{"*"}, nil))},
			candidate(allowStmt([]string{"tasks:*"}, []string{"project/P/*"}, nil)), false},
		{"domain wildcard does not cover star",
			[]Grant{grantOf("", allowStmt([]string{"tasks:*"}, []string{"*"}, nil))},
			candidate(allowStmt([]string{"*"}, []string{"project/P/*"}, nil)), false},
		{"other domain not covered",
			[]Grant{grantOf("", allowStmt([]string{"tasks:*"}, []string{"*"}, nil))},
			candidate(allowStmt([]string{"users:write"}, []string{"user/*"}, nil)), false},
		{"project wildcard covers task kind",
			[]Grant{grantOf("", allowStmt([]string{"tasks:*"}, []string{"project/P/*"}, nil))},
			candidate(allowStmt([]string{"tasks:read"}, []string{"project/P/task/*"}, nil)), true},
		{"specific task does not cover task wildcard",
			[]Grant{grantOf("", allowStmt([]string{"tasks:*"}, []string{"project/P/task/t1"}, nil))},
			candidate(allowStmt([]string{"tasks:read"}, []string{"project/P/task/*"}, nil)), false},
		{"task wildcard covers specific task",
			[]Grant{grantOf("", allowStmt([]string{"tasks:*"}, []string{"project/P/task/*"}, nil))},
			candidate(allowStmt([]string{"tasks:read"}, []string{"project/P/task/t1"}, nil)), true},
		{"other project not covered",
			[]Grant{grantOf("", allowStmt([]string{"tasks:*"}, []string{"project/P/*"}, nil))},
			candidate(allowStmt([]string{"tasks:read"}, []string{"project/Q/task/*"}, nil)), false},
		{"wildcard project not covered by one project",
			[]Grant{grantOf("", allowStmt([]string{"tasks:*"}, []string{"project/P/*"}, nil))},
			candidate(allowStmt([]string{"tasks:read"}, []string{"project/*/task/*"}, nil)), false},
		{"conditional caller allow does not cover",
			[]Grant{grantOf("", allowStmt([]string{"tasks:*"}, []string{"project/P/*"}, cond))},
			candidate(allowStmt([]string{"tasks:read"}, []string{"project/P/task/*"}, nil)), false},
		{"candidate conditions need the same coverage",
			[]Grant{grantOf("", allowStmt([]string{"tasks:read"}, []string{"project/P/*"}, nil))},
			candidate(allowStmt([]string{"tasks:write"}, []string{"project/P/task/*"}, cond)), false},
		{"candidate conditions do not widen the need",
			[]Grant{grantOf("", allowStmt([]string{"tasks:read"}, []string{"project/P/*"}, nil))},
			candidate(allowStmt([]string{"tasks:read"}, []string{"project/P/task/*"}, cond)), true},
		{"every pair must be covered",
			[]Grant{grantOf("", allowStmt([]string{"tasks:*"}, []string{"project/P/*"}, nil))},
			candidate(allowStmt([]string{"tasks:read"}, []string{"project/P/task/*", "project/Q/task/*"}, nil)), false},
		{"every statement must be covered",
			[]Grant{grantOf("", allowStmt([]string{"tasks:*"}, []string{"project/P/*"}, nil))},
			candidate(
				allowStmt([]string{"tasks:read"}, []string{"project/P/task/*"}, nil),
				allowStmt([]string{"users:write"}, []string{"project/P/task/*"}, nil)), false},
		{"candidate deny is always grantable",
			nil,
			candidate(denyStmt([]string{"*"}, []string{"*"}, nil)), true},
		{"policy without statements is grantable",
			nil, candidate(), true},
		{"nothing held, nothing grantable",
			nil, candidate(allowStmt([]string{"tasks:read"}, []string{"*"}, nil)), false},
		{"unparsable caller policy holds nothing",
			[]Grant{{RoleID: "x", Policy: nil}},
			candidate(allowStmt([]string{"tasks:read"}, []string{"*"}, nil)), false},
		{"nil candidate",
			[]Grant{grantOf("", allowStmt([]string{"*"}, []string{"*"}, nil))}, nil, false},

		// Denies of the caller.
		{"unconditional deny of the pair blocks",
			[]Grant{grantOf("",
				allowStmt([]string{"*"}, []string{"*"}, nil),
				denyStmt([]string{"tasks:write"}, []string{"project/P/task/*"}, nil))},
			candidate(allowStmt([]string{"tasks:write"}, []string{"project/P/task/*"}, nil)), false},
		{"conditional deny of the pair blocks too",
			[]Grant{grantOf("",
				allowStmt([]string{"*"}, []string{"*"}, nil),
				denyStmt([]string{"tasks:write"}, []string{"project/P/task/*"}, cond))},
			candidate(allowStmt([]string{"tasks:write"}, []string{"project/P/task/*"}, nil)), false},
		{"deny of one verb blocks the domain wildcard",
			[]Grant{grantOf("",
				allowStmt([]string{"*"}, []string{"*"}, nil),
				denyStmt([]string{"tasks:delete"}, []string{"*"}, nil))},
			candidate(allowStmt([]string{"tasks:*"}, []string{"project/P/task/*"}, nil)), false},
		{"deny of the domain blocks one verb",
			[]Grant{grantOf("",
				allowStmt([]string{"*"}, []string{"*"}, nil),
				denyStmt([]string{"tasks:*"}, []string{"*"}, nil))},
			candidate(allowStmt([]string{"tasks:read"}, []string{"project/P/task/*"}, nil)), false},
		{"deny of a specific task blocks the task wildcard",
			[]Grant{grantOf("",
				allowStmt([]string{"*"}, []string{"*"}, nil),
				denyStmt([]string{"tasks:read"}, []string{"project/P/task/t1"}, nil))},
			candidate(allowStmt([]string{"tasks:read"}, []string{"project/P/task/*"}, nil)), false},
		{"deny elsewhere does not block",
			[]Grant{grantOf("",
				allowStmt([]string{"*"}, []string{"*"}, nil),
				denyStmt([]string{"tasks:write"}, []string{"project/Q/task/*"}, nil),
				denyStmt([]string{"users:write"}, []string{"project/P/task/*"}, nil))},
			candidate(allowStmt([]string{"tasks:write"}, []string{"project/P/task/*"}, nil)), true},
		{"deny in the covering role blocks",
			[]Grant{grantOf("P",
				allowStmt([]string{"*"}, []string{"*"}, nil),
				denyStmt([]string{"tasks:write"}, []string{"project/P/task/*"}, nil))},
			candidate(allowStmt([]string{"tasks:write"}, []string{"project/P/task/*"}, nil)), false},
		{"deny from another role does not block",
			[]Grant{
				grantOf("", allowStmt([]string{"*"}, []string{"*"}, nil)),
				grantOf("", denyStmt([]string{"environments:connect"}, []string{"project/*/environment/*"}, cond)),
			},
			candidate(allowStmt([]string{"environments:*"}, []string{"project/P/*"}, nil)), true},

		// Project-scoped callers.
		{"project-scoped allow covers inside its project",
			[]Grant{grantOf("P", allowStmt([]string{"*"}, []string{"project/P/*"}, nil))},
			candidate(allowStmt([]string{"tasks:*"}, []string{"project/P/task/*"}, nil)), true},
		{"project-scoped allow does not cover another project",
			[]Grant{grantOf("P", allowStmt([]string{"*"}, []string{"project/*/*"}, nil))},
			candidate(allowStmt([]string{"tasks:*"}, []string{"project/Q/task/*"}, nil)), false},
		{"project-scoped star on star stays inside its project",
			[]Grant{grantOf("P", allowStmt([]string{"*"}, []string{"*"}, nil))},
			candidate(allowStmt([]string{"tasks:*"}, []string{"project/Q/task/*"}, nil)), false},
		{"project-scoped allow does not cover platform resources",
			[]Grant{grantOf("P", allowStmt([]string{"*"}, []string{"*"}, nil))},
			candidate(allowStmt([]string{"users:write"}, []string{"user/*"}, nil)), false},
		{"project-scoped allow does not cover a wildcard project",
			[]Grant{grantOf("P", allowStmt([]string{"*"}, []string{"*"}, nil))},
			candidate(allowStmt([]string{"tasks:read"}, []string{"project/*/task/*"}, nil)), false},
		{"project-scoped deny does not limit a platform role",
			[]Grant{
				grantOf("", allowStmt([]string{"*"}, []string{"*"}, nil)),
				grantOf("P", denyStmt([]string{"tasks:write"}, []string{"project/P/task/*"}, nil)),
			},
			candidate(allowStmt([]string{"tasks:write"}, []string{"project/P/task/*"}, nil)), true},
		{"project-scoped deny does not apply in another project",
			[]Grant{
				grantOf("", allowStmt([]string{"*"}, []string{"*"}, nil)),
				grantOf("P", denyStmt([]string{"tasks:write"}, []string{"*"}, nil)),
			},
			candidate(allowStmt([]string{"tasks:write"}, []string{"project/Q/task/*"}, nil)), true},
		{"nor a pattern that reaches its project",
			[]Grant{
				grantOf("", allowStmt([]string{"*"}, []string{"*"}, nil)),
				grantOf("P", denyStmt([]string{"tasks:write"}, []string{"*"}, nil)),
			},
			candidate(allowStmt([]string{"tasks:write"}, []string{"project/*/task/*"}, nil)), true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := covers(tc.grants, tc.cand); got != tc.want {
				t.Fatalf("GrantsCover = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestResourcesOverlap(t *testing.T) {
	tests := []struct {
		a, b string
		want bool
	}{
		{"*", "project/P", true},
		{"project/P", "project/P", true},
		{"project/P/*", "project/P", true},
		{"project/P", "project/P/*", true},
		{"project/P/*", "project/P/task/*", true},
		{"project/P/task/*", "project/P/task/t1", true},
		{"project/P/task/t1", "project/P/task/t2", false},
		{"project/P/*", "project/Q/*", false},
		{"project/*/task/*", "project/P/*", true},
		{"project/*/task/*", "project/P/sprint/*", false},
		{"project/P", "project/P/task/t1", false},
		{"user/*", "role/*", false},
		{"project/*", "project/P/task/t1", true},
		{"project/*/task", "project/P/task/t1", false},
	}
	for _, tc := range tests {
		if got := resourcesOverlap(tc.a, tc.b); got != tc.want {
			t.Errorf("resourcesOverlap(%q,%q) = %v, want %v", tc.a, tc.b, got, tc.want)
		}
		if got := resourcesOverlap(tc.b, tc.a); got != tc.want {
			t.Errorf("resourcesOverlap(%q,%q) = %v, want %v (symmetry)", tc.b, tc.a, got, tc.want)
		}
	}
}
