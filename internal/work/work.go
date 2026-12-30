// Package work runs the jobs of the queue: files the browser put into S3, and core's own, which are files dropped on
// the workbench, facts to learn from a document, copies of namespaces and rules. Beside the jobs it returns expired
// leases, gives up on uploads that never came and on jobs no handler knows, and takes in the messages of the streams.
// Core measures the jobs.
package work

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gstamatakis95/argus-knowledge-base/ports/access"
	"github.com/gstamatakis95/argus-knowledge-base/ports/blob"
	"github.com/gstamatakis95/argus-knowledge-base/ports/jobs"
	"github.com/gstamatakis95/argus-knowledge-base/ports/operations"
	"github.com/gstamatakis95/argus-knowledge-base/ports/scope"
	"github.com/gstamatakis95/argus-knowledge-base/ports/telemetry"
	"github.com/gstamatakis95/argus-knowledge-base/server"

	"github.com/gstamatakis95/argus-platform/internal/config"
	_ "github.com/gstamatakis95/argus-platform/internal/datadog"
	"github.com/gstamatakis95/argus-platform/internal/gate"
	"github.com/gstamatakis95/argus-platform/internal/storage"
)

// reapEvery is how often the table is swept.
const reapEvery = time.Minute

// How the queue is worked. A lease is renewed every third of it while its job runs, and the cap counts the running jobs
// of one tenant over all workers.
const (
	batch     = 4
	tenantCap = 2
	lease     = 5 * time.Minute
	keepDone  = 7 * 24 * time.Hour
)

// Reader is the part of core the handlers use.
type Reader interface {
	ReadFile(ctx context.Context, s scope.Scope, f server.File) (map[string]any, error)
	JobHandlers() map[string]jobs.Handler
	ResumeRules(ctx context.Context) error
	Listen(ctx context.Context) error
}

// Worker works the queue. Bucket is nil when no bucket is configured: then the process that took a dropped file reads
// it, since only that process has it.
type Worker struct {
	Cfg    config.Config
	Core   Reader
	Queue  *jobs.Queue
	Bucket blob.Store
}

// Upload reads a file from the bucket and extracts from it. A file that will never be read is not tried again.
func (w *Worker) Upload(ctx context.Context, j jobs.Job) (json.RawMessage, error) {
	var p Payload
	if err := json.Unmarshal(j.Payload, &p); err != nil || j.BlobKey == "" {
		return nil, jobs.Fatal(errors.New("an upload needs a file name and a blob key"))
	}
	body, info, err := w.Bucket.Get(ctx, j.BlobKey)
	if errors.Is(err, blob.ErrNotFound) {
		return nil, jobs.Fatal(errors.New("the uploaded object is gone from the bucket"))
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = body.Close() }()
	if info.Size > w.Cfg.MaxUpload() {
		return nil, jobs.Fatal(fmt.Errorf("the file is larger than %d bytes", w.Cfg.MaxUpload()))
	}
	data, err := io.ReadAll(io.LimitReader(body, w.Cfg.MaxUpload()))
	if err != nil {
		return nil, err
	}
	v, err := w.Core.ReadFile(ctx, j.Scope, server.File{Name: p.Filename, Data: data, By: p.By, Modified: p.Modified})
	if errors.Is(err, server.ErrRefused) {
		return nil, jobs.Fatal(err)
	}
	if err != nil {
		return nil, err
	}
	if v["status"] == "failed" {
		return nil, jobs.Fatal(fmt.Errorf("the file could not be read: %v", v["error"]))
	}
	return json.Marshal(map[string]any{"upload_id": v["id"], "status": v["status"], "doc_id": v["doc_id"],
		"facts": v["facts"], "entities": v["entities"], "pending": v["pending"]})
}

// queueWorker says which jobs this process runs and how.
func (w *Worker) queueWorker() jobs.Worker {
	h := w.Core.JobHandlers()
	if w.Bucket != nil {
		h[Kind] = w.Upload
	} else {
		delete(h, server.ReadJob)
	}
	return jobs.Worker{Handlers: h, Concurrency: batch, TenantCap: tenantCap,
		Lease: lease, OnFinish: w.finished}
}

// drop deletes the file of an upload that was read. Its text is in the knowledge base by then, and whoever deletes the
// source there must not leave the original behind. The file of a job that was given up stays for another try, until the
// bucket's own rule deletes it.
func (w *Worker) drop(j jobs.Job, outcome string) {
	if w.Bucket == nil || j.Kind != Kind || j.BlobKey == "" || outcome != "done" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := w.Bucket.Delete(ctx, j.BlobKey); err != nil {
		slog.Error("the file of an upload was not deleted", "job", j.ID, "err", err)
	}
}

// finished logs how a job ended, which core measures, and deletes the file of one that is done.
func (w *Worker) finished(j jobs.Job, outcome string, took time.Duration) {
	w.drop(j, outcome)
	slog.Info("job finished", "job", j.ID, "kind", j.Kind, "outcome", outcome, "attempt", j.Attempts,
		"duration_ms", took.Milliseconds())
}

// Sweep returns expired leases and gives up on what will never run.
func (w *Worker) Sweep(ctx context.Context) error {
	n, err := w.Queue.Reap(ctx, PostLasts+time.Hour, keepDone)
	if err != nil {
		return err
	}
	parked, err := w.Queue.ParkUnhandled(ctx, append(slices.Collect(maps.Keys(w.Core.JobHandlers())), Kind))
	if n > 0 || parked > 0 {
		slog.Info("jobs swept", "reaped", n, "no_handler", parked)
	}
	return err
}

// Once sweeps and runs at most one batch. It says how many jobs ran.
func (w *Worker) Once(ctx context.Context) (int, error) {
	if err := w.Sweep(ctx); err != nil {
		return 0, err
	}
	return w.Queue.RunOnce(ctx, w.queueWorker())
}

// resume goes on with the rules that a process left when it stopped.
func (w *Worker) resume(ctx context.Context) {
	if err := w.Core.ResumeRules(ctx); err != nil && ctx.Err() == nil {
		slog.Error("could not go on with every rule", "err", err)
	}
}

// Run works the queue and listens to the streams until ctx ends, then waits for running jobs to finish. A stream that
// can never work stops it with an error.
func (w *Worker) Run(ctx context.Context) error {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	heard := make(chan error, 1)
	go func() {
		err := w.Core.Listen(ctx)
		if err != nil {
			stop()
		}
		heard <- err
	}()
	go w.resume(ctx)
	go repeat(ctx, reapEvery, "sweep the jobs", w.Sweep)
	err := w.Queue.Run(ctx, w.queueWorker())
	stop()
	return errors.Join(err, <-heard)
}

// repeat calls fn now and then every interval until ctx ends. A failure is logged and tried again.
func repeat(ctx context.Context, every time.Duration, what string, fn func(context.Context) error) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		if err := fn(ctx); err != nil && ctx.Err() == nil {
			slog.Error("could not "+what, "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Uploads takes files straight into S3 and is the way into the work queue (docs/pages/jobs.html):
//
//	POST /platform/uploads                 {filename, content_type, size, namespace?, modified?}
//	                                       a waiting job and a presigned form the browser sends the file with
//	POST /platform/uploads/{id}/complete   the browser is done: check the object's size and type and queue the job, or
//	                                       give up on it and delete the object
//	GET  /platform/jobs/{id}               a job of the caller's tenant, for the progress shown in the workbench
//	POST /internal/jobs                    the edge tap files one event as a job (the edge's secret only)
//
// Core says who asks and in which workspace, which is never a field of the body. A namespace in the body, and the
// namespace of a job read back, are asked about like the request's own.

// Kind is the kind of an upload's job.
const Kind = "upload"

// maxBody bounds a request's JSON. The files themselves never come through here.
const maxBody = 1 << 20

var (
	typeRe = regexp.MustCompile(`^[\w.+-]{1,60}/[\w.+-]{1,60}$`)
	dateRe = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
)

// Payload is what an upload's job carries.
type Payload struct {
	Filename    string `json:"filename"`
	ContentType string `json:"content_type"`
	Size        int64  `json:"size"`
	Modified    string `json:"modified,omitempty"`
	By          string `json:"by,omitempty"`
}

// PostLasts is how long a browser has to send its file.
const PostLasts = 15 * time.Minute

// attempts is how often a job is tried before it is parked as dead.
const attempts = 5

// tapNamespace is where the changes of the live tap are filed, in the tenant default.
const tapNamespace = "wikipedia"

// Uploads serves the routes. Guard is core's: it lets whoever has a right through and puts their scope in the context.
// Bucket is nil when no bucket is configured.
type Uploads struct {
	Cfg    config.Config
	Guard  func(action string, next http.Handler) http.Handler
	Queue  *jobs.Queue
	Bucket storage.Store
}

// failure is an answer other than success.
type failure struct {
	code   int
	detail string
}

// Error is the detail.
func (f *failure) Error() string {
	return f.detail
}

// fail makes a failure.
func fail(code int, format string, args ...any) error {
	return &failure{code: code, detail: fmt.Sprintf(format, args...)}
}

// Routes adds the routes to a mux. Those for people and agents need the right to open the workspace, and each asks for
// more itself.
func (u *Uploads) Routes(mux *http.ServeMux) {
	for pattern, h := range map[string]func(*http.Request) (int, any, error){
		"POST /platform/uploads":               u.presign,
		"POST /platform/uploads/{id}/complete": u.complete,
		"GET /platform/jobs/{id}":              u.job,
	} {
		mux.Handle(pattern, u.Guard(access.WorkspaceRead, answering(pattern, h)))
	}
	const event = "POST /internal/jobs"
	mux.Handle(event, answering(event, u.event))
}

// answering serves a route that returns its status and answer.
func answering(pattern string, h func(*http.Request) (int, any, error)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		server.SetRoute(r.Context(), pattern)
		r.Body = http.MaxBytesReader(w, r.Body, maxBody)
		code, body, err := h(r)
		if err != nil {
			refuse(w, err)
			return
		}
		gate.Answer(w, code, body)
	})
}

// refuse answers with an error. One nobody expected is not described to the caller.
func refuse(w http.ResponseWriter, err error) {
	var f *failure
	switch {
	case errors.As(err, &f):
		gate.Answer(w, f.code, map[string]string{"detail": f.detail})
	case errors.Is(err, jobs.ErrNotFound):
		gate.Answer(w, http.StatusNotFound, map[string]string{"detail": "no such job"})
	default:
		slog.Error("upload request failed", "err", err)
		gate.Answer(w, http.StatusInternalServerError, map[string]string{"detail": "internal error"})
	}
}

// jobView is a job as the API shows it. Blob says where the bytes go, for a new upload only.
type jobView struct {
	ID         int64           `json:"id"`
	Kind       string          `json:"kind"`
	State      jobs.State      `json:"state"`
	Namespace  string          `json:"namespace"`
	Attempts   int             `json:"attempts"`
	Error      *string         `json:"error"`
	Result     json.RawMessage `json:"result"`
	CreatedAt  string          `json:"created_at"`
	FinishedAt *string         `json:"finished_at"`
	BlobKey    string          `json:"blob_key,omitempty"`
}

// viewOf shows a job.
func viewOf(j jobs.Job) jobView {
	out := jobView{ID: j.ID, Kind: j.Kind, State: j.State, Namespace: j.Scope.Namespace, Attempts: j.Attempts,
		CreatedAt: j.CreatedAt.UTC().Format(time.RFC3339)}
	if j.LastError != "" {
		out.Error = &j.LastError
	}
	if len(j.Result) > 0 {
		out.Result = j.Result
	}
	if !j.FinishedAt.IsZero() {
		at := j.FinishedAt.UTC().Format(time.RFC3339)
		out.FinishedAt = &at
	}
	return out
}

// jobReply answers with a job. Created is set for an event, false when it was filed before.
type jobReply struct {
	Job     jobView `json:"job"`
	Created *bool   `json:"created,omitempty"`
}

// started answers a new upload: its job, and the form that takes the file.
type started struct {
	Job    jobView `json:"job"`
	Upload form    `json:"upload"`
}

// form is where a browser posts the file, with which fields and for how many seconds.
type form struct {
	URL       string            `json:"url"`
	Fields    map[string]string `json:"fields"`
	ExpiresIn int               `json:"expires_in"`
}

// ask is the body of a new upload.
type ask struct {
	Payload
	Namespace string `json:"namespace"`
}

// check says what is wrong with a new upload.
func (u *Uploads) check(a ask) error {
	switch {
	case a.Filename == "" || len(a.Filename) > 255:
		return fail(http.StatusUnprocessableEntity, "filename must have 1 to 255 characters")
	case !server.Readable(a.Filename):
		return fail(http.StatusUnsupportedMediaType, "%s: this kind of file is not read. Use %s.", a.Filename,
			strings.Join(server.Supported(), ", "))
	case !typeRe.MatchString(a.ContentType):
		return fail(http.StatusBadRequest, "content_type must look like type/subtype")
	case a.Size <= 0:
		return fail(http.StatusUnprocessableEntity, "size must be above zero")
	case a.Size > u.Cfg.MaxUpload():
		return fail(http.StatusRequestEntityTooLarge, "%s is larger than %d bytes", a.Filename, u.Cfg.MaxUpload())
	case a.Modified != "" && !dateRe.MatchString(a.Modified):
		return fail(http.StatusUnprocessableEntity, "modified must be a date like 2026-12-31")
	}
	return nil
}

// allow asks core whether the caller has a right in a scope.
func allow(ctx context.Context, action string, s scope.Scope) error {
	ok, why, err := access.May(ctx, action, access.Resource{Tenant: s.Tenant, Namespace: s.Namespace})
	if err == nil && !ok {
		return fail(http.StatusForbidden, "%s", why)
	}
	return err
}

// target is the caller's scope, in the namespace the body picked when it names one, once they may upload there.
func target(ctx context.Context, namespace string) (scope.Scope, error) {
	s, err := scope.Of(ctx), error(nil)
	if namespace != "" {
		s, err = scope.New(s.Tenant, namespace)
	}
	if err != nil {
		return s, fail(http.StatusBadRequest, "%s", err.Error())
	}
	return s, allow(ctx, access.SourcesUpload, s)
}

// caller is the name of whoever asks.
func caller(r *http.Request) string {
	if p, ok := access.PrincipalOf(r.Context()); ok && !p.Unverified {
		return p.Subject
	}
	name := []rune(r.Header.Get("X-Argus-User"))
	return string(name[:min(len(name), 120)])
}

// presign starts an upload.
func (u *Uploads) presign(r *http.Request) (int, any, error) {
	if u.Bucket == nil {
		return 0, nil, fail(http.StatusServiceUnavailable, "uploads are not configured (uploads_bucket)")
	}
	var a ask
	if err := json.NewDecoder(r.Body).Decode(&a); err != nil {
		return 0, nil, fail(http.StatusBadRequest, "expected a JSON object with filename, content_type and size")
	}
	if err := u.check(a); err != nil {
		return 0, nil, err
	}
	s, err := target(r.Context(), a.Namespace)
	if err != nil {
		return 0, nil, err
	}
	a.By = caller(r)
	payload, err := json.Marshal(a.Payload)
	if err != nil {
		return 0, nil, err
	}
	ctx := r.Context()
	j, _, err := u.Queue.Enqueue(ctx, s, jobs.Job{Kind: Kind, State: jobs.Waiting, Payload: payload,
		MaxAttempts: attempts})
	if err != nil {
		return 0, nil, err
	}
	key, err := storage.UploadKey(s, j.ID, a.Filename)
	if err != nil {
		return 0, nil, err
	}
	if err := u.Queue.SetBlob(ctx, s.Tenant, j.ID, key); err != nil {
		return 0, nil, err
	}
	post, err := u.Bucket.PresignPost(ctx, key, a.ContentType, a.Size, PostLasts)
	if err != nil {
		return 0, nil, err
	}
	view := viewOf(j)
	view.BlobKey = key
	return http.StatusCreated, started{Job: view, Upload: form{URL: post.URL, Fields: post.Fields,
		ExpiresIn: int(PostLasts.Seconds())}}, nil
}

// find reads the job a path names, once the caller may do action in the job's own namespace.
func (u *Uploads) find(r *http.Request, action string) (jobs.Job, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return jobs.Job{}, jobs.ErrNotFound
	}
	j, err := u.Queue.Get(r.Context(), scope.Of(r.Context()).Tenant, id)
	if err != nil {
		return j, err
	}
	return j, allow(r.Context(), action, j.Scope)
}

// job shows a job.
func (u *Uploads) job(r *http.Request) (int, any, error) {
	j, err := u.find(r, access.OntologyRead)
	return http.StatusOK, jobReply{Job: viewOf(j)}, err
}

// complete checks an uploaded object and queues its job. Completing twice is fine.
func (u *Uploads) complete(r *http.Request) (int, any, error) {
	if u.Bucket == nil {
		return 0, nil, fail(http.StatusServiceUnavailable, "uploads are not configured (uploads_bucket)")
	}
	j, err := u.find(r, access.SourcesUpload)
	if err != nil {
		return 0, nil, err
	}
	if j.Kind != Kind {
		return 0, nil, jobs.ErrNotFound
	}
	if j.State == jobs.Waiting {
		if err := u.verify(r.Context(), j); err != nil {
			return 0, nil, err
		}
		if j, err = u.Queue.MarkReady(r.Context(), j.Scope.Tenant, j.ID); err != nil {
			return 0, nil, err
		}
		completed("ok")
	}
	return http.StatusAccepted, jobReply{Job: viewOf(j)}, nil
}

// completed counts a completion.
func completed(outcome string) {
	telemetry.Count("argus.uploads.completions", 1, map[string]string{"outcome": outcome})
}

// verify compares the stored object with what was announced. One that differs is deleted and its job given up.
func (u *Uploads) verify(ctx context.Context, j jobs.Job) error {
	got, err := u.Bucket.Stat(ctx, j.BlobKey)
	if errors.Is(err, blob.ErrNotFound) {
		completed("missing")
		return fail(http.StatusConflict, "the file is not in the bucket yet, send the form first")
	}
	if err != nil {
		return err
	}
	var p Payload
	if err := json.Unmarshal(j.Payload, &p); err != nil {
		return err
	}
	var bad, outcome string
	switch {
	case got.Size != p.Size:
		outcome, bad = "wrong_size", fmt.Sprintf("the stored file is %d bytes, not the %d announced", got.Size, p.Size)
	case got.ContentType != p.ContentType:
		outcome, bad = "wrong_type", fmt.Sprintf("the stored file is %s, not %s", got.ContentType, p.ContentType)
	default:
		return nil
	}
	completed(outcome)
	if err := u.Bucket.Delete(ctx, j.BlobKey); err != nil {
		return err
	}
	if err := u.Queue.Park(ctx, j.Scope.Tenant, j.ID, bad); err != nil {
		return err
	}
	return fail(http.StatusUnprocessableEntity, "%s", bad)
}

// event files one event of the edge tap (contracts/source-event.schema.json) as a job, once per event id.
func (u *Uploads) event(r *http.Request) (int, any, error) {
	if !u.Cfg.Open && !gate.FromEdge(r.Context()) {
		return 0, nil, fail(http.StatusForbidden, "only the edge Worker files events")
	}
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		return 0, nil, fail(http.StatusRequestEntityTooLarge, "an event is at most %d bytes", maxBody)
	}
	var ev struct {
		Source  string `json:"source"`
		EventID string `json:"event_id"`
	}
	if err := json.Unmarshal(raw, &ev); err != nil || ev.Source == "" || ev.EventID == "" {
		return 0, nil, fail(http.StatusBadRequest, "expected a SourceEvent with source and event_id")
	}
	s, err := scope.New("", tapNamespace)
	if err != nil {
		return 0, nil, err
	}
	id := []rune(ev.EventID)
	j, created, err := u.Queue.Enqueue(r.Context(), s, jobs.Job{Kind: ev.Source, State: jobs.Ready, Payload: raw,
		DedupeKey: string(id[:min(len(id), 200)]), MaxAttempts: attempts})
	return http.StatusAccepted, jobReply{Job: viewOf(j), Created: &created}, err
}

// Agents says what agents can do over MCP with the platform's own routes, besides everything in core: files too
// large for a tool call. How operations work is in core's docs/pages/agents.html. This package has no rules of its own,
// the routes ask core.

//go:embed uploads.json
var uploadsJSON []byte

// Operations are the catalogues of the platform.
func Operations() []*operations.Catalogue {
	return []*operations.Catalogue{operations.MustLoad(uploadsJSON, nil)}
}
