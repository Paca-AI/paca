package executor

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/Paca-AI/agent-runner/internal/sandbox"
)

// fileSandbox answers the Execs gitDiffForPath makes: every file is size
// bytes long and new to git.
type fileSandbox struct {
	sandbox.FullBackend
	size, cats int
}

func (f *fileSandbox) Exec(_ context.Context, _ string, cmd []string) (string, int, error) {
	switch {
	case cmd[0] == "cat":
		f.cats++
		return strings.Repeat("x", f.size), 0, nil
	case cmd[3] == "rev-parse":
		return "/repo\n", 0, nil
	}
	return "", 128, nil
}

func completedUpdate(t *testing.T, paths int) json.RawMessage {
	t.Helper()
	locations := make([]map[string]string, paths)
	for i := range locations {
		locations[i] = map[string]string{"path": fmt.Sprintf("/repo/%d.txt", i)}
	}
	raw, err := json.Marshal(map[string]any{"status": "completed", "locations": locations})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestEnrichToolCallUpdateWithDiffs_BoundsTheEvent(t *testing.T) {
	fs := &fileSandbox{size: 1 << 20}
	e := &Executor{sandboxMgr: fs}
	out := e.enrichToolCallUpdateWithDiffs(context.Background(), "c", completedUpdate(t, 1000), map[string]string{})
	if fs.cats > maxDiffLocations {
		t.Errorf("read %d files, want at most %d", fs.cats, maxDiffLocations)
	}
	if len(out) > maxDiffBytes+64<<10 {
		t.Errorf("event is %d bytes, want about %d at most", len(out), maxDiffBytes)
	}
	if !strings.Contains(string(out), `"type":"diff"`) {
		t.Error("the diffs within the budget should still be attached")
	}
}

func TestSetTurnBaseline_BoundsTheTurn(t *testing.T) {
	baseline := map[string]string{}
	content := strings.Repeat("x", sandbox.MaxExecOutputBytes)
	for i := range 20 {
		setTurnBaseline(baseline, fmt.Sprint(i), content)
	}
	total := 0
	for _, c := range baseline {
		total += len(c)
	}
	if total > maxBaselineBytes {
		t.Fatalf("baselines hold %d bytes, want at most %d", total, maxBaselineBytes)
	}
	// Content that no longer fits drops the path's stale baseline.
	setTurnBaseline(baseline, "0", strings.Repeat("y", maxBaselineBytes+1))
	if _, ok := baseline["0"]; ok {
		t.Fatal("stale baseline kept")
	}
}
