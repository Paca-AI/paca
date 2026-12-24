package annotationsvc

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	annotationdom "github.com/Paca-AI/api/internal/domain/annotation"
	attachmentdom "github.com/Paca-AI/api/internal/domain/attachment"
	environmentdom "github.com/Paca-AI/api/internal/domain/environment"
)

// anyPortForward accepts every port forward lookup.
type anyPortForward struct{ environmentdom.Service }

func (anyPortForward) GetPortForward(context.Context, uuid.UUID, uuid.UUID, uuid.UUID) (*environmentdom.EnvironmentPortForward, error) {
	return &environmentdom.EnvironmentPortForward{}, nil
}

type presignStore struct{ fakeStoreNoGet }

func (presignStore) PresignPutObject(context.Context, string, string, string, time.Duration) (string, error) {
	return "https://store.example/upload", nil
}

func TestInitiateScreenshotUpload_FileSizeLimit(t *testing.T) {
	svc := New(&fakeAnnotationRepo{}, anyPortForward{}, nil, nil, nil, presignStore{}, "b")
	cases := map[string]struct {
		size int64
		want error
	}{
		"negative":       {size: -1, want: attachmentdom.ErrFileSizeZero},
		"at the limit":   {size: attachmentdom.MaxUploadSize},
		"over the limit": {size: attachmentdom.MaxUploadSize + 1, want: attachmentdom.ErrFileTooLarge},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := svc.InitiateScreenshotUpload(context.Background(), uuid.New(), uuid.New(), uuid.New(), annotationdom.InitiateScreenshotUploadInput{
				FileName: "s.png", ContentType: "image/png", FileSize: tc.size, UploadedBy: uuid.New(),
			})
			if !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
}
