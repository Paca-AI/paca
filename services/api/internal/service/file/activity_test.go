package filesvc

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	filedom "github.com/Paca-AI/api/internal/domain/file"
	taskdom "github.com/Paca-AI/api/internal/domain/task"
)

type recordedActivity struct{ entries []taskdom.RecordActivityInput }

func (r *recordedActivity) RecordActivity(_ context.Context, in taskdom.RecordActivityInput) error {
	r.entries = append(r.entries, in)
	return nil
}

// A task's file can be deleted and brought back from the Files area too. The
// task's activity log has to say so, as it does for the task's own page.
func TestFilesAreaRecordsTaskAttachmentActivity(t *testing.T) {
	task := uuid.New()
	deletedAt := time.Now()

	for _, tc := range []struct {
		name  string
		setup func(repo *fakeRepo, f *filedom.Node)
		do    func(svc *Service, id uuid.UUID) error
		want  taskdom.ActivityType // empty when nothing may be recorded
	}{
		{
			name: "deleting a task's file",
			do:   deleteFile,
			want: taskdom.ActivityTypeAttachmentRemoved,
		},
		{
			name:  "deleting a screenshot that is in the task's folder",
			setup: func(_ *fakeRepo, f *filedom.Node) { f.Source = filedom.SourceAnnotation },
			do:    deleteFile,
			want:  taskdom.ActivityTypeAttachmentRemoved,
		},
		{
			name:  "trashing a plain upload that is in the task's folder",
			setup: func(_ *fakeRepo, f *filedom.Node) { f.Source = filedom.SourceUpload },
			do:    deleteFile,
			want:  taskdom.ActivityTypeAttachmentRemoved,
		},
		{
			name:  "restoring a task's file",
			setup: func(_ *fakeRepo, f *filedom.Node) { f.DeletedAt = &deletedAt },
			do:    restoreFile,
			want:  taskdom.ActivityTypeAttachmentAdded,
		},
		{
			name:  "deleting a file of no task",
			setup: func(repo *fakeRepo, f *filedom.Node) { delete(repo.tasks, f.ID) },
			do:    deleteFile,
		},
		{
			name: "restoring a file that no longer goes back to a task",
			setup: func(repo *fakeRepo, f *filedom.Node) {
				f.DeletedAt = &deletedAt
				delete(repo.tasks, f.ID)
			},
			do: restoreFile,
		},
		{
			name: "a delete that another request won",
			setup: func(repo *fakeRepo, _ *filedom.Node) {
				repo.purgeObjs = nil
			},
			do: deleteFile,
		},
		{
			name: "emptying it from the trash, where it was already off the task",
			setup: func(_ *fakeRepo, f *filedom.Node) {
				f.DeletedAt = &deletedAt
			},
			do: func(svc *Service, id uuid.UUID) error {
				return svc.DeletePermanently(context.Background(), scope, id)
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			taskFolder := folder("PACA-1", filedom.SystemKeyTask, &project)
			f := fileNode("spec.pdf", filedom.SourceTaskAttachment, taskFolder)
			f.Size = 2048
			repo := newFakeRepo(taskFolder, f)
			repo.tasks[f.ID] = task
			repo.purgeObjs = []filedom.StorageObject{{Bucket: "b", Key: "k/spec.pdf"}}
			if tc.setup != nil {
				tc.setup(repo, f)
			}
			log := &recordedActivity{}
			svc, _, _ := newSvc(repo)
			svc.WithTaskActivity(log)

			if err := tc.do(svc, f.ID); err != nil {
				t.Fatal(err)
			}
			if tc.want == "" {
				if len(log.entries) != 0 {
					t.Fatalf("recorded %+v, want nothing", log.entries)
				}
				return
			}
			if len(log.entries) != 1 {
				t.Fatalf("recorded %d entries, want 1", len(log.entries))
			}
			got := log.entries[0]
			if got.ActivityType != tc.want || got.TaskID != task || got.ProjectID != project {
				t.Errorf("recorded %s on task %s of project %s, want %s on %s of %s", got.ActivityType, got.TaskID, got.ProjectID, tc.want, task, project)
			}
			if got.ActorID == nil || *got.ActorID != actor {
				t.Errorf("actor = %v, want %s", got.ActorID, actor)
			}
			var content struct {
				FileName string `json:"file_name"`
				FileSize int64  `json:"file_size"`
			}
			if err := json.Unmarshal(got.Content, &content); err != nil || content.FileName != "spec.pdf" || content.FileSize != 2048 {
				t.Errorf("content = %s (%v)", got.Content, err)
			}
		})
	}
}

// Recording is best-effort: the file is gone or back either way.
func TestFilesAreaWorksWhenTheTaskIsUnknown(t *testing.T) {
	f := fileNode("spec.pdf", filedom.SourceTaskAttachment, folder("PACA-1", filedom.SystemKeyTask, &project))
	repo := newFakeRepo(f)
	repo.tasksErr = errors.New("database is away")
	log := &recordedActivity{}
	svc, _, _ := newSvc(repo)
	svc.WithTaskActivity(log)

	if err := deleteFile(svc, f.ID); err != nil {
		t.Fatalf("delete = %v, want it to go through", err)
	}
	if len(repo.purged) != 1 || len(log.entries) != 0 {
		t.Fatalf("purged %v, recorded %+v", repo.purged, log.entries)
	}
}

func deleteFile(svc *Service, id uuid.UUID) error {
	return svc.Trash(context.Background(), scope, actor, id)
}

func restoreFile(svc *Service, id uuid.UUID) error {
	_, err := svc.Restore(context.Background(), scope, actor, id)
	return err
}
