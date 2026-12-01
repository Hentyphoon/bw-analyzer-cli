package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Hentyphoon/bw-analyzer-cli/internal/pipeline"
	"github.com/Hentyphoon/bw-analyzer-cli/internal/replay"
	"github.com/Hentyphoon/bw-analyzer-cli/internal/store"
)

// fakeStore answers from canned data and records the last list filter.
type fakeStore struct {
	mu        sync.Mutex
	pingErr   error
	pingPanic bool
	list      []store.ReplaySummary
	filter    store.ReplayFilter
}

// Ping implements Store.
func (f *fakeStore) Ping(context.Context) error {
	if f.pingPanic {
		panic("boom")
	}
	return f.pingErr
}

// ListReplays implements Store, returning at most f.Limit canned rows.
func (f *fakeStore) ListReplays(_ context.Context, filter store.ReplayFilter) ([]store.ReplaySummary, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.filter = filter
	return f.list[:min(len(f.list), filter.Limit)], nil
}

// LoadReplay implements Store; every ID is unknown.
func (f *fakeStore) LoadReplay(context.Context, int64) (store.Record, error) {
	return store.Record{}, store.ErrNotFound
}

// MatchupStats implements Store with no games.
func (f *fakeStore) MatchupStats(context.Context) ([]store.MatchupStat, error) { return nil, nil }

// OpeningStats implements Store with no games.
func (f *fakeStore) OpeningStats(context.Context, string) ([]store.OpeningStat, error) {
	return nil, nil
}

// PlayerOpenings implements Store with no games.
func (f *fakeStore) PlayerOpenings(context.Context, string, replay.Race) ([]store.OpeningStat, error) {
	return nil, nil
}

// fakeIngester returns a fixed result. When block is set, it waits for it
// to be closed first, so a test can hold an upload in progress.
type fakeIngester struct {
	result  pipeline.Result
	err     error
	block   chan struct{}
	started chan struct{}
}

// IngestBytes implements Ingester.
func (f *fakeIngester) IngestBytes(context.Context, string, []byte) (pipeline.Result, error) {
	if f.started != nil {
		f.started <- struct{}{}
	}
	if f.block != nil {
		<-f.block
	}
	return f.result, f.err
}

// quietLog discards log output.
func quietLog() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// do sends one request to h and returns the status and body.
func do(t *testing.T, h http.Handler, method, target string, body io.Reader, contentType string) (int, string) {
	t.Helper()
	req := httptest.NewRequest(method, target, body)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code, rec.Body.String()
}

// multipartFile builds a multipart body with one file field.
func multipartFile(t *testing.T, field, name string, data []byte) (*bytes.Buffer, string) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile(field, name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fw.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	return &buf, mw.FormDataContentType()
}

// TestValidation checks that every bad parameter is a 400 with a JSON
// error naming the problem, before the store is asked anything.
func TestValidation(t *testing.T) {
	h := New(&fakeStore{}, &fakeIngester{}, quietLog(), 1).Handler()
	tests := []struct {
		name, target, wantErr string
	}{
		{"limit zero", "/replays?limit=0", "invalid limit"},
		{"limit too large", "/replays?limit=101", "invalid limit"},
		{"limit not a number", "/replays?limit=ten", "invalid limit"},
		{"negative cursor", "/replays?cursor=-5", "invalid cursor"},
		{"cursor not a number", "/replays?cursor=abc", "invalid cursor"},
		{"unsorted matchup", "/replays?matchup=TvP", "invalid matchup"},
		{"id not a number", "/replays/abc", "invalid replay id"},
		{"id zero", "/replays/0", "invalid replay id"},
		{"id on build orders", "/replays/x/build-orders", "invalid replay id"},
		{"id on timeline", "/replays/-1/timeline", "invalid replay id"},
		{"openings without matchup", "/stats/openings", "invalid matchup"},
		{"openings with bad matchup", "/stats/openings?matchup=PvX", "invalid matchup"},
		{"scouting without vs", "/players/bob/openings", "vs: invalid race"},
		{"scouting with bad vs", "/players/bob/openings?vs=R", "vs: invalid race"},
		{"scouting with lower-case vs", "/players/bob/openings?vs=z", "vs: invalid race"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, body := do(t, h, http.MethodGet, tt.target, nil, "")
			if code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400 (body %s)", code, body)
			}
			var e errorBody
			if err := json.Unmarshal([]byte(body), &e); err != nil || !strings.Contains(e.Error, tt.wantErr) {
				t.Errorf("body = %s, want an error containing %q", body, tt.wantErr)
			}
		})
	}
}

// TestNotFoundAndHealth checks 404 for an unknown replay and both answers
// of the health check.
func TestNotFoundAndHealth(t *testing.T) {
	fs := &fakeStore{}
	h := New(fs, &fakeIngester{}, quietLog(), 1).Handler()
	if code, body := do(t, h, http.MethodGet, "/replays/7", nil, ""); code != http.StatusNotFound || !strings.Contains(body, "no replay with id 7") {
		t.Errorf("unknown replay: %d %s", code, body)
	}
	if code, body := do(t, h, http.MethodGet, "/healthz", nil, ""); code != http.StatusOK || !strings.Contains(body, `"ok"`) {
		t.Errorf("healthy: %d %s", code, body)
	}
	fs.pingErr = errors.New("connection refused")
	if code, body := do(t, h, http.MethodGet, "/healthz", nil, ""); code != http.StatusServiceUnavailable || strings.Contains(body, "refused") {
		t.Errorf("unhealthy: %d %s (should not leak the error)", code, body)
	}
}

// TestPanicRecovery checks that a panicking handler answers 500 with a
// JSON error and the server keeps working.
func TestPanicRecovery(t *testing.T) {
	fs := &fakeStore{pingPanic: true}
	h := New(fs, &fakeIngester{}, quietLog(), 1).Handler()
	code, body := do(t, h, http.MethodGet, "/healthz", nil, "")
	if code != http.StatusInternalServerError || !strings.Contains(body, `"error":"internal error"`) {
		t.Errorf("panic: %d %s", code, body)
	}
	fs.pingPanic = false
	if code, _ := do(t, h, http.MethodGet, "/healthz", nil, ""); code != http.StatusOK {
		t.Errorf("after a panic: %d, want 200", code)
	}
}

// TestListPaging checks that the list asks the store for one row more than
// the limit and turns that extra row into next_cursor.
func TestListPaging(t *testing.T) {
	fs := &fakeStore{}
	for id := int64(10); id >= 1; id-- {
		fs.list = append(fs.list, store.ReplaySummary{ID: id, Matchup: "PvT"})
	}
	h := New(fs, &fakeIngester{}, quietLog(), 1).Handler()

	tests := []struct {
		target     string
		wantLimit  int
		wantItems  int
		wantCursor string
	}{
		{"/replays", defaultLimit + 1, 10, ""},
		{"/replays?limit=4", 5, 4, "7"},
		{"/replays?limit=10", 11, 10, ""},
		{"/replays?limit=9&matchup=PvT&map=%20Fighting%20Spirit%20&player=Bob", 10, 9, "2"},
	}
	for _, tt := range tests {
		t.Run(tt.target, func(t *testing.T) {
			code, body := do(t, h, http.MethodGet, tt.target, nil, "")
			if code != http.StatusOK {
				t.Fatalf("status %d: %s", code, body)
			}
			var got replayList
			if err := json.Unmarshal([]byte(body), &got); err != nil {
				t.Fatal(err)
			}
			if fs.filter.Limit != tt.wantLimit || len(got.Items) != tt.wantItems || got.NextCursor != tt.wantCursor {
				t.Errorf("asked for %d, got %d items and cursor %q; want %d, %d, %q",
					fs.filter.Limit, len(got.Items), got.NextCursor, tt.wantLimit, tt.wantItems, tt.wantCursor)
			}
		})
	}
	if fs.filter.Map != "Fighting Spirit" || fs.filter.Player != "Bob" || fs.filter.Matchup != "PvT" {
		t.Errorf("filter = %+v, want trimmed map and player", fs.filter)
	}
	do(t, h, http.MethodGet, "/replays?cursor=42", nil, "")
	if fs.filter.BeforeID != 42 {
		t.Errorf("cursor not passed as BeforeID: %+v", fs.filter)
	}
}

// TestUploadStatus checks how upload outcomes map to status codes.
func TestUploadStatus(t *testing.T) {
	tests := []struct {
		name     string
		result   pipeline.Result
		err      error
		wantCode int
		wantBody string
	}{
		{"new replay", pipeline.Result{ID: 5, Status: store.StatusOK}, nil, http.StatusCreated, `"id":5`},
		{"duplicate", pipeline.Result{ID: 3, Duplicate: true}, nil, http.StatusOK, `"status":"duplicate"`},
		{"not a replay", pipeline.Result{ID: 6, Status: store.StatusFailed, Reason: "invalid replay"}, nil, http.StatusUnprocessableEntity, "replay failed: invalid replay"},
		{"not 1v1", pipeline.Result{ID: 7, Status: store.StatusSkipped, Reason: "not 1v1: 4 non-observer players"}, nil, http.StatusUnprocessableEntity, "replay skipped: not 1v1"},
		{"database down", pipeline.Result{}, errors.New("connection refused"), http.StatusInternalServerError, "internal error"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := New(&fakeStore{}, &fakeIngester{result: tt.result, err: tt.err}, quietLog(), 1).Handler()
			body, ct := multipartFile(t, "file", "game.rep", []byte("bytes"))
			code, resp := do(t, h, http.MethodPost, "/replays", body, ct)
			if code != tt.wantCode || !strings.Contains(resp, tt.wantBody) {
				t.Errorf("got %d %s, want %d containing %q", code, resp, tt.wantCode, tt.wantBody)
			}
		})
	}
}

// TestUploadBadRequests checks a missing file field, a non-multipart
// body, and a body over the size cap.
func TestUploadBadRequests(t *testing.T) {
	h := New(&fakeStore{}, &fakeIngester{result: pipeline.Result{ID: 1, Status: store.StatusOK}}, quietLog(), 1).Handler()

	wrongField, ct := multipartFile(t, "replay", "game.rep", []byte("bytes"))
	if code, body := do(t, h, http.MethodPost, "/replays", wrongField, ct); code != http.StatusBadRequest {
		t.Errorf("wrong field: %d %s", code, body)
	}
	if code, body := do(t, h, http.MethodPost, "/replays", strings.NewReader("raw bytes"), "application/octet-stream"); code != http.StatusBadRequest {
		t.Errorf("not multipart: %d %s", code, body)
	}
	huge, ct := multipartFile(t, "file", "huge.rep", make([]byte, maxUploadBody+1))
	if code, body := do(t, h, http.MethodPost, "/replays", huge, ct); code != http.StatusRequestEntityTooLarge {
		t.Errorf("too large: %d %s", code, body)
	}
}

// TestUploadLimit holds one upload in progress with a limit of one and
// checks that a second gets 429 at once, and that the slot frees up after.
func TestUploadLimit(t *testing.T) {
	in := &fakeIngester{
		result:  pipeline.Result{ID: 1, Status: store.StatusOK},
		block:   make(chan struct{}),
		started: make(chan struct{}, 2),
	}
	h := New(&fakeStore{}, in, quietLog(), 1).Handler()

	first := make(chan int, 1)
	go func() { // owned by this test: it waits on first below
		body, ct := multipartFile(t, "file", "a.rep", []byte("a"))
		code, _ := do(t, h, http.MethodPost, "/replays", body, ct)
		first <- code
	}()
	<-in.started // the first upload holds the only slot

	body, ct := multipartFile(t, "file", "b.rep", []byte("b"))
	if code, resp := do(t, h, http.MethodPost, "/replays", body, ct); code != http.StatusTooManyRequests {
		t.Errorf("second upload: %d %s, want 429", code, resp)
	}
	close(in.block)
	if code := <-first; code != http.StatusCreated {
		t.Errorf("first upload: %d, want 201", code)
	}
	body, ct = multipartFile(t, "file", "c.rep", []byte("c"))
	if code, _ := do(t, h, http.MethodPost, "/replays", body, ct); code != http.StatusCreated {
		t.Errorf("upload after the slot freed: %d, want 201", code)
	}
}

// TestServeShutsDownGracefully starts Serve on a real port, cancels it
// while a request is in flight, and checks the request still completes and
// Serve returns nil.
func TestServeShutsDownGracefully(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	inHandler, release := make(chan struct{}), make(chan struct{})
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(inHandler)
		<-release
		writeJSON(w, http.StatusOK, map[string]string{"status": "done"})
	})

	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- Serve(ctx, ln, h, quietLog()) }() // owned: the test waits on served

	type response struct {
		code int
		err  error
	}
	got := make(chan response, 1)
	go func() { // owned: the test waits on got
		resp, err := http.Get("http://" + ln.Addr().String() + "/slow")
		if err != nil {
			got <- response{err: err}
			return
		}
		_ = resp.Body.Close()
		got <- response{code: resp.StatusCode}
	}()

	<-inHandler
	cancel() // like Ctrl-C while a request is being handled
	select {
	case err := <-served:
		t.Fatalf("Serve returned %v before the request in flight finished", err)
	case <-time.After(100 * time.Millisecond):
	}
	close(release)

	if r := <-got; r.err != nil || r.code != http.StatusOK {
		t.Errorf("in-flight request: %d, %v; want 200", r.code, r.err)
	}
	if err := <-served; err != nil {
		t.Errorf("Serve = %v, want nil after a clean shutdown", err)
	}
	if _, err := http.Get("http://" + ln.Addr().String() + "/slow"); err == nil {
		t.Error("server still accepts connections after shutdown")
	}
}
