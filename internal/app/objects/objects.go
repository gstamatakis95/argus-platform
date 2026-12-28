// Package objects is where uploaded bytes live: one S3 bucket (SeaweedFS locally), a prefix per tenant and namespace:
//
//	tenants/<tenant>/<namespace>/uploads/<job id>/<file name>   put there by the browser
//	tenants/<tenant>/<namespace>/...                            put there by core (files dropped on the workbench)
//
// The browser sends its file straight to the bucket with a presigned POST whose policy pins the key, the content type
// and the size, so the API never carries the bytes and the bucket refuses anything else. Credentials come from the
// AWS SDK's usual chain. The bucket, its CORS, encryption and lifecycle are in deploy/terraform/aws/uploads.tf.
package objects

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"

	"github.com/gstamatakis95/argus-knowledge-base/ports/blob"
	"github.com/gstamatakis95/argus-knowledge-base/ports/scope"
)

// root is the prefix everything is under.
const root = "tenants/"

// maxPut bounds what core may put into the bucket at once.
const maxPut = 512 << 20

var unsafeRe = regexp.MustCompile(`[^A-Za-z0-9._ -]+`)

// Post is a form a browser can send a file with.
type Post struct {
	URL    string            `json:"url"`
	Fields map[string]string `json:"fields"`
}

// Store is a blob store under Root that can also hand out presigned forms.
type Store interface {
	blob.Store
	PresignPost(ctx context.Context, key, contentType string, size int64, ttl time.Duration) (Post, error)
}

// uploadName is the name of an upload inside its scope. The file name is cleaned of anything S3 or a shell may trip
// over.
func uploadName(job int64, filename string) string {
	name := filename[strings.LastIndexAny(filename, `/\`)+1:]
	name = strings.Trim(unsafeRe.ReplaceAllString(name, "_"), " .")
	if name == "" {
		name = "file"
	}
	return fmt.Sprintf("uploads/%d/%s", job, name[:min(len(name), 200)])
}

// UploadKey is the key of an upload.
func UploadKey(s scope.Scope, job int64, filename string) (string, error) {
	return blob.Key(s, uploadName(job, filename))
}

// Open opens a bucket, "memory" keeps the objects in the process, for tests.
func Open(ctx context.Context, bucket string) (Store, error) {
	if bucket == "memory" {
		return newMemory(), nil
	}
	cfg, err := awsconfig.LoadDefaultConfig(ctx)
	if err != nil {
		return nil, err
	}
	c := s3.NewFromConfig(cfg, func(o *s3.Options) {
		o.UsePathStyle = true
		o.RequestChecksumCalculation = aws.RequestChecksumCalculationWhenRequired
		o.ResponseChecksumValidation = aws.ResponseChecksumValidationWhenRequired
	})
	return &S3{bucket: bucket, c: c, sign: s3.NewPresignClient(c)}, nil
}

// S3 is one bucket.
type S3 struct {
	bucket string
	c      *s3.Client
	sign   *s3.PresignClient
}

// missing tells whether an error says that there is no such object.
func missing(err error) bool {
	var api smithy.APIError
	if !errors.As(err, &api) {
		return false
	}
	code := api.ErrorCode()
	return code == "NoSuchKey" || code == "NotFound" || code == "404"
}

// PresignPost makes a form that takes exactly one file: this key, this type, at most this size.
func (b *S3) PresignPost(ctx context.Context, key, contentType string, size int64, ttl time.Duration) (Post, error) {
	in := &s3.PutObjectInput{Bucket: &b.bucket, Key: aws.String(root + key)}
	got, err := b.sign.PresignPostObject(ctx, in, func(o *s3.PresignPostOptions) {
		o.Expires = ttl
		o.Conditions = []any{map[string]string{"Content-Type": contentType}, []any{"content-length-range", 1, size}}
	})
	if err != nil {
		return Post{}, err
	}
	got.Values["Content-Type"] = contentType
	return Post{URL: got.URL, Fields: got.Values}, nil
}

// Put stores bytes.
func (b *S3) Put(ctx context.Context, key string, r io.Reader, contentType string) (blob.Info, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxPut+1))
	if err != nil {
		return blob.Info{}, err
	}
	if len(data) > maxPut {
		return blob.Info{}, fmt.Errorf("%s is larger than %d bytes", key, maxPut)
	}
	_, err = b.c.PutObject(ctx, &s3.PutObjectInput{Bucket: &b.bucket, Key: aws.String(root + key),
		Body: bytes.NewReader(data), ContentType: &contentType})
	return blob.Info{Key: key, Size: int64(len(data)), ContentType: contentType, Modified: time.Now()}, err
}

// Get opens an object.
func (b *S3) Get(ctx context.Context, key string) (io.ReadCloser, blob.Info, error) {
	got, err := b.c.GetObject(ctx, &s3.GetObjectInput{Bucket: &b.bucket, Key: aws.String(root + key)})
	if missing(err) {
		return nil, blob.Info{}, blob.ErrNotFound
	}
	if err != nil {
		return nil, blob.Info{}, err
	}
	return got.Body, blob.Info{Key: key, Size: aws.ToInt64(got.ContentLength), ContentType: aws.ToString(
		got.ContentType), Modified: aws.ToTime(got.LastModified)}, nil
}

// Stat describes an object.
func (b *S3) Stat(ctx context.Context, key string) (blob.Info, error) {
	got, err := b.c.HeadObject(ctx, &s3.HeadObjectInput{Bucket: &b.bucket, Key: aws.String(root + key)})
	if missing(err) {
		return blob.Info{}, blob.ErrNotFound
	}
	if err != nil {
		return blob.Info{}, err
	}
	return blob.Info{Key: key, Size: aws.ToInt64(got.ContentLength), ContentType: aws.ToString(got.ContentType),
		Modified: aws.ToTime(got.LastModified)}, nil
}

// Delete drops an object. One that is not there is fine.
func (b *S3) Delete(ctx context.Context, key string) error {
	_, err := b.c.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: &b.bucket, Key: aws.String(root + key)})
	if missing(err) {
		return nil
	}
	return err
}

// List describes the objects under a prefix.
func (b *S3) List(ctx context.Context, prefix string) ([]blob.Info, error) {
	var out []blob.Info
	pages := s3.NewListObjectsV2Paginator(b.c, &s3.ListObjectsV2Input{Bucket: &b.bucket,
		Prefix: aws.String(root + prefix)})
	for pages.HasMorePages() {
		page, err := pages.NextPage(ctx)
		if err != nil {
			return nil, err
		}
		for _, o := range page.Contents {
			out = append(out, info(o))
		}
	}
	return out, nil
}

// info describes a listed object.
func info(o types.Object) blob.Info {
	return blob.Info{Key: strings.TrimPrefix(aws.ToString(o.Key), root), Size: aws.ToInt64(o.Size),
		Modified: aws.ToTime(o.LastModified)}
}
