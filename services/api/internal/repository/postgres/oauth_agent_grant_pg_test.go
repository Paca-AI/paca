package postgres

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/ory/fosite"

	oauthsvc "github.com/Paca-AI/api/internal/service/oauth"
)

// insertAgentGrant stores a live grant that acts as agentID, approved by
// approver.
func (fx *oauthStoreFx) insertAgentGrant(t *testing.T, agentID, approver uuid.UUID, requestID string) {
	t.Helper()
	for _, kind := range []string{oauthKindAccess, oauthKindRefresh} {
		r := fx.requester(requestID)
		s := sessionExpiring(agentID.String(), kind, time.Now().Add(time.Hour))
		s.Extra = map[string]any{oauthsvc.GrantedByExtra: approver.String()}
		r.Session = s
		if err := fx.store.create(t.Context(), kind, kind+"-"+requestID, r); err != nil {
			t.Fatal(err)
		}
	}
}

func TestOAuthAgentGrantsPG_TheApproverSeesAndRevokesThem(t *testing.T) {
	fx := newOAuthStoreFx(t)
	ctx := t.Context()
	iam := newIAMFx(t, fx.db)
	other := iam.user(false)
	agentID := iam.agent(nil, false)
	fx.insertGrant(t, fx.account, "own", time.Hour, time.Hour)
	fx.insertAgentGrant(t, agentID, fx.account, "bridge")

	// The approver is kept through the store, which is what authentication reads.
	session := &fosite.DefaultSession{}
	if _, err := fx.store.GetAccessTokenSession(ctx, "access_token-bridge", session); err != nil {
		t.Fatal(err)
	}
	if session.Subject != agentID.String() || session.Extra[oauthsvc.GrantedByExtra] != fx.account.String() {
		t.Fatalf("session = %+v", session)
	}

	got, err := fx.store.ListConnectors(ctx, fx.account)
	if err != nil {
		t.Fatal(err)
	}
	var agents, own int
	for _, c := range got {
		if c.AgentID == nil {
			own++
			continue
		}
		agents++
		if *c.AgentID != agentID || c.AgentName == "" {
			t.Errorf("agent connector = %+v", c)
		}
	}
	if own != 1 || agents != 1 {
		t.Fatalf("connectors = %+v, want the user's own and the agent's", got)
	}
	if theirs, _ := fx.store.ListConnectors(ctx, other); len(theirs) != 0 {
		t.Errorf("another user sees %+v", theirs)
	}

	// Someone else cannot end it by guessing the client id.
	if gone, err := fx.store.RevokeConnector(ctx, other, fx.clientID); err != nil || len(gone) != 0 {
		t.Fatalf("other user's revoke: %v, %v", gone, err)
	}
	if fx.count(t, oauthKindAccess, "bridge") != 1 {
		t.Fatal("another user revoked the agent grant")
	}
	gone, err := fx.store.RevokeConnector(ctx, fx.account, fx.clientID)
	if err != nil || len(gone) != 1 || gone[0] != agentID {
		t.Fatalf("revoke: %v, %v, want [%s]", gone, err, agentID)
	}
	if fx.count(t, oauthKindAccess, "bridge")+fx.count(t, oauthKindAccess, "own") != 0 {
		t.Error("tokens left after revoke")
	}
}

func TestOAuthAgentGrantsPG_RevokeAgentGrantsAndDeletedAgents(t *testing.T) {
	fx := newOAuthStoreFx(t)
	ctx := t.Context()
	iam := newIAMFx(t, fx.db)
	agentID, keep, deleted := iam.agent(nil, false), iam.agent(nil, false), iam.agent(nil, true)
	fx.insertGrant(t, fx.account, "own", time.Hour, time.Hour)
	fx.insertAgentGrant(t, agentID, fx.account, "one")
	fx.insertAgentGrant(t, keep, fx.account, "two")
	fx.insertAgentGrant(t, deleted, fx.account, "three")

	if err := fx.store.RevokeAgentGrants(ctx, agentID); err != nil {
		t.Fatal(err)
	}
	// A user's own id never matches: those rows have no approver.
	if err := fx.store.RevokeAgentGrants(ctx, fx.account); err != nil {
		t.Fatal(err)
	}
	if fx.count(t, oauthKindAccess, "one") != 0 || fx.count(t, oauthKindAccess, "two") != 1 || fx.count(t, oauthKindAccess, "own") != 1 {
		t.Error("revoked the wrong grants")
	}
	got, err := fx.store.ListConnectors(ctx, fx.account)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range got {
		if c.AgentID != nil && *c.AgentID == deleted {
			t.Error("a deleted agent's grant is listed")
		}
	}
}
