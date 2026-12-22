package storage

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"testing"
	"testing/iotest"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

// fakeStream records what PutObjectStream sends.
type fakeStream struct {
	put       []byte
	parts     [][]byte
	completed []byte
	aborted   bool
	failPart  int32
}

func (f *fakeStream) PutObject(_ context.Context, in *s3.PutObjectInput, _ ...func(*s3.Options)) (*s3.PutObjectOutput, error) {
	f.put, _ = io.ReadAll(in.Body)
	return &s3.PutObjectOutput{}, nil
}

func (f *fakeStream) CreateMultipartUpload(context.Context, *s3.CreateMultipartUploadInput, ...func(*s3.Options)) (*s3.CreateMultipartUploadOutput, error) {
	return &s3.CreateMultipartUploadOutput{UploadId: aws.String("up-1")}, nil
}

func (f *fakeStream) UploadPart(_ context.Context, in *s3.UploadPartInput, _ ...func(*s3.Options)) (*s3.UploadPartOutput, error) {
	if aws.ToInt32(in.PartNumber) == f.failPart {
		return nil, errors.New("store down")
	}
	b, _ := io.ReadAll(in.Body)
	if int64(len(b)) != aws.ToInt64(in.ContentLength) {
		return nil, fmt.Errorf("part %d: length %d, declared %d", aws.ToInt32(in.PartNumber), len(b), aws.ToInt64(in.ContentLength))
	}
	f.parts = append(f.parts, b)
	return &s3.UploadPartOutput{ETag: aws.String(fmt.Sprintf("e%d", aws.ToInt32(in.PartNumber)))}, nil
}

func (f *fakeStream) CompleteMultipartUpload(_ context.Context, in *s3.CompleteMultipartUploadInput, _ ...func(*s3.Options)) (*s3.CompleteMultipartUploadOutput, error) {
	for i, p := range in.MultipartUpload.Parts {
		if aws.ToInt32(p.PartNumber) != int32(i+1) || aws.ToString(p.ETag) != fmt.Sprintf("e%d", i+1) {
			return nil, fmt.Errorf("part %d out of order", i)
		}
	}
	f.completed = bytes.Join(f.parts, nil)
	return &s3.CompleteMultipartUploadOutput{}, nil
}

func (f *fakeStream) AbortMultipartUpload(context.Context, *s3.AbortMultipartUploadInput, ...func(*s3.Options)) (*s3.AbortMultipartUploadOutput, error) {
	f.aborted = true
	return &s3.AbortMultipartUploadOutput{}, nil
}

func TestPutStream(t *testing.T) {
	data := bytes.Repeat([]byte("0123456789"), 5) // 50 bytes
	for _, tc := range []struct {
		name      string
		size      int
		multipart bool
		parts     int
	}{
		{"empty", 0, false, 0},
		{"under one part", 15, false, 0},
		{"exactly one part", 16, true, 1},
		{"several parts", 50, true, 4},
		{"whole parts", 48, true, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeStream{}
			// A reader that returns a byte at a time, as a network does.
			n, err := putStream(context.Background(), f, "b", "k", "text/plain", iotest.OneByteReader(bytes.NewReader(data[:tc.size])), 16)
			if err != nil || n != int64(tc.size) {
				t.Fatalf("putStream = %d, %v", n, err)
			}
			got := f.put
			if tc.multipart {
				got = f.completed
				if len(f.parts) != tc.parts {
					t.Errorf("%d parts, want %d", len(f.parts), tc.parts)
				}
			}
			if !bytes.Equal(got, data[:tc.size]) {
				t.Errorf("stored %q", got)
			}
		})
	}
}

func TestPutStream_AbortsOnFailure(t *testing.T) {
	data := bytes.Repeat([]byte("x"), 50)
	f := &fakeStream{failPart: 2}
	if _, err := putStream(context.Background(), f, "b", "k", "", bytes.NewReader(data), 16); err == nil {
		t.Fatal("a failed part was not reported")
	}
	if !f.aborted || f.completed != nil {
		t.Errorf("aborted=%v completed=%v", f.aborted, f.completed != nil)
	}

	f = &fakeStream{}
	body := io.MultiReader(bytes.NewReader(data[:20]), iotest.ErrReader(errors.New("connection reset")))
	if _, err := putStream(context.Background(), f, "b", "k", "", body, 16); err == nil {
		t.Fatal("a failed read was not reported")
	}
	if !f.aborted {
		t.Error("the upload was not abandoned after a failed read")
	}
}
