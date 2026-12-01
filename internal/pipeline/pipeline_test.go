package pipeline

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Hentyphoon/bw-analyzer-cli/internal/replay"
	"github.com/Hentyphoon/bw-analyzer-cli/internal/store"
)

// mixedDir is a directory with every kind of outcome, including a nested
// directory, an upper-case extension, and a file that is not a replay.
func mixedDir(t *testing.T) string {
	dir := t.TempDir()
	writeFiles(t, dir, map[string][]byte{
		"ok-1.rep":     []byte("ok-1"),
		"ok-2.REP":     []byte("ok-2"),
		"sub/ok-3.rep": []byte("ok-3"),
		"teams.rep":    []byte("2v2"),
		"bad.rep":      []byte("bad"),
		"panic.rep":    []byte("panic"),
		"huge.rep":     nil, // over the size cap
		"notes.txt":    []byte("ok-ignored"),
	})
	return dir
}

// TestRunRecordsEveryOutcome ingests the mixed directory with 1 and 4
// workers and checks the counts and the stored reason for each outcome.
func TestRunRecordsEveryOutcome(t *testing.T) {
	for _, workers := range []int{1, 4} {
		t.Run(fmt.Sprintf("%d workers", workers), func(t *testing.T) {
			fs := newFakeStore()
			in := New(&fakeParser{}, fs, quietLog(), Config{Workers: workers})
			sum, err := in.Run(context.Background(), mixedDir(t))
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
			want := Summary{Seen: 7, OK: 3, Skipped: 1, Failed: 3}
			if sum.Seen != want.Seen || sum.OK != want.OK || sum.Skipped != want.Skipped ||
				sum.Failed != want.Failed || sum.Duplicates != 0 || sum.Interrupted {
				t.Errorf("summary = %+v, want %+v", sum, want)
			}

			reasons := map[store.Status][]string{}
			for _, rec := range fs.records() {
				reasons[rec.Status] = append(reasons[rec.Status], rec.Reason)
				if rec.Status == store.StatusOK {
					if rec.Matchup != "TvZ" || len(rec.Players) != 2 || len(rec.Players[0].BuildOrder) == 0 ||
						len(rec.Players[0].Minutes) != 11 || rec.Players[0].OpponentRace != replay.Terran ||
						rec.Players[0].Opening == "" {
						t.Errorf("ok record incomplete: %+v", rec)
					}
				}
			}
			failed := strings.Join(reasons[store.StatusFailed], " | ")
			for _, want := range []string{"invalid replay", "panic while processing: boom", "too large"} {
				if !strings.Contains(failed, want) {
					t.Errorf("failed reasons %q missing %q", failed, want)
				}
			}
			if len(reasons[store.StatusSkipped]) != 1 || !strings.Contains(reasons[store.StatusSkipped][0], "not 1v1") {
				t.Errorf("skipped reasons = %v", reasons[store.StatusSkipped])
			}
		})
	}
}

// TestRunTwiceWritesNothingNew checks that a second run counts every file as
// a duplicate and saves nothing.
func TestRunTwiceWritesNothingNew(t *testing.T) {
	fs := newFakeStore()
	dir := mixedDir(t)
	in := New(&fakeParser{}, fs, quietLog(), Config{Workers: 3})
	if _, err := in.Run(context.Background(), dir); err != nil {
		t.Fatal(err)
	}
	firstSaves := len(fs.saveCalls())

	sum, err := in.Run(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if sum.Duplicates != 7 || sum.Ingested() != 0 {
		t.Errorf("second run summary = %+v, want 7 duplicates and nothing ingested", sum)
	}
	if got := len(fs.saveCalls()); got != firstSaves {
		t.Errorf("second run made %d saves, want 0", got-firstSaves)
	}
}

// TestRunForceReplaces checks that Force re-ingests every file and saves
// with replace set.
func TestRunForceReplaces(t *testing.T) {
	fs := newFakeStore()
	dir := mixedDir(t)
	if _, err := New(&fakeParser{}, fs, quietLog(), Config{Workers: 2}).Run(context.Background(), dir); err != nil {
		t.Fatal(err)
	}
	before := len(fs.saveCalls())

	sum, err := New(&fakeParser{}, fs, quietLog(), Config{Workers: 2, Force: true}).Run(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if sum.Duplicates != 0 || sum.Ingested() != 7 {
		t.Errorf("forced run summary = %+v, want 7 ingested", sum)
	}
	for _, c := range fs.saveCalls()[before:] {
		if !c.replace {
			t.Errorf("forced save of %s without replace", c.rec.FileName)
		}
	}
}

// TestRunWriteModeIsPassedThrough checks that the configured write mode
// reaches Store.Save.
func TestRunWriteModeIsPassedThrough(t *testing.T) {
	for _, mode := range []store.WriteMode{store.WriteRows, store.WriteCopy} {
		fs := newFakeStore()
		dir := t.TempDir()
		writeFiles(t, dir, map[string][]byte{"a.rep": []byte("ok-a")})
		if _, err := New(&fakeParser{}, fs, quietLog(), Config{WriteMode: mode}).Run(context.Background(), dir); err != nil {
			t.Fatal(err)
		}
		if calls := fs.saveCalls(); len(calls) != 1 || calls[0].mode != mode {
			t.Errorf("mode %s: saves = %+v", mode, calls)
		}
	}
}

// TestRunStopsOnFatalStoreError checks that a database error stops the run,
// is returned, and is not reported as an interruption.
func TestRunStopsOnFatalStoreError(t *testing.T) {
	fs := newFakeStore()
	fs.saveErr = errors.New("connection refused")
	sum, err := New(&fakeParser{}, fs, quietLog(), Config{Workers: 2}).Run(context.Background(), mixedDir(t))
	if err == nil || !strings.Contains(err.Error(), "connection refused") {
		t.Fatalf("Run err = %v, want the store error", err)
	}
	if sum.Interrupted {
		t.Error("a fatal error is not an interruption")
	}
}

// TestRunMissingDirectory checks that a directory that does not exist is a
// fatal error.
func TestRunMissingDirectory(t *testing.T) {
	_, err := New(&fakeParser{}, newFakeStore(), quietLog(), Config{}).Run(context.Background(), "does-not-exist")
	if err == nil {
		t.Fatal("Run on a missing directory returned no error")
	}
}

// TestRunCancelFinishesReplayInHand cancels mid-batch while a worker is
// inside Parse. That replay must still be saved, with a live context, and
// the remaining files must be left alone.
func TestRunCancelFinishesReplayInHand(t *testing.T) {
	dir := t.TempDir()
	files := map[string][]byte{}
	for i := range 20 {
		files[fmt.Sprintf("r%02d.rep", i)] = fmt.Appendf(nil, "block-%02d", i)
	}
	writeFiles(t, dir, files)

	fp := &fakeParser{started: make(chan string, 1), block: make(chan struct{})}
	fs := newFakeStore()
	in := New(fp, fs, quietLog(), Config{Workers: 1})

	ctx, cancel := context.WithCancel(context.Background())
	type result struct {
		sum Summary
		err error
	}
	done := make(chan result, 1)
	go func() {
		sum, err := in.Run(ctx, dir)
		done <- result{sum, err}
	}()

	inHand := <-fp.started // the worker is now blocked inside Parse
	cancel()
	close(fp.block) // let the parse finish after the cancellation

	var res result
	select {
	case res = <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return after cancellation")
	}
	if res.err != nil {
		t.Fatalf("Run err = %v, want nil for an interrupted run", res.err)
	}
	if !res.sum.Interrupted {
		t.Error("summary not marked interrupted")
	}
	if res.sum.Seen >= 20 {
		t.Errorf("Seen = %d, want the run to stop before all 20 files", res.sum.Seen)
	}
	calls := fs.saveCalls()
	if len(calls) != 1 {
		t.Fatalf("saves = %d, want exactly the replay in hand", len(calls))
	}
	if calls[0].cancelled {
		t.Error("the replay in hand was saved with a cancelled context")
	}
	if calls[0].rec.Status != store.StatusOK || !strings.HasPrefix(inHand, "block-") {
		t.Errorf("saved %+v for %q", calls[0].rec.Status, inHand)
	}
}

// TestIngestBytes checks the upload path: a new replay, the same bytes
// again, an unparseable file, a 2v2, and an oversized file.
func TestIngestBytes(t *testing.T) {
	ctx := context.Background()
	fs := newFakeStore()
	in := New(&fakeParser{}, fs, quietLog(), Config{})

	first, err := in.IngestBytes(ctx, "a.rep", []byte("ok-a"))
	if err != nil || first.Status != store.StatusOK || first.ID == 0 || first.Duplicate {
		t.Fatalf("first upload = %+v, %v", first, err)
	}
	again, err := in.IngestBytes(ctx, "copy-of-a.rep", []byte("ok-a"))
	if err != nil || !again.Duplicate || again.ID != first.ID {
		t.Errorf("second upload = %+v, %v; want a duplicate of ID %d", again, err, first.ID)
	}
	bad, err := in.IngestBytes(ctx, "bad.rep", []byte("bad"))
	if err != nil || bad.Status != store.StatusFailed || !strings.Contains(bad.Reason, "invalid replay") {
		t.Errorf("bad upload = %+v, %v", bad, err)
	}
	skipped, err := in.IngestBytes(ctx, "teams.rep", []byte("2v2"))
	if err != nil || skipped.Status != store.StatusSkipped {
		t.Errorf("2v2 upload = %+v, %v", skipped, err)
	}
	huge := make([]byte, replay.MaxFileSize+1)
	tooLarge, err := in.IngestBytes(ctx, "huge.rep", huge)
	if err != nil || tooLarge.Status != store.StatusFailed || !strings.Contains(tooLarge.Reason, "too large") {
		t.Errorf("huge upload = %+v, %v", tooLarge, err)
	}
}

// TestSummaryRate checks that replays/sec leaves duplicates out and is 0
// when no time has passed.
func TestSummaryRate(t *testing.T) {
	tests := []struct {
		sum  Summary
		want float64
	}{
		{Summary{OK: 8, Failed: 1, Skipped: 1, Duplicates: 100, Wall: 2 * time.Second}, 5},
		{Summary{OK: 3}, 0},
	}
	for _, tt := range tests {
		if got := tt.sum.ReplaysPerSecond(); got != tt.want {
			t.Errorf("ReplaysPerSecond(%+v) = %v, want %v", tt.sum, got, tt.want)
		}
	}
}
