package e2e_test

import (
	"fmt"
	"math"
	"net/http"
	"testing"
)

// Every upload that presigns one URL per 5 MiB part shares one size limit, so
// a declared file_size cannot make the server allocate without bound.
func TestE2EUploadInitiation_FileSizeLimit(t *testing.T) {
	t.Parallel()
	env, client, token, projID, docs := docSeqSetup(t, "upload-limit-user")
	if env.attachmentSvc == nil {
		t.Skip("attachment service not available (RustFS container did not start)")
	}
	taskID := createTaskForAttachmentsViaAPI(t, env, client, token, projID)
	docID := postDocViaAPI(t, env, client, token, docs, map[string]any{"title": "Upload limit"})

	const (
		limit    = int64(5) << 30 // 5 GiB
		partSize = int64(5) << 20
	)
	paths := map[string]string{
		"task attachment": attachmentPath(env.base, projID, taskID, "/initiate-upload"),
		"doc file":        docs + "/" + docID + "/files/initiate-upload",
		"file manager":    fmt.Sprintf("%s/api/v1/projects/%s/files/uploads/initiate", env.base, projID),
	}
	for name, url := range paths {
		t.Run(name, func(t *testing.T) {
			initiate := func(size int64) (int, envelope, []byte) {
				t.Helper()
				status, e, _, raw := docRequest(t, env, client, token, http.MethodPost, url,
					map[string]any{"file_name": "big.bin", "content_type": "application/octet-stream", "file_size": size}, nil)
				return status, e, raw
			}

			for _, size := range []int64{limit + 1, 1 << 50, math.MaxInt64} {
				status, e, raw := initiate(size)
				if status != http.StatusRequestEntityTooLarge || e.ErrorCode != "FILE_TOO_LARGE" {
					t.Fatalf("file_size %d: %d %.300s, want 413 FILE_TOO_LARGE", size, status, raw)
				}
			}

			// A file of exactly the limit is still accepted, in 5 MiB parts.
			status, e, raw := initiate(limit)
			if status != http.StatusCreated {
				t.Fatalf("file at the limit: %d %.300s", status, raw)
			}
			multipart, _ := assertDataMap(t, e)["multipart"].(map[string]any)
			parts, _ := multipart["parts"].([]any)
			if int64(len(parts)) != limit/partSize {
				t.Fatalf("parts = %d, want %d", len(parts), limit/partSize)
			}
		})
	}
}
