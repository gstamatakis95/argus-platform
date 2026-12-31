// Package storage is where uploaded bytes live: one S3 bucket (SeaweedFS locally), a prefix per tenant and namespace:
//
//	tenants/<tenant>/<namespace>/uploads/<job id>/<file name>   put there by the browser
//	tenants/<tenant>/<namespace>/...                            put there by core (files dropped on the workbench)
//
// The browser sends its file straight to the bucket with a presigned POST whose policy pins the key, the content type
// and the size, so the API never carries the bytes and the bucket refuses anything else. Credentials come from the
// AWS SDK's usual chain. The bucket, its CORS, encryption and lifecycle are in deploy/terraform/aws/uploads.tf.
package storage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"
	"github.com/gstamatakis95/argus-knowledge-base/ports/blob"
	"github.com/gstamatakis95/argus-knowledge-base/ports/scope"
	"github.com/gstamatakis95/argus-knowledge-base/ports/search/opensearch"
	"github.com/gstamatakis95/argus-knowledge-base/server"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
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

// OpenFiles opens a bucket, "memory" keeps the objects in the process, for tests. Its forms send a file to the address
// public, for a browser that cannot reach the one the SDK uses.
func OpenFiles(ctx context.Context, bucket, public string) (Store, error) {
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
	forms := c
	if public != "" {
		forms = s3.New(c.Options(), func(o *s3.Options) { o.BaseEndpoint = &public })
	}
	return &S3{bucket: bucket, c: c, sign: s3.NewPresignClient(forms)}, nil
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

// The bucket of tests (uploads_bucket: memory): a map that keeps presigned policies as S3 does.

// Memory keeps objects in the process.
type Memory struct {
	mu       sync.Mutex
	data     map[string][]byte
	info     map[string]blob.Info
	policies map[string]blob.Info
}

// newMemory makes an empty bucket.
func newMemory() *Memory {
	return &Memory{data: map[string][]byte{}, info: map[string]blob.Info{}, policies: map[string]blob.Info{}}
}

// PresignPost remembers what the form allows.
func (m *Memory) PresignPost(_ context.Context, key, contentType string, size int64, _ time.Duration) (Post, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.policies[key] = blob.Info{Size: size, ContentType: contentType}
	return Post{URL: "memory://uploads", Fields: map[string]string{"key": root + key, "Content-Type": contentType}}, nil
}

// Send is what the bucket does with a presigned form: it refuses what the policy does not allow.
func (m *Memory) Send(key string, data []byte, contentType string) error {
	m.mu.Lock()
	want, ok := m.policies[key]
	m.mu.Unlock()
	if !ok || contentType != want.ContentType || len(data) == 0 || int64(len(data)) > want.Size {
		return errors.New("policy condition failed")
	}
	_, err := m.Put(context.Background(), key, bytes.NewReader(data), contentType)
	return err
}

// Put stores bytes.
func (m *Memory) Put(_ context.Context, key string, r io.Reader, contentType string) (blob.Info, error) {
	b, err := io.ReadAll(r)
	if err != nil {
		return blob.Info{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.data[key] = b
	m.info[key] = blob.Info{Key: key, Size: int64(len(b)), ContentType: contentType, Modified: time.Now()}
	return m.info[key], nil
}

// Get opens an object.
func (m *Memory) Get(_ context.Context, key string) (io.ReadCloser, blob.Info, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	b, ok := m.data[key]
	if !ok {
		return nil, blob.Info{}, blob.ErrNotFound
	}
	return io.NopCloser(bytes.NewReader(b)), m.info[key], nil
}

// Stat describes an object.
func (m *Memory) Stat(_ context.Context, key string) (blob.Info, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	i, ok := m.info[key]
	if !ok {
		return blob.Info{}, blob.ErrNotFound
	}
	return i, nil
}

// Delete drops an object.
func (m *Memory) Delete(_ context.Context, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.data, key)
	delete(m.info, key)
	return nil
}

// List describes the objects under a prefix, by key.
func (m *Memory) List(_ context.Context, prefix string) ([]blob.Info, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []blob.Info
	for k, i := range m.info {
		if strings.HasPrefix(k, prefix) {
			out = append(out, i)
		}
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Key < out[b].Key })
	return out, nil
}

// Opensearch opens core's OpenSearch index (ports/search/opensearch) for the platform. It adds the one thing
// that core leaves to its host: ?aws=<region> in the URL signs every request with the process's IAM role, as Amazon
// OpenSearch Service wants it.

// OpenIndex reads the URL. The cluster is first asked when something is written or searched.
func OpenIndex(ctx context.Context, raw string) (*opensearch.Index, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, errors.New("the search URL does not parse")
	}
	q := u.Query()
	region := q.Get("aws")
	q.Del("aws")
	u.RawQuery = q.Encode()
	if region == "" {
		return opensearch.Open(u.String(), opensearch.Options{})
	}
	cfg, err := awsconfig.LoadDefaultConfig(ctx, awsconfig.WithRegion(region))
	if err != nil {
		return nil, err
	}
	return opensearch.Open(u.String(), opensearch.Options{Sign: signer(cfg.Credentials, region)})
}

// signer signs requests for Amazon OpenSearch Service.
func signer(creds aws.CredentialsProvider, region string) opensearch.Signer {
	s := v4.NewSigner()
	return func(ctx context.Context, req *http.Request, body []byte) error {
		c, err := creds.Retrieve(ctx)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(body)
		hash := hex.EncodeToString(sum[:])
		req.Header.Set("X-Amz-Content-Sha256", hash)
		return s.SignHTTP(ctx, c, req, hash, "es", region, time.Now())
	}
}

// Database answers what the platform asks about core's database besides using it: whether it is up, and whether
// the role in the URL is held back by row-level security. A database in memory (memory://) is always up and has no
// roles.

// startingUp is what Postgres says while it starts.
const startingUp = "57P03"

// inMemory tells whether the URL names a database in the process.
func inMemory(address string) bool {
	return strings.HasPrefix(address, "memory:")
}

// Named adds the name of the program to the URL, so that Postgres and Datadog tell the connections of the API, the
// worker and the relay apart. A URL that has a name keeps it, and one that is no URL stays as it is.
func Named(address, program string) string {
	u, err := url.Parse(address)
	if err != nil || program == "" || !strings.HasPrefix(u.Scheme, "postgres") {
		return address
	}
	q := u.Query()
	if q.Get("application_name") != "" {
		return address
	}
	q.Set("application_name", program)
	u.RawQuery = q.Encode()
	return u.String()
}

// Up tells whether the database answers. An answer that refuses this role is fine, because migrate makes the role.
func Up(ctx context.Context, address string) error {
	if inMemory(address) {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	c, err := pgx.Connect(ctx, address)
	var said *pgconn.PgError
	if errors.As(err, &said) && said.Code != startingUp {
		return nil
	}
	if err != nil {
		return err
	}
	return c.Close(ctx)
}

// Migrated tells whether the database has the tables of this version. The error is server.ErrNewer when a later
// version changed them in a way that this one can't work with, and then waiting does not help.
func Migrated(ctx context.Context, address string) error {
	if inMemory(address) {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	found, err := server.Look(ctx, address)
	if err == nil && len(found.Pending) > 0 {
		err = fmt.Errorf("%d changes of the tables are still to come, the first is %s", len(found.Pending),
			found.Pending[0])
	}
	return err
}

// Role names the role of the database URL, which must not be able to look past row-level security.
func Role(ctx context.Context, address string) (string, error) {
	if inMemory(address) {
		return "none", nil
	}
	c, err := pgx.Connect(ctx, address)
	if err != nil {
		return "", err
	}
	defer func() { _ = c.Close(ctx) }()
	var role string
	var free bool
	err = c.QueryRow(ctx, `SELECT rolname, rolsuper OR rolbypassrls FROM pg_roles
		WHERE rolname = current_user`).Scan(&role, &free)
	if err == nil && free {
		err = fmt.Errorf("the role %s bypasses row-level security", role)
	}
	return role, err
}
