package postgres

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"

	"github.com/jmoiron/sqlx"

	automationdom "github.com/Paca-AI/api/internal/domain/automation"
	"github.com/Paca-AI/api/internal/platform/secret"
)

// secretColumns are the columns that hold bare ciphertext, into which versions
// before v0.25 wrote plaintext when ENCRYPTION_KEY was unset.
var secretColumns = []struct{ table, id, column string }{
	{"agents", "id", "llm_api_key_secret"},
	{"agents", "id", "cli_api_key_secret"},
	{"agent_environment_variables", "id", "encrypted_value"},
	{"environments", "id", "secret_key_encrypted"},
	{"projects", "id", "jev_api_key_secret"},
	{"oidc_providers", "id", "client_secret"},
	{"push_vapid_keys", "id", "private_key"},
}

// EncryptStoredSecrets encrypts the secrets earlier versions stored in
// plaintext: the columns above, MCP env and header values, and call_api header
// values and bodies. It runs at every startup and changes nothing once they are
// encrypted. A row that changes underneath it is left for the next start.
func EncryptStoredSecrets(ctx context.Context, db *sqlx.DB, enc *secret.Encryptor, log *slog.Logger) error {
	if enc == nil {
		return nil
	}
	total := 0
	for _, c := range secretColumns {
		n, err := encryptColumn(ctx, db, enc, log, c.table, c.id, c.column)
		if err != nil {
			return fmt.Errorf("encrypt %s.%s: %w", c.table, c.column, err)
		}
		total += n
	}
	n, err := sealMCPServers(ctx, db, enc)
	if err != nil {
		return fmt.Errorf("encrypt MCP server values: %w", err)
	}
	total += n
	n, err = sealCallAPINodes(ctx, db, enc)
	if err != nil {
		return fmt.Errorf("encrypt call_api values: %w", err)
	}
	total += n
	if total > 0 {
		log.Info("encrypted secrets stored in plaintext", "rows", total)
	}
	return nil
}

// isCiphertext reports whether v has the shape of secret.Encryptor output
// (base64 of nonce and tag at least). Lower-case hex also decodes as base64,
// but real ciphertext of this length is never all hex.
func isCiphertext(v string) bool {
	raw, err := base64.StdEncoding.DecodeString(v)
	return err == nil && len(raw) >= 28 && strings.Trim(v, "0123456789abcdef") != ""
}

func encryptColumn(ctx context.Context, db *sqlx.DB, enc *secret.Encryptor, log *slog.Logger, table, id, column string) (int, error) {
	var rows []struct {
		ID    string `db:"id"`
		Value string `db:"value"`
	}
	// The names are the constants of secretColumns, never input.
	query := fmt.Sprintf(`SELECT %s::text AS id, %s AS value FROM %s WHERE %s <> ''`, id, column, table, column) //nolint:gosec
	if err := db.SelectContext(ctx, &rows, query); err != nil {
		return 0, err
	}
	update := fmt.Sprintf(`UPDATE %s SET %s = $1 WHERE %s::text = $2 AND %s = $3`, table, column, id, column) //nolint:gosec
	changed := 0
	for _, row := range rows {
		if _, err := enc.Decrypt(row.Value); err == nil {
			continue
		}
		// Encrypting another key's ciphertext would bury it, so anything that
		// could be one is left alone and reported.
		if isCiphertext(row.Value) {
			log.Warn("stored secret does not decrypt with ENCRYPTION_KEY; save it again",
				"table", table, "column", column, "id", row.ID)
			continue
		}
		sealed, err := enc.Encrypt(row.Value)
		if err != nil {
			return changed, err
		}
		if _, err := db.ExecContext(ctx, update, sealed, row.ID, row.Value); err != nil {
			return changed, err
		}
		changed++
	}
	return changed, nil
}

// sealPlain seals value unless it already is, and records that it did.
func sealPlain(enc *secret.Encryptor, value string, changed *bool) (string, error) {
	if value == "" || secret.IsSealed(value) {
		return value, nil
	}
	*changed = true
	return enc.Seal(value)
}

func sealMCPServers(ctx context.Context, db *sqlx.DB, enc *secret.Encryptor) (int, error) {
	var rows []struct {
		ID      string `db:"id"`
		Env     []byte `db:"env"`
		Headers []byte `db:"headers"`
	}
	if err := db.SelectContext(ctx, &rows, `SELECT id, env, headers FROM agent_mcp_servers`); err != nil {
		return 0, err
	}
	total := 0
	for _, row := range rows {
		changed := false
		seal := func(raw []byte) ([]byte, error) {
			var values map[string]string
			if err := json.Unmarshal(raw, &values); err != nil {
				return raw, nil // not a name -> value map: nothing to encrypt
			}
			for name, value := range values {
				sealed, err := sealPlain(enc, value, &changed)
				if err != nil {
					return nil, err
				}
				values[name] = sealed
			}
			return json.Marshal(values)
		}
		env, err := seal(row.Env)
		if err != nil {
			return total, err
		}
		headers, err := seal(row.Headers)
		if err != nil {
			return total, err
		}
		if !changed {
			continue
		}
		if _, err := db.ExecContext(ctx, `UPDATE agent_mcp_servers SET env = $1, headers = $2
			WHERE id = $3 AND env = $4::jsonb AND headers = $5::jsonb`,
			string(env), string(headers), row.ID, string(row.Env), string(row.Headers)); err != nil {
			return total, err
		}
		total++
	}
	return total, nil
}

func sealCallAPINodes(ctx context.Context, db *sqlx.DB, enc *secret.Encryptor) (int, error) {
	var rows []struct {
		ID     string `db:"id"`
		Config []byte `db:"config"`
	}
	if err := db.SelectContext(ctx, &rows, `SELECT id, config FROM automation_nodes WHERE kind = 'action' AND type = $1`,
		string(automationdom.ActionCallAPI)); err != nil {
		return 0, err
	}
	total := 0
	for _, row := range rows {
		changed := false
		config, err := automationdom.MapCallAPISecrets(row.Config, func(_, value string) (string, error) {
			return sealPlain(enc, value, &changed)
		})
		if err != nil {
			return total, err
		}
		if !changed {
			continue
		}
		if _, err := db.ExecContext(ctx, `UPDATE automation_nodes SET config = $1 WHERE id = $2 AND config = $3::jsonb`,
			string(config), row.ID, string(row.Config)); err != nil {
			return total, err
		}
		total++
	}
	return total, nil
}
