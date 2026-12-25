package postgres

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"

	projectdom "github.com/Paca-AI/api/internal/domain/project"
	projectgroupdom "github.com/Paca-AI/api/internal/domain/projectgroup"
	roledom "github.com/Paca-AI/api/internal/domain/role"
)

// interleave runs first up to the row that hold locks, starts second, and lets
// both finish. By then second waits for a lock, or is done, so the two overlap in
// the same place every time.
func (f *projectGroupFx) interleave(hold string, held any, first, second func() error) (error, error) {
	f.t.Helper()
	holder, err := f.db.BeginTxx(f.t.Context(), nil)
	if err != nil {
		f.t.Fatal(err)
	}
	defer func() { _ = holder.Rollback() }()
	if _, err := holder.ExecContext(f.t.Context(), hold, held); err != nil {
		f.t.Fatal(err)
	}
	start := func(do func() error, waiting int) chan error {
		done := make(chan error, 1)
		go func() { done <- do() }()
		deadline := time.Now().Add(20 * time.Second)
		for len(done) == 0 {
			var n int
			if err := f.db.Get(&n, `
				SELECT count(*) FROM pg_stat_activity
				WHERE datname = current_database() AND wait_event_type = 'Lock'`); err != nil {
				f.t.Fatal(err)
			}
			if n >= waiting {
				break
			}
			if time.Now().After(deadline) {
				f.t.Fatal("neither waiting nor done")
			}
			time.Sleep(time.Millisecond)
		}
		return done
	}
	firstDone := start(first, 1)
	if len(firstDone) > 0 {
		f.t.Fatalf("the first change did not wait for the held row: %v", <-firstDone)
	}
	secondDone := start(second, 2)
	if err := holder.Rollback(); err != nil {
		f.t.Fatal(err)
	}
	return <-firstDone, <-secondDone
}

const (
	holdRole       = `SELECT 1 FROM roles WHERE id = $1 FOR UPDATE`
	holdAccount    = `SELECT 1 FROM accounts WHERE id = $1 FOR UPDATE`
	holdMembership = `SELECT 1 FROM project_members WHERE id = $1 FOR UPDATE`
	holdGroups     = `SELECT 1 FROM project_groups WHERE id = ANY($1::uuid[]) FOR KEY SHARE`
)

// Two changes to one group overlap, in either order. Neither fails with a
// deadlock, and afterwards the memberships are what the two add up to.
func TestProjectGroupRaces_PG(t *testing.T) {
	type race struct {
		hold          string
		held          any
		first, second func() error
		wantSecond    error
		grants        []string
	}
	// Every case gets a group of its own with one project and one member, and the
	// account the case is about.
	type world struct {
		*projectGroupFx
		group, project, member, role, given, account uuid.UUID
	}
	join := func(w world, account uuid.UUID, roles ...uuid.UUID) func() error {
		return func() error {
			_, err := w.groups.SetMember(w.t.Context(), projectgroupdom.SetMemberInput{GroupID: w.group, AccountID: account, RoleIDs: roles})
			return err
		}
	}
	move := func(w world, project uuid.UUID, group *uuid.UUID) func() error {
		return func() error {
			_, err := w.projects.MoveToGroup(w.t.Context(), project, group)
			return err
		}
	}
	create := func(w world, id uuid.UUID, group uuid.UUID, creator *uuid.UUID) func() error {
		return func() error {
			setup := projectdom.ProjectSetup{}
			if creator != nil {
				setup = projectdom.ProjectSetup{Roles: []projectdom.SetupRole{{Name: "Admin", Policy: []byte(rolePolicyRead)}}, Creator: creator, CreatorRole: "Admin"}
			}
			return w.projects.Create(w.t.Context(), &projectdom.Project{ID: id, Name: id.String(), CreatedAt: time.Now(), ProjectGroupID: &group}, setup)
		}
	}
	remove := func(w world) func() error {
		return func() error { return w.projects.RemoveMember(w.t.Context(), w.project, w.account) }
	}
	allow := func(w world, account uuid.UUID, ids ...uuid.UUID) func() error {
		return func() error { return NewAgentRepository(w.db).SetAllowedProjectIDs(w.t.Context(), account, &ids) }
	}

	for name, build := range map[string]func(w world) race{
		"a member joins, a project is created": func(w world) race {
			id := uuid.New()
			return race{hold: holdRole, held: w.role, first: join(w, w.account, w.role), second: create(w, id, w.group, nil),
				grants: []string{grantIn(w.role, w.project), grantIn(w.role, id)}}
		},
		"a project is created, a member joins": func(w world) race {
			id := uuid.New()
			return race{hold: holdAccount, held: w.member, first: create(w, id, w.group, nil), second: join(w, w.account, w.role),
				grants: []string{grantIn(w.role, w.project), grantIn(w.role, id)}}
		},
		"a member joins, a project moves in": func(w world) race {
			p := w.projectIn("other", nil)
			return race{hold: holdRole, held: w.role, first: join(w, w.account, w.role), second: move(w, p, &w.group),
				grants: []string{grantIn(w.role, w.project), grantIn(w.role, p)}}
		},
		"a project moves in, a member joins": func(w world) race {
			p := w.projectIn("other", nil)
			return race{hold: holdAccount, held: w.member, first: move(w, p, &w.group), second: join(w, w.account, w.role),
				grants: []string{grantIn(w.role, w.project), grantIn(w.role, p)}}
		},
		"a member joins, a project moves out": func(w world) race {
			return race{hold: holdRole, held: w.role, first: join(w, w.account, w.role), second: move(w, w.project, nil)}
		},
		"a project moves out, a member leaves": func(w world) race {
			w.setMember(w.group, w.account, w.role)
			return race{hold: holdMembership, held: w.memberID(w.project, w.account), first: move(w, w.project, nil), second: join(w, w.account)}
		},
		"a member leaves, the project is given a direct one": func(w world) race {
			w.setMember(w.group, w.account, w.role)
			add := func() error {
				return w.projects.AddMember(w.t.Context(), &projectdom.ProjectMember{ID: uuid.New(), ProjectID: w.project, AccountID: w.account}, []uuid.UUID{w.given}, nil)
			}
			return race{hold: holdMembership, held: w.memberID(w.project, w.account), first: join(w, w.account), second: add,
				grants: []string{grantIn(w.given, w.project)}}
		},
		"a direct member is removed and joins": func(w world) race {
			id := w.addDirect(w.project, w.account, w.given)
			return race{hold: holdMembership, held: id, first: remove(w), second: join(w, w.account, w.role),
				grants: []string{grantIn(w.role, w.project)}}
		},
		"a direct member joins and is removed": func(w world) race {
			w.addDirect(w.project, w.account, w.given)
			return race{hold: holdRole, held: w.role, first: join(w, w.account, w.role), second: remove(w), wantSecond: projectdom.ErrMemberFromGroup,
				grants: []string{grantIn(w.role, w.project), grantIn(w.given, w.project)}}
		},
		"a project moves in, a direct member is removed": func(w world) race {
			p := w.projectIn("other", nil)
			w.addDirect(p, w.account, w.given)
			w.setMember(w.group, w.account, w.role)
			return race{hold: holdAccount, held: w.member, first: move(w, p, &w.group),
				second:     func() error { return w.projects.RemoveMember(w.t.Context(), p, w.account) },
				wantSecond: projectdom.ErrMemberFromGroup,
				grants:     []string{grantIn(w.role, w.project), grantIn(w.role, p), grantIn(w.given, p)}}
		},
		"a member leaves and is given a role in the project": func(w world) race {
			w.setMember(w.group, w.account, w.role)
			give := func() error {
				_, err := NewRoleRepository(w.db).ReplaceAttachments(w.t.Context(), roledom.ReplaceAttachmentsInput{AccountID: w.account, ProjectID: &w.project, RoleIDs: []uuid.UUID{w.given}})
				return err
			}
			return race{hold: holdMembership, held: w.memberID(w.project, w.account), first: join(w, w.account), second: give, wantSecond: roledom.ErrMemberNotFound}
		},
		"two projects change places between two groups": func(w world) race {
			other := w.projectGroupFx.group("other")
			p := w.projectIn("other", &other)
			w.setMember(w.group, w.account, w.role)
			w.setMember(other, w.account, w.given)
			// Both groups are held, so that each move would have one of them when it
			// asks for the other, if it took the old one first.
			return race{hold: holdGroups, held: uuidStrings([]uuid.UUID{w.group, other}), first: move(w, w.project, &other), second: move(w, p, &w.group),
				grants: []string{grantIn(w.given, w.project), grantIn(w.role, p)}}
		},
		"a member joins, the group is deleted": func(w world) race {
			w.setMember(w.group, w.member)
			del := func() error { _, err := w.groups.Delete(w.t.Context(), w.group); return err }
			return race{hold: holdRole, held: w.role, first: join(w, w.account, w.role), second: del, wantSecond: projectgroupdom.ErrHasMembers,
				grants: []string{grantIn(w.role, w.project)}}
		},
		"the group is deleted while a project is created in it": func(w world) race {
			w.setMember(w.group, w.member)
			id := uuid.New()
			del := func() error {
				projects, err := w.groups.Delete(w.t.Context(), w.group)
				if err == nil && len(projects) != 2 {
					err = fmt.Errorf("the delete reports %v, not the new project too", projects)
				}
				return err
			}
			return race{hold: holdAccount, held: w.member, first: create(w, id, w.group, &w.member), second: del}
		},
		"the group is deleted while its project moves out": func(w world) race {
			w.setMember(w.group, w.member)
			del := func() error { _, err := w.groups.Delete(w.t.Context(), w.group); return err }
			return race{hold: holdGroups, held: uuidStrings([]uuid.UUID{w.group}), first: del, second: move(w, w.project, nil)}
		},
		"an agent joins, its allow-list changes": func(w world) race {
			w.account = w.agent(nil, false)
			return race{hold: holdRole, held: w.role, first: join(w, w.account, w.role), second: allow(w, w.account)}
		},
		"an allow-list changes, a project moves in": func(w world) race {
			a, p := w.agent(nil, false), w.projectIn("other", nil)
			w.setMember(w.group, a, w.role)
			return race{hold: holdMembership, held: w.memberID(w.project, a), first: allow(w, a, p), second: move(w, p, &w.group)}
		},
		"an agent joins and is deleted": func(w world) race {
			a := w.agent(nil, false)
			del := func() error { return NewAgentRepository(w.db).SoftDeleteGlobalAgentCascade(w.t.Context(), a) }
			return race{hold: holdRole, held: w.role, first: join(w, a, w.role), second: del}
		},
		"an agent is deleted and joins": func(w world) race {
			a := w.agent(nil, false)
			w.setMember(w.group, a, w.role)
			del := func() error { return NewAgentRepository(w.db).SoftDeleteGlobalAgentCascade(w.t.Context(), a) }
			return race{hold: holdMembership, held: w.memberID(w.project, a), first: del, second: join(w, a, w.role), wantSecond: roledom.ErrUserNotFound}
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newProjectGroupFx(t)
			w := world{projectGroupFx: f, group: f.group("g"), member: f.user(false), role: f.role(rolePolicyRead), given: f.role(rolePolicyRead), account: f.user(false)}
			w.project = f.projectIn("p", &w.group)
			f.setMember(w.group, w.member, w.given)
			r := build(w)
			first, second := f.interleave(r.hold, r.held, r.first, r.second)
			if first != nil {
				t.Errorf("first: %v", first)
			}
			if !errors.Is(second, r.wantSecond) {
				t.Errorf("second: %v, want %v", second, r.wantSecond)
			}
			f.consistent("afterwards")
			wantStrings(t, "grants", f.grants(w.account), r.grants...)
		})
	}
}
