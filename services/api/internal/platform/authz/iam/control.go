package iam

import (
	"context"
	"fmt"
)

// Controls reports whether caller may do something that lets them act as the
// account accountID (change its credentials, or what it runs). They may if it
// is their own, or if for every role it holds, in every scope, they hold that
// role or may roles:assign it. A role is held when it is attached to the caller
// there, or their other roles allow everything it allows. The kind of account
// makes no difference. An error means the answer is unknown: deny.
func (a *Authorizer) Controls(ctx context.Context, caller Principal, accountID string) (bool, error) {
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
	if len(targetGrants) == 0 {
		return true, nil
	}
	own, err := a.store.ListGrants(ctx, caller)
	if err != nil {
		return false, fmt.Errorf("iam: list grants: %w", err)
	}
	return a.coversAll(ctx, caller, own, targetGrants)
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
