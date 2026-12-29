package acpbridge

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestAsksPermission_FollowsTheConnectedBridgesHello(t *testing.T) {
	r, client := newTestRegistry(t)
	ctx := context.Background()
	agentID := uuid.New()
	asks := func() bool {
		t.Helper()
		got, err := r.AsksPermission(ctx, agentID)
		if err != nil {
			t.Fatalf("AsksPermission: %v", err)
		}
		return got
	}

	if asks() {
		t.Error("an agent without a bridge can ask")
	}
	if _, err := r.Register(ctx, agentID, nil, newFakeConn()); err != nil {
		t.Fatal(err)
	}
	if asks() {
		t.Error("a bridge that announced nothing can ask")
	}
	sessionID, err := r.Register(ctx, agentID, nil, newFakeConn(), "something_newer", CapabilityPermissionRequests)
	if err != nil {
		t.Fatal(err)
	}
	if !asks() {
		t.Error("a bridge that announced it cannot ask")
	}

	// Presence that lapsed under a live connection comes back with what its
	// bridge can do.
	if err := client.Del(ctx, presenceKey(agentID)).Err(); err != nil {
		t.Fatal(err)
	}
	if err := r.Heartbeat(ctx, agentID, sessionID); err != nil {
		t.Fatal(err)
	}
	if !asks() {
		t.Error("the restored presence forgot that the bridge can ask")
	}

	r.Unregister(ctx, agentID, nil, sessionID)
	if asks() {
		t.Error("a disconnected bridge can ask")
	}
}

func TestTurnTimeLeft(t *testing.T) {
	const timeout = 30 * time.Minute
	for name, tc := range map[string]struct {
		elapsed, waited time.Duration
		open            bool
		want            time.Duration
	}{
		"nothing was asked":                       {elapsed: timeout, want: 0},
		"a person took 20 minutes":                {elapsed: timeout, waited: 20 * time.Minute, want: 20 * time.Minute},
		"that time is used up too":                {elapsed: 50 * time.Minute, waited: 20 * time.Minute, want: 0},
		"still waiting after a week":              {elapsed: 7 * 24 * time.Hour, waited: 7*24*time.Hour - timeout, open: true, want: permissionRecheckInterval},
		"asked just before the end":               {elapsed: timeout, waited: time.Second, open: true, want: permissionRecheckInterval},
		"waiting since the start, first check-in": {elapsed: timeout, waited: timeout, open: true, want: timeout},
	} {
		if got := turnTimeLeft(timeout, tc.elapsed, tc.waited, tc.open); got != tc.want {
			t.Errorf("%s: %v left, want %v", name, got, tc.want)
		}
	}
}
