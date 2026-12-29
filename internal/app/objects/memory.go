// The bucket of tests (uploads_bucket: memory): a map that keeps presigned policies as S3 does.

package objects

import (
	"bytes"
	"context"
	"errors"
	"io"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gstamatakis95/argus-knowledge-base/ports/blob"
)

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
