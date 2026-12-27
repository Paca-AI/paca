package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/ory/fosite"
	"github.com/ory/fosite/handler/oauth2"
	"github.com/ory/fosite/handler/pkce"
	"github.com/ory/fosite/storage"

	oauthdom "github.com/Paca-AI/api/internal/domain/oauth"
	oauthsvc "github.com/Paca-AI/api/internal/service/oauth"
)

// The fosite (v0.49.0) storage interfaces the OAuth provider composes:
// clients, the authorization code flow, refresh and revocation, PKCE, and
// transactions for fosite's refresh rotation and replay handling.
var (
	_ fosite.ClientManager          = (*OAuthStore)(nil)
	_ oauth2.CoreStorage            = (*OAuthStore)(nil)
	_ oauth2.TokenRevocationStorage = (*OAuthStore)(nil)
	_ pkce.PKCERequestStorage       = (*OAuthStore)(nil)
	_ storage.Transactional         = (*OAuthStore)(nil)
)

// Row kinds in oauth_tokens.
const (
	oauthKindCode    = "authorize_code"
	oauthKindPKCE    = "pkce"
	oauthKindAccess  = "access_token"
	oauthKindRefresh = "refresh_token"
)

// OAuthStore is fosite's storage over oauth_clients (registered through DCR)
// and oauth_tokens. Every token method receives the token's HMAC signature
// from fosite, never the token, so only signatures reach the database.
type OAuthStore struct {
	db *sqlx.DB
	// audience is what every client may request: the MCP resource
	// (PUBLIC_URL/mcp).
	audience []string
}

// NewOAuthStore returns an OAuthStore backed by db. audience is the resource
// every client may be granted (PUBLIC_URL + "/mcp").
func NewOAuthStore(db *sqlx.DB, audience []string) *OAuthStore {
	return &OAuthStore{db: db, audience: audience}
}

// --- transactions (storage.Transactional) ---------------------------------

type oauthTxKey struct{}

// BeginTX starts a transaction and carries it in the returned context; every
// store call made with that context runs inside it.
func (s *OAuthStore) BeginTX(ctx context.Context) (context.Context, error) {
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return ctx, fmt.Errorf("oauth store: begin: %w", err)
	}
	return context.WithValue(ctx, oauthTxKey{}, tx), nil
}

// Commit commits the transaction BeginTX put in ctx.
func (s *OAuthStore) Commit(ctx context.Context) error {
	tx, ok := ctx.Value(oauthTxKey{}).(*sqlx.Tx)
	if !ok {
		return errors.New("oauth store: commit without a transaction")
	}
	return tx.Commit()
}

// Rollback rolls back the transaction BeginTX put in ctx.
func (s *OAuthStore) Rollback(ctx context.Context) error {
	tx, ok := ctx.Value(oauthTxKey{}).(*sqlx.Tx)
	if !ok {
		return errors.New("oauth store: rollback without a transaction")
	}
	return tx.Rollback()
}

// q returns the transaction in ctx, or the database outside one.
func (s *OAuthStore) q(ctx context.Context) sqlx.ExtContext {
	if tx, ok := ctx.Value(oauthTxKey{}).(*sqlx.Tx); ok {
		return tx
	}
	return s.db
}

// --- clients (fosite.ClientManager) ---------------------------------------

// GetClient loads a registered client. fosite checks a confidential client's
// secret against the stored bcrypt hash itself (Config.ClientSecretsHasher,
// bcrypt.CompareHashAndPassword).
func (s *OAuthStore) GetClient(ctx context.Context, id string) (fosite.Client, error) {
	var row struct {
		ID            string    `db:"id"`
		SecretHash    []byte    `db:"secret_hash"`
		RedirectURIs  textArray `db:"redirect_uris"`
		GrantTypes    textArray `db:"grant_types"`
		ResponseTypes textArray `db:"response_types"`
		Scopes        textArray `db:"scopes"`
		AuthMethod    string    `db:"token_endpoint_auth_method"`
	}
	err := sqlx.GetContext(ctx, s.q(ctx), &row, `
		SELECT id, secret_hash, to_json(redirect_uris) AS redirect_uris, to_json(grant_types) AS grant_types,
		       to_json(response_types) AS response_types, to_json(scopes) AS scopes, token_endpoint_auth_method
		FROM oauth_clients WHERE id = $1`, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fosite.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("oauth store: get client: %w", err)
	}
	return fositeClient(&oauthdom.Client{
		ID: row.ID, SecretHash: row.SecretHash, TokenEndpointAuthMethod: row.AuthMethod,
		RedirectURIs: row.RedirectURIs, GrantTypes: row.GrantTypes,
		ResponseTypes: row.ResponseTypes, Scopes: row.Scopes,
	}, s.audience), nil
}

// fositeClient maps a registered client to fosite's model. It is an
// OpenIDConnectClient only so that fosite enforces the registered
// token_endpoint_auth_method; no OpenID Connect flow is composed.
func fositeClient(c *oauthdom.Client, audience []string) fosite.Client {
	return &fosite.DefaultOpenIDConnectClient{
		DefaultClient: &fosite.DefaultClient{
			ID:            c.ID,
			Secret:        c.SecretHash,
			RedirectURIs:  c.RedirectURIs,
			GrantTypes:    c.GrantTypes,
			ResponseTypes: c.ResponseTypes,
			Scopes:        c.Scopes,
			Audience:      audience,
			Public:        c.IsPublic(),
		},
		TokenEndpointAuthMethod: c.TokenEndpointAuthMethod,
	}
}

var errClientAssertions = errors.New("oauth store: JWT client assertions are not supported")

// ClientAssertionJWTValid fails closed: no client can register
// private_key_jwt, so no assertion is ever valid.
func (s *OAuthStore) ClientAssertionJWTValid(context.Context, string) error {
	return errClientAssertions
}

// SetClientAssertionJWT fails closed, as ClientAssertionJWTValid.
func (s *OAuthStore) SetClientAssertionJWT(context.Context, string, time.Time) error {
	return errClientAssertions
}

// --- authorization codes (oauth2.AuthorizeCodeStorage) --------------------

// CreateAuthorizeCodeSession stores an authorization code under its signature.
func (s *OAuthStore) CreateAuthorizeCodeSession(ctx context.Context, signature string, req fosite.Requester) error {
	return s.create(ctx, oauthKindCode, signature, req)
}

// GetAuthorizeCodeSession returns the requester together with
// fosite.ErrInvalidatedAuthorizeCode for a used code: fosite then revokes the
// tokens issued from it (code replay).
func (s *OAuthStore) GetAuthorizeCodeSession(ctx context.Context, signature string, session fosite.Session) (fosite.Requester, error) {
	req, active, err := s.get(ctx, oauthKindCode, signature, session)
	if err != nil {
		return nil, err
	}
	if !active {
		return req, fosite.ErrInvalidatedAuthorizeCode
	}
	return req, nil
}

// InvalidateAuthorizeCodeSession consumes an authorization code; the row is
// kept, inactive, so a replay is detected. fosite checks the code before it
// opens the transaction that calls this, so this update is what makes the code
// single-use: only an active code can be consumed, and a concurrent exchange
// that lost gets fosite.ErrInvalidatedAuthorizeCode and issues nothing.
func (s *OAuthStore) InvalidateAuthorizeCodeSession(ctx context.Context, signature string) error {
	res, err := s.q(ctx).ExecContext(ctx,
		`UPDATE oauth_tokens SET active = FALSE WHERE kind = $1 AND signature = $2 AND active`, oauthKindCode, signature)
	if err != nil {
		return fmt.Errorf("oauth store: invalidate code: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return fosite.ErrInvalidatedAuthorizeCode
	}
	return nil
}

// --- PKCE (pkce.PKCERequestStorage) ---------------------------------------

// CreatePKCERequestSession stores the PKCE request under the code's signature.
func (s *OAuthStore) CreatePKCERequestSession(ctx context.Context, signature string, req fosite.Requester) error {
	return s.create(ctx, oauthKindPKCE, signature, req)
}

// GetPKCERequestSession loads the PKCE request stored for a code.
func (s *OAuthStore) GetPKCERequestSession(ctx context.Context, signature string, session fosite.Session) (fosite.Requester, error) {
	req, _, err := s.get(ctx, oauthKindPKCE, signature, session)
	return req, err
}

// DeletePKCERequestSession removes the PKCE request once the code is exchanged.
func (s *OAuthStore) DeletePKCERequestSession(ctx context.Context, signature string) error {
	return s.delete(ctx, oauthKindPKCE, signature)
}

// --- access tokens (oauth2.AccessTokenStorage) ----------------------------

// CreateAccessTokenSession stores an access token under its signature.
func (s *OAuthStore) CreateAccessTokenSession(ctx context.Context, signature string, req fosite.Requester) error {
	return s.create(ctx, oauthKindAccess, signature, req)
}

// GetAccessTokenSession loads the request behind an active access token.
func (s *OAuthStore) GetAccessTokenSession(ctx context.Context, signature string, session fosite.Session) (fosite.Requester, error) {
	req, _, err := s.get(ctx, oauthKindAccess, signature, session)
	return req, err
}

// DeleteAccessTokenSession removes an access token.
func (s *OAuthStore) DeleteAccessTokenSession(ctx context.Context, signature string) error {
	return s.delete(ctx, oauthKindAccess, signature)
}

// --- refresh tokens (oauth2.RefreshTokenStorage) --------------------------

// CreateRefreshTokenSession stores a refresh token. The paired access token
// signature is not kept: the family is found by request ID.
func (s *OAuthStore) CreateRefreshTokenSession(ctx context.Context, signature, _ string, req fosite.Requester) error {
	return s.create(ctx, oauthKindRefresh, signature, req)
}

// GetRefreshTokenSession returns the requester together with
// fosite.ErrInactiveToken for a rotated token: fosite then revokes the whole
// family and answers invalid_grant (refresh token replay).
func (s *OAuthStore) GetRefreshTokenSession(ctx context.Context, signature string, session fosite.Session) (fosite.Requester, error) {
	req, active, err := s.get(ctx, oauthKindRefresh, signature, session)
	if err != nil {
		return nil, err
	}
	if !active {
		return req, fosite.ErrInactiveToken
	}
	return req, nil
}

// DeleteRefreshTokenSession removes a refresh token.
func (s *OAuthStore) DeleteRefreshTokenSession(ctx context.Context, signature string) error {
	return s.delete(ctx, oauthKindRefresh, signature)
}

// RotateRefreshToken retires the refresh token being exchanged (kept, inactive,
// so a replay is detected) and deletes the family's access tokens. fosite
// calls it inside BeginTX before storing the new pair. Only an active token
// can be retired: if a concurrent refresh already did, this one fails with
// fosite.ErrSerializationFailure (rolled back, "retry") instead of minting a
// second token family from one refresh token.
func (s *OAuthStore) RotateRefreshToken(ctx context.Context, requestID, signature string) error {
	res, err := s.q(ctx).ExecContext(ctx, `
		UPDATE oauth_tokens SET active = FALSE
		WHERE kind = $1 AND signature = $2 AND request_id = $3 AND active`,
		oauthKindRefresh, signature, requestID)
	if err != nil {
		return fmt.Errorf("oauth store: rotate refresh token: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return fosite.ErrSerializationFailure
	}
	return s.RevokeAccessToken(ctx, requestID)
}

// --- revocation (oauth2.TokenRevocationStorage) ---------------------------

// RevokeRefreshToken deletes every refresh token of the grant.
func (s *OAuthStore) RevokeRefreshToken(ctx context.Context, requestID string) error {
	return s.deleteFamily(ctx, oauthKindRefresh, requestID)
}

// RevokeAccessToken deletes every access token of the grant.
func (s *OAuthStore) RevokeAccessToken(ctx context.Context, requestID string) error {
	return s.deleteFamily(ctx, oauthKindAccess, requestID)
}

// --- shared row plumbing --------------------------------------------------

// oauthTokenRow is one oauth_tokens row.
type oauthTokenRow struct {
	Kind            string          `db:"kind"`
	Signature       string          `db:"signature"`
	RequestID       string          `db:"request_id"`
	ClientID        string          `db:"client_id"`
	AccountID       uuid.UUID       `db:"account_id"`
	GrantedBy       *uuid.UUID      `db:"granted_by"`
	RequestedAt     time.Time       `db:"requested_at"`
	ExpiresAt       time.Time       `db:"expires_at"`
	Scopes          textArray       `db:"scopes"`
	GrantedScopes   textArray       `db:"granted_scopes"`
	Audience        textArray       `db:"audience"`
	GrantedAudience textArray       `db:"granted_audience"`
	FormData        json.RawMessage `db:"form_data"`
	SessionData     json.RawMessage `db:"session_data"`
	Active          bool            `db:"active"`
}

// tokenTypeOf is the session expiry each kind of row carries. A PKCE row lives
// exactly as long as its authorization code.
var tokenTypeOf = map[string]fosite.TokenType{
	oauthKindCode:    fosite.AuthorizeCode,
	oauthKindPKCE:    fosite.AuthorizeCode,
	oauthKindAccess:  fosite.AccessToken,
	oauthKindRefresh: fosite.RefreshToken,
}

// toOAuthTokenRow encodes what fosite hands to storage. The form is already
// sanitized by fosite (Requester.Sanitize: grant_type, response_type, scope,
// client_id, plus code_challenge(_method) for PKCE), so no code, verifier,
// secret or token is in it.
func toOAuthTokenRow(kind, signature string, req fosite.Requester) (oauthTokenRow, error) {
	sess := req.GetSession()
	if sess == nil {
		return oauthTokenRow{}, errors.New("oauth store: requester has no session")
	}
	// The subject is the account the grant acts as: the user's own, or an
	// agent's, in which case the session names the user who approved it.
	account, err := uuid.Parse(sess.GetSubject())
	if err != nil {
		return oauthTokenRow{}, errors.New("oauth store: session subject is not an account ID")
	}
	grantedBy, err := grantedByOf(sess)
	if err != nil {
		return oauthTokenRow{}, err
	}
	// Also refuses an unknown kind, whose zero TokenType has no expiry.
	exp := sess.GetExpiresAt(tokenTypeOf[kind])
	if exp.IsZero() {
		return oauthTokenRow{}, fmt.Errorf("oauth store: session has no expiry for %s", kind)
	}
	form, err := json.Marshal(req.GetRequestForm())
	if err != nil {
		return oauthTokenRow{}, fmt.Errorf("oauth store: encode form: %w", err)
	}
	sessJSON, err := json.Marshal(sess)
	if err != nil {
		return oauthTokenRow{}, fmt.Errorf("oauth store: encode session: %w", err)
	}
	return oauthTokenRow{
		Kind:            kind,
		Signature:       signature,
		RequestID:       req.GetID(),
		ClientID:        req.GetClient().GetID(),
		AccountID:       account,
		GrantedBy:       grantedBy,
		RequestedAt:     req.GetRequestedAt(),
		ExpiresAt:       exp,
		Scopes:          textArray(req.GetRequestedScopes()),
		GrantedScopes:   textArray(req.GetGrantedScopes()),
		Audience:        textArray(req.GetRequestedAudience()),
		GrantedAudience: textArray(req.GetGrantedAudience()),
		FormData:        form,
		SessionData:     sessJSON,
		Active:          true,
	}, nil
}

// grantedByOf reads who approved an agent's grant; nil for a user's own.
func grantedByOf(sess fosite.Session) (*uuid.UUID, error) {
	s, ok := sess.(*fosite.DefaultSession)
	if !ok {
		return nil, nil
	}
	v, present := s.Extra[oauthsvc.GrantedByExtra]
	if !present {
		return nil, nil
	}
	raw, _ := v.(string)
	id, err := uuid.Parse(raw)
	if err != nil {
		return nil, errors.New("oauth store: session approver is not an account ID")
	}
	return &id, nil
}

// requester decodes the row into session (fosite passes the concrete type to
// fill) and rebuilds fosite's request around client.
func (r *oauthTokenRow) requester(client fosite.Client, session fosite.Session) (fosite.Requester, error) {
	// A nil session fails here too (json: Unmarshal(nil)).
	if err := json.Unmarshal(r.SessionData, session); err != nil {
		return nil, fmt.Errorf("oauth store: decode session: %w", err)
	}
	form := url.Values{}
	if err := json.Unmarshal(r.FormData, &form); err != nil {
		return nil, fmt.Errorf("oauth store: decode form: %w", err)
	}
	return &fosite.Request{
		ID:                r.RequestID,
		RequestedAt:       r.RequestedAt,
		Client:            client,
		RequestedScope:    fosite.Arguments(r.Scopes),
		GrantedScope:      fosite.Arguments(r.GrantedScopes),
		RequestedAudience: fosite.Arguments(r.Audience),
		GrantedAudience:   fosite.Arguments(r.GrantedAudience),
		Form:              form,
		Session:           session,
	}, nil
}

func (s *OAuthStore) create(ctx context.Context, kind, signature string, req fosite.Requester) error {
	r, err := toOAuthTokenRow(kind, signature, req)
	if err != nil {
		return err
	}
	_, err = s.q(ctx).ExecContext(ctx, `
		INSERT INTO oauth_tokens (kind, signature, request_id, client_id, account_id, granted_by, requested_at, expires_at,
		                          scopes, granted_scopes, audience, granted_audience, form_data, session_data)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9::text[], $10::text[], $11::text[], $12::text[], $13::jsonb, $14::jsonb)`,
		r.Kind, r.Signature, r.RequestID, r.ClientID, r.AccountID, r.GrantedBy, r.RequestedAt, r.ExpiresAt,
		nonNil(r.Scopes), nonNil(r.GrantedScopes), nonNil(r.Audience), nonNil(r.GrantedAudience),
		r.FormData, r.SessionData)
	if err != nil {
		return fmt.Errorf("oauth store: create %s: %w", kind, err)
	}
	return nil
}

// get loads one row and its client. A missing row is fosite.ErrNotFound.
func (s *OAuthStore) get(ctx context.Context, kind, signature string, session fosite.Session) (fosite.Requester, bool, error) {
	// fosite's revocation handler (handler/oauth2/revocation.go) looks tokens
	// up with a nil session: it only needs the request ID and client.
	if session == nil {
		session = &fosite.DefaultSession{}
	}
	var r oauthTokenRow
	err := sqlx.GetContext(ctx, s.q(ctx), &r, `
		SELECT kind, signature, request_id, client_id, account_id, requested_at, expires_at,
		       to_json(scopes) AS scopes, to_json(granted_scopes) AS granted_scopes,
		       to_json(audience) AS audience, to_json(granted_audience) AS granted_audience,
		       form_data, session_data, active
		FROM oauth_tokens WHERE kind = $1 AND signature = $2`, kind, signature)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, fosite.ErrNotFound
	}
	if err != nil {
		return nil, false, fmt.Errorf("oauth store: get %s: %w", kind, err)
	}
	client, err := s.GetClient(ctx, r.ClientID)
	if err != nil {
		return nil, false, err
	}
	req, err := r.requester(client, session)
	if err != nil {
		return nil, false, err
	}
	return req, r.Active, nil
}

// TouchAccessToken stamps last_used_at on the access token of request
// requestID, at most once a minute so a busy client does not write on every
// request.
func (s *OAuthStore) TouchAccessToken(ctx context.Context, requestID string) error {
	if _, err := s.q(ctx).ExecContext(ctx, `
		UPDATE oauth_tokens SET last_used_at = now()
		WHERE kind = $1 AND request_id = $2
		  AND (last_used_at IS NULL OR last_used_at < now() - interval '1 minute')`,
		oauthKindAccess, requestID); err != nil {
		return fmt.Errorf("oauth store: touch access token: %w", err)
	}
	return nil
}

func (s *OAuthStore) delete(ctx context.Context, kind, signature string) error {
	if _, err := s.q(ctx).ExecContext(ctx,
		`DELETE FROM oauth_tokens WHERE kind = $1 AND signature = $2`, kind, signature); err != nil {
		return fmt.Errorf("oauth store: delete %s: %w", kind, err)
	}
	return nil
}

func (s *OAuthStore) deleteFamily(ctx context.Context, kind, requestID string) error {
	if _, err := s.q(ctx).ExecContext(ctx,
		`DELETE FROM oauth_tokens WHERE kind = $1 AND request_id = $2`, kind, requestID); err != nil {
		return fmt.Errorf("oauth store: revoke %s: %w", kind, err)
	}
	return nil
}

// textArray scans a to_json(text[]) column: pgx's database/sql driver
// cannot scan text[] into []string, and there is no lib/pq here.
type textArray []string

func (a *textArray) Scan(src any) error {
	switch v := src.(type) {
	case []byte:
		return json.Unmarshal(v, (*[]string)(a))
	case string:
		return json.Unmarshal([]byte(v), (*[]string)(a))
	}
	return fmt.Errorf("oauth store: cannot scan %T into a string array", src)
}

// nonNil keeps NOT NULL array columns from receiving NULL for an empty list.
func nonNil(v textArray) []string {
	if v == nil {
		return []string{}
	}
	return v
}
