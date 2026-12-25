package iam

import (
	"context"
	"fmt"
	"slices"
)

// Controls reports whether caller may do something that lets them act as the
// account accountID (change its credentials, or what it runs). They may if it
// is their own, or if for every role it holds, in every scope, they hold that
// role or may roles:assign it. A role is held when it is attached to the caller
// there, or their other roles allow everything it allows. The kind of account
// makes no difference. An error means the answer is unknown: deny.
//
// A role held through a project group is judged once for the group, not in the
// projects that give it today: see controlsGroupRoles.
func (a *Authorizer) Controls(ctx context.Context, caller Principal, accountID string, groups GroupRoles) (bool, error) {
	if !caller.valid() || accountID == "" {
		return false, nil
	}
	if caller.ID == accountID {
		return true, nil
	}
	targetGrants, err := a.store.ListGrants(ctx, Principal{ID: accountID})
	if err != nil {
		return false, fmt.Errorf("iam: list grants: %w", err)
	}
	groupGrants, err := groups.GroupGrants(ctx, accountID)
	if err != nil {
		return false, fmt.Errorf("iam: list group grants: %w", err)
	}
	targetGrants = slices.DeleteFunc(slices.Clone(targetGrants), func(g Grant) bool { return g.ViaGroup })
	if len(targetGrants) == 0 && len(groupGrants) == 0 {
		return true, nil
	}
	own, err := a.store.ListGrants(ctx, caller)
	if err != nil {
		return false, fmt.Errorf("iam: list grants: %w", err)
	}
	if ok, err := a.coversAll(ctx, caller, own, targetGrants); err != nil || !ok {
		return false, err
	}
	return a.controlsGroupRoles(ctx, caller, own, groupGrants, groups)
}

// GroupGrant is a role an account holds in a project group, and so in every
// project the group has or will have.
type GroupGrant struct {
	GroupID string
	RoleID  string
	Policy  *Policy
}

// GroupRoles reads the roles accounts hold in project groups. It has to list a
// role also when the group has no project, or an agent's allow-list names none
// of them. A policy that does not parse comes back nil, as from a Store.
type GroupRoles interface {
	GroupGrants(ctx context.Context, accountID string) ([]GroupGrant, error)
}

// controlsGroupRoles is the Controls rule for roles held in project groups. The
// group can get any project, and whoever controls an agent can widen its
// allow-list, so what the caller holds or may assign in the projects of today
// does not count. They need, for every role, one of:
//
//   - that role, or roles that allow everything it allows in any project, held
//     platform-wide or in the same group;
//   - roles:assign on it in the group, or in every project.
func (a *Authorizer) controlsGroupRoles(ctx context.Context, caller Principal, own []Grant, grants []GroupGrant, groups GroupRoles) (bool, error) {
	if len(grants) == 0 {
		return true, nil
	}
	var ownGroups []GroupGrant
	if caller.Type != PrincipalAgent { // an allow-list can keep an agent's group roles from it
		var err error
		if ownGroups, err = groups.GroupGrants(ctx, caller.ID); err != nil {
			return false, fmt.Errorf("iam: list group grants: %w", err)
		}
	}
	for _, g := range grants {
		held := slices.Clone(own)
		for _, o := range ownGroups {
			if o.GroupID == g.GroupID {
				held = append(held, Grant{RoleID: o.RoleID, Policy: o.Policy})
			}
		}
		if slices.ContainsFunc(held, func(h Grant) bool { return h.RoleID == g.RoleID && h.ProjectID == "" }) ||
			covers(held, narrowToProjects(g.Policy)) ||
			slices.ContainsFunc(own, func(h Grant) bool { return roleCovers(h, string(ActionRolesAssign), "project/*/role/"+g.RoleID) }) {
			continue
		}
		res, err := a.evaluate(ctx, own, caller, string(ActionRolesAssign), "project_group/"+g.GroupID+"/role/"+g.RoleID, nil)
		if err != nil || !res.Allowed {
			return false, err
		}
	}
	return true, nil
}

// HoldsOrMayAssign reports whether caller holds the role grant attaches or may
// roles:assign it: the Controls rule for an account that does not exist yet and
// will start with that role. An error means the answer is unknown: deny.
func (a *Authorizer) HoldsOrMayAssign(ctx context.Context, caller Principal, grant Grant) (bool, error) {
	if !caller.valid() {
		return false, nil
	}
	own, err := a.store.ListGrants(ctx, caller)
	if err != nil {
		return false, fmt.Errorf("iam: list grants: %w", err)
	}
	return a.coversAll(ctx, caller, own, []Grant{grant})
}

// AuthorizeAll reports whether caller may do action on every resource matching
// resourcePattern, such as "project/<id>/role/*", where Authorize answers for
// one resource. One role has to allow all of it: a conditional Allow does not
// count, and any Deny in that role that touches the pattern refuses. An error
// means the answer is unknown: deny.
func (a *Authorizer) AuthorizeAll(ctx context.Context, caller Principal, action Action, resourcePattern string) (bool, error) {
	if !caller.valid() {
		return false, nil
	}
	own, err := a.store.ListGrants(ctx, caller)
	if err != nil {
		return false, fmt.Errorf("iam: list grants: %w", err)
	}
	return slices.ContainsFunc(own, func(g Grant) bool { return roleCovers(g, string(action), resourcePattern) }), nil
}

// coversAll reports whether caller, whose grants are own, holds or may assign
// every attachment in grants.
func (a *Authorizer) coversAll(ctx context.Context, caller Principal, own, grants []Grant) (bool, error) {
	held := make(map[Grant]bool, len(own))
	for _, g := range own {
		held[Grant{RoleID: g.RoleID, ProjectID: g.ProjectID}] = true
	}
	for _, g := range grants {
		if held[Grant{RoleID: g.RoleID}] || held[Grant{RoleID: g.RoleID, ProjectID: g.ProjectID}] {
			continue
		}
		policy := g.Policy
		if g.ProjectID != "" && policy != nil {
			policy = NarrowToProject(policy, g.ProjectID)
		}
		if covers(own, policy) {
			continue
		}
		resource := "role/" + g.RoleID
		if g.ProjectID != "" {
			resource = "project/" + g.ProjectID + "/role/" + g.RoleID
		}
		res, err := a.evaluate(ctx, own, caller, string(ActionRolesAssign), resource, nil)
		if err != nil {
			return false, err
		}
		if !res.Allowed {
			return false, nil
		}
	}
	return true, nil
}
