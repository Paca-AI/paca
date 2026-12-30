package handler_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"

	attachmentdom "github.com/Paca-AI/api/internal/domain/attachment"
	domainauth "github.com/Paca-AI/api/internal/domain/auth"
	taskdom "github.com/Paca-AI/api/internal/domain/task"
	"github.com/Paca-AI/api/internal/transport/http/handler"
	httpmw "github.com/Paca-AI/api/internal/transport/http/middleware"
)

// ---------------------------------------------------------------------------
// Minimal fakes
// ---------------------------------------------------------------------------

type fakeAttachmentSvc struct {
	contentData []byte
	contentType string
	contentErr  error
	// attachment is the only attachment the task has; nil for none.
	attachment  *attachmentdom.TaskAttachment
	completeErr error
	deleteErr   error
}

func (f *fakeAttachmentSvc) InitiateUpload(_ context.Context, _ uuid.UUID, _ attachmentdom.InitiateUploadInput) (*attachmentdom.UploadSession, error) {
	return &attachmentdom.UploadSession{FileID: uuid.New()}, nil
}
func (f *fakeAttachmentSvc) CompleteUpload(_ context.Context, _ uuid.UUID, _ attachmentdom.CompleteUploadInput) (*attachmentdom.TaskAttachment, error) {
	if f.completeErr != nil {
		return nil, f.completeErr
	}
	if f.attachment != nil {
		return f.attachment, nil
	}
	return &attachmentdom.TaskAttachment{}, nil
}
func (f *fakeAttachmentSvc) GetDownloadURL(_ context.Context, _, _, _ uuid.UUID, _ time.Duration, _ bool) (string, error) {
	return "https://example.com/download", nil
}
func (f *fakeAttachmentSvc) GetTaskAttachment(_ context.Context, _, _, _ uuid.UUID) (*attachmentdom.TaskAttachment, error) {
	if f.attachment == nil {
		return nil, attachmentdom.ErrAttachmentNotFound
	}
	return f.attachment, nil
}
func (f *fakeAttachmentSvc) ListTaskAttachments(_ context.Context, _, _ uuid.UUID, _ *uuid.UUID, _ *string, _ int) ([]*attachmentdom.TaskAttachment, bool, int, error) {
	return nil, false, 0, nil
}
func (f *fakeAttachmentSvc) DeleteTaskAttachment(_ context.Context, _, _, _ uuid.UUID) error {
	return f.deleteErr
}
func (f *fakeAttachmentSvc) GetAttachmentContent(_ context.Context, _, _, _ uuid.UUID) ([]byte, string, error) {
	if f.contentErr != nil {
		return nil, "", f.contentErr
	}
	return f.contentData, f.contentType, nil
}

var _ attachmentdom.Service = (*fakeAttachmentSvc)(nil)

// ---------------------------------------------------------------------------
// Router helper
// ---------------------------------------------------------------------------

// injectAuthClaims injects JWT claims for the attachment handler tests
// (InitiateUpload/CompleteUpload require claims.Subject for the uploader UUID).
func injectAuthClaimsMiddleware(sub string) func(http.Handler) http.Handler {
	claims := &domainauth.Claims{
		RegisteredClaims: jwt.RegisteredClaims{Subject: sub},
		Kind:             "access",
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx := context.WithValue(r.Context(), httpmw.ClaimsContextKey(), claims)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

func newAttachmentRouterWithAuth() chi.Router {
	h := handler.NewAttachmentHandler(&fakeAttachmentSvc{}, nil, newFakeActivitySvc())
	r := chi.NewRouter()
	r.Use(injectAuthClaimsMiddleware(uuid.New().String()))
	r.Route("/projects/{projectId}/tasks/{taskId}/attachments", func(r chi.Router) {
		r.Post("/initiate-upload", h.InitiateUpload)
		r.Post("/complete-upload", h.CompleteUpload)
	})
	return r
}

func newAttachmentContentRouter(svc *fakeAttachmentSvc) chi.Router {
	h := handler.NewAttachmentHandler(svc, nil, newFakeActivitySvc())
	r := chi.NewRouter()
	r.Use(injectAuthClaimsMiddleware(uuid.New().String()))
	r.Route("/projects/{projectId}/tasks/{taskId}/attachments", func(r chi.Router) {
		r.Get("/{attachmentId}/content", h.GetAttachmentContent)
	})
	return r
}

func doAttachRequest(t *testing.T, r chi.Router, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf *bytes.Buffer
	if body != nil {
		b, _ := json.Marshal(body)
		buf = bytes.NewBuffer(b)
	} else {
		buf = bytes.NewBuffer(nil)
	}
	req := httptest.NewRequestWithContext(context.Background(), method, path, buf)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

// ---------------------------------------------------------------------------
// Tests
// ---------------------------------------------------------------------------

func TestInitiateUpload_MissingFileName_Returns400(t *testing.T) {
	r := newAttachmentRouterWithAuth()
	projectID := uuid.New()
	taskID := uuid.New()
	path := "/projects/" + projectID.String() + "/tasks/" + taskID.String() + "/attachments/initiate-upload"

	w := doAttachRequest(t, r, http.MethodPost, path,
		map[string]any{"content_type": "image/png", "file_size": 1024})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for missing file_name, got %d: %s", w.Code, w.Body.String())
	}
}

func TestInitiateUpload_MissingContentType_Returns400(t *testing.T) {
	r := newAttachmentRouterWithAuth()
	projectID := uuid.New()
	taskID := uuid.New()
	path := "/projects/" + projectID.String() + "/tasks/" + taskID.String() + "/attachments/initiate-upload"

	w := doAttachRequest(t, r, http.MethodPost, path,
		map[string]any{"file_name": "photo.png", "content_type": "", "file_size": 1024})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for missing content_type, got %d: %s", w.Code, w.Body.String())
	}
}

func TestInitiateUpload_ZeroFileSize_Returns400(t *testing.T) {
	r := newAttachmentRouterWithAuth()
	projectID := uuid.New()
	taskID := uuid.New()
	path := "/projects/" + projectID.String() + "/tasks/" + taskID.String() + "/attachments/initiate-upload"

	w := doAttachRequest(t, r, http.MethodPost, path,
		map[string]any{"file_name": "photo.png", "content_type": "image/png", "file_size": 0})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for zero file_size, got %d: %s", w.Code, w.Body.String())
	}
}

func TestCompleteUpload_MissingFileID_Returns400(t *testing.T) {
	r := newAttachmentRouterWithAuth()
	projectID := uuid.New()
	taskID := uuid.New()
	path := "/projects/" + projectID.String() + "/tasks/" + taskID.String() + "/attachments/complete-upload"

	// file_id absent → decodes to uuid.Nil → returns 400
	w := doAttachRequest(t, r, http.MethodPost, path, map[string]any{})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for missing file_id, got %d: %s", w.Code, w.Body.String())
	}
}

func TestGetAttachmentContent_ReturnsRawBytesWithContentType(t *testing.T) {
	svc := &fakeAttachmentSvc{contentData: []byte("hello world"), contentType: "text/plain"}
	r := newAttachmentContentRouter(svc)
	projectID := uuid.New()
	taskID := uuid.New()
	attachmentID := uuid.New()
	path := "/projects/" + projectID.String() + "/tasks/" + taskID.String() +
		"/attachments/" + attachmentID.String() + "/content"

	w := doAttachRequest(t, r, http.MethodGet, path, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if got := w.Header().Get("Content-Type"); got != "text/plain" {
		t.Fatalf("expected Content-Type text/plain, got %q", got)
	}
	if got := w.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("expected X-Content-Type-Options nosniff, got %q", got)
	}
	if got := w.Header().Get("Content-Disposition"); got != "attachment" {
		t.Fatalf("expected Content-Disposition attachment, got %q", got)
	}
	if got := w.Body.String(); got != "hello world" {
		t.Fatalf("expected body %q, got %q", "hello world", got)
	}
}

func TestGetAttachmentContent_TooLarge_Returns413(t *testing.T) {
	svc := &fakeAttachmentSvc{contentErr: attachmentdom.ErrAttachmentContentTooLarge}
	r := newAttachmentContentRouter(svc)
	projectID := uuid.New()
	taskID := uuid.New()
	attachmentID := uuid.New()
	path := "/projects/" + projectID.String() + "/tasks/" + taskID.String() +
		"/attachments/" + attachmentID.String() + "/content"

	w := doAttachRequest(t, r, http.MethodGet, path, nil)
	if w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413, got %d: %s", w.Code, w.Body.String())
	}
}

// ---------------------------------------------------------------------------
// Activity log
// ---------------------------------------------------------------------------

func TestAttachmentHandler_RecordsActivity(t *testing.T) {
	projectID, taskID, actorID := uuid.New(), uuid.New(), uuid.New()
	attached := &attachmentdom.TaskAttachment{
		ID: uuid.New(), TaskID: taskID,
		File: &attachmentdom.File{FileName: "screenshot.png", FileSize: 102400},
	}
	base := "/projects/" + projectID.String() + "/tasks/" + taskID.String() + "/attachments"
	complete := func(t *testing.T, r chi.Router) *httptest.ResponseRecorder {
		return doAttachRequest(t, r, http.MethodPost, base+"/complete-upload", map[string]any{"file_id": uuid.New()})
	}
	remove := func(t *testing.T, r chi.Router) *httptest.ResponseRecorder {
		return doAttachRequest(t, r, http.MethodDelete, base+"/"+attached.ID.String(), nil)
	}

	for _, tc := range []struct {
		name   string
		svc    *fakeAttachmentSvc
		do     func(*testing.T, chi.Router) *httptest.ResponseRecorder
		status int
		want   taskdom.ActivityType // empty when nothing may be recorded
	}{
		{"upload", &fakeAttachmentSvc{attachment: attached}, complete, http.StatusCreated, taskdom.ActivityTypeAttachmentAdded},
		{"delete", &fakeAttachmentSvc{attachment: attached}, remove, http.StatusNoContent, taskdom.ActivityTypeAttachmentRemoved},
		{"failed upload", &fakeAttachmentSvc{completeErr: attachmentdom.ErrUploadNotPending}, complete, http.StatusConflict, ""},
		{"delete of an unknown attachment", &fakeAttachmentSvc{}, remove, http.StatusNotFound, ""},
		{"delete lost to another request", &fakeAttachmentSvc{attachment: attached, deleteErr: attachmentdom.ErrAttachmentNotFound}, remove, http.StatusNotFound, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			log := newFakeActivitySvc()
			h := handler.NewAttachmentHandler(tc.svc, nil, log)
			r := chi.NewRouter()
			r.Use(injectAuthClaimsMiddleware(actorID.String()))
			r.Route("/projects/{projectId}/tasks/{taskId}/attachments", func(r chi.Router) {
				r.Post("/complete-upload", h.CompleteUpload)
				r.Delete("/{attachmentId}", h.DeleteTaskAttachment)
			})

			if w := tc.do(t, r); w.Code != tc.status {
				t.Fatalf("expected %d, got %d: %s", tc.status, w.Code, w.Body.String())
			}
			got, _, _ := log.ListActivities(context.Background(), projectID, taskID, nil, 10)
			if tc.want == "" {
				if len(got) != 0 {
					t.Fatalf("a failed request must not be recorded, got %s", got[0].ActivityType)
				}
				return
			}
			if len(got) != 1 || got[0].ActivityType != tc.want {
				t.Fatalf("expected one %s activity, got %+v", tc.want, got)
			}
			if got[0].ActorID == nil || *got[0].ActorID != actorID {
				t.Errorf("expected actor %s, got %v", actorID, got[0].ActorID)
			}
			// The content documented in docs/api/task-activity.md.
			var content struct {
				FileName string `json:"file_name"`
				FileSize int64  `json:"file_size"`
			}
			if err := json.Unmarshal(got[0].Content, &content); err != nil {
				t.Fatalf("decode content: %v", err)
			}
			if content.FileName != "screenshot.png" || content.FileSize != 102400 {
				t.Errorf("unexpected content %s", got[0].Content)
			}
		})
	}
}
