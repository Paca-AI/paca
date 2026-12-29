package plugin

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	plugindom "github.com/Paca-AI/api/internal/domain/plugin"
	"github.com/Paca-AI/api/internal/platform/netguard"
)

// Installer downloads marketplace plugin artifacts and installs them into the
// plugin Store (local folders or the bucket, per PLUGINS_STORE).
type Installer struct {
	store      Store
	httpClient *http.Client
	log        *slog.Logger
}

// NewInstaller creates a marketplace installer.
func NewInstaller(store Store, httpClient *http.Client, log *slog.Logger) *Installer {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 5 * time.Minute}
	}
	// Enforce the private/internal IP guard at dial time so a caller-provided
	// client (which typically only sets Timeout) can't silently skip the
	// DNS-rebinding protection applied to the marketplace catalog client. A
	// caller that supplies its own Transport (e.g. a test double) is left
	// untouched.
	if httpClient.Transport == nil {
		httpClient.Transport = netguard.NewSafeHTTPTransport()
	}
	return &Installer{store: store, httpClient: httpClient, log: log}
}

// Install downloads, validates, and installs artifacts for one plugin.
// It returns the parsed plugin manifest used for DB registration.
//
// checkManifest is called with the downloaded manifest immediately after it
// is parsed and validated (PluginManifest.Validate runs first, then
// checkManifest), before any of the plugin's live on-disk artifacts
// are touched (the backend/frontend/migrations/mcp/skills copy steps below
// overwrite or os.RemoveAll the existing installed directories in place, with
// no staging — so a compatibility check run after those steps would be too
// late to prevent them). If checkManifest returns an error, Install returns
// it unwrapped and leaves any already-installed artifacts for this plugin
// name completely untouched.
func (i *Installer) Install(ctx context.Context, item MarketplacePlugin, checkManifest func(plugindom.PluginManifest) error) (plugindom.PluginManifest, error) {
	if i.store == nil {
		return plugindom.PluginManifest{}, fmt.Errorf("plugin store is not configured")
	}
	if err := i.store.CheckInstallable(); err != nil {
		return plugindom.PluginManifest{}, err
	}

	if err := item.Artifacts.validateDigests(); err != nil {
		return plugindom.PluginManifest{}, err
	}

	tmpRoot, err := os.MkdirTemp("", "paca-plugin-install-*")
	if err != nil {
		return plugindom.PluginManifest{}, fmt.Errorf("create temp dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmpRoot) }()

	backendExtract := filepath.Join(tmpRoot, "backend")
	frontendExtract := filepath.Join(tmpRoot, "frontend")
	migrationsExtract := filepath.Join(tmpRoot, "migrations")
	manifestExtract := filepath.Join(tmpRoot, "manifest")
	mcpExtract := filepath.Join(tmpRoot, "mcp")
	skillsExtract := filepath.Join(tmpRoot, "skills")

	if err := i.downloadAndExtractTarGz(ctx, item.Artifacts.ManifestTarGzURL, item.Artifacts.ManifestTarGzSHA256, manifestExtract); err != nil {
		return plugindom.PluginManifest{}, fmt.Errorf("download manifest: %w", err)
	}
	if strings.TrimSpace(item.Artifacts.BackendTarGzURL) != "" {
		if err := i.downloadAndExtractTarGz(ctx, item.Artifacts.BackendTarGzURL, item.Artifacts.BackendTarGzSHA256, backendExtract); err != nil {
			return plugindom.PluginManifest{}, fmt.Errorf("download backend: %w", err)
		}
	}
	if strings.TrimSpace(item.Artifacts.FrontendTarGzURL) != "" {
		if err := i.downloadAndExtractTarGz(ctx, item.Artifacts.FrontendTarGzURL, item.Artifacts.FrontendTarGzSHA256, frontendExtract); err != nil {
			return plugindom.PluginManifest{}, fmt.Errorf("download frontend: %w", err)
		}
	}
	if strings.TrimSpace(item.Artifacts.MigrationsTarGzURL) != "" {
		if err := i.downloadAndExtractTarGz(ctx, item.Artifacts.MigrationsTarGzURL, item.Artifacts.MigrationsTarGzSHA256, migrationsExtract); err != nil {
			return plugindom.PluginManifest{}, fmt.Errorf("download migrations: %w", err)
		}
	}

	manifestPath, err := findFirstFile(manifestExtract, func(path string) bool {
		return filepath.Base(path) == "plugin.json"
	})
	if err != nil {
		return plugindom.PluginManifest{}, fmt.Errorf("resolve plugin.json: %w", err)
	}

	manifestBytes, err := os.ReadFile(manifestPath)
	if err != nil {
		return plugindom.PluginManifest{}, fmt.Errorf("read plugin.json: %w", err)
	}
	var manifest plugindom.PluginManifest
	if err := json.Unmarshal(manifestBytes, &manifest); err != nil {
		return plugindom.PluginManifest{}, fmt.Errorf("parse plugin.json: %w", err)
	}
	if manifest.ID != item.Name {
		return plugindom.PluginManifest{}, fmt.Errorf("manifest id %q does not match catalog name %q", manifest.ID, item.Name)
	}
	// Validate before checkManifest and before anything on disk is touched:
	// a manifest the registry would reject (e.g. the retired
	// requirePermissions middleware) must not overwrite a live plugin's
	// artifacts or reach its migrations/runtime load.
	if err := manifest.Validate(); err != nil {
		return plugindom.PluginManifest{}, fmt.Errorf("invalid plugin manifest: %w", err)
	}
	if checkManifest != nil {
		if err := checkManifest(manifest); err != nil {
			return plugindom.PluginManifest{}, err
		}
	}

	if err := plugindom.ValidatePluginName(item.Name); err != nil {
		return plugindom.PluginManifest{}, err
	}

	// MCP and skills bundles — optional, each in its own store served at
	// /plugins-mcp/ and /plugins-skills/. Fetched here with the others, so
	// that every archive is checked before any installed file changes.
	bundles := []struct {
		kind    ArtifactKind
		url     string
		sha256  string
		extract string
	}{
		{KindMCP, item.Artifacts.MCPTarGzURL, item.Artifacts.MCPTarGzSHA256, mcpExtract},
		{KindSkills, item.Artifacts.SkillsTarGzURL, item.Artifacts.SkillsTarGzSHA256, skillsExtract},
	}
	for _, b := range bundles {
		if strings.TrimSpace(b.url) == "" {
			continue
		}
		if err := i.store.RequireKind(b.kind); err != nil {
			return plugindom.PluginManifest{}, err
		}
		if err := i.downloadAndExtractTarGz(ctx, b.url, b.sha256, b.extract); err != nil {
			return plugindom.PluginManifest{}, fmt.Errorf("download %s: %w", b.kind, err)
		}
	}

	// Backend (WASM + manifest) and migrations — both optional.
	var backend BackendBundle
	if strings.TrimSpace(item.Artifacts.BackendTarGzURL) != "" {
		backendWASM, err := findFirstFile(backendExtract, func(path string) bool {
			return strings.HasSuffix(strings.ToLower(filepath.Base(path)), ".wasm")
		})
		if err != nil {
			return plugindom.PluginManifest{}, fmt.Errorf("resolve .wasm file: %w", err)
		}
		backend.WASMPath = backendWASM
		backend.ManifestPath = manifestPath
	}
	if strings.TrimSpace(item.Artifacts.MigrationsTarGzURL) != "" {
		migrationFiles, err := findAllFiles(migrationsExtract, func(path string) bool {
			return strings.HasSuffix(strings.ToLower(path), ".sql")
		})
		if err != nil {
			return plugindom.PluginManifest{}, fmt.Errorf("list migration files: %w", err)
		}
		backend.Migrations = migrationFiles
		backend.HasMigrations = true
	}
	if err := i.store.PutBackend(ctx, item.Name, backend); err != nil {
		return plugindom.PluginManifest{}, err
	}

	// Frontend bundle — optional.
	if strings.TrimSpace(item.Artifacts.FrontendTarGzURL) != "" {
		frontendContentRoot, err := resolveSingleRootDir(frontendExtract)
		if err != nil {
			return plugindom.PluginManifest{}, fmt.Errorf("resolve frontend content root: %w", err)
		}
		if err := i.store.PutTree(ctx, KindFrontend, item.Name, frontendContentRoot); err != nil {
			return plugindom.PluginManifest{}, err
		}
	}

	for _, b := range bundles {
		if strings.TrimSpace(b.url) == "" {
			continue
		}
		root, err := resolveSingleRootDir(b.extract)
		if err != nil {
			return plugindom.PluginManifest{}, fmt.Errorf("resolve %s content root: %w", b.kind, err)
		}
		if err := i.store.PutTree(ctx, b.kind, item.Name, root); err != nil {
			return plugindom.PluginManifest{}, err
		}
	}

	if i.log != nil {
		i.log.Info("plugin artifacts installed", "name", item.Name, "store", i.store.Mode())
	}

	return manifest, nil
}

// Uninstall removes all installed files for a plugin from the backend,
// frontend, MCP, and skills stores. It does NOT touch the database.
//
// It runs on its own context rather than the caller's: it is mostly called to
// roll back a failed request, whose context may already be cancelled.
func (i *Installer) Uninstall(name string) error {
	// Plugin names come from the database and may predate name validation;
	// the store refuses anything that could resolve outside the plugin roots
	// before any delete runs.
	if i.store == nil {
		return fmt.Errorf("plugin store is not configured")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if err := i.store.DeleteAll(ctx, name); err != nil {
		return err
	}
	if i.log != nil {
		i.log.Info("plugin files removed", "name", name)
	}
	return nil
}

type snapshotStore interface {
	Snapshot(ctx context.Context, name string) (restore func(context.Context) error, discard func(), err error)
}

// Backup snapshots a plugin's currently installed artifacts so an upgrade can
// restore them if a later step fails. When the underlying store does not
// support snapshots, Backup returns no-op restore and discard functions.
func (i *Installer) Backup(ctx context.Context, name string) (func() error, func(), error) {
	if i.store == nil {
		return nil, nil, fmt.Errorf("plugin store is not configured")
	}
	ss, ok := i.store.(snapshotStore)
	if !ok {
		return func() error { return nil }, func() {}, nil
	}
	restoreFn, discard, err := ss.Snapshot(ctx, name)
	if err != nil {
		return nil, nil, err
	}
	restore := func() error {
		rctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		return restoreFn(rctx)
	}
	return restore, discard, nil
}

// safePluginDir joins name onto root and verifies the cleaned result is a
// strict descendant of root, so a crafted name can never address root itself
// or anything outside it.
func safePluginDir(root, name string) (string, error) {
	cleanRoot := filepath.Clean(root)
	target := filepath.Join(cleanRoot, name)
	if !strings.HasPrefix(target, cleanRoot+string(filepath.Separator)) {
		return "", fmt.Errorf("plugin name %q resolves outside plugin directory", name)
	}
	return target, nil
}

// downloadAndExtractTarGz unpacks the archive at url into dest. When digest is
// set, nothing is unpacked unless the archive's SHA-256 matches it.
func (i *Installer) downloadAndExtractTarGz(ctx context.Context, url, digest, dest string) error {
	if strings.TrimSpace(url) == "" {
		return fmt.Errorf("artifact URL is empty")
	}
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return fmt.Errorf("mkdir extract destination: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, http.NoBody)
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}

	resp, err := i.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("download artifact: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("unexpected status code %d", resp.StatusCode)
	}

	// Limit download size to 100MB
	const maxDownloadSize = 100 * 1024 * 1024
	archive, err := os.CreateTemp(filepath.Dir(dest), "archive-*.tar.gz")
	if err != nil {
		return fmt.Errorf("create archive file: %w", err)
	}
	defer func() {
		_ = archive.Close()
		_ = os.Remove(archive.Name())
	}()

	sum := sha256.New()
	size, err := io.Copy(io.MultiWriter(archive, sum), io.LimitReader(resp.Body, maxDownloadSize+1))
	if err != nil {
		return fmt.Errorf("download artifact: %w", err)
	}
	if size > maxDownloadSize {
		return fmt.Errorf("artifact exceeds maximum size of %d bytes", maxDownloadSize)
	}
	if got := hex.EncodeToString(sum.Sum(nil)); digest != "" && !strings.EqualFold(got, digest) {
		return fmt.Errorf("checksum mismatch: the catalog gives SHA-256 %s, the download is %s", digest, got)
	}
	if _, err := archive.Seek(0, io.SeekStart); err != nil {
		return fmt.Errorf("read artifact: %w", err)
	}

	if err := untarGz(archive, dest, maxDownloadSize); err != nil {
		return fmt.Errorf("extract artifact: %w", err)
	}
	return nil
}

func untarGz(r io.Reader, dest string, maxExtractedSize int64) error {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return err
	}
	defer func() { _ = gz.Close() }()

	tr := tar.NewReader(gz)
	destClean := filepath.Clean(dest)

	const maxFiles = 10000
	var fileCount int
	var totalExtracted int64

	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}

		fileCount++
		if fileCount > maxFiles {
			return fmt.Errorf("archive contains too many files (max %d)", maxFiles)
		}

		name := filepath.Clean(hdr.Name)
		if name == "." || strings.HasPrefix(name, "..") {
			continue
		}
		target := filepath.Join(dest, name)
		targetClean := filepath.Clean(target)
		if !strings.HasPrefix(targetClean, destClean+string(os.PathSeparator)) && targetClean != destClean {
			return fmt.Errorf("illegal archive path %q", hdr.Name)
		}

		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(targetClean, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			// Check individual file size
			const maxFileSize = 50 * 1024 * 1024 // 50MB per file
			if hdr.Size > maxFileSize {
				return fmt.Errorf("file %q exceeds maximum size of %d bytes", hdr.Name, maxFileSize)
			}

			if err := os.MkdirAll(filepath.Dir(targetClean), 0o755); err != nil {
				return err
			}
			f, err := os.OpenFile(targetClean, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
			if err != nil {
				return err
			}

			// Limit bytes written per file
			fileLimitReader := io.LimitReader(tr, hdr.Size)
			written, err := io.Copy(f, fileLimitReader)
			if err != nil {
				_ = f.Close()
				return err
			}
			if err := f.Close(); err != nil {
				return err
			}

			totalExtracted += written
			if totalExtracted > maxExtractedSize {
				return fmt.Errorf("total extracted size exceeds maximum of %d bytes", maxExtractedSize)
			}
		}
	}

	return nil
}

func findFirstFile(root string, predicate func(path string) bool) (string, error) {
	var found string
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		if predicate(path) {
			found = path
			return io.EOF
		}
		return nil
	})
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	if found == "" {
		return "", fmt.Errorf("file not found in %s", root)
	}
	return found, nil
}

func findAllFiles(root string, predicate func(path string) bool) ([]string, error) {
	items := make([]string, 0)
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		if predicate(path) {
			items = append(items, path)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return items, nil
}

func resolveSingleRootDir(root string) (string, error) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return "", err
	}
	if len(entries) != 1 || !entries[0].IsDir() {
		return root, nil
	}
	return filepath.Join(root, entries[0].Name()), nil
}

func copyDir(src, dst string) error {
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return err
	}
	return filepath.WalkDir(src, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		return copyFile(path, target)
	})
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()

	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer func() { _ = out.Close() }()

	if _, err := io.Copy(out, in); err != nil {
		return err
	}

	return out.Sync()
}
