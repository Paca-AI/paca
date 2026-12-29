package filesvc

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	attachmentdom "github.com/Paca-AI/api/internal/domain/attachment"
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
			name: "a delete for good that another request won",
			setup: func(repo *fakeRepo, f *filedom.Node) {
				f.Source = filedom.SourceAnnotation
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
	f := fileNode("shot.png", filedom.SourceAnnotation, folder("PACA-1", filedom.SystemKeyTask, &project))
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

// Every file that joins or leaves a task is in that task's log, also when it was
// moved, or came with its folder.
func TestFilesAreaRecordsEveryFileThatChangesTask(t *testing.T) {
	one, two := uuid.New(), uuid.New()
	deletedAt := time.Now()
	to := func(id uuid.UUID) *uuid.UUID { return &id }
	type fx struct {
		svc                *Service
		repo               *fakeRepo
		files              *fakeFiles
		inOne, inTwo       *filedom.Node // the tasks' folders
		file, sub, outside *filedom.Node // the first two are in inOne
	}
	added, removed := string(taskdom.ActivityTypeAttachmentAdded), string(taskdom.ActivityTypeAttachmentRemoved)

	for _, tc := range []struct {
		name string
		do   func(f fx) error
		want []string
	}{
		{"moving a file to another task", func(f fx) error {
			_, err := f.svc.Move(t.Context(), scope, actor, f.file.ID, &f.inTwo.ID)
			return err
		}, []string{removed + " a.txt one", added + " a.txt two"}},
		{"moving a project file onto a task under a new name", func(f fx) error {
			name := "new.txt"
			_, err := f.svc.Update(t.Context(), scope, actor, f.outside.ID, &name, true, &f.inTwo.ID)
			return err
		}, []string{added + " new.txt two"}},
		{"moving a folder out", func(f fx) error {
			_, err := f.svc.Update(t.Context(), scope, actor, f.sub.ID, nil, true, nil)
			return err
		}, []string{removed + " b.txt one", removed + " c.txt one"}},
		{"renaming a file", func(f fx) error {
			_, err := f.svc.Rename(t.Context(), scope, actor, f.file.ID, "x.txt")
			return err
		}, nil},
		{"deleting a folder with files", func(f fx) error {
			return f.svc.Trash(t.Context(), scope, actor, f.sub.ID, true)
		}, []string{removed + " b.txt one", removed + " c.txt one"}},
		{"restoring it", func(f fx) error {
			f.repo.nodes[f.sub.ID].DeletedAt = &deletedAt
			_, err := f.svc.Restore(t.Context(), scope, actor, f.sub.ID)
			return err
		}, []string{added + " b.txt one", added + " c.txt one"}},
		{"uploading into the folder", func(f fx) error {
			id := uuid.New()
			f.files.files[id] = &attachmentdom.File{ID: id, StorageKey: "files/" + project.String() + "/" + id.String() + "/up.txt",
				UploadStatus: attachmentdom.UploadStatusPending, UploadedBy: &actor, ProjectID: &project, FolderID: &f.inTwo.ID}
			f.repo.nodes[id] = &filedom.Node{ID: id, ProjectID: &project, ParentID: &f.inTwo.ID, Kind: filedom.KindFile, Name: "up.txt"}
			f.repo.tasks[id] = two
			_, err := f.svc.CompleteUpload(t.Context(), scope, actor, filedom.CompleteInput{FileID: id})
			return err
		}, []string{added + " up.txt two"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := fx{inOne: folder("PACA-1", filedom.SystemKeyTask, &project), inTwo: folder("PACA-2", filedom.SystemKeyTask, &project),
				sub: folder("Designs", "", &project), outside: fileNode("plan.txt", filedom.SourceUpload, nil)}
			f.file = fileNode("a.txt", filedom.SourceTaskAttachment, f.inOne)
			f.sub.ParentID = to(f.inOne.ID)
			f.repo = newFakeRepo(f.inOne, f.inTwo, f.file, f.sub, f.outside)
			f.repo.tasks = map[uuid.UUID]uuid.UUID{f.inOne.ID: one, f.inTwo.ID: two, f.file.ID: one, f.sub.ID: one}
			f.repo.contents = []*filedom.Node{fileNode("b.txt", filedom.SourceUpload, f.sub), fileNode("c.txt", filedom.SourceUpload, f.sub)}
			log := &recordedActivity{}
			f.svc, f.files, _ = newSvc(f.repo)
			f.svc.WithTaskActivity(log)
			if err := tc.do(f); err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, e := range log.entries {
				var content struct {
					FileName string `json:"file_name"`
				}
				if err := json.Unmarshal(e.Content, &content); err != nil {
					t.Fatal(err)
				}
				if e.ActorID == nil || *e.ActorID != actor || e.ProjectID != project {
					t.Errorf("recorded by %v in %s, want %s in %s", e.ActorID, e.ProjectID, actor, project)
				}
				got = append(got, string(e.ActivityType)+" "+content.FileName+" "+map[uuid.UUID]string{one: "one", two: "two"}[e.TaskID])
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("recorded %q, want %q", got, tc.want)
			}
		})
	}
}

func deleteFile(svc *Service, id uuid.UUID) error {
	return svc.Trash(context.Background(), scope, actor, id, false)
}

func restoreFile(svc *Service, id uuid.UUID) error {
	_, err := svc.Restore(context.Background(), scope, actor, id)
	return err
}
