package attachmentsvc

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	attachmentdom "github.com/Paca-AI/api/internal/domain/attachment"
	docdom "github.com/Paca-AI/api/internal/domain/doc"
)

// dispositionStore records the Content-Disposition passed to PresignGetObject.
type dispositionStore struct {
	fakeStore
	got string
}

func (s *dispositionStore) PresignGetObject(_ context.Context, _, _ string, _ time.Duration, cd string) (string, error) {
	s.got = cd
	return "https://storage.test/x", nil
}

// Active content must always be presigned as a download, so it can never be
// rendered as a same-origin document (stored XSS).
func TestDownloadURLs_ActiveContentForcedToAttachment(t *testing.T) {
	cases := []struct {
		name, ct, file string
		wantAttachment bool
	}{
		{"html", "text/html", "report.html", true},
		{"svg", "image/svg+xml", "d.svg", true},
		{"html disguised as text", "text/plain", "x.html", true},
		{"svg with mislabeled ext", "image/svg+xml; charset=utf-8", "d.png", true},
		{"png", "image/png", "a.png", false},
		{"pdf", "application/pdf", "a.pdf", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			projectID, taskID, docID, fileID, attID := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
			repo := &fakeRepo{
				files: map[uuid.UUID]*attachmentdom.File{fileID: {
					ID: fileID, Bucket: "b", FileName: c.file, ContentType: c.ct,
					StorageKey: "docs/" + docID.String() + "/" + fileID.String() + "/" + c.file,
				}},
				attachments: map[uuid.UUID]*attachmentdom.TaskAttachment{
					attID: {ID: attID, TaskID: taskID, FileID: fileID},
				},
			}
			docRepo := &fakeDocRepoForChecker{docs: map[uuid.UUID]*docdom.Document{docID: {ID: docID, ProjectID: projectID}}}
			store := &dispositionStore{}
			svc := New(repo, fakeTaskChecker{}, NewDocOwnerChecker(docRepo), store, "b")

			check := func(label string) {
				t.Helper()
				if isAtt := strings.HasPrefix(store.got, "attachment"); isAtt != c.wantAttachment {
					t.Fatalf("%s: disposition %q, wantAttachment=%v", label, store.got, c.wantAttachment)
				}
			}
			// download=false must not opt out of the protection.
			if _, err := svc.GetDownloadURL(context.Background(), projectID, taskID, attID, time.Minute, false); err != nil {
				t.Fatal(err)
			}
			check("task attachment")
			if _, err := svc.GetDocFileDownloadURL(context.Background(), projectID, docID, fileID, time.Minute); err != nil {
				t.Fatal(err)
			}
			check("doc file")
		})
	}
}
