package store_test

// Integration tests. They skip unless TEST_DATABASE_URL is set.

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/Hentyphoon/bw-analyzer-cli/internal/replay"
	"github.com/Hentyphoon/bw-analyzer-cli/internal/store"
	"github.com/Hentyphoon/bw-analyzer-cli/internal/store/storetest"
)

// okRecord is an analyzed replay. Floats are chosen to be exact in float32,
// the precision of the REAL columns.
func okRecord(hash string) store.Record {
	player := func(id byte, name string, race, opp replay.Race, res replay.Result) store.Player {
		return store.Player{
			InGameID: id, Name: name, Race: race, OpponentRace: opp, Result: res,
			APM: 250.5, EAPM: 200.25, Redundancy: 0.125,
			BuildOrder: []store.BuildEvent{
				{Frame: 30, Kind: "unit", Name: "Drone"},
				{Frame: 2759, Kind: "structure", Name: "Spawning Pool"},
				{Frame: 4746, Kind: "research", Name: "Metabolic Boost (Zergling Speed)"},
			},
			Minutes: []store.Minute{{0, 300, 200}, {1, 280, 250}, {2, 0, 0}},
		}
	}
	return store.Record{
		Hash: hash, FileName: hash + ".rep", Status: store.StatusOK,
		Replay: &replay.Replay{
			MapName: "Eclipse 1.3", Version: "1.21+", GameType: "Top vs Bottom",
			Frames: 30979, StartTime: time.Date(2025, 4, 27, 8, 32, 49, 0, time.UTC),
		},
		Matchup: "TvZ",
		Players: []store.Player{
			player(0, "zergplayer", replay.Zerg, replay.Terran, replay.Loss),
			player(1, "terranplayer", replay.Terran, replay.Zerg, replay.Win),
		},
	}
}

// TestMigrateIsIdempotent checks that the first Migrate applies 0001_init
// and a second one applies nothing.
func TestMigrateIsIdempotent(t *testing.T) {
	s, _ := storetest.OpenURL(t, 0)
	ctx := context.Background()
	first, err := s.Migrate(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(first) == 0 || first[0] != "0001_init" {
		t.Errorf("first run applied %v, want 0001_init first", first)
	}
	second, err := s.Migrate(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(second) != 0 {
		t.Errorf("second run applied %v, want nothing", second)
	}
}

// TestSaveAndLoad saves ok, failed, and skipped records in both write modes
// and checks that each reads back unchanged, with the expected row counts.
func TestSaveAndLoad(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name string
		rec  store.Record
		want store.Counts
	}{
		{"ok replay", okRecord("aaa"), store.Counts{Replays: 1, Players: 2, BuildEvents: 6, APMMinutes: 6, OK: 1}},
		{
			"failed replay has no game columns",
			store.Record{Hash: "bbb", FileName: "bad.rep", Status: store.StatusFailed, Reason: "invalid replay: not a replay file"},
			store.Counts{Replays: 1, Failed: 1},
		},
		{
			"skipped replay keeps game columns",
			store.Record{Hash: "ccc", FileName: "2v2.rep", Status: store.StatusSkipped, Reason: "not 1v1: 4 non-observer players",
				Replay: &replay.Replay{MapName: "La Mancha 1.1", Version: "-1.16", GameType: "Use map settings", Frames: 37860,
					StartTime: time.Date(2016, 10, 11, 14, 33, 22, 0, time.UTC)}},
			store.Counts{Replays: 1, Skipped: 1},
		},
	}
	for _, mode := range []store.WriteMode{store.WriteRows, store.WriteCopy} {
		for _, tt := range tests {
			t.Run(string(mode)+"/"+tt.name, func(t *testing.T) {
				s := storetest.Open(t, 0)
				id, err := s.Save(ctx, tt.rec, mode, false)
				if err != nil {
					t.Fatalf("Save: %v", err)
				}
				got, err := s.LoadReplay(ctx, id)
				if err != nil {
					t.Fatalf("LoadReplay: %v", err)
				}
				if !reflect.DeepEqual(got, tt.rec) {
					t.Errorf("loaded record differs\n got: %+v\nwant: %+v", got, tt.rec)
				}
				counts, err := s.Counts(ctx)
				if err != nil {
					t.Fatal(err)
				}
				if counts != tt.want {
					t.Errorf("counts = %+v, want %+v", counts, tt.want)
				}
			})
		}
	}
}

// TestSaveDuplicateAndReplace checks ErrDuplicate on a second Save, and that
// replace stores a new row and cascades the old rows away.
func TestSaveDuplicateAndReplace(t *testing.T) {
	ctx := context.Background()
	s := storetest.Open(t, 0)
	rec := okRecord("dup")
	firstID, err := s.Save(ctx, rec, store.WriteCopy, false)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := s.Save(ctx, rec, store.WriteCopy, false); !errors.Is(err, store.ErrDuplicate) {
		t.Fatalf("second Save err = %v, want ErrDuplicate", err)
	}
	if ok, err := s.HasHash(ctx, "dup"); err != nil || !ok {
		t.Fatalf("HasHash = %v, %v", ok, err)
	}

	rec.Matchup = "TvZ"
	rec.Players[0].Name = "renamed"
	newID, err := s.Save(ctx, rec, store.WriteCopy, true)
	if err != nil {
		t.Fatalf("replace: %v", err)
	}
	if newID == firstID {
		t.Errorf("replace kept ID %d, want a new row", newID)
	}
	if _, err := s.LoadReplay(ctx, firstID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("old replay still loads: %v", err)
	}
	got, err := s.LoadReplay(ctx, newID)
	if err != nil || got.Players[0].Name != "renamed" {
		t.Errorf("replaced replay = %+v, %v", got.Players, err)
	}
	counts, err := s.Counts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if want := (store.Counts{Replays: 1, Players: 2, BuildEvents: 6, APMMinutes: 6, OK: 1}); counts != want {
		t.Errorf("after replace counts = %+v, want %+v (old rows should cascade away)", counts, want)
	}
}

// TestParseWriteMode checks the accepted --write-mode values and the error
// for anything else.
func TestParseWriteMode(t *testing.T) {
	tests := []struct {
		in      string
		want    store.WriteMode
		wantErr bool
	}{
		{"copy", store.WriteCopy, false},
		{"rows", store.WriteRows, false},
		{"COPY", "", true},
		{"", "", true},
	}
	for _, tt := range tests {
		got, err := store.ParseWriteMode(tt.in)
		if got != tt.want || (err != nil) != tt.wantErr {
			t.Errorf("ParseWriteMode(%q) = %q, %v", tt.in, got, err)
		}
	}
}
