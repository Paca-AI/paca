package annotationsvc

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"reflect"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	annotationdom "github.com/Paca-AI/api/internal/domain/annotation"
	attachmentdom "github.com/Paca-AI/api/internal/domain/attachment"
	taskdom "github.com/Paca-AI/api/internal/domain/task"
	"github.com/Paca-AI/api/internal/events"
	"github.com/Paca-AI/api/internal/platform/messaging"
)

// ---------------------------------------------------------------------------
// verifyAnnotationScreenshotFile
// ---------------------------------------------------------------------------

func TestVerifyAnnotationScreenshotFile(t *testing.T) {
	uploader := uuid.New()
	other := uuid.New()

	cases := []struct {
		name    string
		file    *attachmentdom.File
		wantErr bool
	}{
		{
			name:    "correct prefix and matching uploader passes",
			file:    &attachmentdom.File{StorageKey: "annotations/" + uuid.New().String() + "/screenshot.png", UploadedBy: &uploader},
			wantErr: false,
		},
		{
			name:    "wrong domain prefix is rejected (task attachment)",
			file:    &attachmentdom.File{StorageKey: "tasks/" + uuid.New().String() + "/file.png", UploadedBy: &uploader},
			wantErr: true,
		},
		{
			name:    "wrong domain prefix is rejected (doc file)",
			file:    &attachmentdom.File{StorageKey: "docs/" + uuid.New().String() + "/file.png", UploadedBy: &uploader},
			wantErr: true,
		},
		{
			name:    "wrong domain prefix is rejected (avatar)",
			file:    &attachmentdom.File{StorageKey: "avatars/user/" + uuid.New().String() + "/full.png", UploadedBy: &uploader},
			wantErr: true,
		},
		{
			name:    "correct prefix but a different uploader is rejected",
			file:    &attachmentdom.File{StorageKey: "annotations/" + uuid.New().String() + "/screenshot.png", UploadedBy: &other},
			wantErr: true,
		},
		{
			name:    "correct prefix but no uploader recorded is rejected",
			file:    &attachmentdom.File{StorageKey: "annotations/" + uuid.New().String() + "/screenshot.png", UploadedBy: nil},
			wantErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := verifyAnnotationScreenshotFile(tc.file, uploader)
			if tc.wantErr && !errors.Is(err, annotationdom.ErrAnnotationScreenshotMismatch) {
				t.Fatalf("expected ErrAnnotationScreenshotMismatch, got %v", err)
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("expected nil error, got %v", err)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// fakes — only the methods CompleteScreenshotUpload/GetScreenshotURL
// actually call are meaningfully implemented; the rest are unused stubs
// satisfying the interfaces.
// ---------------------------------------------------------------------------

type fakeAnnotationRepo struct {
	annotations map[uuid.UUID]*annotationdom.PageAnnotation
	// claimTaskCreationOverride, when set, replaces the default
	// map-based ClaimTaskCreation behavior — used to simulate a claim
	// already held by another (or a very recent) call.
	claimTaskCreationOverride func() (bool, error)
	// setTaskIDFailures counts down on each SetTaskID call, failing while
	// > 0 — used to simulate transient failures that setTaskIDWithRetry
	// should recover from.
	setTaskIDFailures int
	setTaskIDCalls    int
}

func (r *fakeAnnotationRepo) ListForPage(context.Context, uuid.UUID, string) ([]*annotationdom.PageAnnotation, error) {
	return nil, nil
}
func (r *fakeAnnotationRepo) ListForPortForward(context.Context, uuid.UUID) ([]*annotationdom.PageAnnotation, error) {
	return nil, nil
}
func (r *fakeAnnotationRepo) FindVisibleInProject(_ context.Context, projectID, annotationID uuid.UUID) (*annotationdom.PageAnnotation, error) {
	a, ok := r.annotations[annotationID]
	if !ok || a.ProjectID != projectID {
		return nil, annotationdom.ErrAnnotationNotFound
	}
	return a, nil
}
func (r *fakeAnnotationRepo) SearchInProject(context.Context, uuid.UUID, annotationdom.SearchFilter) ([]*annotationdom.PageAnnotation, bool, error) {
	return nil, false, nil
}
func (r *fakeAnnotationRepo) Create(context.Context, *annotationdom.PageAnnotation) error {
	return nil
}
func (r *fakeAnnotationRepo) SetScreenshotFileID(_ context.Context, id, fileID uuid.UUID) error {
	if a, ok := r.annotations[id]; ok {
		a.ScreenshotFileID = &fileID
	}
	return nil
}
func (r *fakeAnnotationRepo) SetStatus(context.Context, uuid.UUID, string, *uuid.UUID, *time.Time) error {
	return nil
}
func (r *fakeAnnotationRepo) SetTaskID(_ context.Context, id, taskID uuid.UUID) error {
	r.setTaskIDCalls++
	if r.setTaskIDFailures > 0 {
		r.setTaskIDFailures--
		return errors.New("transient failure")
	}
	if a, ok := r.annotations[id]; ok {
		a.TaskID = &taskID
	}
	return nil
}
func (r *fakeAnnotationRepo) ClaimTaskCreation(_ context.Context, id uuid.UUID) (bool, error) {
	if r.claimTaskCreationOverride != nil {
		return r.claimTaskCreationOverride()
	}
	a, ok := r.annotations[id]
	if !ok || a.TaskID != nil {
		return false, nil
	}
	return true, nil
}
func (r *fakeAnnotationRepo) AddComment(context.Context, *annotationdom.AnnotationComment) error {
	return nil
}
func (r *fakeAnnotationRepo) CreatePendingScreenshotFile(context.Context, uuid.UUID, uuid.UUID, string, string, string, string, int64) error {
	return nil
}
func (r *fakeAnnotationRepo) MarkScreenshotFileUploaded(context.Context, uuid.UUID) error {
	return nil
}
func (r *fakeAnnotationRepo) ResolvePortForward(context.Context, uuid.UUID, int) (*annotationdom.PortForwardMatch, error) {
	return nil, annotationdom.ErrPortForwardNotFound
}

var _ annotationdom.Repository = (*fakeAnnotationRepo)(nil)

type fakeFileFinder struct {
	files map[uuid.UUID]*attachmentdom.File
}

func (f *fakeFileFinder) FindFileByID(_ context.Context, id uuid.UUID) (*attachmentdom.File, error) {
	file, ok := f.files[id]
	if !ok {
		return nil, errors.New("file not found")
	}
	return file, nil
}

var _ FileFinder = (*fakeFileFinder)(nil)

// ---------------------------------------------------------------------------
// CompleteScreenshotUpload / GetScreenshotURL
// ---------------------------------------------------------------------------

func TestCompleteScreenshotUpload_ForeignFile_Rejected(t *testing.T) {
	projectID := uuid.New()
	annotationID := uuid.New()
	victim := uuid.New()
	attacker := uuid.New()

	// A file the victim uploaded through their own InitiateScreenshotUpload
	// call, in some other project/annotation the attacker has no access to.
	foreignFileID := uuid.New()
	repo := &fakeAnnotationRepo{annotations: map[uuid.UUID]*annotationdom.PageAnnotation{
		annotationID: {ID: annotationID, ProjectID: projectID, CreatedBy: attacker},
	}}
	files := &fakeFileFinder{files: map[uuid.UUID]*attachmentdom.File{
		foreignFileID: {ID: foreignFileID, StorageKey: "annotations/" + foreignFileID.String() + "/shot.png", UploadedBy: &victim},
	}}
	svc := New(repo, nil, nil, nil, files, nil, "test-bucket")

	// The attacker knows foreignFileID (e.g. leaked, or from another
	// annotation they can see) and tries to attach it to their own
	// annotation by completing "their own" upload with it.
	_, err := svc.CompleteScreenshotUpload(context.Background(), projectID, uuid.Nil, uuid.Nil, annotationID, foreignFileID, attacker)
	if !errors.Is(err, annotationdom.ErrAnnotationScreenshotMismatch) {
		t.Fatalf("expected ErrAnnotationScreenshotMismatch, got %v", err)
	}
	if repo.annotations[annotationID].ScreenshotFileID != nil {
		t.Error("a rejected foreign file must never be attached to the annotation")
	}
}

func TestCompleteScreenshotUpload_OwnFile_Succeeds(t *testing.T) {
	projectID := uuid.New()
	annotationID := uuid.New()
	uploader := uuid.New()

	fileID := uuid.New()
	repo := &fakeAnnotationRepo{annotations: map[uuid.UUID]*annotationdom.PageAnnotation{
		annotationID: {ID: annotationID, ProjectID: projectID, CreatedBy: uploader},
	}}
	files := &fakeFileFinder{files: map[uuid.UUID]*attachmentdom.File{
		fileID: {ID: fileID, StorageKey: "annotations/" + fileID.String() + "/shot.png", UploadedBy: &uploader},
	}}
	svc := New(repo, nil, nil, nil, files, nil, "test-bucket")

	if _, err := svc.CompleteScreenshotUpload(context.Background(), projectID, uuid.Nil, uuid.Nil, annotationID, fileID, uploader); err != nil {
		t.Fatalf("expected the uploader's own screenshot to be accepted, got %v", err)
	}
	if repo.annotations[annotationID].ScreenshotFileID == nil || *repo.annotations[annotationID].ScreenshotFileID != fileID {
		t.Error("expected the annotation's screenshot_file_id to be set")
	}
}

// fakeStoreNoGet fails any attempt to actually presign, so
// GetScreenshotURL_LegitimateScreenshot_Succeeds only proves the ownership
// check passed, not that presigning itself works — mirrors
// attachmentsvc's own doc_service_test.go convention of using an
// unimplemented store stub for the same reason.
type fakeStoreNoGet struct{}

func (fakeStoreNoGet) PresignPutObject(context.Context, string, string, string, time.Duration) (string, error) {
	return "", errors.New("not implemented")
}
func (fakeStoreNoGet) PresignGetObject(context.Context, string, string, time.Duration, string) (string, error) {
	return "https://example.com/presigned", nil
}

var _ ObjectStore = fakeStoreNoGet{}

func TestGetScreenshotURL_WrongDomainPrefix_Rejected(t *testing.T) {
	// Simulates a screenshot_file_id that ended up pointing at a file from
	// a completely different domain (a task attachment, doc, or avatar —
	// e.g. a future bug elsewhere, or data from before this check existed)
	// — GetScreenshotURL must not hand out a presigned URL for it, even
	// though Create/CompleteScreenshotUpload already guard the write side.
	projectID := uuid.New()
	annotationID := uuid.New()
	creator := uuid.New()

	fileID := uuid.New()
	repo := &fakeAnnotationRepo{annotations: map[uuid.UUID]*annotationdom.PageAnnotation{
		annotationID: {ID: annotationID, ProjectID: projectID, CreatedBy: creator, ScreenshotFileID: &fileID},
	}}
	files := &fakeFileFinder{files: map[uuid.UUID]*attachmentdom.File{
		fileID: {ID: fileID, StorageKey: "tasks/" + fileID.String() + "/file.png", UploadedBy: &creator},
	}}
	svc := New(repo, nil, nil, nil, files, fakeStoreNoGet{}, "test-bucket")

	_, err := svc.GetScreenshotURL(context.Background(), projectID, uuid.Nil, uuid.Nil, annotationID)
	if !errors.Is(err, annotationdom.ErrAnnotationScreenshotMismatch) {
		t.Fatalf("expected ErrAnnotationScreenshotMismatch, got %v", err)
	}
}

func TestGetScreenshotURL_LegitimateScreenshot_Succeeds(t *testing.T) {
	projectID := uuid.New()
	annotationID := uuid.New()
	creator := uuid.New()

	fileID := uuid.New()
	repo := &fakeAnnotationRepo{annotations: map[uuid.UUID]*annotationdom.PageAnnotation{
		annotationID: {ID: annotationID, ProjectID: projectID, CreatedBy: creator, ScreenshotFileID: &fileID},
	}}
	files := &fakeFileFinder{files: map[uuid.UUID]*attachmentdom.File{
		fileID: {ID: fileID, StorageKey: "annotations/" + fileID.String() + "/shot.png", UploadedBy: &creator},
	}}
	svc := New(repo, nil, nil, nil, files, fakeStoreNoGet{}, "test-bucket")

	url, err := svc.GetScreenshotURL(context.Background(), projectID, uuid.Nil, uuid.Nil, annotationID)
	if err != nil {
		t.Fatalf("expected a legitimate screenshot to presign successfully, got %v", err)
	}
	if url == "" {
		t.Error("expected a non-empty presigned URL")
	}
}

func TestGetScreenshotURL_UploaderDifferentFromCreator_StillSucceeds(t *testing.T) {
	// annotations.write lets any project member complete a screenshot
	// upload onto any annotation, not just their own (see router.go's
	// "Resolve is a separate permission tier" reasoning for the analogous
	// case) — a screenshot legitimately attached by someone other than the
	// annotation's own creator must still be viewable by the whole project,
	// not just rejected because the uploader and creator differ.
	projectID := uuid.New()
	annotationID := uuid.New()
	creator := uuid.New()
	teammateWhoAttachedIt := uuid.New()

	fileID := uuid.New()
	repo := &fakeAnnotationRepo{annotations: map[uuid.UUID]*annotationdom.PageAnnotation{
		annotationID: {ID: annotationID, ProjectID: projectID, CreatedBy: creator, ScreenshotFileID: &fileID},
	}}
	files := &fakeFileFinder{files: map[uuid.UUID]*attachmentdom.File{
		fileID: {ID: fileID, StorageKey: "annotations/" + fileID.String() + "/shot.png", UploadedBy: &teammateWhoAttachedIt},
	}}
	svc := New(repo, nil, nil, nil, files, fakeStoreNoGet{}, "test-bucket")

	if _, err := svc.GetScreenshotURL(context.Background(), projectID, uuid.Nil, uuid.Nil, annotationID); err != nil {
		t.Fatalf("expected a screenshot attached by a teammate (not the annotation's creator) to still be viewable, got %v", err)
	}
}

// ---------------------------------------------------------------------------
// CreateTaskFromAnnotation
// ---------------------------------------------------------------------------

type fakeTaskCreator struct {
	calls int
}

func (c *fakeTaskCreator) CreateTask(_ context.Context, in taskdom.CreateTaskInput) (*taskdom.Task, error) {
	c.calls++
	return &taskdom.Task{ID: uuid.New(), ProjectID: in.ProjectID, Title: in.Title}, nil
}

var _ TaskCreator = (*fakeTaskCreator)(nil)

func TestCreateTaskFromAnnotation_AlreadyHasTask_Rejected(t *testing.T) {
	projectID := uuid.New()
	annotationID := uuid.New()
	existingTaskID := uuid.New()
	repo := &fakeAnnotationRepo{annotations: map[uuid.UUID]*annotationdom.PageAnnotation{
		annotationID: {ID: annotationID, ProjectID: projectID, Body: "fix this", TaskID: &existingTaskID},
	}}
	tasks := &fakeTaskCreator{}
	svc := New(repo, nil, tasks, nil, nil, nil, "test-bucket")

	_, err := svc.CreateTaskFromAnnotation(context.Background(), projectID, uuid.Nil, uuid.Nil, annotationID, annotationdom.CreateTaskFromAnnotationInput{ReporterID: uuid.New()})
	if !errors.Is(err, annotationdom.ErrAnnotationAlreadyHasTask) {
		t.Fatalf("expected ErrAnnotationAlreadyHasTask, got %v", err)
	}
	if tasks.calls != 0 {
		t.Errorf("expected no task to be created, got %d calls", tasks.calls)
	}
}

// TestCreateTaskFromAnnotation_ClaimConflict_Rejected is the regression
// test for the duplicate-task bug: if another call (e.g. a client retry
// that's still in flight, or one that already succeeded but hasn't been
// observed yet) holds the ClaimTaskCreation claim, this call must bail out
// with ErrAnnotationTaskCreationInProgress instead of creating a second
// task.
func TestCreateTaskFromAnnotation_ClaimConflict_Rejected(t *testing.T) {
	projectID := uuid.New()
	annotationID := uuid.New()
	repo := &fakeAnnotationRepo{
		annotations: map[uuid.UUID]*annotationdom.PageAnnotation{
			annotationID: {ID: annotationID, ProjectID: projectID, Body: "fix this"},
		},
		claimTaskCreationOverride: func() (bool, error) { return false, nil },
	}
	tasks := &fakeTaskCreator{}
	svc := New(repo, nil, tasks, nil, nil, nil, "test-bucket")

	_, err := svc.CreateTaskFromAnnotation(context.Background(), projectID, uuid.Nil, uuid.Nil, annotationID, annotationdom.CreateTaskFromAnnotationInput{ReporterID: uuid.New()})
	if !errors.Is(err, annotationdom.ErrAnnotationTaskCreationInProgress) {
		t.Fatalf("expected ErrAnnotationTaskCreationInProgress, got %v", err)
	}
	if tasks.calls != 0 {
		t.Errorf("expected no task to be created while another attempt holds the claim, got %d calls", tasks.calls)
	}
}

func TestCreateTaskFromAnnotation_Succeeds(t *testing.T) {
	projectID := uuid.New()
	annotationID := uuid.New()
	repo := &fakeAnnotationRepo{annotations: map[uuid.UUID]*annotationdom.PageAnnotation{
		annotationID: {ID: annotationID, ProjectID: projectID, Body: "fix this"},
	}}
	tasks := &fakeTaskCreator{}
	svc := New(repo, nil, tasks, nil, nil, nil, "test-bucket")

	a, err := svc.CreateTaskFromAnnotation(context.Background(), projectID, uuid.Nil, uuid.Nil, annotationID, annotationdom.CreateTaskFromAnnotationInput{ReporterID: uuid.New()})
	if err != nil {
		t.Fatalf("expected success, got %v", err)
	}
	if tasks.calls != 1 {
		t.Errorf("expected exactly one task to be created, got %d calls", tasks.calls)
	}
	if a.TaskID == nil {
		t.Error("expected the returned annotation to have TaskID set")
	}
}

// TestCreateTaskFromAnnotation_TransientSetTaskIDFailure_RecoversWithoutDuplicateTask
// covers the failure window the claim was added to close: SetTaskID
// failing transiently after the task was already created must not result
// in a second task, and setTaskIDWithRetry's in-process retry should
// recover without the caller needing to retry the whole request.
func TestCreateTaskFromAnnotation_TransientSetTaskIDFailure_RecoversWithoutDuplicateTask(t *testing.T) {
	projectID := uuid.New()
	annotationID := uuid.New()
	repo := &fakeAnnotationRepo{
		annotations: map[uuid.UUID]*annotationdom.PageAnnotation{
			annotationID: {ID: annotationID, ProjectID: projectID, Body: "fix this"},
		},
		setTaskIDFailures: setTaskIDCreationLinkRetries - 1, // fails until the last allowed attempt
	}
	tasks := &fakeTaskCreator{}
	svc := New(repo, nil, tasks, nil, nil, nil, "test-bucket")

	a, err := svc.CreateTaskFromAnnotation(context.Background(), projectID, uuid.Nil, uuid.Nil, annotationID, annotationdom.CreateTaskFromAnnotationInput{ReporterID: uuid.New()})
	if err != nil {
		t.Fatalf("expected the retry to recover, got %v", err)
	}
	if tasks.calls != 1 {
		t.Errorf("expected exactly one task to be created despite the SetTaskID retries, got %d calls", tasks.calls)
	}
	if a.TaskID == nil {
		t.Error("expected TaskID to end up set once the retry succeeds")
	}
	if repo.setTaskIDCalls != setTaskIDCreationLinkRetries {
		t.Errorf("expected %d SetTaskID attempts, got %d", setTaskIDCreationLinkRetries, repo.setTaskIDCalls)
	}
}

type fakeMover struct {
	moved  map[uuid.UUID]uuid.UUID // file -> task
	err    error
	onMove func()
}

func (m *fakeMover) MoveFileToTaskFolder(_ context.Context, taskID, fileID uuid.UUID) error {
	if m.onMove != nil {
		m.onMove()
	}
	m.moved[fileID] = taskID
	return m.err
}

// The task made from an annotation gets its screenshot, and is still made when
// the screenshot cannot be moved.
func TestCreateTaskFromAnnotation_MovesTheScreenshot(t *testing.T) {
	for name, moveErr := range map[string]error{"moved": nil, "move fails": errors.New("no")} {
		t.Run(name, func(t *testing.T) {
			projectID, annotationID, fileID := uuid.New(), uuid.New(), uuid.New()
			repo := &fakeAnnotationRepo{annotations: map[uuid.UUID]*annotationdom.PageAnnotation{
				annotationID: {ID: annotationID, ProjectID: projectID, Body: "fix this", ScreenshotFileID: &fileID},
			}}
			mover := &fakeMover{moved: map[uuid.UUID]uuid.UUID{}, err: moveErr}
			svc := New(repo, nil, &fakeTaskCreator{}, mover, nil, nil, "test-bucket")

			a, err := svc.CreateTaskFromAnnotation(context.Background(), projectID, uuid.Nil, uuid.Nil, annotationID, annotationdom.CreateTaskFromAnnotationInput{ReporterID: uuid.New()})
			if err != nil {
				t.Fatal(err)
			}
			if a.TaskID == nil || mover.moved[fileID] != *a.TaskID {
				t.Fatalf("moved = %v, want the screenshot %s to task %v", mover.moved, fileID, a.TaskID)
			}
		})
	}
}

type fakeTaskActivity struct{ entries []taskdom.RecordActivityInput }

func (r *fakeTaskActivity) RecordActivity(_ context.Context, in taskdom.RecordActivityInput) error {
	r.entries = append(r.entries, in)
	return nil
}

// The log of a task made from an annotation says who made it and that the
// screenshot was attached. The recorder looks the actor up by account, so the
// reporter's project member id would leave both entries without an author.
func TestCreateTaskFromAnnotation_RecordsActivity(t *testing.T) {
	created, added := taskdom.ActivityTypeTaskCreated, taskdom.ActivityTypeAttachmentAdded
	for _, tc := range []struct {
		name       string
		screenshot bool
		moveErr    error
		want       []taskdom.ActivityType
	}{
		{"with a screenshot", true, nil, []taskdom.ActivityType{created, added}},
		{"screenshot could not be moved", true, errors.New("no"), []taskdom.ActivityType{created}},
		{"without a screenshot", false, nil, []taskdom.ActivityType{created}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			projectID, annotationID, fileID := uuid.New(), uuid.New(), uuid.New()
			account, member := uuid.New(), uuid.New()
			ann := &annotationdom.PageAnnotation{ID: annotationID, ProjectID: projectID, Body: "fix this"}
			if tc.screenshot {
				ann.ScreenshotFileID = &fileID
			}
			repo := &fakeAnnotationRepo{annotations: map[uuid.UUID]*annotationdom.PageAnnotation{annotationID: ann}}
			files := &fakeFileFinder{files: map[uuid.UUID]*attachmentdom.File{fileID: {ID: fileID, FileName: "shot.png", FileSize: 512}}}
			log := &fakeTaskActivity{}
			svc := New(repo, nil, &fakeTaskCreator{}, &fakeMover{moved: map[uuid.UUID]uuid.UUID{}, err: tc.moveErr}, files, nil, "test-bucket").
				WithActivityRecorder(log)

			a, err := svc.CreateTaskFromAnnotation(context.Background(), projectID, uuid.Nil, uuid.Nil, annotationID,
				annotationdom.CreateTaskFromAnnotationInput{ReporterID: member, ActorID: account})
			if err != nil {
				t.Fatal(err)
			}
			if len(log.entries) != len(tc.want) {
				t.Fatalf("recorded %+v, want %v", log.entries, tc.want)
			}
			for i, e := range log.entries {
				if e.ActivityType != tc.want[i] || e.TaskID != *a.TaskID || e.ProjectID != projectID || e.Origin != taskdom.OriginAnnotation {
					t.Errorf("entry %d = %+v, want %s on task %s", i, e, tc.want[i], a.TaskID)
				}
				if e.ActorID == nil || *e.ActorID != account {
					t.Errorf("entry %d: actor = %v, want the account %s", i, e.ActorID, account)
				}
			}
			if len(tc.want) == 2 {
				if got := string(log.entries[1].Content); got != `{"file_name":"shot.png","file_size":512}` {
					t.Errorf("content = %s", got)
				}
			}
		})
	}
}

// fakeUserSetFields notes what was recorded, and how many activity entries
// there were at that moment.
type fakeUserSetFields struct {
	log   *fakeTaskActivity
	calls []userSetCall
}

type userSetCall struct {
	taskID        uuid.UUID
	keys          []string
	entriesBefore int
}

func (f *fakeUserSetFields) RecordUserSetFields(_ context.Context, taskID uuid.UUID, keys []string) error {
	f.calls = append(f.calls, userSetCall{taskID, keys, len(f.log.entries)})
	return errors.New("the task is there, so this must not fail the request")
}

// newTaskFixture is an annotation with a screenshot and a service that
// announces the task made from it on an in-memory Redis.
type newTaskFixture struct {
	projectID, annotationID uuid.UUID
	client                  *redis.Client
	repo                    *fakeAnnotationRepo
	mover                   *fakeMover
	log                     *fakeTaskActivity
	fields                  *fakeUserSetFields
	svc                     *Service
}

func newNewTaskFixture(t *testing.T) *newTaskFixture {
	t.Helper()
	client := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
	t.Cleanup(func() { _ = client.Close() })
	f := &newTaskFixture{projectID: uuid.New(), annotationID: uuid.New(), client: client, log: &fakeTaskActivity{}}
	fileID := uuid.New()
	f.repo = &fakeAnnotationRepo{annotations: map[uuid.UUID]*annotationdom.PageAnnotation{
		f.annotationID: {ID: f.annotationID, ProjectID: f.projectID, Body: "fix this", ScreenshotFileID: &fileID},
	}}
	f.mover = &fakeMover{moved: map[uuid.UUID]uuid.UUID{}}
	f.fields = &fakeUserSetFields{log: f.log}
	files := &fakeFileFinder{files: map[uuid.UUID]*attachmentdom.File{fileID: {ID: fileID, FileName: "shot.png"}}}
	f.svc = New(f.repo, nil, &fakeTaskCreator{}, f.mover, files, nil, "test-bucket").
		WithActivityRecorder(f.log).
		WithTaskAnnouncements(messaging.NewPublisher(client, slog.New(slog.NewTextHandler(io.Discard, nil))), f.fields, func(task *taskdom.Task) any { return "snapshot of " + task.ID.String() })
	return f
}

func (f *newTaskFixture) createTask(in annotationdom.CreateTaskFromAnnotationInput) (*annotationdom.PageAnnotation, error) {
	return f.createTaskCtx(context.Background(), in)
}

func (f *newTaskFixture) createTaskCtx(ctx context.Context, in annotationdom.CreateTaskFromAnnotationInput) (*annotationdom.PageAnnotation, error) {
	return f.svc.CreateTaskFromAnnotation(ctx, f.projectID, uuid.Nil, uuid.Nil, f.annotationID, in)
}

// assignments are the payloads on the stream that notifies assignees and
// starts agents, oldest first.
func (f *newTaskFixture) assignments(t *testing.T) []map[string]string {
	t.Helper()
	entries, err := f.client.XRange(context.Background(), events.StreamTaskAssignments, "-", "+").Result()
	if err != nil {
		t.Fatal(err)
	}
	out := []map[string]string{}
	for _, e := range entries {
		if e.Values["type"] != "task.assigned" {
			t.Errorf("event type = %v", e.Values["type"])
		}
		var payload map[string]string
		if err := json.Unmarshal([]byte(e.Values["payload"].(string)), &payload); err != nil {
			t.Fatal(err)
		}
		out = append(out, payload)
	}
	return out
}

// Everyone the new task is assigned to is announced, as when the task is made
// on the board: that is what notifies a person and starts an agent.
func TestCreateTaskFromAnnotation_AnnouncesEachAssignee(t *testing.T) {
	f := newNewTaskFixture(t)
	account, person, agent := uuid.New(), uuid.New(), uuid.New()
	a, err := f.createTask(annotationdom.CreateTaskFromAnnotationInput{
		ReporterID: uuid.New(), ActorID: account, AssigneeIDs: []uuid.UUID{person, agent},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []map[string]string{}
	for _, member := range []uuid.UUID{person, agent} {
		want = append(want, map[string]string{
			"task_id": a.TaskID.String(), "project_id": f.projectID.String(),
			"new_assignee_member_id": member.String(), "actor_id": account.String(),
		})
	}
	if got := f.assignments(t); !reflect.DeepEqual(got, want) {
		t.Errorf("announced %v, want %v", got, want)
	}
}

func TestCreateTaskFromAnnotation_NoAssigneeAnnouncesNothing(t *testing.T) {
	f := newNewTaskFixture(t)
	if _, err := f.createTask(annotationdom.CreateTaskFromAnnotationInput{ReporterID: uuid.New(), ActorID: uuid.New()}); err != nil {
		t.Fatal(err)
	}
	if got := f.assignments(t); len(got) != 0 {
		t.Errorf("announced %v, want nothing", got)
	}
}

// An agent reads the task as soon as it is announced, so its screenshot has to
// be on the task by then.
func TestCreateTaskFromAnnotation_AnnouncesAfterTheScreenshot(t *testing.T) {
	f := newNewTaskFixture(t)
	f.mover.onMove = func() {
		if got := f.assignments(t); len(got) != 0 {
			t.Errorf("announced %v before the screenshot was on the task", got)
		}
	}
	in := annotationdom.CreateTaskFromAnnotationInput{ReporterID: uuid.New(), ActorID: uuid.New(), AssigneeIDs: []uuid.UUID{uuid.New()}}
	if _, err := f.createTask(in); err != nil {
		t.Fatal(err)
	}
	if len(f.mover.moved) != 1 || len(f.assignments(t)) != 1 {
		t.Errorf("moved %v, announced %v", f.mover.moved, f.assignments(t))
	}
}

// Without the link the call fails, and a second try makes another task. Its
// assignee hears of that one only, so an agent does not do the work twice.
func TestCreateTaskFromAnnotation_AnnouncesNothingWhenTheLinkFails(t *testing.T) {
	f := newNewTaskFixture(t)
	f.repo.setTaskIDFailures = setTaskIDCreationLinkRetries
	in := annotationdom.CreateTaskFromAnnotationInput{ReporterID: uuid.New(), ActorID: uuid.New(), AssigneeIDs: []uuid.UUID{uuid.New()}}
	if _, err := f.createTask(in); err == nil {
		t.Fatal("want the link's error")
	}
	if got := f.assignments(t); len(got) != 0 {
		t.Errorf("announced %v, want nothing", got)
	}
}

// From the moment the task exists the rest is done too, whether or not the
// caller still waits for it.
func TestCreateTaskFromAnnotation_FinishesWhenTheCallerHangsUp(t *testing.T) {
	f := newNewTaskFixture(t)
	ctx, hangUp := context.WithCancel(context.Background())
	f.mover.onMove = hangUp
	in := annotationdom.CreateTaskFromAnnotationInput{ReporterID: uuid.New(), ActorID: uuid.New(), AssigneeIDs: []uuid.UUID{uuid.New()}}
	if _, err := f.createTaskCtx(ctx, in); err != nil {
		t.Fatal(err)
	}
	if got := f.assignments(t); len(got) != 1 {
		t.Errorf("announced %v, want the assignee", got)
	}
}

// Autofill reads the fields a person chose when it hears that the task was
// created, so a chosen type is recorded before that.
func TestCreateTaskFromAnnotation_KeepsTheChosenTypeFromAutofill(t *testing.T) {
	typeID := uuid.New()
	for name, tc := range map[string]struct {
		chosen *uuid.UUID
		want   []string
	}{
		"chosen":     {&typeID, []string{"task_type_id"}},
		"not chosen": {nil, nil},
	} {
		t.Run(name, func(t *testing.T) {
			f := newNewTaskFixture(t)
			a, err := f.createTask(annotationdom.CreateTaskFromAnnotationInput{ReporterID: uuid.New(), ActorID: uuid.New(), TaskTypeID: tc.chosen})
			if err != nil {
				t.Fatal(err)
			}
			var want []userSetCall
			if tc.want != nil {
				want = []userSetCall{{*a.TaskID, tc.want, 0}}
			}
			if !reflect.DeepEqual(f.fields.calls, want) {
				t.Errorf("recorded %+v, want %+v", f.fields.calls, want)
			}
		})
	}
}

// Browsers patch the new task into their lists from the entry instead of
// loading every list again.
func TestCreateTaskFromAnnotation_SendsTheTaskToClients(t *testing.T) {
	f := newNewTaskFixture(t)
	a, err := f.createTask(annotationdom.CreateTaskFromAnnotationInput{ReporterID: uuid.New(), ActorID: uuid.New()})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := f.log.entries[0].Snapshot, any("snapshot of "+a.TaskID.String()); got != want {
		t.Errorf("snapshot = %v, want %v", got, want)
	}
}

func TestNestedAnnotationOperations_RejectWrongEnvironmentOrPortForward(t *testing.T) {
	projectID := uuid.New()
	envID := uuid.New()
	otherEnvID := uuid.New()
	pfID := uuid.New()
	otherPFID := uuid.New()
	annotationID := uuid.New()
	actorID := uuid.New()
	fileID := uuid.New()

	newFixture := func(withScreenshot bool) *Service {
		ann := &annotationdom.PageAnnotation{
			ID:            annotationID,
			ProjectID:     projectID,
			EnvironmentID: envID,
			PortForwardID: pfID,
			Body:          "button broken",
			CreatedBy:     actorID,
		}
		if withScreenshot {
			ann.ScreenshotFileID = &fileID
		}
		repo := &fakeAnnotationRepo{annotations: map[uuid.UUID]*annotationdom.PageAnnotation{
			annotationID: ann,
		}}
		files := &fakeFileFinder{files: map[uuid.UUID]*attachmentdom.File{
			fileID: {ID: fileID, StorageKey: "annotations/" + fileID.String() + "/shot.png", UploadedBy: &actorID},
		}}
		return New(repo, nil, &fakeTaskCreator{}, nil, files, fakeStoreNoGet{}, "test-bucket")
	}

	scopes := []struct {
		name      string
		env       uuid.UUID
		pf        uuid.UUID
		wantError bool
	}{
		{"wrong environment", otherEnvID, pfID, true},
		{"wrong port forward", envID, otherPFID, true},
		{"matching environment and port forward", envID, pfID, false},
	}

	for _, sc := range scopes {
		t.Run(sc.name, func(t *testing.T) {
			ctx := context.Background()
			check := func(op string, err error) {
				t.Helper()
				if sc.wantError {
					if !errors.Is(err, annotationdom.ErrAnnotationNotFound) {
						t.Fatalf("%s: expected ErrAnnotationNotFound, got %v", op, err)
					}
					return
				}
				if err != nil {
					t.Fatalf("%s: unexpected error: %v", op, err)
				}
			}

			svc := newFixture(true)
			_, err := svc.GetInPortForward(ctx, projectID, sc.env, sc.pf, annotationID)
			check("GetInPortForward", err)

			svc = newFixture(true)
			_, err = svc.Resolve(ctx, projectID, sc.env, sc.pf, annotationID, actorID)
			check("Resolve", err)

			svc = newFixture(true)
			_, err = svc.Reopen(ctx, projectID, sc.env, sc.pf, annotationID)
			check("Reopen", err)

			svc = newFixture(true)
			_, err = svc.AddComment(ctx, projectID, sc.env, sc.pf, annotationID, actorID, "reply")
			check("AddComment", err)

			svc = newFixture(false)
			_, err = svc.CreateTaskFromAnnotation(ctx, projectID, sc.env, sc.pf, annotationID, annotationdom.CreateTaskFromAnnotationInput{ReporterID: actorID})
			check("CreateTaskFromAnnotation", err)

			svc = newFixture(false)
			_, err = svc.CompleteScreenshotUpload(ctx, projectID, sc.env, sc.pf, annotationID, fileID, actorID)
			check("CompleteScreenshotUpload", err)

			svc = newFixture(true)
			_, err = svc.GetScreenshotURL(ctx, projectID, sc.env, sc.pf, annotationID)
			check("GetScreenshotURL", err)
		})
	}
}
