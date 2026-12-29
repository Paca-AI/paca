package storage

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
)

// StreamPartSize is the size of each part PutObjectStream uploads, and so
// the most it holds in memory.
const StreamPartSize = 8 * 1024 * 1024 // 8 MiB

// streamAPI is the part of the S3 API PutObjectStream uses.
type streamAPI interface {
	PutObject(ctx context.Context, in *s3.PutObjectInput, opts ...func(*s3.Options)) (*s3.PutObjectOutput, error)
	CreateMultipartUpload(ctx context.Context, in *s3.CreateMultipartUploadInput, opts ...func(*s3.Options)) (*s3.CreateMultipartUploadOutput, error)
	UploadPart(ctx context.Context, in *s3.UploadPartInput, opts ...func(*s3.Options)) (*s3.UploadPartOutput, error)
	CompleteMultipartUpload(ctx context.Context, in *s3.CompleteMultipartUploadInput, opts ...func(*s3.Options)) (*s3.CompleteMultipartUploadOutput, error)
	AbortMultipartUpload(ctx context.Context, in *s3.AbortMultipartUploadInput, opts ...func(*s3.Options)) (*s3.AbortMultipartUploadOutput, error)
}

// PutObjectStream uploads everything read from body, whose size need not be
// known, and returns how many bytes it stored. It holds one part in memory at
// a time: a body that fits in one part is uploaded at once, a larger one as a
// multipart upload, which is abandoned if anything fails. Use it from the
// server for objects too large for PutObject.
func (c *S3Client) PutObjectStream(ctx context.Context, bucket, key, contentType string, body io.Reader) (int64, error) {
	return putStream(ctx, c.s3, bucket, key, contentType, body, StreamPartSize)
}

func putStream(ctx context.Context, api streamAPI, bucket, key, contentType string, body io.Reader, partSize int) (int64, error) {
	buf := make([]byte, partSize)
	n, err := readPart(body, buf)
	if err != nil {
		return 0, err
	}
	if n < partSize {
		_, err := api.PutObject(ctx, &s3.PutObjectInput{
			Bucket: aws.String(bucket), Key: aws.String(key), ContentType: aws.String(contentType),
			Body: bytes.NewReader(buf[:n]), ContentLength: aws.Int64(int64(n)),
		})
		if err != nil {
			return 0, fmt.Errorf("storage: put object %q: %w", key, err)
		}
		return int64(n), nil
	}

	created, err := api.CreateMultipartUpload(ctx, &s3.CreateMultipartUploadInput{
		Bucket: aws.String(bucket), Key: aws.String(key), ContentType: aws.String(contentType),
	})
	if err != nil {
		return 0, fmt.Errorf("storage: create multipart upload: %w", err)
	}
	uploadID := created.UploadId
	var (
		parts []s3types.CompletedPart
		total int64
	)
	fail := func(err error) (int64, error) {
		_, _ = api.AbortMultipartUpload(context.WithoutCancel(ctx), &s3.AbortMultipartUploadInput{
			Bucket: aws.String(bucket), Key: aws.String(key), UploadId: uploadID,
		})
		return 0, err
	}
	for number := int32(1); n > 0; number++ {
		out, err := api.UploadPart(ctx, &s3.UploadPartInput{
			Bucket: aws.String(bucket), Key: aws.String(key), UploadId: uploadID,
			PartNumber: aws.Int32(number), Body: bytes.NewReader(buf[:n]), ContentLength: aws.Int64(int64(n)),
		})
		if err != nil {
			return fail(fmt.Errorf("storage: upload part %d of %q: %w", number, key, err))
		}
		parts = append(parts, s3types.CompletedPart{PartNumber: aws.Int32(number), ETag: out.ETag})
		total += int64(n)
		if n < partSize {
			break
		}
		if n, err = readPart(body, buf); err != nil {
			return fail(err)
		}
	}
	_, err = api.CompleteMultipartUpload(ctx, &s3.CompleteMultipartUploadInput{
		Bucket: aws.String(bucket), Key: aws.String(key), UploadId: uploadID,
		MultipartUpload: &s3types.CompletedMultipartUpload{Parts: parts},
	})
	if err != nil {
		return fail(fmt.Errorf("storage: complete multipart upload of %q: %w", key, err))
	}
	return total, nil
}

// readPart fills buf from r, and returns fewer bytes only at the end of r.
func readPart(r io.Reader, buf []byte) (int, error) {
	n, err := io.ReadFull(r, buf)
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return n, nil
	}
	if err != nil {
		return 0, fmt.Errorf("storage: read upload: %w", err)
	}
	return n, nil
}
