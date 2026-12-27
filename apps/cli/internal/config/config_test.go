package config

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUpdate(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "paca")
	t.Setenv("PACA_CONFIG_DIR", dir)

	f, err := Load()
	require.NoError(t, err)
	assert.Empty(t, f.Servers)

	require.NoError(t, Update(t.Context(), func(f *File) error {
		f.Server("https://a").User = &Credential{Type: TypeAPIKey, APIKey: "k"}
		return nil
	}))
	f, err = Load()
	require.NoError(t, err)
	assert.Equal(t, "k", f.Servers["https://a"].User.APIKey)

	if runtime.GOOS != "windows" {
		info, err := os.Stat(filepath.Join(dir, fileName))
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	}

	// A change that fails writes nothing.
	boom := errors.New("boom")
	require.ErrorIs(t, Update(t.Context(), func(f *File) error {
		f.Current = "https://a"
		return boom
	}), boom)
	f, err = Load()
	require.NoError(t, err)
	assert.Empty(t, f.Current)
}

// Every paca process shares one refresh token, so changes must not overlap.
func TestUpdatesDoNotLoseEachOther(t *testing.T) {
	t.Setenv("PACA_CONFIG_DIR", t.TempDir())
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			assert.NoError(t, Update(context.Background(), func(f *File) error {
				f.Server("https://" + strconv.Itoa(i))
				return nil
			}))
		}()
	}
	wg.Wait()

	f, err := Load()
	require.NoError(t, err)
	assert.Len(t, f.Servers, 20)
}

func TestLockOfADeadProcessIsTaken(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PACA_CONFIG_DIR", dir)
	lockPath := filepath.Join(dir, lockName)
	require.NoError(t, os.WriteFile(lockPath, nil, 0o600))

	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	require.ErrorIs(t, Update(ctx, func(*File) error { return nil }), context.DeadlineExceeded)

	old := time.Now().Add(-2 * lockStale)
	require.NoError(t, os.Chtimes(lockPath, old, old))
	require.NoError(t, Update(t.Context(), func(*File) error { return nil }))
}
