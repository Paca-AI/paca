package handler_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	plugindom "github.com/Paca-AI/api/internal/domain/plugin"
	"github.com/Paca-AI/api/internal/transport/http/handler"
)

// Two updates at once would each write back what they read, so the second
// could drop a key the first had just granted.
func TestUpdatePlugin_UpdatesOfOnePluginRunOneAtATime(t *testing.T) {
	id := uuid.New()
	entered := make(chan struct{}, 2)
	release := make(chan struct{})
	svc := &mockPluginSvc{
		listPlugins: func(context.Context) ([]*plugindom.Plugin, error) {
			return []*plugindom.Plugin{{ID: id, Name: "com.example.a"}}, nil
		},
		update: func(context.Context, uuid.UUID, plugindom.UpdateInput) (*plugindom.Plugin, error) {
			entered <- struct{}{}
			<-release
			return &plugindom.Plugin{ID: id, Name: "com.example.a"}, nil
		},
	}
	r := chi.NewRouter()
	r.Patch("/admin/plugins/{pluginId}", handler.NewPluginHandler(svc, nil, nil).UpdatePlugin)
	done := make(chan int, 2)
	for range 2 {
		go func() {
			done <- doPluginRequest(t, r, http.MethodPatch, "/admin/plugins/"+id.String(), map[string]any{}).Code
		}()
	}

	<-entered
	select {
	case <-entered:
		t.Error("a second update started while the first was still running")
	case <-time.After(200 * time.Millisecond):
	}
	close(release)
	for range 2 {
		if code := <-done; code != http.StatusOK {
			t.Errorf("status = %d", code)
		}
	}
}
