package pipeline

// Integration tests against Postgres. They skip unless TEST_DATABASE_URL
// is set (CI sets it).

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/Hentyphoon/bw-analyzer-cli/internal/parser"
	"github.com/Hentyphoon/bw-analyzer-cli/internal/store"
	"github.com/Hentyphoon/bw-analyzer-cli/internal/store/storetest"
)

// TestIngestTwiceSameCounts: ingesting a directory a second time adds no
// rows, and a corrupt file among good ones is recorded as failed without
// stopping the batch.
func TestIngestTwiceSameCounts(t *testing.T) {
	ctx := context.Background()
	s := storetest.Open(t, 4)
	in := New(&fakeParser{}, s, quietLog(), Config{Workers: 4})
	dir := mixedDir(t)

	if _, err := in.Run(ctx, dir); err != nil {
		t.Fatal(err)
	}
	first, err := s.Counts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := store.Counts{Replays: 7, OK: 3, Failed: 3, Skipped: 1, Players: 6, BuildEvents: 6, APMMinutes: 66}
	if first != want {
		t.Errorf("after first run counts = %+v, want %+v", first, want)
	}

	sum, err := in.Run(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.Counts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if second != first || sum.Duplicates != 7 {
		t.Errorf("second run: counts %+v (want %+v), duplicates %d (want 7)", second, first, sum.Duplicates)
	}
}

// TestWriteModesStoreIdenticalRows ingests the same directory once per
// write mode, each into its own schema, and compares every stored replay.
func TestWriteModesStoreIdenticalRows(t *testing.T) {
	storetest.RequireDB(t)
	ctx := context.Background()
	// Real replays exercise far more rows when they are present.
	dir, p := mixedDir(t), parser.Parser(&fakeParser{})
	if hasSampleReplays() {
		dir, p = sampleReplayDir, parser.Screp{}
	}

	stored := map[store.WriteMode]map[string]store.Record{}
	for _, mode := range []store.WriteMode{store.WriteRows, store.WriteCopy} {
		t.Run(string(mode), func(t *testing.T) {
			s := storetest.Open(t, 4)
			in := New(p, s, quietLog(), Config{Workers: 4, WriteMode: mode})
			if _, err := in.Run(ctx, dir); err != nil {
				t.Fatal(err)
			}
			stored[mode] = loadAll(t, s, dir)
		})
	}
	rows, copied := stored[store.WriteRows], stored[store.WriteCopy]
	if len(rows) == 0 || len(rows) != len(copied) {
		t.Fatalf("stored %d replays with rows, %d with copy", len(rows), len(copied))
	}
	for hash, r := range rows {
		if !reflect.DeepEqual(r, copied[hash]) {
			t.Errorf("replay %s differs between write modes", r.FileName)
		}
	}
}

// TestIngestSampleReplaysTwice runs the real parser over the local sample
// replays. It skips when there are none (always in CI).
func TestIngestSampleReplaysTwice(t *testing.T) {
	dir := replayDirOrSkip(t)
	ctx := context.Background()
	s := storetest.Open(t, 4)
	in := New(parser.Screp{}, s, quietLog(), Config{Workers: 4})

	sum, err := in.Run(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	if sum.OK == 0 || sum.Failed != 0 {
		t.Errorf("first run summary = %+v, want some ok and none failed", sum)
	}
	first, err := s.Counts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := in.Run(ctx, dir); err != nil {
		t.Fatal(err)
	}
	second, err := s.Counts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if first != second {
		t.Errorf("counts changed on the second run: %+v then %+v", first, second)
	}
}

// sampleReplayDir holds the local sample replays, which are not committed.
const sampleReplayDir = "../../testdata/replays"

// hasSampleReplays reports whether sampleReplayDir has any .rep file.
func hasSampleReplays() bool {
	files, _ := filepath.Glob(filepath.Join(sampleReplayDir, "*.rep"))
	return len(files) > 0
}

// replayDirOrSkip returns sampleReplayDir, skipping the test when it has no
// replays.
func replayDirOrSkip(t *testing.T) string {
	t.Helper()
	if !hasSampleReplays() {
		t.Skip("no sample replays in testdata/replays")
	}
	return sampleReplayDir
}

// loadAll loads every stored replay of the .rep files in dir, by hash.
func loadAll(t *testing.T, s *store.Store, dir string) map[string]store.Record {
	t.Helper()
	ctx := context.Background()
	out := map[string]store.Record{}
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !isReplay(path) {
			return err
		}
		_, hash, _ := readFile(path)
		id, err := s.IDByHash(ctx, hash)
		if err != nil {
			t.Fatalf("%s not stored: %v", path, err)
		}
		rec, err := s.LoadReplay(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		out[hash] = rec
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}
