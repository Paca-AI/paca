package handler

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	plugindom "github.com/Paca-AI/api/internal/domain/plugin"
	pluginrt "github.com/Paca-AI/api/internal/platform/plugin"
)

type fakeMarketplace struct {
	find func(ctx context.Context, name string) (*pluginrt.MarketplacePlugin, error)
}

func (f *fakeMarketplace) List(_ context.Context) (*pluginrt.MarketplaceCatalog, error) {
	return &pluginrt.MarketplaceCatalog{}, nil
}

func (f *fakeMarketplace) FindPlugin(ctx context.Context, name string) (*pluginrt.MarketplacePlugin, error) {
	return f.find(ctx, name)
}

type fakePluginSvc struct {
	listPlugins func(ctx context.Context) ([]*plugindom.Plugin, error)
	install     func(ctx context.Context, in plugindom.InstallInput) (*plugindom.Plugin, error)
	update      func(ctx context.Context, id uuid.UUID, in plugindom.UpdateInput) (*plugindom.Plugin, error)
	deleteFn    func(ctx context.Context, id uuid.UUID) error
}

func (f *fakePluginSvc) ListPlugins(ctx context.Context) ([]*plugindom.Plugin, error) {
	if f.listPlugins != nil {
		return f.listPlugins(ctx)
	}
	return nil, nil
}
func (f *fakePluginSvc) InstallPlugin(ctx context.Context, in plugindom.InstallInput) (*plugindom.Plugin, error) {
	if f.install != nil {
		return f.install(ctx, in)
	}
	return nil, errors.New("not configured")
}
func (f *fakePluginSvc) UpdatePlugin(ctx context.Context, id uuid.UUID, in plugindom.UpdateInput) (*plugindom.Plugin, error) {
	if f.update != nil {
		return f.update(ctx, id, in)
	}
	return nil, errors.New("not configured")
}
func (f *fakePluginSvc) DeletePlugin(ctx context.Context, id uuid.UUID) error {
	if f.deleteFn != nil {
		return f.deleteFn(ctx, id)
	}
	return nil
}
func (f *fakePluginSvc) CheckHostCompatibility(plugindom.PluginManifest) error { return nil }
func (f *fakePluginSvc) UpdateExtensionSetting(context.Context, plugindom.UpdateExtensionSettingInput) (*plugindom.PluginExtensionSetting, error) {
	return nil, nil
}
func (f *fakePluginSvc) ListExtensionSettings(context.Context, uuid.UUID) ([]*plugindom.PluginExtensionSetting, error) {
	return nil, nil
}
func (f *fakePluginSvc) ListExtensionSettingsForPlugins(context.Context, []uuid.UUID) (map[uuid.UUID][]*plugindom.PluginExtensionSetting, error) {
	return nil, nil
}
func (f *fakePluginSvc) ResolvePlugin(context.Context, uuid.UUID) (*plugindom.Plugin, error) {
	return nil, nil
}
func (f *fakePluginSvc) GetPluginByName(context.Context, string) (*plugindom.Plugin, error) {
	return nil, nil
}
func (f *fakePluginSvc) TogglePlugin(context.Context, uuid.UUID, bool) (*plugindom.Plugin, error) {
	return nil, nil
}

func buildTarGz(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gw)
	for name, content := range files {
		hdr := &tar.Header{
			Name: name,
			Mode: 0o644,
			Size: int64(len(content)),
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func newLocalTestStore(t *testing.T) (pluginrt.Store, pluginrt.StoreConfig) {
	t.Helper()
	roots := t.TempDir()
	cfg := pluginrt.StoreConfig{
		Store:       "local",
		WASMDir:     filepath.Join(roots, "backend"),
		FrontendDir: filepath.Join(roots, "frontend"),
		MCPDir:      filepath.Join(roots, "mcp"),
		SkillsDir:   filepath.Join(roots, "skills"),
	}
	store, err := pluginrt.NewStore(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	return store, cfg
}

func newArtifactServer(t *testing.T, name, version, remoteEntryContent string, onFrontend func()) *httptest.Server {
	t.Helper()
	manifestJSON, err := json.Marshal(plugindom.PluginManifest{
		ID:      name,
		Version: version,
	})
	if err != nil {
		t.Fatal(err)
	}
	manifestTar := buildTarGz(t, map[string]string{"plugin.json": string(manifestJSON)})
	frontendTar := buildTarGz(t, map[string]string{"dist/assets/remoteEntry.js": remoteEntryContent})

	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manifest.tar.gz":
			_, _ = w.Write(manifestTar)
		case "/frontend.tar.gz":
			if onFrontend != nil {
				onFrontend()
			}
			_, _ = w.Write(frontendTar)
		default:
			http.NotFound(w, r)
		}
	}))
}

func TestInstallMarketplacePlugin_ConcurrentInstallsSerialized_KeepsFiles(t *testing.T) {
	const name = "com.paca.concurrent"
	store, cfg := newLocalTestStore(t)

	var activeDownloads atomic.Int32
	var maxDownloads atomic.Int32
	firstInDownload := make(chan struct{})
	releaseFirst := make(chan struct{})
	var downloadCount atomic.Int32

	srv := newArtifactServer(t, name, "1.0.0", "export const v = 1;", func() {
		cur := activeDownloads.Add(1)
		defer activeDownloads.Add(-1)
		for {
			prev := maxDownloads.Load()
			if cur <= prev || maxDownloads.CompareAndSwap(prev, cur) {
				break
			}
		}
		if downloadCount.Add(1) == 1 {
			close(firstInDownload)
			<-releaseFirst
		}
	})
	defer srv.Close()

	var mu sync.Mutex
	var installed []*plugindom.Plugin
	svc := &fakePluginSvc{
		listPlugins: func(context.Context) ([]*plugindom.Plugin, error) {
			mu.Lock()
			defer mu.Unlock()
			out := make([]*plugindom.Plugin, len(installed))
			copy(out, installed)
			return out, nil
		},
		install: func(_ context.Context, in plugindom.InstallInput) (*plugindom.Plugin, error) {
			mu.Lock()
			defer mu.Unlock()
			pl := &plugindom.Plugin{ID: uuid.New(), Name: in.Name, Version: in.Version, Manifest: in.Manifest, Enabled: in.Enabled}
			installed = append(installed, pl)
			return pl, nil
		},
	}

	h := NewPluginHandler(svc, nil, nil)
	h.marketplace = &fakeMarketplace{
		find: func(_ context.Context, n string) (*pluginrt.MarketplacePlugin, error) {
			return &pluginrt.MarketplacePlugin{
				Name:    n,
				Version: "1.0.0",
				Artifacts: pluginrt.MarketplacePluginArtifact{
					ManifestTarGzURL: srv.URL + "/manifest.tar.gz",
					FrontendTarGzURL: srv.URL + "/frontend.tar.gz",
				},
			}, nil
		},
	}
	h.installer = pluginrt.NewInstaller(store, &http.Client{Transport: http.DefaultTransport}, slog.New(slog.NewTextHandler(io.Discard, nil)))

	r := chi.NewRouter()
	r.Post("/admin/plugins/marketplace/install", h.InstallMarketplacePlugin)

	doInstall := func() *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/admin/plugins/marketplace/install", strings.NewReader(`{"name":"`+name+`"}`))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}

	res1Ch := make(chan *httptest.ResponseRecorder, 1)
	go func() { res1Ch <- doInstall() }()

	<-firstInDownload
	res2Ch := make(chan *httptest.ResponseRecorder, 1)
	go func() { res2Ch <- doInstall() }()
	close(releaseFirst)

	w1 := <-res1Ch
	w2 := <-res2Ch

	if w1.Code != http.StatusCreated {
		t.Fatalf("first install: want 201, got %d: %s", w1.Code, w1.Body.String())
	}
	if w2.Code != http.StatusConflict || !strings.Contains(w2.Body.String(), "PLUGIN_NAME_TAKEN") {
		t.Fatalf("second install: want 409 PLUGIN_NAME_TAKEN, got %d: %s", w2.Code, w2.Body.String())
	}
	if maxDownloads.Load() != 1 || downloadCount.Load() != 1 {
		t.Errorf("expected serialized single download, got maxConcurrent=%d total=%d", maxDownloads.Load(), downloadCount.Load())
	}

	got, err := os.ReadFile(filepath.Join(cfg.FrontendDir, name, "assets", "remoteEntry.js"))
	if err != nil {
		t.Fatalf("installed frontend file missing: %v", err)
	}
	if string(got) != "export const v = 1;" {
		t.Errorf("unexpected frontend content: %q", string(got))
	}
}

func TestInstallMarketplacePlugin_PostFailureRegistryChecks_KeepFiles(t *testing.T) {
	const name = "com.paca.guard"

	cases := []struct {
		name            string
		secondListReply func() ([]*plugindom.Plugin, error)
	}{
		{
			name: "already registered by concurrent install skips cleanup",
			secondListReply: func() ([]*plugindom.Plugin, error) {
				return []*plugindom.Plugin{{ID: uuid.New(), Name: name, Version: "1.0.0"}}, nil
			},
		},
		{
			name: "registry lookup error fails closed and keeps files",
			secondListReply: func() ([]*plugindom.Plugin, error) {
				return nil, errors.New("temporary db outage")
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store, cfg := newLocalTestStore(t)
			srv := newArtifactServer(t, name, "1.0.0", "export const v = 1;", nil)
			defer srv.Close()

			var listCalls int
			svc := &fakePluginSvc{
				listPlugins: func(context.Context) ([]*plugindom.Plugin, error) {
					listCalls++
					if listCalls == 1 {
						return nil, nil
					}
					return tc.secondListReply()
				},
				install: func(context.Context, plugindom.InstallInput) (*plugindom.Plugin, error) {
					return nil, plugindom.ErrNameTaken
				},
			}

			h := NewPluginHandler(svc, nil, nil)
			h.marketplace = &fakeMarketplace{
				find: func(_ context.Context, n string) (*pluginrt.MarketplacePlugin, error) {
					return &pluginrt.MarketplacePlugin{
						Name:    n,
						Version: "1.0.0",
						Artifacts: pluginrt.MarketplacePluginArtifact{
							ManifestTarGzURL: srv.URL + "/manifest.tar.gz",
							FrontendTarGzURL: srv.URL + "/frontend.tar.gz",
						},
					}, nil
				},
			}
			h.installer = pluginrt.NewInstaller(store, &http.Client{Transport: http.DefaultTransport}, slog.New(slog.NewTextHandler(io.Discard, nil)))

			r := chi.NewRouter()
			r.Post("/admin/plugins/marketplace/install", h.InstallMarketplacePlugin)
			req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/admin/plugins/marketplace/install", strings.NewReader(`{"name":"`+name+`"}`))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)

			if w.Code != http.StatusConflict {
				t.Fatalf("want 409, got %d: %s", w.Code, w.Body.String())
			}
			entry := filepath.Join(cfg.FrontendDir, name, "assets", "remoteEntry.js")
			if _, err := os.Stat(entry); err != nil {
				t.Fatalf("expected plugin files to remain intact, got stat err: %v", err)
			}
		})
	}
}

func TestUpgradeMarketplacePlugin_FailedUpgradeRestoresPreviousFiles(t *testing.T) {
	const name = "com.paca.upgradeable"
	pluginID := uuid.New()

	cases := []struct {
		name           string
		failSecondList bool
		failUpdate     bool
		wantStatus     int
	}{
		{
			name:       "db update failure restores v1 files",
			failUpdate: true,
			wantStatus: http.StatusInternalServerError,
		},
		{
			name:           "post-install state lookup failure restores v1 files",
			failSecondList: true,
			wantStatus:     http.StatusInternalServerError,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store, cfg := newLocalTestStore(t)
			entryPath := filepath.Join(cfg.FrontendDir, name, "assets", "remoteEntry.js")
			if err := os.MkdirAll(filepath.Dir(entryPath), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(entryPath, []byte("export const v = 1;"), 0o644); err != nil {
				t.Fatal(err)
			}

			srv := newArtifactServer(t, name, "2.0.0", "export const v = 2;", nil)
			defer srv.Close()

			existing := &plugindom.Plugin{
				ID:      pluginID,
				Name:    name,
				Version: "1.0.0",
				Enabled: true,
			}
			var listCalls int
			svc := &fakePluginSvc{
				listPlugins: func(context.Context) ([]*plugindom.Plugin, error) {
					listCalls++
					if tc.failSecondList && listCalls >= 3 {
						return nil, errors.New("state lookup failed")
					}
					return []*plugindom.Plugin{existing}, nil
				},
				update: func(context.Context, uuid.UUID, plugindom.UpdateInput) (*plugindom.Plugin, error) {
					if tc.failUpdate {
						return nil, errors.New("db write failed")
					}
					return existing, nil
				},
			}

			h := NewPluginHandler(svc, nil, nil)
			h.marketplace = &fakeMarketplace{
				find: func(_ context.Context, n string) (*pluginrt.MarketplacePlugin, error) {
					return &pluginrt.MarketplacePlugin{
						Name:    n,
						Version: "2.0.0",
						Artifacts: pluginrt.MarketplacePluginArtifact{
							ManifestTarGzURL: srv.URL + "/manifest.tar.gz",
							FrontendTarGzURL: srv.URL + "/frontend.tar.gz",
						},
					}, nil
				},
			}
			h.installer = pluginrt.NewInstaller(store, &http.Client{Transport: http.DefaultTransport}, slog.New(slog.NewTextHandler(io.Discard, nil)))

			r := chi.NewRouter()
			r.Post("/admin/plugins/{pluginId}/upgrade", h.UpgradeMarketplacePlugin)
			req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/admin/plugins/"+pluginID.String()+"/upgrade", http.NoBody)
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)

			if w.Code != tc.wantStatus {
				t.Fatalf("want %d, got %d: %s", tc.wantStatus, w.Code, w.Body.String())
			}
			got, err := os.ReadFile(entryPath)
			if err != nil {
				t.Fatalf("expected v1 file to be restored, got err: %v", err)
			}
			if string(got) != "export const v = 1;" {
				t.Errorf("want restored v1 content, got %q", string(got))
			}
		})
	}
}

func (f *fakePluginSvc) PendingConfigKeys(string, plugindom.PluginManifest, []string) []string {
	return nil
}

func (f *fakePluginSvc) CheckPermissions(string, plugindom.PluginManifest, []string, []string) error {
	return nil
}
