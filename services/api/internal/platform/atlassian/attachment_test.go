package atlassian

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestAttachmentContent(t *testing.T) {
	f := newFakeJira(t, true)
	f.route("GET /rest/api/3/attachment/content/10001", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("redirect") != "false" {
			// What Jira does without it: send the client to the media service.
			http.Redirect(w, r, "https://api.media.atlassian.com/file/x/binary", http.StatusSeeOther)
			return
		}
		_, _ = io.WriteString(w, "file bytes")
	})
	c, _ := connected(t, f)

	rc, err := c.AttachmentContent(context.Background(), "10001")
	if err != nil {
		t.Fatalf("AttachmentContent: %v", err)
	}
	got, err := io.ReadAll(rc)
	_ = rc.Close()
	if err != nil || string(got) != "file bytes" {
		t.Fatalf("read %q, %v", got, err)
	}

	if _, err := c.AttachmentContent(context.Background(), "10002"); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing attachment: %v, want ErrNotFound", err)
	}
	if _, err := c.AttachmentContent(context.Background(), "../myself"); err == nil {
		t.Error("a bad id was sent")
	}
}

func TestAttachmentContent_StopsWhenStalled(t *testing.T) {
	f := newFakeJira(t, true)
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	f.route("GET /rest/api/3/attachment/content/10001", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "start")
		w.(http.Flusher).Flush()
		select {
		case <-release:
		case <-r.Context().Done():
		}
	})
	c, _ := connected(t, f)
	c.downloadIdle = 50 * time.Millisecond

	rc, err := c.AttachmentContent(context.Background(), "10001")
	if err != nil {
		t.Fatalf("AttachmentContent: %v", err)
	}
	defer func() { _ = rc.Close() }()
	done := make(chan error, 1)
	go func() {
		_, err := io.ReadAll(rc)
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Error("a stalled download ended without an error")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a stalled download was not stopped")
	}
}

func TestAttachmentMediaID(t *testing.T) {
	f := newFakeJira(t, true)
	f.route("GET /rest/api/3/attachment/content/10001", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://api.media.atlassian.com/file/0F1E2D3C-4B5A-6978-8796-A5B4C3D2E1F0/binary?token=t&name=a.png", http.StatusSeeOther)
	})
	f.route("GET /rest/api/3/attachment/content/10002", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "sent directly")
	})
	c, _ := connected(t, f)

	id, err := c.AttachmentMediaID(context.Background(), "10001")
	if err != nil || id != "0f1e2d3c-4b5a-6978-8796-a5b4c3d2e1f0" {
		t.Fatalf("AttachmentMediaID = %q, %v", id, err)
	}
	if id, err := c.AttachmentMediaID(context.Background(), "10002"); err != nil || id != "" {
		t.Errorf("no redirect: %q, %v", id, err)
	}
	if _, err := c.AttachmentMediaID(context.Background(), "10003"); !IsMissing(err) {
		t.Errorf("missing attachment: %v", err)
	}
	for _, req := range f.seen() {
		if strings.Contains(req, "media.atlassian.com") {
			t.Errorf("the redirect was followed: %s", req)
		}
	}
}
