package attachmentsvc

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	attachmentdom "github.com/Paca-AI/api/internal/domain/attachment"
	"github.com/Paca-AI/api/internal/platform/storage"
)

// sizeRecordingStore accepts every upload and records the sizes it is asked
// to split into parts, without allocating any.
type sizeRecordingStore struct {
	fakeStore
	multipartSizes []int64
}

func (s *sizeRecordingStore) InitiateMultipartUpload(_ context.Context, _, _, _ string, total, _ int64, _ time.Duration) (*storage.MultipartUpload, error) {
	s.multipartSizes = append(s.multipartSizes, total)
	return &storage.MultipartUpload{UploadID: "u"}, nil
}

func TestInitiateUpload_FileSizeLimit(t *testing.T) {
	const limit = int64(5) << 30 // 5 GiB

	paths := map[string]func(svc *Service, size int64) error{
		"task attachment": func(svc *Service, size int64) error {
			_, err := svc.InitiateUpload(context.Background(), uuid.New(), attachmentdom.InitiateUploadInput{
				TaskID: uuid.New(), FileName: "a.bin", ContentType: "application/octet-stream", FileSize: size,
			})
			return err
		},
		"doc file": func(svc *Service, size int64) error {
			_, err := svc.InitiateDocUpload(context.Background(), uuid.New(), attachmentdom.DocUploadInput{
				DocID: uuid.New(), FileName: "a.bin", ContentType: "application/octet-stream", FileSize: size,
			})
			return err
		},
	}

	for name, initiate := range paths {
		t.Run(name, func(t *testing.T) {
			repo := &fakeRepo{files: map[uuid.UUID]*attachmentdom.File{}}
			store := &sizeRecordingStore{}
			svc := New(repo, fakeTaskChecker{}, fakeDocChecker{}, store, "b")

			if err := initiate(svc, limit); err != nil {
				t.Fatalf("a file at the limit must be accepted: %v", err)
			}
			if err := initiate(svc, limit+1); err == nil {
				t.Fatal("a file over the limit must be rejected")
			}
			if len(repo.files) != 1 || len(store.multipartSizes) != 1 {
				t.Fatalf("a rejected upload left state behind: %d file rows, %d multipart uploads", len(repo.files), len(store.multipartSizes))
			}
		})
	}
}
