package projectsvc

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/google/uuid"

	projectdom "github.com/Paca-AI/api/internal/domain/project"
	roledom "github.com/Paca-AI/api/internal/domain/role"
	activitysvc "github.com/Paca-AI/api/internal/service/activity"
)

// groupAccessFake answers the reads before and after a change, and records what
// follows it.
type groupAccessFake struct {
	reads   [][]*projectdom.ProjectMember
	readErr error
	dropped []uuid.UUID
}

func (f *groupAccessFake) next(ctx context.Context) ([]*projectdom.ProjectMember, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if len(f.reads) == 0 {
		return nil, f.readErr
	}
	members := f.reads[0]
	f.reads = f.reads[1:]
	return members, nil
}

func (f *groupAccessFake) ListMembershipsOfAccount(ctx context.Context, _ uuid.UUID) ([]*projectdom.ProjectMember, error) {
	return f.next(ctx)
}

func (f *groupAccessFake) InvalidateMembersCache(ctx context.Context, projectID uuid.UUID) error {
	f.dropped = append(f.dropped, projectID)
	return ctx.Err()
}

func groupMembership(direct, viaGroup string) *projectdom.ProjectMember {
	m := &projectdom.ProjectMember{ID: uuid.New(), ProjectID: uuid.New(), AccountID: uuid.New(), MemberType: "human", FullName: "Ann"}
	if direct != "" {
		m.Roles = []roledom.Summary{{ID: uuid.New(), Name: direct}}
	}
	if viaGroup != "" {
		m.GroupRoles = []roledom.Summary{{ID: uuid.New(), Name: viaGroup}}
	}
	return m
}

// with returns the same membership with another group role.
func with(m *projectdom.ProjectMember, viaGroup string) *projectdom.ProjectMember {
	other := *m
	other.GroupRoles = nil
	if viaGroup != "" {
		other.GroupRoles = []roledom.Summary{{ID: uuid.New(), Name: viaGroup}}
	}
	return &other
}

// addedMembers records the calls of a member-added hook.
type addedMembers [][2]uuid.UUID

func (a *addedMembers) hook(ctx context.Context, projectID, accountID uuid.UUID) {
	if ctx.Err() == nil {
		*a = append(*a, [2]uuid.UUID{projectID, accountID})
	}
}

// check expects one call, for the member that joined.
func (a addedMembers) check(t *testing.T, joined *projectdom.ProjectMember) {
	t.Helper()
	if want := (addedMembers{{joined.ProjectID, joined.AccountID}}); !slices.Equal(a, want) {
		t.Errorf("member-added hook called for %v, want %v", a, want)
	}
}

// checkGroupEntries expects one entry that left and one that joined.
func checkGroupEntries(t *testing.T, entries []activitysvc.Entry, left, joined *projectdom.ProjectMember) {
	t.Helper()
	if len(entries) != 2 {
		t.Fatalf("entries = %+v, want two", entries)
	}
	for i, want := range []struct {
		topic  string
		member *projectdom.ProjectMember
	}{{TopicMemberRemoved, left}, {TopicMemberAdded, joined}} {
		e, role := entries[i], want.member.GroupRoles[0].Name
		payload, _ := e.Payload.(map[string]any)
		names, _ := payload["role_names"].([]string)
		if e.Topic != want.topic || e.ProjectID != want.member.ProjectID || e.EntityID != want.member.ID ||
			payload["via_group"] != true || payload["name"] != "Ann" || payload["role_name"] != role || !slices.Equal(names, []string{role}) {
			t.Errorf("entry %d = %+v, want %s of %s", i, e, want.topic, want.member.ID)
		}
	}
}

// The client goes away as soon as the change is stored: the member lists, open
// connections and the log follow all the same.
func TestGroupAccessChange_FollowsUp(t *testing.T) {
	left, joined := groupMembership("", "Reader"), groupMembership("", "Editor")
	kept, direct, elsewhere := groupMembership("", "Reader"), groupMembership("Admin", ""), groupMembership("Admin", "")
	f := &groupAccessFake{reads: [][]*projectdom.ProjectMember{
		{left, kept, direct, elsewhere},
		{joined, with(kept, "Editor"), with(direct, "Editor"), elsewhere},
	}}
	inv, entries, added := &countingInvalidator{}, recordedEntries{}, addedMembers{}
	ctx, cancel := context.WithCancel(t.Context())
	if err := NewGroupAccess(f, f, inv, &entries).WithMemberAddedHook(added.hook).Change(ctx, uuid.New(), func() error { cancel(); return nil }); err != nil {
		t.Fatal(err)
	}
	if want := []uuid.UUID{left.ProjectID, kept.ProjectID, joined.ProjectID, direct.ProjectID}; !slices.Equal(f.dropped, want) {
		t.Errorf("dropped the member lists of %v, want %v", f.dropped, want)
	}
	if inv.calls != 1 {
		t.Errorf("%d announcements, want one", inv.calls)
	}
	checkGroupEntries(t, entries, left, joined)
	added.check(t, joined)
}

func TestGroupAccessChange_Failures(t *testing.T) {
	boom := errors.New("boom")
	member := groupMembership("", "Reader")
	for _, tc := range []struct {
		name          string
		fake          *groupAccessFake
		change        error
		want          error
		ran           bool
		dropped, told int
	}{
		{name: "not read before", fake: &groupAccessFake{readErr: boom}, want: boom},
		{name: "not changed", fake: &groupAccessFake{reads: [][]*projectdom.ProjectMember{{member}, {}}}, change: boom, want: boom, ran: true},
		// The change is stored, so it is not reported as failed.
		{name: "not read after", fake: &groupAccessFake{reads: [][]*projectdom.ProjectMember{{member}}, readErr: boom}, ran: true, dropped: 1, told: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			inv, entries, ran := &countingInvalidator{}, recordedEntries{}, false
			err := NewGroupAccess(tc.fake, tc.fake, inv, &entries).Change(t.Context(), uuid.New(), func() error { ran = true; return tc.change })
			if !errors.Is(err, tc.want) || ran != tc.ran || len(tc.fake.dropped) != tc.dropped || inv.calls != tc.told || len(entries) != 0 {
				t.Errorf("err %v, ran %v, dropped %d, announced %d, recorded %d", err, ran, len(tc.fake.dropped), inv.calls, len(entries))
			}
		})
	}
}

// groupedProjectRepo is a repository whose member list changes with the group.
type groupedProjectRepo struct {
	*fakeProjectRepo
	members *groupAccessFake
}

func (r groupedProjectRepo) ListAllMembers(ctx context.Context, _ uuid.UUID) ([]*projectdom.ProjectMember, error) {
	return r.members.next(ctx)
}

func TestMoveToGroup_RecordsWhoCameAndWent(t *testing.T) {
	left, joined, direct := groupMembership("", "Reader"), groupMembership("", "Editor"), groupMembership("Admin", "Reader")
	members := &groupAccessFake{reads: [][]*projectdom.ProjectMember{{left, direct}, {joined, with(direct, "")}}}
	repo := groupedProjectRepo{newFakeProjectRepo(), members}
	project := &projectdom.Project{ID: uuid.New(), Name: "Website"}
	repo.projects[project.ID] = project
	inv, entries, added, group := &countingInvalidator{}, recordedEntries{}, addedMembers{}, uuid.New()
	svc := New(repo, nil, nil).WithActivityRecorder(&entries).WithRoleInvalidator(inv).WithMemberAddedHook(added.hook)
	if _, err := svc.MoveToGroup(t.Context(), project.ID, &group); err != nil || inv.calls != 1 || len(entries) != 3 {
		t.Fatalf("move: %v, %d announcements, entries %+v", err, inv.calls, entries)
	}
	checkGroupEntries(t, entries[1:], left, joined)
	added.check(t, joined)

	if _, err := svc.MoveToGroup(t.Context(), project.ID, &group); err != nil || inv.calls != 1 || len(entries) != 3 {
		t.Errorf("no move: %v, %d announcements, %d entries", err, inv.calls, len(entries))
	}
}

func TestCreate_RecordsTheMembersOfItsGroup(t *testing.T) {
	joined, creator, group := groupMembership("", "Editor"), groupMembership("Admin", "Editor"), uuid.New()
	for _, in := range []projectdom.CreateProjectInput{{Name: "A"}, {Name: "B", ProjectGroupID: &group}} {
		repo := groupedProjectRepo{newFakeProjectRepo(), &groupAccessFake{reads: [][]*projectdom.ProjectMember{{joined, creator}}}}
		inv, entries := &countingInvalidator{}, recordedEntries{}
		if _, err := New(repo, nil, nil).WithActivityRecorder(&entries).WithRoleInvalidator(inv).Create(t.Context(), in); err != nil {
			t.Fatal(err)
		}
		want := 0
		if in.ProjectGroupID != nil {
			want = 1
		}
		if inv.calls != want || len(entries) != want || (want == 1 && entries[0].EntityID != joined.ID) {
			t.Errorf("%s: %d announcements, entries %+v", in.Name, inv.calls, entries)
		}
	}
}
