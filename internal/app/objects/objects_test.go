// Tests for the bucket: names, and one life of an object in memory and in a real S3 (ARGUS_TEST_S3_BUCKET, with the
// AWS SDK's own variables naming the endpoint), sent with the presigned form as a browser does.

package objects

import (
	"bytes"
	"context"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gstamatakis95/argus-knowledge-base/ports/blob"
	"github.com/gstamatakis95/argus-knowledge-base/ports/scope"
)

// TestUploadKey checks that names are cleaned and stay in their scope.
func TestUploadKey(t *testing.T) {
	s := scope.Scope{Tenant: "acme", Namespace: "calls"}
	for name, want := range map[string]string{"a b.pdf": "a b.pdf", `C:\x\Straße?.txt`: "Stra_e_.txt",
		"../../etc/passwd": "passwd", "...": "file", "": "file"} {
		got, err := UploadKey(s, 7, name)
		if err != nil || got != "acme/calls/uploads/7/"+want {
			t.Errorf("%q: %q %v", name, got, err)
		}
	}
	if got := uploadName(1, strings.Repeat("x", 300)); len(got) != len("uploads/1/")+200 {
		t.Errorf("a long name is cut: %d", len(got))
	}
}

// post sends a file with a presigned form and returns the status.
func post(t *testing.T, p Post, data string) int {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for k, v := range p.Fields {
		if err := w.WriteField(k, v); err != nil {
			t.Fatal(err)
		}
	}
	f, err := w.CreateFormFile("file", "x.txt")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.Write([]byte(data))
	_ = w.Close()
	res, err := http.Post(p.URL, w.FormDataContentType(), &buf)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	return res.StatusCode
}

// TestPresignedForm sends a file as a browser does. The bucket refuses one that is too large.
func TestPresignedForm(t *testing.T) {
	bucket, ctx := os.Getenv("ARGUS_TEST_S3_BUCKET"), context.Background()
	if bucket == "" {
		t.Skip("ARGUS_TEST_S3_BUCKET is not set")
	}
	b, err := Open(ctx, bucket)
	if err != nil {
		t.Fatal(err)
	}
	const key = "test/ns/uploads/1/x.txt"
	p, err := b.PresignPost(ctx, key, "text/plain", 5, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if code := post(t, p, "far too long"); code < 400 {
		t.Fatalf("a file over the size is refused, not %d", code)
	}
	if code := post(t, p, "hello"); code >= 300 {
		t.Fatalf("the bucket answered %d", code)
	}
	life(t, b, key)
}

// TestMemory runs the same life in memory.
func TestMemory(t *testing.T) {
	m, ctx := newMemory(), context.Background()
	const key = "test/ns/uploads/1/x.txt"
	if _, err := m.PresignPost(ctx, key, "text/plain", 5, time.Minute); err != nil {
		t.Fatal(err)
	}
	if m.Send(key, []byte("far too long"), "text/plain") == nil || m.Send(key, []byte("hello"), "text/html") == nil {
		t.Fatal("the policy is kept")
	}
	if err := m.Send(key, []byte("hello"), "text/plain"); err != nil {
		t.Fatal(err)
	}
	life(t, m, key)
}

// life checks a stored "hello", then deletes it.
func life(t *testing.T, b Store, key string) {
	t.Helper()
	ctx := context.Background()
	if i, err := b.Stat(ctx, key); err != nil || i.Size != 5 || i.ContentType != "text/plain" {
		t.Fatalf("stat %+v %v", i, err)
	}
	r, _, err := b.Get(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(r)
	_ = r.Close()
	if l, err := b.List(ctx, "test/ns/"); string(got) != "hello" || err != nil || len(l) != 1 || l[0].Key != key {
		t.Fatalf("%q %v %v", got, l, err)
	}
	if err := b.Delete(ctx, key); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Stat(ctx, key); !errors.Is(err, blob.ErrNotFound) {
		t.Fatalf("after the delete: %v", err)
	}
	if _, _, err := b.Get(ctx, key); !errors.Is(err, blob.ErrNotFound) {
		t.Fatalf("get after the delete: %v", err)
	}
}
