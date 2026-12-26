package acpbridge

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

// replicas returns two servers that share one Valkey, as two agent-runner
// processes do.
func replicas(t *testing.T, secret string) (*miniredis.Miniredis, [2]*Server) {
	t.Helper()
	mr := miniredis.RunT(t)
	var servers [2]*Server
	for i := range servers {
		client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
		t.Cleanup(func() { _ = client.Close() })
		servers[i] = &Server{InternalToken: secret, Registry: New(client, nil, nil)}
	}
	return mr, servers
}

func TestUseTicket_OpensOneConnectionAcrossReplicas(t *testing.T) {
	const secret = "shared-internal-api-key"
	ctx := context.Background()
	envID := uuid.New()
	mr, servers := replicas(t, secret)
	ticket := mintTicket([]byte(secret), ticketPurposeTerminal, envID, time.Now().Add(time.Minute))

	var let atomic.Int32
	var wg sync.WaitGroup
	for i := range 40 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			switch err := servers[i%2].useTicket(ctx, ticketPurposeTerminal, ticket, envID); {
			case err == nil:
				let.Add(1)
			case !errors.Is(err, errTicketUsed):
				t.Errorf("useTicket: %v", err)
			}
		}()
	}
	wg.Wait()
	if got := let.Load(); got != 1 {
		t.Fatalf("ticket was accepted %d times, want once", got)
	}

	// The record outlives the ticket and then goes away.
	keys := mr.Keys()
	if len(keys) != 1 {
		t.Fatalf("keys = %v, want the one used ticket", keys)
	}
	if ttl := mr.TTL(keys[0]); ttl <= time.Minute || ttl > time.Minute+usedTicketGrace {
		t.Fatalf("ttl = %v, want longer than the ticket's and bounded", ttl)
	}

	// Asking for a new ticket is how a client reconnects.
	again := mintTicket([]byte(secret), ticketPurposeTerminal, envID, time.Now().Add(time.Minute))
	if err := servers[1].useTicket(ctx, ticketPurposeTerminal, again, envID); err != nil {
		t.Fatalf("a new ticket was refused: %v", err)
	}
}

func TestUseTicket_RefusesWhenItCannotRecordTheUse(t *testing.T) {
	const secret = "shared-internal-api-key"
	ctx := context.Background()
	envID := uuid.New()
	mr, servers := replicas(t, secret)
	ticket := mintTicket([]byte(secret), ticketPurposeStats, envID, time.Now().Add(time.Minute))

	mr.Close()
	if err := servers[0].useTicket(ctx, ticketPurposeStats, ticket, envID); err == nil {
		t.Fatal("ticket accepted while Valkey was down")
	}
	none := &Server{InternalToken: secret}
	if err := none.useTicket(ctx, ticketPurposeStats, ticket, envID); err == nil {
		t.Fatal("ticket accepted with nowhere to record it")
	}
}
