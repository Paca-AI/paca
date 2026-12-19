package handler

import (
	"encoding/csv"
	"strings"
	"testing"
	"time"

	auditdom "github.com/Paca-AI/api/internal/domain/audit"
)

func TestAuditCSVRow_NeutralisesEveryCallerSuppliedCell(t *testing.T) {
	e := &auditdom.Entry{
		OccurredAt: time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC),
		ActorName:  "@admin",
		ActorKind:  "user",
		AuthMethod: "session",
		Action:     "users:create",
		TargetID:   "-1",
		Outcome:    auditdom.OutcomeSuccess,
		Status:     201,
		HTTPMethod: "POST",
		Route:      "=cmd",
		IP:         "+1",
		RequestID:  `=HYPERLINK("http://attacker/?",A1)`,
		Request:    []byte(`{"a":1}`),
	}
	row := auditCSVRow(e)
	for i, cell := range row {
		if cell != "" && strings.ContainsRune("=+-@\t\r", rune(cell[0])) {
			t.Errorf("cell %d would run as a formula: %q", i, cell)
		}
	}
	if got := row[12]; got != `'=HYPERLINK("http://attacker/?",A1)` {
		t.Errorf("request_id cell = %q", got)
	}
	if row[0] != "2026-12-04T10:00:00Z" || row[8] != "201" || row[13] != `{"a":1}` {
		t.Errorf("harmless cells changed: %q", row)
	}
	// The row survives a CSV round trip with the same number of columns.
	var b strings.Builder
	w := csv.NewWriter(&b)
	_ = w.Write(row)
	w.Flush()
	back, err := csv.NewReader(strings.NewReader(b.String())).Read()
	if err != nil || len(back) != 14 {
		t.Fatalf("round trip: %v, %d columns", err, len(back))
	}
}
