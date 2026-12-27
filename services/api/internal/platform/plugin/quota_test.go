package plugin

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestPluginLogger(t *testing.T) {
	var out strings.Builder
	l := newPluginLogger(slog.New(slog.NewTextHandler(&out, nil)), "com.example.noisy", 2)
	now := time.Unix(1000, 0)
	l.now = func() time.Time { return now }
	ctx := context.Background()

	// A disabled level spends none of the budget.
	for range 100 {
		l.write(ctx, slog.LevelDebug, "debug")
	}
	for range 100 {
		l.write(ctx, slog.LevelInfo, "line")
	}
	if n := strings.Count(out.String(), "msg=line"); n != 20 {
		t.Fatalf("%d lines written in one burst, want 20", n)
	}

	out.Reset()
	now = now.Add(time.Second)
	for range 10 {
		l.write(ctx, slog.LevelInfo, "later")
	}
	if n := strings.Count(out.String(), "msg=later"); n != 2 {
		t.Fatalf("%d lines written after a second, want 2", n)
	}
	if !strings.Contains(out.String(), "dropped=80") {
		t.Fatalf("the dropped lines were not reported: %s", out.String())
	}

	out.Reset()
	now = now.Add(time.Hour)
	l.write(ctx, slog.LevelError, strings.Repeat("é", maxPluginLogBytes))
	if got := out.String(); len(got) > maxPluginLogBytes+500 || !strings.Contains(got, "(truncated)") || strings.Contains(got, `\x`) {
		t.Fatalf("long line not cut on a rune boundary: %d bytes", len(got))
	}
}

func TestPluginLogger_NoLimit(t *testing.T) {
	var out strings.Builder
	l := newPluginLogger(slog.New(slog.NewTextHandler(&out, nil)), "com.example.noisy", 0)
	for range 5000 {
		l.write(context.Background(), slog.LevelInfo, "line")
	}
	if n := strings.Count(out.String(), "msg=line"); n != 5000 {
		t.Fatalf("%d lines written without a limit, want 5000", n)
	}
}

func TestDropUnsafeLinks(t *testing.T) {
	for _, tc := range []struct {
		url                string
		avatar, repository bool
	}{
		{"https://github.com/Paca-AI/paca-plugin-bdd", true, true},
		{"http://git.example.com/plugin", false, true},
		{"javascript:alert(1)", false, false},
		{"data:image/svg+xml,<svg/>", false, false},
		{"/api/v1/auth/logout", false, false},
		{"//evil.example/x.png", false, false},
		{"https://user:pw@example.com/x.png", false, false},
		{"https:///x.png", false, false},
		{"https://exa mple.com/x", false, false},
	} {
		p := MarketplacePlugin{AvatarURL: tc.url, RepositoryURL: tc.url}
		dropUnsafeLinks(&p)
		if (p.AvatarURL == tc.url) != tc.avatar {
			t.Errorf("avatar_url %q: kept=%v, want %v", tc.url, !tc.avatar, tc.avatar)
		}
		if (p.RepositoryURL == tc.url) != tc.repository {
			t.Errorf("repository_url %q: kept=%v, want %v", tc.url, !tc.repository, tc.repository)
		}
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestMarketplaceList_DropsUnsafeLinks(t *testing.T) {
	// IP literals, so that validating the URLs needs no DNS.
	const catalog = `{"plugins":[{"name":"com.example.x","version":"1.0.0",
		"avatar_url":"/api/v1/auth/logout","repository_url":"javascript:alert(1)",
		"artifacts":{"manifest_tar_gz_url":"https://93.184.216.34/m.tar.gz"}}]}`
	c := NewMarketplaceClient("https://93.184.216.34/catalog.json", time.Second)
	c.httpClient.Transport = roundTrip(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(catalog))}, nil
	})

	got, err := c.List(context.Background())
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(got.Plugins) != 1 || got.Plugins[0].AvatarURL != "" || got.Plugins[0].RepositoryURL != "" {
		t.Fatalf("unsafe links were served: %+v", got.Plugins)
	}
}
