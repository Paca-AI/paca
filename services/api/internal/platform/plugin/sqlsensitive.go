package plugin

import (
	"context"
	"fmt"
	"strings"

	plugindom "github.com/Paca-AI/api/internal/domain/plugin"
)

// checkSensitiveReadShape is the admission gate for a SELECT that reaches a
// table with sensitive columns the caller hasn't requested. Read redaction
// (redactColumns) only masks result columns by output name, so any query that
// lets a sensitive value surface under a different name — wrapped in an
// expression (concat(password_hash)), packed into a whole-row value
// (to_jsonb(users), SELECT u FROM users u), pulled through a derived table, CTE
// or set operation — would slip past it. Rather than trying to track the value
// through arbitrary SQL, such queries are rejected: when the statement touches
// a sensitive table, a sensitive column may only appear as a plain select-list
// item of the top-level query, so its output name is its own (or an explicit
// AS alias, which is returned so the caller can redact it too).
//
// Concretely, for a statement touching one of tables:
//   - a column in cols may only be a bare select item (optionally qualified,
//     optionally followed by AS alias) of the top-level SELECT; any other use
//     (expressions, casts, WHERE/ORDER BY/GROUP BY, JOIN ... USING) is rejected,
//     which also closes boolean/ordering side channels;
//   - "*" / "t.*" may only be a bare select item of the top-level SELECT
//     (count(*) and multiplication are unaffected);
//   - a sensitive table's name or alias may not be used as a whole-row value,
//     and "alias.name" must name a real column: Postgres reads any other name
//     as a function applied to the row ("u.to_jsonb" is to_jsonb(u));
//   - a parenthesized join may not be aliased, as the alias is a whole row of
//     every joined column;
//   - WITH, TABLE, NATURAL, set operations, and subqueries other than IN/EXISTS/ANY/ALL/SOME
//     operands are rejected, so a sensitive value can't be relabelled by an
//     inner query.
//
// Like the rest of the plugin SQL guards this is lexical, not a parser, and
// errs on the side of rejecting. columnsOf returns the column names of one of
// tables; it is only asked about tables the query qualifies a name with. It
// returns the AS aliases given to sensitive columns.
func checkSensitiveReadShape(
	sqlStr string,
	cols map[string]struct{},
	tables map[string]map[string]struct{},
	columnsOf func(table string) (map[string]struct{}, error),
) ([]string, error) {
	toks, err := lexSQL(sqlStr)
	if err != nil {
		return nil, err
	}
	if len(toks) > 0 && toks[len(toks)-1].kind == sqlTokSemicolon {
		toks = toks[:len(toks)-1]
	}
	n := len(toks)

	isIdent := func(i int) bool {
		return i >= 0 && i < n && (toks[i].kind == sqlTokWord || toks[i].kind == sqlTokQuotedIdent)
	}
	isWord := func(i int, w string) bool {
		return i >= 0 && i < n && toks[i].kind == sqlTokWord && toks[i].text == w
	}
	isPunct := func(i int, p string) bool {
		return i >= 0 && i < n && toks[i].kind == sqlTokOther && toks[i].text == p
	}

	// Pass 1: depth and clause of every token. clause is "select", "from" or
	// "other" for the innermost enclosing query block / parenthesis.
	depth := make([]int, n)
	clause := make([]string, n)
	stack := []string{"other"}
	for i, t := range toks {
		if isPunct(i, ")") && len(stack) > 1 {
			stack = stack[:len(stack)-1]
		}
		depth[i] = len(stack) - 1
		clause[i] = stack[len(stack)-1]
		switch {
		case isPunct(i, "("):
			stack = append(stack, "other")
		// A keyword after "." is a column name ("t.offset"), not a clause.
		case t.kind == sqlTokWord && !isPunct(i-1, "."):
			switch t.text {
			case "select":
				stack[len(stack)-1] = "select"
			case "from", "join":
				stack[len(stack)-1] = "from"
			case "where", "group", "order", "having", "limit", "offset", "window", "fetch", "for", "returning":
				stack[len(stack)-1] = "other"
			}
		}
	}

	// Pass 2: structural bans.
	for _, t := range toks {
		if t.kind != sqlTokWord {
			continue
		}
		switch t.text {
		// TABLE t and NATURAL JOIN use every column of t without naming one.
		case "with", "union", "intersect", "except", "table", "natural":
			return nil, fmt.Errorf("%q is not allowed in a query that reads sensitive columns", t.text)
		}
	}
	for i := range toks {
		if !isPunct(i, "(") {
			continue
		}
		if isWord(i+1, "select") || isWord(i+1, "values") || isWord(i+1, "table") {
			if !isWord(i-1, "in") && !isWord(i-1, "exists") && !isWord(i-1, "any") && !isWord(i-1, "all") && !isWord(i-1, "some") {
				return nil, fmt.Errorf("subqueries are only allowed as IN/EXISTS/ANY/ALL/SOME operands in a query that reads sensitive columns")
			}
		}
	}

	// itemStart reports whether token j begins a select-list item of the
	// top-level SELECT.
	itemStart := func(j int) bool {
		if j < 0 || depth[j] != 0 || clause[j] != "select" {
			return false
		}
		if j == 0 {
			return false
		}
		return isWord(j-1, "select") || isWord(j-1, "distinct") || isWord(j-1, "all") || isPunct(j-1, ",")
	}
	// qualifierStart walks back over "a.b." qualifiers preceding token i.
	qualifierStart := func(i int) int {
		j := i
		for isPunct(j-1, ".") && isIdent(j-2) {
			j -= 2
		}
		return j
	}

	// Words that may follow a table or join in a FROM list without being its
	// alias.
	nonAlias := map[string]struct{}{
		"where": {}, "join": {}, "inner": {}, "left": {}, "right": {}, "full": {}, "outer": {},
		"cross": {}, "natural": {}, "on": {}, "using": {}, "group": {}, "order": {}, "limit": {},
		"offset": {}, "having": {}, "window": {}, "for": {}, "fetch": {}, "returning": {},
		"tablesample": {}, "lateral": {},
	}
	isAlias := func(j int) bool {
		if !isIdent(j) {
			return false
		}
		_, stop := nonAlias[toks[j].text]
		return toks[j].kind == sqlTokQuotedIdent || !stop
	}

	// A parenthesis holds a join if it has "join" directly inside it, or wraps
	// nothing but one that does. An alias after it names a row of all the
	// joined tables' columns.
	type group struct {
		start    int
		join     bool
		wrapsEnd int // index of the ")" of a join group opening this one, or 0
	}
	var groups []group
	for i := range toks {
		switch {
		case isPunct(i, "("):
			groups = append(groups, group{start: i})
		case isWord(i, "join") && len(groups) > 0:
			groups[len(groups)-1].join = true
		case isPunct(i, ")") && len(groups) > 0:
			g := groups[len(groups)-1]
			groups = groups[:len(groups)-1]
			subquery := isWord(g.start+1, "select") || isWord(g.start+1, "values")
			if subquery || (!g.join && g.wrapsEnd != i-1) {
				continue
			}
			if isWord(i+1, "as") || isAlias(i+1) {
				return nil, fmt.Errorf("a parenthesized join may not be given an alias in a query that reads sensitive columns")
			}
			if n := len(groups); n > 0 && groups[n-1].start == g.start-1 {
				groups[n-1].wrapsEnd = i
			}
		}
	}

	// Pass 3: whole-row references. Find where each sensitive table appears in a
	// FROM list and any alias it is given.
	names := make(map[string]map[string]struct{}, len(tables)) // name or alias -> tables it may mean
	addName := func(name, table string) {
		if names[name] == nil {
			names[name] = make(map[string]struct{})
		}
		names[name][table] = struct{}{}
	}
	for tbl := range tables {
		addName(tbl, tbl)
	}
	tablePos := make([]bool, n)
	aliasDef := make([]bool, n)
	for i := range toks {
		if !isIdent(i) {
			continue
		}
		if _, ok := tables[toks[i].text]; !ok {
			continue
		}
		pos := isPunct(i-1, ".") ||
			isWord(i-1, "from") || isWord(i-1, "join") || isWord(i-1, "only") || isWord(i-1, "table") ||
			(isPunct(i-1, ",") && clause[i] == "from")
		if !pos {
			continue
		}
		tablePos[i] = true
		j := i + 1
		if isPunct(j, "*") {
			j++
		}
		if isWord(j, "as") {
			j++
		}
		if isAlias(j) {
			aliasDef[j] = true
			addName(toks[j].text, toks[i].text)
			if isPunct(j+1, "(") {
				return nil, fmt.Errorf("column alias list on %q is not allowed in a query that reads sensitive columns", toks[i].text)
			}
		}
	}
	for i := range toks {
		if !isIdent(i) {
			continue
		}
		if _, ok := names[toks[i].text]; !ok {
			continue
		}
		if tablePos[i] || aliasDef[i] || isPunct(i+1, ".") || isPunct(i-1, ".") {
			continue
		}
		return nil, fmt.Errorf("%q may not be referenced as a whole-row value in a query that reads sensitive columns", toks[i].text)
	}

	// "name.x" is a column only if the table has one called x; otherwise
	// Postgres calls the function x with the whole row.
	for i := range toks {
		if !isIdent(i) || !isPunct(i+1, ".") || !isIdent(i+2) {
			continue
		}
		for tbl := range names[toks[i].text] {
			columns, err := columnsOf(tbl)
			if err != nil {
				return nil, err
			}
			if _, ok := columns[toks[i+2].text]; !ok {
				return nil, fmt.Errorf("%q is not a column of %q: only columns may be read from a table with sensitive columns", toks[i+2].text, tbl)
			}
		}
	}

	// Reserved words that can follow the last item of a select list, so never
	// the right-hand operand of a multiplication.
	afterSelectList := map[string]struct{}{
		"from": {}, "where": {}, "union": {}, "intersect": {}, "except": {}, "order": {},
		"group": {}, "limit": {}, "offset": {}, "window": {}, "having": {}, "for": {},
		"fetch": {}, "into": {},
	}

	// Pass 4: sensitive columns and wildcards may only be bare top-level select
	// items.
	var aliases []string
	for i, t := range toks {
		switch {
		case isIdent(i):
			if _, ok := cols[t.text]; !ok {
				continue
			}
			if !itemStart(qualifierStart(i)) {
				return nil, fmt.Errorf("sensitive column %q may only be selected directly, not used in an expression, filter or subquery", t.text)
			}
			switch {
			case i+1 >= n, isPunct(i+1, ","), isWord(i+1, "from"):
			case isWord(i+1, "as") && isIdent(i+2):
				aliases = append(aliases, toks[i+2].text)
			default:
				return nil, fmt.Errorf("sensitive column %q may only be selected directly (use AS to rename it)", t.text)
			}
		case isPunct(i, "*"):
			if isPunct(i-1, "(") && isWord(i-2, "count") && isPunct(i+1, ")") {
				continue
			}
			if tablePos[i-1] {
				continue // "FROM users *" includes child tables
			}
			// Multiplication never follows ",", and always has a right-hand
			// operand. What the clause tracking thinks of the position is not
			// trusted: "DISTINCT ON (x) *" is a wildcard too.
			wildcard := isPunct(i-1, ".") || isPunct(i-1, ",") || isWord(i-1, "select") ||
				isWord(i-1, "distinct") || isWord(i-1, "all") || i+1 >= n || isPunct(i+1, ",") || isPunct(i+1, ")")
			if i+1 < n && toks[i+1].kind == sqlTokWord {
				_, endsItem := afterSelectList[toks[i+1].text]
				wildcard = wildcard || endsItem
			}
			if !wildcard {
				continue // multiplication
			}
			if !itemStart(qualifierStart(i)) {
				return nil, fmt.Errorf("\"*\" may only be selected directly in a query that reads sensitive columns")
			}
			if i+1 < n && !isPunct(i+1, ",") && !isWord(i+1, "from") {
				return nil, fmt.Errorf("\"*\" may only be selected directly in a query that reads sensitive columns")
			}
		}
	}
	return aliases, nil
}

// sensitiveReadTables returns the lowercased names of the tables the query
// reaches that have at least one sensitive column the caller hasn't requested,
// each with the schemas holding it, and those columns. Besides the regex-derived table references it also
// matches core sensitive table names appearing anywhere as a token, so an
// unusual table-reference spelling can't hide one.
func (r *Runtime) sensitiveReadTables(caller plugindom.Plugin, sqlStr string) (tables map[string]map[string]struct{}, cols map[string]struct{}) {
	tables = make(map[string]map[string]struct{})
	cols = make(map[string]struct{})
	callerSchema := schemaName(caller.Name)
	add := func(owner string, ref tableRef, cs []string) {
		for _, c := range cs {
			if isRequestedSensitiveField(caller, owner, ref.table, c) {
				continue
			}
			schema := strings.ToLower(ref.schema)
			if owner == "" {
				schema = "public"
			}
			if tables[ref.table] == nil {
				tables[ref.table] = make(map[string]struct{})
			}
			tables[ref.table][schema] = struct{}{}
			cols[strings.ToLower(c)] = struct{}{}
		}
	}
	for _, ref := range referencedTables(sqlStr) {
		owner, cs := r.sensitiveTableColumns(callerSchema, ref)
		add(owner, ref, cs)
	}
	if toks, err := lexSQL(sqlStr); err == nil {
		for _, t := range toks {
			if t.kind != sqlTokWord && t.kind != sqlTokQuotedIdent {
				continue
			}
			if cs, ok := coreSensitiveFields[t.text]; ok {
				add("", tableRef{table: t.text}, cs)
			}
		}
	}
	return tables, cols
}

// tableColumns returns the lowercased names of the columns, system columns
// included, that table has in every one of schemas.
func (r *Runtime) tableColumns(ctx context.Context, schemas map[string]struct{}, table string) (map[string]struct{}, error) {
	var common map[string]struct{}
	for schema := range schemas {
		rows, err := r.services.DB.QueryContext(ctx,
			"SELECT attname FROM pg_catalog.pg_attribute WHERE attrelid = pg_catalog.to_regclass($1) AND NOT attisdropped",
			quoteIdentifier(schema)+"."+quoteIdentifier(table))
		if err != nil {
			return nil, fmt.Errorf("read the columns of %q: %w", table, err)
		}
		names, err := scanStrings(rows)
		if err != nil {
			return nil, fmt.Errorf("read the columns of %q: %w", table, err)
		}
		found := make(map[string]struct{}, len(names))
		for _, name := range names {
			name = strings.ToLower(name)
			if _, ok := common[name]; ok || common == nil {
				found[name] = struct{}{}
			}
		}
		common = found
	}
	return common, nil
}
