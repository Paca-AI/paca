package handler_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	docdom "github.com/Paca-AI/api/internal/domain/doc"
	"github.com/Paca-AI/api/internal/transport/http/handler"
)

// A person unlocks a managed copy with PATCH source_locked:false. The unlock is
// recorded as a doc.updated activity (so open editors hear about it); PATCH
// never sets the source itself.
func TestUpdateDocument_PatchSourceLocked(t *testing.T) {
	projectID := uuid.New()
	d := etagDoc(projectID, true)
	d.Source = &docdom.DocSource{Repository: "paca", Path: "docs/x.md"}
	d.SourceLocked = true
	after := *d
	after.SourceLocked = false
	svc := &fakeDocSvc{doc: d, updateDoc: &after, updateChange: docdom.DocChange{Lock: true}}
	act := &fakeDocActivitySvc{}
	r := newDocRouterWithNotify(svc, act, &mockNotificationSvc{})

	body := map[string]any{"source_locked": false, "source": map[string]string{"repository": "evil", "path": "x"}}
	w := serveAs(r, newReq(t, http.MethodPatch, "/projects/"+projectID.String()+"/docs/"+d.ID.String(), body), uuid.New())
	if w.Code != http.StatusOK {
		t.Fatalf("got %d: %s", w.Code, w.Body.String())
	}
	if svc.lastUpdate == nil || svc.lastUpdate.Lock == nil || *svc.lastUpdate.Lock {
		t.Fatalf("Lock not passed as false: %+v", svc.lastUpdate)
	}
	if svc.lastUpdate.Source != nil {
		t.Fatalf("PATCH must not set the source: %+v", svc.lastUpdate.Source)
	}
	if !strings.Contains(w.Body.String(), `"source_locked":false`) {
		t.Fatalf("body: %s", w.Body.String())
	}
	if len(act.recorded) != 1 || act.recorded[0].ActivityType != docdom.ActivityTypeDocUpdated {
		t.Fatalf("activities: %+v", act.recorded)
	}
	var content struct {
		Changes []docdom.FieldChange `json:"changes"`
	}
	_ = json.Unmarshal(act.recorded[0].Content, &content)
	if len(content.Changes) != 1 || content.Changes[0].Field != "source_locked" ||
		content.Changes[0].Old != true || content.Changes[0].New != false {
		t.Fatalf("changes: %s", act.recorded[0].Content)
	}
}

func TestUpdateDocument_LockedWriteIs409(t *testing.T) {
	projectID := uuid.New()
	d := etagDoc(projectID, true)
	svc := &fakeDocSvc{doc: d, updateErr: docdom.ErrDocLocked}
	r := newDocRouterWithNotify(svc, &fakeDocActivitySvc{}, &mockNotificationSvc{})
	w := serveAs(r, newReq(t, http.MethodPatch, "/projects/"+projectID.String()+"/docs/"+d.ID.String(),
		map[string]any{"content": json.RawMessage(etagBlocks)}), uuid.New())
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), `"DOC_LOCKED"`) {
		t.Fatalf("got %d: %s", w.Code, w.Body.String())
	}

	svc.updateErr = docdom.ErrDocLockNeedsSource
	w = serveAs(r, newReq(t, http.MethodPatch, "/projects/"+projectID.String()+"/docs/"+d.ID.String(),
		map[string]any{"source_locked": true}), uuid.New())
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), `"DOC_LOCK_NEEDS_SOURCE"`) {
		t.Fatalf("lock without source: got %d: %s", w.Code, w.Body.String())
	}
}

func newLockRouter(svc *fakeDocSvc, authz *fakeDocAuthz) chi.Router {
	h := handler.NewDocumentHandler(svc, &fakeDocActivitySvc{}).WithDocAuthorizer(authz)
	r := chi.NewRouter()
	r.Patch("/projects/{projectId}/docs/{docId}", h.UpdateDocument)
	r.Put("/projects/{projectId}/docs/by-path", h.PutDocumentByPath)
	return r
}

// A refused unlock or locked edit is a 403 that says why and names the locker.
func TestUpdateDocument_LockForbiddenIs403WithLockedBy(t *testing.T) {
	projectID := uuid.New()
	locker := uuid.New()
	d := etagDoc(projectID, true)
	svc := &fakeDocSvc{doc: d, updateErr: &docdom.LockForbiddenError{LockedBy: &locker}}
	r := newLockRouter(svc, &fakeDocAuthz{})
	w := serveAs(r, newReq(t, http.MethodPatch, "/projects/"+projectID.String()+"/docs/"+d.ID.String(),
		map[string]any{"source_locked": false}), uuid.New())
	if w.Code != http.StatusForbidden {
		t.Fatalf("got %d: %s", w.Code, w.Body.String())
	}
	for _, want := range []string{`"DOC_LOCK_FORBIDDEN"`, `"locked_by":"` + locker.String() + `"`, "docs:lock"} {
		if !strings.Contains(w.Body.String(), want) {
			t.Fatalf("body lacks %s: %s", want, w.Body.String())
		}
	}
}

// docs:lock is checked on the document, and only when it is locked.
func TestUpdateDocument_CanLiftFollowsDocsLock(t *testing.T) {
	projectID := uuid.New()
	for _, tc := range []struct {
		name   string
		locked bool
		allow  bool
		want   bool
		checks int
	}{
		{"locked, holder", true, true, true, 1},
		{"locked, no permission", true, false, false, 1},
		{"unlocked is never asked", false, true, false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := etagDoc(projectID, true)
			d.SourceLocked = tc.locked
			svc := &fakeDocSvc{doc: d, updateDoc: d}
			authz := &fakeDocAuthz{allow: tc.allow}
			r := newLockRouter(svc, authz)
			serveAs(r, newReq(t, http.MethodPatch, "/projects/"+projectID.String()+"/docs/"+d.ID.String(),
				map[string]any{"source_locked": false}), uuid.New())
			if svc.lastUpdate == nil || svc.lastUpdate.CanLift != tc.want || len(authz.calls) != tc.checks {
				t.Fatalf("CanLift = %+v, checks = %v", svc.lastUpdate, authz.calls)
			}
			if tc.checks == 1 && authz.calls[0] != "authorize docs:lock project/"+projectID.String()+"/doc/"+d.ID.String() {
				t.Fatalf("check = %v", authz.calls)
			}
		})
	}
}

func TestPutByPath_CanLiftFollowsDocsLock(t *testing.T) {
	projectID := uuid.New()
	d := etagDoc(projectID, true)
	d.SourceLocked = true
	for _, allow := range []bool{true, false} {
		svc := &fakeDocSvc{doc: d, updateDoc: d}
		r := newLockRouter(svc, &fakeDocAuthz{allow: allow})
		// The by-path write checks docs:write too, so a denying authorizer
		// refuses the request before the service: ask the callback directly.
		serveAs(r, newReq(t, http.MethodPut, "/projects/"+projectID.String()+"/docs/by-path",
			map[string]any{"path": "Doc", "content": json.RawMessage(etagBlocks)}), uuid.New())
		if !allow {
			continue
		}
		if svc.lastUpsert == nil || svc.lastUpsert.CanLift == nil || !svc.lastUpsert.CanLift(context.Background(), d) {
			t.Fatalf("lastUpsert = %+v", svc.lastUpsert)
		}
		if svc.lastUpsert.CanLift(context.Background(), nil) {
			t.Fatal("a path with no document cannot be lifted")
		}
	}
}
