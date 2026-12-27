package plugin

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func digestOf(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// GHSA-q6g7-6rw4-r4ff MED-04: an archive that is not the one the catalog gives
// a digest for must not be installed, whichever archive it is.
func TestInstall_Checksums(t *testing.T) {
	files := map[string][]byte{
		"manifest": buildTarGz(t, map[string]string{"plugin.json": `{"id":"com.paca.test","version":"1.0.0"}`}),
		"backend":  buildTarGz(t, map[string]string{"backend.wasm": "WASM"}),
		"skills":   buildTarGz(t, map[string]string{"skills/a/SKILL.md": "a"}),
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/{name}", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(files[r.PathValue("name")]) })
	srv := httptest.NewServer(mux)
	defer srv.Close()

	install := func(t *testing.T, change func(*MarketplacePluginArtifact)) (string, error) {
		t.Helper()
		backendDir := t.TempDir()
		store := newLocalStore(StoreConfig{WASMDir: backendDir, FrontendDir: t.TempDir(), SkillsDir: t.TempDir()})
		installer := newTestInstaller(t, backendDir, t.TempDir())
		installer.store = store
		artifacts := MarketplacePluginArtifact{
			ManifestTarGzURL: srv.URL + "/manifest", ManifestTarGzSHA256: digestOf(files["manifest"]),
			BackendTarGzURL: srv.URL + "/backend", BackendTarGzSHA256: strings.ToUpper(digestOf(files["backend"])),
			SkillsTarGzURL: srv.URL + "/skills", SkillsTarGzSHA256: digestOf(files["skills"]),
		}
		change(&artifacts)
		_, err := installer.Install(context.Background(), MarketplacePlugin{Name: "com.paca.test", Version: "1.0.0", Artifacts: artifacts}, nil)
		return filepath.Join(backendDir, "com.paca.test", "backend.wasm"), err
	}

	t.Run("matching digests install", func(t *testing.T) {
		wasm, err := install(t, func(*MarketplacePluginArtifact) {})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(wasm); err != nil {
			t.Fatal(err)
		}
	})

	wrong := digestOf([]byte("something else"))
	for name, change := range map[string]func(*MarketplacePluginArtifact){
		"manifest": func(a *MarketplacePluginArtifact) { a.ManifestTarGzSHA256 = wrong },
		"backend":  func(a *MarketplacePluginArtifact) { a.BackendTarGzSHA256 = wrong },
		"skills":   func(a *MarketplacePluginArtifact) { a.SkillsTarGzSHA256 = wrong },
	} {
		t.Run("wrong "+name+" digest writes nothing", func(t *testing.T) {
			wasm, err := install(t, change)
			if err == nil || !strings.Contains(err.Error(), "checksum") {
				t.Fatalf("err = %v, want a checksum error", err)
			}
			if _, err := os.Stat(wasm); !os.IsNotExist(err) {
				t.Fatalf("backend.wasm was written: %v", err)
			}
		})
	}
}

func TestValidateArtifactDigests(t *testing.T) {
	digest := digestOf(nil)
	for name, tc := range map[string]struct {
		artifacts MarketplacePluginArtifact
		valid     bool
	}{
		"none":      {MarketplacePluginArtifact{ManifestTarGzURL: "u", BackendTarGzURL: "u"}, true},
		"all":       {MarketplacePluginArtifact{ManifestTarGzURL: "u", ManifestTarGzSHA256: digest}, true},
		"some":      {MarketplacePluginArtifact{ManifestTarGzURL: "u", ManifestTarGzSHA256: digest, BackendTarGzURL: "u"}, false},
		"not a sha": {MarketplacePluginArtifact{ManifestTarGzURL: "u", ManifestTarGzSHA256: "abc"}, false},
	} {
		if err := tc.artifacts.validateDigests(); (err == nil) != tc.valid {
			t.Errorf("%s: err = %v, want valid %v", name, err, tc.valid)
		}
	}
}
