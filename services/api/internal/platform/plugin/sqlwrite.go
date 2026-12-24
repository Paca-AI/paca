package plugin

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
)

// Plugin SQL may write only to tables in the plugin's own schema
// (GHSA-q6g7-6rw4-r4ff). Reads are not restricted here.
//
// Which tables a statement writes is asked of Postgres, not read from the SQL
// text: the plan names the real target of every data-modifying node, including
// those in a WITH clause and the base table behind a view. Writes made inside a
// function do not appear in a plan, so core functions that write are refused by
// name (forbiddenSQLIdentifierPrefixes), and a SELECT runs in a read-only
// transaction.

// maxPostgresIdentifierLen is where Postgres truncates a longer identifier.
const maxPostgresIdentifierLen = 63

// explainNode is the part of an EXPLAIN (FORMAT JSON) plan node that names
// what it writes.
type explainNode struct {
	NodeType     string          `json:"Node Type"`
	Schema       string          `json:"Schema"`
	RelationName string          `json:"Relation Name"`
	TargetTables []explainTarget `json:"Target Tables"`
	Plans        []explainNode   `json:"Plans"`
}

type explainTarget struct {
	Schema       string `json:"Schema"`
	RelationName string `json:"Relation Name"`
}

// writeTargets returns every table that n or a node below it modifies.
func (n explainNode) writeTargets() []explainTarget {
	var targets []explainTarget
	if n.NodeType == "ModifyTable" {
		targets = append(targets, n.TargetTables...)
		if n.RelationName != "" || len(n.TargetTables) == 0 {
			targets = append(targets, explainTarget{Schema: n.Schema, RelationName: n.RelationName})
		}
	}
	for _, child := range n.Plans {
		targets = append(targets, child.writeTargets()...)
	}
	return targets
}

// checkWriteTargets plans sqlStr inside tx, whose search_path must already be
// set, and rejects it if it would modify a table outside schema. sqlStr must
// have passed validatePluginSQL, which limits it to a single statement that
// cannot turn the EXPLAIN below into one that executes it.
func checkWriteTargets(ctx context.Context, tx *sql.Tx, schema, sqlStr string, params []any) error {
	rows, err := tx.QueryContext(ctx, "EXPLAIN (VERBOSE, FORMAT JSON) "+sqlStr, params...)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()

	own := schema
	if len(own) > maxPostgresIdentifierLen {
		own = own[:maxPostgresIdentifierLen]
	}
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return err
		}
		var plans []struct {
			Plan explainNode `json:"Plan"`
		}
		if err := json.Unmarshal(raw, &plans); err != nil {
			return fmt.Errorf("read statement plan: %w", err)
		}
		for _, p := range plans {
			for _, t := range p.Plan.writeTargets() {
				if !strings.EqualFold(t.Schema, own) {
					return fmt.Errorf("plugins may write only to their own schema, not to table %q in schema %q",
						t.RelationName, t.Schema)
				}
			}
		}
	}
	return rows.Err()
}
