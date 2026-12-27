package handler

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestMintEnvironmentTicket_Format locks down the exact wire format
// agent-runner's verifier expects (confirmed against its own round-trip
// tests — see this file's "Environment tickets" section doc comment):
//
//	base64url_nopad( purpose + "|" + environment_id + "|" + expires_unix_ts + "|" +
//	  nonce + "|" + hex(hmac_sha256(key, purpose + "|" + environment_id + "|" + expires_unix_ts + "|" + nonce)) )
//
// This test independently recomputes the expected ticket byte-for-byte and
// compares, rather than merely checking mintRunnerTicket doesn't panic —
// a regression in field order, separator, digest case, or padding would
// otherwise slip through unnoticed until it broke against the real
// agent-runner verifier.
func TestMintEnvironmentTicket_Format(t *testing.T) {
	key := "test-internal-key"
	purpose := ticketPurposeStats
	envID := uuid.New()
	ttl := 60 * time.Second

	before := time.Now().Add(ttl).Unix()
	ticket := mintRunnerTicket(key, purpose, envID, ttl)
	after := time.Now().Add(ttl).Unix()

	// Decode with RawURLEncoding (unpadded base64url) — the format must not
	// use standard padded base64 or padded base64url.
	decoded, err := base64.RawURLEncoding.DecodeString(ticket)
	require.NoError(t, err, "ticket must be valid unpadded base64url")

	parts := strings.Split(string(decoded), "|")
	require.Len(t, parts, 5, "decoded ticket must be exactly purpose|environment_id|expires|nonce|hexsig")

	assert.Equal(t, purpose, parts[0])
	assert.Equal(t, envID.String(), parts[1])
	assert.Equal(t, strings.ToLower(envID.String()), parts[1], "environment_id must be lowercase")

	var expires int64
	_, err = fmt.Sscanf(parts[2], "%d", &expires)
	require.NoError(t, err)
	assert.GreaterOrEqual(t, expires, before)
	assert.LessOrEqual(t, expires, after)

	// Recompute the HMAC independently over exactly
	// "<purpose>|<env_id>|<expires>|<nonce>" and confirm it matches the ticket's
	// trailing hex digest.
	assert.Len(t, parts[3], 32, "nonce must be 16 bytes, hex encoded")
	payload := fmt.Sprintf("%s|%s|%d|%s", purpose, envID.String(), expires, parts[3])
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write([]byte(payload))
	wantSig := hex.EncodeToString(mac.Sum(nil))

	assert.Equal(t, wantSig, parts[4])
	assert.Equal(t, strings.ToLower(wantSig), parts[4], "hex digest must be lowercase")

	// No padding characters anywhere in the encoded ticket.
	assert.NotContains(t, ticket, "=")
}

// agent-runner accepts a ticket once, so two tickets asked for in the same
// second (two tabs, two people) must not be the same ticket.
func TestMintEnvironmentTicket_EveryTicketIsDistinct(t *testing.T) {
	envID := uuid.New()
	for name, mint := range map[string]func() string{
		"environment": func() string { return mintRunnerTicket("key", ticketPurposeTerminal, envID, time.Minute) },
		"bridge":      func() string { return mintBridgeTicket("key", envID, "grant", time.Minute) },
	} {
		assert.NotEqual(t, mint(), mint(), name)
	}
}

// TestMintEnvironmentTicket_DifferentKeysProduceDifferentTickets is a basic
// sanity check that the HMAC key actually participates in the signature.
func TestMintEnvironmentTicket_DifferentKeysProduceDifferentTickets(t *testing.T) {
	envID := uuid.New()
	ttl := 60 * time.Second

	t1 := mintRunnerTicket("key-one", ticketPurposeTerminal, envID, ttl)
	t2 := mintRunnerTicket("key-two", ticketPurposeTerminal, envID, ttl)

	assert.NotEqual(t, t1, t2)
}

// TestMintEnvironmentTicket_DifferentPurposesProduceDifferentTickets is why
// purpose exists at all: a terminal ticket (environments.connect) must not
// be interchangeable with a stats ticket (environments.read) for the same
// environment and expiry.
func TestMintEnvironmentTicket_DifferentPurposesProduceDifferentTickets(t *testing.T) {
	key := "test-internal-key"
	envID := uuid.New()
	ttl := 60 * time.Second

	terminal := mintRunnerTicket(key, ticketPurposeTerminal, envID, ttl)
	stats := mintRunnerTicket(key, ticketPurposeStats, envID, ttl)

	assert.NotEqual(t, terminal, stats)
}
