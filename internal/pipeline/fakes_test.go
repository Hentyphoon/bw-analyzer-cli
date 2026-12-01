package pipeline

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/Hentyphoon/bw-analyzer-cli/internal/parser"
	"github.com/Hentyphoon/bw-analyzer-cli/internal/replay"
	"github.com/Hentyphoon/bw-analyzer-cli/internal/store"
)

// fakeParser decides the outcome from the file's first bytes, so tests can
// build a directory of replays without real .rep files:
//
//	"ok..."    a ZvT 1v1 that analyzes cleanly
//	"2v2..."   a game the 1v1 filter skips
//	"bad..."   a parse error
//	"panic..." a panic inside Parse
//	"block..." waits on block, then behaves like "ok"
type fakeParser struct {
	started chan string   // receives the content of each "block" file when it starts
	block   chan struct{} // closed to release "block" files
}

// Parse implements parser.Parser, choosing the outcome from the data's
// first bytes as listed on fakeParser.
func (f *fakeParser) Parse(data []byte) (*replay.Replay, error) {
	switch {
	case bytes.HasPrefix(data, []byte("ok")):
		return fakeReplay(2), nil
	case bytes.HasPrefix(data, []byte("2v2")):
		return fakeReplay(4), nil
	case bytes.HasPrefix(data, []byte("bad")):
		return nil, fmt.Errorf("%w: not a replay file", parser.ErrInvalid)
	case bytes.HasPrefix(data, []byte("panic")):
		panic("boom")
	case bytes.HasPrefix(data, []byte("block")):
		f.started <- string(data)
		<-f.block
		return fakeReplay(2), nil
	}
	return nil, errors.New("fakeParser: unknown content")
}

// fakeReplay returns a 10-minute game with n human players, alternating
// Zerg and Terran on teams 1 and 2, each with a few actions and orders.
func fakeReplay(n int) *replay.Replay {
	r := &replay.Replay{
		MapName: "Fake Map", Version: "1.21+", GameType: "Melee",
		Frames:    replay.FrameAt(10 * time.Minute),
		StartTime: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
	}
	races := []replay.Race{replay.Zerg, replay.Terran}
	structures := map[replay.Race]string{replay.Zerg: "Spawning Pool", replay.Terran: "Barracks"}
	for i := range n {
		race := races[i%2]
		p := replay.Player{ID: byte(i), Name: fmt.Sprintf("player%d", i), Race: race, Team: i%2 + 1, Human: true, Result: replay.ResultUnknown}
		r.Players = append(r.Players, p)
		for m := range 3 {
			r.Actions = append(r.Actions, replay.Action{Frame: replay.FrameAt(time.Duration(m) * time.Minute), PlayerID: p.ID, Effective: true})
		}
		r.Production = append(r.Production, replay.ProductionCmd{
			Frame: replay.FrameAt(time.Minute), PlayerID: p.ID, Kind: replay.KindBuild,
			Name: structures[race], Pos: &replay.Point{X: 32 * i, Y: 32}, Effective: true,
		})
	}
	return r
}

// fakeStore keeps records in memory, keyed by hash, like the replays
// table's unique constraint.
type fakeStore struct {
	mu      sync.Mutex
	byHash  map[string]store.Record
	ids     map[string]int64
	nextID  int64
	saves   []saveCall
	saveErr error // returned by every Save when set
}

// saveCall records the arguments of one Save call, for tests to inspect.
type saveCall struct {
	rec       store.Record
	mode      store.WriteMode
	replace   bool
	cancelled bool // ctx was already cancelled when Save ran
}

// newFakeStore returns an empty fakeStore.
func newFakeStore() *fakeStore {
	return &fakeStore{byHash: map[string]store.Record{}, ids: map[string]int64{}}
}

// IDByHash implements Store.
func (s *fakeStore) IDByHash(_ context.Context, hash string) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if id, ok := s.ids[hash]; ok {
		return id, nil
	}
	return 0, store.ErrNotFound
}

// Save implements Store. It returns saveErr when set, and ErrDuplicate for
// a stored hash unless replace is set.
func (s *fakeStore) Save(ctx context.Context, rec store.Record, mode store.WriteMode, replace bool) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.saves = append(s.saves, saveCall{rec: rec, mode: mode, replace: replace, cancelled: ctx.Err() != nil})
	if s.saveErr != nil {
		return 0, s.saveErr
	}
	if _, ok := s.ids[rec.Hash]; ok && !replace {
		return 0, store.ErrDuplicate
	}
	s.nextID++
	s.ids[rec.Hash] = s.nextID
	s.byHash[rec.Hash] = rec
	return s.nextID, nil
}

// records returns a copy of the stored records, keyed by hash.
func (s *fakeStore) records() map[string]store.Record {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]store.Record, len(s.byHash))
	for k, v := range s.byHash {
		out[k] = v
	}
	return out
}

// saveCalls returns a copy of every Save call so far.
func (s *fakeStore) saveCalls() []saveCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]saveCall(nil), s.saves...)
}

// writeFiles creates files under dir; a nil content means a file one byte
// over replay.MaxFileSize.
func writeFiles(t *testing.T, dir string, files map[string][]byte) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if content == nil {
			content = bytes.Repeat([]byte("x"), replay.MaxFileSize+1)
		}
		if err := os.WriteFile(path, content, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// quietLog returns a logger that discards everything, to keep test output
// clean.
func quietLog() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}
