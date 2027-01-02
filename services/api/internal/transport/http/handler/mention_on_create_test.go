package handler_test

import (
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	docdom "github.com/Paca-AI/api/internal/domain/doc"
	"github.com/Paca-AI/api/internal/transport/http/handler"
)

// mentionBlocks is BlockNote content that @mentions each of ids, in order.
func mentionBlocks(ids ...uuid.UUID) json.RawMessage {
	inline := []any{map[string]any{"type": "text", "text": "please look ", "styles": map[string]any{}}}
	for _, id := range ids {
		inline = append(inline, map[string]any{"type": "teamMention", "props": map[string]any{"id": id.String(), "name": "Pat"}})
	}
	raw, _ := json.Marshal([]any{map[string]any{"id": "b1", "type": "paragraph", "content": inline}})
	return raw
}

// Everyone @mentioned in a new task's description is notified once. They would
// never hear of it otherwise: an edit notifies only people it newly mentions.
func TestCreateTask_NotifiesMentionedUsers(t *testing.T) {
	notify := &mockNotificationSvc{}
	h := handler.NewTaskHandler(newFakeTaskSvc(), &fakeViewSvcTask{}, newFakeActivitySvc(), handler.WithTaskNotificationService(notify))
	r := chi.NewRouter()
	r.Post("/projects/{projectId}/tasks", h.CreateTask)
	r.Patch("/projects/{projectId}/tasks/{taskId}", h.UpdateTask)
	projectID, actor, pat, sam := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	tasksURL := "/projects/" + projectID.String() + "/tasks"

	w := serveAs(r, newReq(t, http.MethodPost, tasksURL, map[string]any{"title": "New", "description": mentionBlocks(pat, sam, pat)}), actor)
	if w.Code != http.StatusCreated {
		t.Fatalf("got %d: %s", w.Code, w.Body.String())
	}
	taskID := uuid.MustParse(decodeTaskID(t, w.Body.Bytes()))
	want := []mentionCall{{pat, actor, projectID, taskID}, {sam, actor, projectID, taskID}}
	if !slices.Equal(notify.taskMentions, want) {
		t.Fatalf("notified %v, want %v", notify.taskMentions, want)
	}

	// Saving the same description again tells nobody a second time.
	w = serveAs(r, newReq(t, http.MethodPatch, tasksURL+"/"+taskID.String(), map[string]any{"description": mentionBlocks(pat, sam)}), actor)
	if w.Code != http.StatusOK || len(notify.taskMentions) != len(want) {
		t.Fatalf("update: got %d, notified %v", w.Code, notify.taskMentions)
	}

	// An edit tells only the person it adds.
	kim := uuid.New()
	w = serveAs(r, newReq(t, http.MethodPatch, tasksURL+"/"+taskID.String(), map[string]any{"description": mentionBlocks(pat, kim)}), actor)
	want = append(want, mentionCall{kim, actor, projectID, taskID})
	if w.Code != http.StatusOK || !slices.Equal(notify.taskMentions, want) {
		t.Fatalf("second update: got %d, notified %v, want %v", w.Code, notify.taskMentions, want)
	}

	// Nothing to notify about: no description, or one that mentions nobody.
	for _, body := range []map[string]any{
		{"title": "Plain"},
		{"title": "Plain", "description": mentionBlocks()},
	} {
		if w := serveAs(r, newReq(t, http.MethodPost, tasksURL, body), actor); w.Code != http.StatusCreated || len(notify.taskMentions) != len(want) {
			t.Fatalf("%v: got %d, notified %v", body, w.Code, notify.taskMentions)
		}
	}
}

// The same for a new document, whether it is created in a folder or by path.
func TestCreateDocument_NotifiesMentionedUsers(t *testing.T) {
	projectID, actor, pat, sam := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	d := etagDoc(projectID, true)
	d.Content = mentionBlocks(pat, sam, pat)
	want := []mentionCall{{pat, actor, projectID, d.ID}, {sam, actor, projectID, d.ID}}

	t.Run("in a folder", func(t *testing.T) {
		notify := &mockNotificationSvc{}
		h := handler.NewDocumentHandler(&createReturningSvc{fakeDocSvc: &fakeDocSvc{}, created: d}, &fakeDocActivitySvc{}).WithDocNotificationService(notify)
		r := chi.NewRouter()
		r.Post("/projects/{projectId}/docs", h.CreateDocument)
		w := serveAs(r, newReq(t, http.MethodPost, "/projects/"+projectID.String()+"/docs", map[string]any{"title": "Doc", "content": d.Content}), actor)
		if w.Code != http.StatusCreated || !slices.Equal(notify.docMentionCalls, want) {
			t.Fatalf("got %d, notified %v, want %v", w.Code, notify.docMentionCalls, want)
		}
	})

	t.Run("by path", func(t *testing.T) {
		notify := &mockNotificationSvc{}
		svc := &fakeDocSvc{updateDoc: d}
		h := handler.NewDocumentHandler(svc, &fakeDocActivitySvc{}).WithDocNotificationService(notify).WithDocAuthorizer(&fakeDocAuthz{allow: true})
		r := chi.NewRouter()
		r.Put("/projects/{projectId}/docs/by-path", h.PutDocumentByPath)
		put := func() int {
			return serveAs(r, newReq(t, http.MethodPut, "/projects/"+projectID.String()+"/docs/by-path", map[string]any{"path": "Doc", "content": d.Content}), actor).Code
		}
		if code := put(); code != http.StatusCreated || !slices.Equal(notify.docMentionCalls, want) {
			t.Fatalf("got %d, notified %v, want %v", code, notify.docMentionCalls, want)
		}

		// Written again over the document that now exists, it mentions nobody new.
		svc.doc, svc.updateChange = d, docdom.DocChange{Content: true}
		if code := put(); code != http.StatusOK || len(notify.docMentionCalls) != len(want) {
			t.Fatalf("second write: got %d, notified %v", code, notify.docMentionCalls)
		}
	})
}
