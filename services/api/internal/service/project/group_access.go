package projectsvc

import (
	"context"
	"log/slog"
	"strings"

	"github.com/google/uuid"

	projectdom "github.com/Paca-AI/api/internal/domain/project"
	"github.com/Paca-AI/api/internal/events"
	activitysvc "github.com/Paca-AI/api/internal/service/activity"
)

// accountMemberships reads an account's memberships of all live projects, with
// their roles; *postgres.ProjectRepository implements it.
type accountMemberships interface {
	ListMembershipsOfAccount(ctx context.Context, accountID uuid.UUID) ([]*projectdom.ProjectMember, error)
}

// membersCache drops a project's cached member list; *CachedService implements it.
type membersCache interface {
	InvalidateMembersCache(ctx context.Context, projectID uuid.UUID) error
}

// GroupAccess does what follows a change of what one account may do through its
// project groups. Moving a project is the other such change; see MoveToGroup.
type GroupAccess struct {
	memberships accountMemberships
	members     membersCache
	roles       RoleInvalidator
	activity    activitysvc.Recorder
}

// NewGroupAccess returns a GroupAccess.
func NewGroupAccess(memberships accountMemberships, members membersCache, roles RoleInvalidator, activity activitysvc.Recorder) *GroupAccess {
	return &GroupAccess{memberships: memberships, members: members, roles: roles, activity: activity}
}

// Change runs change, which stores a new set of group roles or a new allow-list
// for the account. Then it drops the member lists that show the account, has open
// connections checked again and records where the account came or went.
func (g *GroupAccess) Change(ctx context.Context, accountID uuid.UUID, change func() error) error {
	before, err := g.memberships.ListMembershipsOfAccount(ctx, accountID)
	if err != nil {
		return err
	}
	if err := change(); err != nil {
		return err
	}
	// The change is stored; a request cancelled now must not skip the rest.
	ctx = context.WithoutCancel(ctx)
	g.roles.Invalidate()
	after, err := g.memberships.ListMembershipsOfAccount(ctx, accountID)
	dropped := make(map[uuid.UUID]bool)
	for _, m := range append(append([]*projectdom.ProjectMember{}, before...), after...) {
		if len(m.GroupRoles) > 0 && !dropped[m.ProjectID] {
			dropped[m.ProjectID] = true
			_ = g.members.InvalidateMembersCache(ctx, m.ProjectID)
		}
	}
	if err != nil {
		slog.WarnContext(ctx, "changes of project group access not recorded", "account_id", accountID, "error", err)
		return nil
	}
	recordGroupAccess(ctx, g.activity, before, after)
	return nil
}

// recordGroupAccess records who became a member of a project, or stopped being
// one, because of a group: the difference between before and after, without the
// members that were given a role in the project itself.
func recordGroupAccess(ctx context.Context, rec activitysvc.Recorder, before, after []*projectdom.ProjectMember) {
	recordOnlyIn := func(topic string, members, others []*projectdom.ProjectMember) {
		ids := make(map[uuid.UUID]bool, len(others))
		for _, m := range others {
			ids[m.ID] = true
		}
		for _, m := range members {
			if ids[m.ID] || len(m.Roles) > 0 || len(m.GroupRoles) == 0 {
				continue
			}
			names := make([]string, len(m.GroupRoles))
			for i, r := range m.GroupRoles {
				names[i] = r.Name
			}
			// The payload says that a group is behind it, not which one: whoever
			// reads the log may not be allowed to see the group.
			payload := memberPayload(m)
			payload["role_name"], payload["role_names"], payload["via_group"] = strings.Join(names, ", "), names, true
			rec.Record(ctx, activitysvc.Entry{
				ProjectID: m.ProjectID, EntityType: events.EntityMember, EntityID: m.ID, Topic: topic, Payload: payload,
			})
		}
	}
	recordOnlyIn(TopicMemberRemoved, before, after)
	recordOnlyIn(TopicMemberAdded, after, before)
}
