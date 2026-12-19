package postgres

import (
	"context"
	"strconv"
	"strings"

	"github.com/jmoiron/sqlx"
)

// maxBindParams is the most parameters Postgres takes in one statement.
const maxBindParams = 65535

// insertRows writes rows with as few statements as the parameter limit
// allows: head is the INSERT up to and including VALUES, tail follows the
// tuples (an ON CONFLICT clause). Every row has the same number of values.
func insertRows(ctx context.Context, tx *sqlx.Tx, head, tail string, rows [][]any) error {
	if len(rows) == 0 {
		return nil
	}
	perStatement := maxBindParams / len(rows[0])
	for start := 0; start < len(rows); start += perStatement {
		chunk := rows[start:min(start+perStatement, len(rows))]
		var q strings.Builder
		q.WriteString(head)
		args := make([]any, 0, len(chunk)*len(chunk[0]))
		for i, row := range chunk {
			if i > 0 {
				q.WriteByte(',')
			}
			q.WriteByte('(')
			for j, v := range row {
				if j > 0 {
					q.WriteByte(',')
				}
				args = append(args, v)
				q.WriteByte('$')
				q.WriteString(strconv.Itoa(len(args)))
			}
			q.WriteByte(')')
		}
		q.WriteString(tail)
		if _, err := tx.ExecContext(ctx, q.String(), args...); err != nil {
			return err
		}
	}
	return nil
}
