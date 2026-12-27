package plugin

import (
	"context"
	"os"
	"testing"

	"github.com/tetratelabs/wazero"
)

// Compiling a fixture under the race detector takes tens of seconds, enough to
// push the package past CI's time limit when every test compiles its own.
func TestMain(m *testing.M) {
	compilationCache = wazero.NewCompilationCache()
	code := m.Run()
	_ = compilationCache.Close(context.Background())
	os.Exit(code)
}
