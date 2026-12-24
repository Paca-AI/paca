package storage

import (
	"context"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// newFakeS3 returns a client pointed at a stub that accepts
// CreateMultipartUpload, and counts the requests it receives. Part URLs are
// presigned locally, so no other S3 behaviour is needed.
func newFakeS3(t *testing.T) (*S3Client, *atomic.Int32) {
	t.Helper()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/xml")
		_, _ = io.WriteString(w, `<InitiateMultipartUploadResult><UploadId>upload-1</UploadId></InitiateMultipartUploadResult>`)
	}))
	t.Cleanup(srv.Close)
	c, err := NewS3Client(context.Background(), S3Config{
		Endpoint: srv.URL, Region: "us-east-1", AccessKeyID: "k", SecretAccessKey: "s", ForcePathStyle: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	return c, &calls
}

func TestInitiateMultipartUpload_RejectsBadSizes(t *testing.T) {
	cases := map[string]struct{ total, part int64 }{
		"one part over the S3 limit": {total: 10_000*DefaultPartSize + 1, part: DefaultPartSize},
		"zero size":                  {total: 0, part: DefaultPartSize},
		"negative size":              {total: -1, part: DefaultPartSize},
		"zero part size":             {total: DefaultPartSize, part: 0},
	}
	// math.MaxInt64 overflows the part count; keep it last so the cheaper
	// cases still report on code without the check.
	cases["largest int64"] = struct{ total, part int64 }{total: math.MaxInt64, part: DefaultPartSize}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			c, calls := newFakeS3(t)
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("panicked: %v", r)
				}
			}()
			mu, err := c.InitiateMultipartUpload(context.Background(), "b", "k", "text/plain", tc.total, tc.part, time.Minute)
			if err == nil {
				t.Fatalf("want an error, got %d presigned parts", len(mu.Parts))
			}
			if n := calls.Load(); n != 0 {
				t.Errorf("an upload was opened in the store before the size was rejected (%d calls)", n)
			}
		})
	}
}

func TestInitiateMultipartUpload_AllowsS3PartLimit(t *testing.T) {
	c, _ := newFakeS3(t)
	mu, err := c.InitiateMultipartUpload(context.Background(), "b", "k", "text/plain", 10_000*DefaultPartSize, DefaultPartSize, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if len(mu.Parts) != 10_000 {
		t.Fatalf("parts = %d, want 10000", len(mu.Parts))
	}
}
