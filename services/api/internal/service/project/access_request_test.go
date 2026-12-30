package projectsvc

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"

	notificationdom "github.com/Paca-AI/api/internal/domain/notification"
	projectdom "github.com/Paca-AI/api/internal/domain/project"
	"github.com/Paca-AI/api/internal/platform/authz/iam"
)

// accessRequestFake stands in for everything AccessRequests depends on.
type accessRequestFake struct {
	pending  map[uuid.UUID]bool
	project  uuid.UUID
	members  []*projectdom.ProjectMember
	managers map[uuid.UUID]bool
	broken   uuid.UUID // whose authorization fails
	sent     []notificationdom.NotifyAccessInput
	sendErr  error
}

func (f *accessRequestFake) Create(_ context.Context, projectID, accountID uuid.UUID, _ string) (bool, error) {
	if projectID != f.project || f.pending[accountID] {
		return false, nil
	}
	f.pending[accountID] = true
	return true, nil
}

func (f *accessRequestFake) List(context.Context, uuid.UUID) ([]*projectdom.AccessRequest, error) {
	return nil, nil
}

func (f *accessRequestFake) Delete(_ context.Context, _, accountID uuid.UUID) (bool, error) {
	was := f.pending[accountID]
	delete(f.pending, accountID)
	return was, nil
}

func (f *accessRequestFake) FindByID(_ context.Context, id uuid.UUID) (*projectdom.Project, error) {
	return &projectdom.Project{ID: id, Name: "Secret"}, nil
}

func (f *accessRequestFake) ListAllMembers(context.Context, uuid.UUID) ([]*projectdom.ProjectMember, error) {
	return f.members, nil
}

func (f *accessRequestFake) Authorize(_ context.Context, p iam.Principal, action, resource string, _ ...iam.AuthzOption) (iam.Result, error) {
	id := uuid.MustParse(p.ID)
	if id == f.broken {
		return iam.Result{Allowed: true}, errors.New("store down")
	}
	ok := p.Type == "user" && action == "project.members:write" && resource == "project/"+f.project.String()
	return iam.Result{Allowed: ok && f.managers[id]}, nil
}

func (f *accessRequestFake) NotifyAccess(_ context.Context, in notificationdom.NotifyAccessInput) error {
	f.sent = append(f.sent, in)
	return f.sendErr
}

func newAccessRequestFake() (*accessRequestFake, *AccessRequests) {
	f := &accessRequestFake{pending: map[uuid.UUID]bool{}, project: uuid.New(), managers: map[uuid.UUID]bool{}}
	return f, NewAccessRequests(f, f, f, f)
}

func (f *accessRequestFake) member(kind string, manages bool) uuid.UUID {
	id := uuid.New()
	f.members = append(f.members, &projectdom.ProjectMember{AccountID: id, MemberType: kind})
	f.managers[id] = manages
	return id
}

func TestAccessRequests_TellsThoseWhoCanDecide(t *testing.T) {
	f, svc := newAccessRequestFake()
	admin := f.member("human", true)
	f.member("human", false)
	f.member("agent", true)
	f.broken = f.member("human", true)
	second := f.member("human", true)
	asker := uuid.New()

	assert.NoError(t, svc.Request(t.Context(), f.project, asker, "please"))

	want := func(to uuid.UUID) notificationdom.NotifyAccessInput {
		return notificationdom.NotifyAccessInput{
			Type: notificationdom.NotificationTypeAccessRequested, ProjectID: f.project, ProjectName: "Secret",
			RecipientAccountID: to, ActorAccountID: &asker, Message: "please",
		}
	}
	assert.Equal(t, []notificationdom.NotifyAccessInput{want(admin), want(second)}, f.sent)

	f.sent = nil
	assert.NoError(t, svc.Request(t.Context(), f.project, asker, "please!"), "asking twice")
	assert.NoError(t, svc.Request(t.Context(), uuid.New(), asker, ""), "a project that does not exist")
	assert.Empty(t, f.sent)
}

func TestAccessRequests_TellsWhoAskedOnce(t *testing.T) {
	f, svc := newAccessRequestFake()
	asker, admin := uuid.New(), uuid.New()
	last := func() notificationdom.NotificationType {
		t.Helper()
		if assert.Len(t, f.sent, 1) {
			assert.Equal(t, asker, f.sent[0].RecipientAccountID)
			assert.Equal(t, &admin, f.sent[0].ActorAccountID)
			return f.sent[0].Type
		}
		return ""
	}

	svc.MemberAdded(t.Context(), f.project, asker, &admin)
	assert.Empty(t, f.sent, "added without having asked")

	f.pending[asker] = true
	svc.MemberAdded(t.Context(), f.project, asker, &admin)
	assert.Equal(t, notificationdom.NotificationTypeAccessApproved, last())

	f.sent = nil
	assert.NoError(t, svc.Decline(t.Context(), f.project, asker, admin), "already decided")
	assert.Empty(t, f.sent)

	f.pending[asker], f.sendErr = true, errors.New("no inbox")
	assert.NoError(t, svc.Decline(t.Context(), f.project, asker, admin), "a lost notification does not undo the decision")
	assert.Equal(t, notificationdom.NotificationTypeAccessDeclined, last())
	assert.Empty(t, f.pending)
}

func TestAddMember_RunsTheMemberAddedHook(t *testing.T) {
	projectID, userID, admin := uuid.New(), uuid.New(), uuid.New()
	added := false
	addErr := errors.New("no such role")
	repo := &memberServiceRepoMock{
		findByID: func(_ context.Context, id uuid.UUID) (*projectdom.Project, error) {
			return &projectdom.Project{ID: id}, nil
		},
		findMember: func(context.Context, uuid.UUID, uuid.UUID) (*projectdom.ProjectMember, error) {
			if !added {
				return nil, projectdom.ErrMemberNotFound
			}
			return &projectdom.ProjectMember{ID: uuid.New()}, nil
		},
		addMember: func(context.Context, *projectdom.ProjectMember) error {
			added = addErr == nil
			return addErr
		},
	}
	calls := 0
	svc := New(repo, nil, nil).WithMemberAddedHook(func(_ context.Context, p, a uuid.UUID, by *uuid.UUID) {
		calls++
		assert.Equal(t, []uuid.UUID{projectID, userID, admin}, []uuid.UUID{p, a, *by})
	})
	in := projectdom.AddMemberInput{UserID: userID, RoleIDs: []uuid.UUID{uuid.New()}, CreatedBy: &admin}

	_, err := svc.AddMember(t.Context(), projectID, in)
	assert.ErrorIs(t, err, addErr)
	assert.Zero(t, calls, "nobody was added")

	addErr = nil
	_, err = svc.AddMember(t.Context(), projectID, in)
	assert.NoError(t, err)
	assert.Equal(t, 1, calls)
}
