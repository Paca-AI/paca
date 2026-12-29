// ticket.go implements the short-lived, HMAC-signed tickets that
// authenticate a browser connecting *directly* to one of this package's
// public WebSocket endpoints (terminal.go's browser terminal, stats.go's
// live usage stream) — every other endpoint in this package is
// server-to-server, guarded by requireInternalToken's X-Internal-Token
// header, but a browser tab has no way to hold that secret without
// exposing it to the page. Minted by services/api (a parallel change,
// using the exact same shared secret — Server.InternalToken, i.e.
// INTERNAL_API_KEY/AI_AGENT_INTERNAL_KEY — reused here as an HMAC signing
// key, not as a bearer token) using the byte-for-byte reference
// implementation this file's own mintTicket is (used directly only by
// this package's tests; verifyTicket is what every real connection runs
// through).
//
// # Ticket format
//
//		base64url_nopad( purpose + "|" + environment_id + "|" + expires_unix_ts + "|" + nonce + "|" + hex(hmac_sha256(secret, purpose + "|" + environment_id + "|" + expires_unix_ts + "|" + nonce)) )
//
//	  - purpose: which endpoint this ticket is good for — "terminal" or
//	    "stats" today. Binds a ticket to the one endpoint it was minted
//	    for: terminal tickets require environments.connect (a shell is a
//	    live interactive session), stats tickets only need
//	    environments.read (viewing usage numbers isn't), so without this a
//	    lower-privilege stats ticket could never grant terminal access,
//	    but a terminal ticket could otherwise be replayed against the
//	    stats endpoint (or any future ticket-authenticated endpoint) even
//	    though it was only ever meant to unlock the one it was requested
//	    for.
//	  - environment_id: the environment's UUID, lowercase canonical string
//	    form (uuid.UUID.String()).
//	  - expires_unix_ts: decimal seconds-since-epoch (int64, base 10, no
//	    leading zeros/sign), e.g. "1755878400".
//	  - nonce: 32 random hex characters, so that no two tickets are the
//	    same one (see "Single use" below).
//	  - The HMAC-SHA256 is computed over the ASCII bytes of
//	    "<purpose>|<environment_id>|<expires_unix_ts>|<nonce>", keyed by the
//	    raw bytes of the shared secret string, and hex-lowercase encoded (64
//	    hex characters).
//	  - The five fields above are joined with "|" into one string and the
//	    whole thing is base64url-encoded WITHOUT padding (Go:
//	    base64.RawURLEncoding; Node: Buffer.from(str).toString('base64url'),
//	    which is unpadded by default).
//
// A bridge ticket carries one more signed field, the OAuth grant it was asked
// for under: purpose|agent_id|expires_unix_ts|grant_id|nonce|signature. The
// connection it opens is dropped once that grant is revoked (see recheck.go).
//
// # Single use
//
// A ticket opens one connection. The first replica to see it records its
// signature in Valkey (SET NX, kept until the ticket has expired), and every
// later attempt on any replica is refused; a client that reconnects asks for a
// new ticket. If Valkey cannot be asked, the connection is refused.
//
// Known, accepted limitation: a ticket is not re-checked against the
// connecting user's current authorization at connect time (a bridge ticket's
// grant is). Each minting endpoint's short TTL (60s, see
// services/api/internal/transport/http/handler/environment_handler.go)
// bounds that.
package acpbridge

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

// ticketPurposeTerminal/ticketPurposeStats/ticketPurposeBridge are the only
// values purpose can take — see this file's own doc comment on why a ticket
// is scoped to exactly one. A bridge ticket names an agent rather than an
// environment: it authenticates the hello of /agent-bridge/ws.
const (
	ticketPurposeTerminal = "terminal"
	ticketPurposeStats    = "stats"
	ticketPurposeBridge   = "bridge"
)

// mintTicket builds a ticket for purpose/environmentID, expiring at
// expiresAt — the reference implementation of the format documented in
// this file's package doc comment. Exported-in-spirit only via its doc
// comment: kept unexported since agent-runner never mints its own tickets
// in production (services/api does), used directly only by this
// package's own tests to generate a valid ticket to verify against.
func mintTicket(secret []byte, purpose string, environmentID uuid.UUID, expiresAt time.Time) string {
	payload := ticketPayload(purpose, environmentID.String(), expiresAt.Unix()) + "|" + ticketNonce()
	sig := ticketSignature(secret, payload)
	raw := payload + "|" + sig
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

// mintBridgeTicket is mintTicket for a bridge ticket (see services/api's
// function of the same name).
func mintBridgeTicket(secret []byte, agentID uuid.UUID, grantID string, expiresAt time.Time) string {
	payload := ticketPayload(ticketPurposeBridge, agentID.String(), expiresAt.Unix()) + "|" + grantID + "|" + ticketNonce()
	return base64.RawURLEncoding.EncodeToString([]byte(payload + "|" + ticketSignature(secret, payload)))
}

func ticketNonce() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b) // never fails
	return hex.EncodeToString(b)
}

func ticketPayload(purpose, environmentID string, expiresUnix int64) string {
	return purpose + "|" + environmentID + "|" + strconv.FormatInt(expiresUnix, 10)
}

func ticketSignature(secret []byte, payload string) string {
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(payload))
	return hex.EncodeToString(mac.Sum(nil))
}

// openedTicket is a ticket that checks out but has not been used up yet.
type openedTicket struct {
	fields    []string
	signature string
	expiresAt time.Time
}

// verifyTicket checks ticket against secret, wantPurpose, and
// wantEnvironmentID — see this file's package doc comment for the exact
// wire format. Returns a non-nil error for any of: malformed
// encoding/shape, a signature mismatch, a purpose that doesn't match
// wantPurpose, an environment_id that doesn't match wantEnvironmentID, or
// an expiry in the past. It does not use the ticket up: see consumeTicket.
func verifyTicket(secret []byte, wantPurpose string, ticket string, wantEnvironmentID uuid.UUID) (openedTicket, error) {
	return openTicket(secret, wantPurpose, ticket, wantEnvironmentID, 4)
}

// verifyBridgeTicket is verifyTicket for a bridge ticket, and also returns the
// OAuth grant the ticket names.
func verifyBridgeTicket(secret []byte, ticket string, agentID uuid.UUID) (openedTicket, string, error) {
	opened, err := openTicket(secret, ticketPurposeBridge, ticket, agentID, 5)
	if err != nil {
		return openedTicket{}, "", err
	}
	if opened.fields[3] == "" {
		return openedTicket{}, "", fmt.Errorf("acpbridge: ticket names no grant")
	}
	return opened, opened.fields[3], nil
}

// openTicket returns a ticket that has n signed fields and checks out.
func openTicket(secret []byte, wantPurpose, ticket string, wantID uuid.UUID, n int) (openedTicket, error) {
	if ticket == "" {
		return openedTicket{}, fmt.Errorf("acpbridge: missing ticket")
	}
	raw, err := base64.RawURLEncoding.DecodeString(ticket)
	if err != nil {
		return openedTicket{}, fmt.Errorf("acpbridge: malformed ticket encoding: %w", err)
	}
	parts := strings.Split(string(raw), "|")
	if len(parts) != n+1 {
		return openedTicket{}, fmt.Errorf("acpbridge: malformed ticket shape")
	}
	fields, gotSig := parts[:n], parts[n]

	expectedSig := ticketSignature(secret, strings.Join(fields, "|"))
	if !hmac.Equal([]byte(gotSig), []byte(expectedSig)) {
		return openedTicket{}, fmt.Errorf("acpbridge: invalid ticket signature")
	}

	if fields[0] != wantPurpose {
		return openedTicket{}, fmt.Errorf("acpbridge: ticket purpose mismatch")
	}

	id, err := uuid.Parse(fields[1])
	if err != nil || id != wantID {
		return openedTicket{}, fmt.Errorf("acpbridge: ticket environment_id mismatch")
	}

	expiresUnix, err := strconv.ParseInt(fields[2], 10, 64)
	if err != nil {
		return openedTicket{}, fmt.Errorf("acpbridge: malformed ticket expiry")
	}
	if time.Now().Unix() > expiresUnix {
		return openedTicket{}, fmt.Errorf("acpbridge: ticket expired")
	}
	return openedTicket{fields: fields, signature: gotSig, expiresAt: time.Unix(expiresUnix, 0)}, nil
}

// usedTicketPrefix keys the tickets already used, by signature.
const usedTicketPrefix = "paca:agent:ticket-used:"

// usedTicketGrace keeps a used ticket recorded past its expiry, for a replica
// whose clock runs behind.
const usedTicketGrace = time.Minute

var errTicketUsed = errors.New("acpbridge: ticket already used")

// consumeTicket uses a verified ticket up. It succeeds once per ticket across
// every replica sharing Valkey.
func (r *Registry) consumeTicket(ctx context.Context, t openedTicket) error {
	if r == nil || r.redis == nil {
		return errors.New("acpbridge: no store to record used tickets in")
	}
	err := r.redis.SetArgs(ctx, usedTicketPrefix+t.signature, 1, redis.SetArgs{
		Mode: "NX",
		TTL:  max(time.Until(t.expiresAt), 0) + usedTicketGrace,
	}).Err()
	if errors.Is(err, redis.Nil) {
		return errTicketUsed
	}
	if err != nil {
		return fmt.Errorf("acpbridge: record used ticket: %w", err)
	}
	return nil
}

// useTicket is verifyTicket followed by consumeTicket: what a connection has to
// pass to be let in.
func (s *Server) useTicket(ctx context.Context, wantPurpose, ticket string, environmentID uuid.UUID) error {
	opened, err := verifyTicket([]byte(s.InternalToken), wantPurpose, ticket, environmentID)
	if err != nil {
		return err
	}
	return s.Registry.consumeTicket(ctx, opened)
}
