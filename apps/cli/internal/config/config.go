// Package config stores the CLI's sign-ins: one file in the user's config
// directory, readable only by that user, never inside a repository.
package config

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// Credential types.
const (
	TypeOAuth  = "oauth"
	TypeAPIKey = "api_key"
)

// Credential is one sign-in: an OAuth grant or an API key.
type Credential struct {
	Type   string `json:"type"`
	APIKey string `json:"api_key,omitempty"`

	AccessToken  string    `json:"access_token,omitempty"`
	RefreshToken string    `json:"refresh_token,omitempty"`
	ExpiresAt    time.Time `json:"expires_at,omitzero"`
	ClientID     string    `json:"client_id,omitempty"`
	TokenURL     string    `json:"token_url,omitempty"`
	RevokeURL    string    `json:"revoke_url,omitempty"`
}

// Server is what is stored for one Paca instance.
type Server struct {
	// User is the person signed in on this computer.
	User *Credential `json:"user,omitempty"`
	// Agents are the agent sign-ins, by agent id.
	Agents map[string]*Credential `json:"agents,omitempty"`
	// Project is the default project id.
	Project string `json:"project,omitempty"`
}

// File is the whole stored configuration.
type File struct {
	Current string             `json:"current_server,omitempty"`
	Servers map[string]*Server `json:"servers,omitempty"`
}

// Server returns the entry for url, creating it.
func (f *File) Server(url string) *Server {
	if f.Servers == nil {
		f.Servers = map[string]*Server{}
	}
	s := f.Servers[url]
	if s == nil {
		s = &Server{}
		f.Servers[url] = s
	}
	return s
}

const (
	fileName = "config.json"
	lockName = "config.lock"
	// A holder only reads, refreshes one token (bounded by the HTTP timeout)
	// and writes, so a lock this old was left by a process that died.
	lockStale = 90 * time.Second
	lockRetry = 50 * time.Millisecond
)

// Dir is PACA_CONFIG_DIR, or "paca" in the user's config directory.
func Dir() (string, error) {
	if d := os.Getenv("PACA_CONFIG_DIR"); d != "" {
		return d, nil
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("find the config directory (set PACA_CONFIG_DIR): %w", err)
	}
	return filepath.Join(base, "paca"), nil
}

// Load reads the configuration; a missing file is an empty one.
func Load() (*File, error) {
	dir, err := Dir()
	if err != nil {
		return nil, err
	}
	return load(filepath.Join(dir, fileName))
}

func load(path string) (*File, error) {
	raw, err := os.ReadFile(path) // #nosec G304 -- the CLI's own config file
	if errors.Is(err, fs.ErrNotExist) {
		return &File{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	f := &File{}
	if err := json.Unmarshal(raw, f); err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	return f, nil
}

// Update runs change on the stored configuration while holding its lock and
// writes the result. Every paca process shares one refresh token, and the
// server revokes the whole grant when a used one comes back, so a refresh must
// happen inside Update. Nothing is written when change fails.
func Update(ctx context.Context, change func(*File) error) error {
	dir, err := Dir()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create %s: %w", dir, err)
	}
	unlock, err := lock(ctx, filepath.Join(dir, lockName))
	if err != nil {
		return err
	}
	defer unlock()

	path := filepath.Join(dir, fileName)
	f, err := load(path)
	if err != nil {
		return err
	}
	if err := change(f); err != nil {
		return err
	}
	return write(path, f)
}

func write(path string, f *File) error {
	raw, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	// CreateTemp makes the file with mode 0600.
	tmp, err := os.CreateTemp(filepath.Dir(path), ".config-*")
	if err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	_, werr := tmp.Write(append(raw, '\n'))
	if err := errors.Join(werr, tmp.Close()); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

// lock takes an exclusive lock file. O_EXCL works on every platform the CLI
// ships for, which flock does not.
func lock(ctx context.Context, path string) (func(), error) {
	for {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600) // #nosec G304 -- the CLI's own lock file
		if err == nil {
			_ = f.Close()
			return func() { _ = os.Remove(path) }, nil
		}
		// Windows answers "access denied" while a removed lock is still closing.
		if !errors.Is(err, fs.ErrExist) && !errors.Is(err, fs.ErrPermission) {
			return nil, fmt.Errorf("lock %s: %w", path, err)
		}
		if info, serr := os.Stat(path); serr == nil && time.Since(info.ModTime()) > lockStale {
			_ = os.Remove(path)
			continue
		}
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("lock %s: %w", path, ctx.Err())
		case <-time.After(lockRetry):
		}
	}
}
