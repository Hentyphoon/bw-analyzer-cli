package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Hentyphoon/bw-analyzer-cli/internal/parser"
	"github.com/Hentyphoon/bw-analyzer-cli/internal/pipeline"
	"github.com/Hentyphoon/bw-analyzer-cli/internal/replay"
	"github.com/Hentyphoon/bw-analyzer-cli/internal/store"
	"github.com/Hentyphoon/bw-analyzer-cli/internal/store/storetest"
)

// seedPlayer is one player of a seeded game.
type seedPlayer struct {
	name    string
	race    replay.Race
	result  replay.Result
	opening string
}

// seedGame saves one analyzed 1v1 and returns its ID.
func seedGame(t *testing.T, s *store.Store, hash, mapName string, a, b seedPlayer) int64 {
	t.Helper()
	player := func(id byte, p seedPlayer, opp replay.Race) store.Player {
		return store.Player{
			InGameID: id, Name: p.name, Race: p.race, OpponentRace: opp, Result: p.result,
			APM: 250, EAPM: 180, Redundancy: 0.25, Opening: p.opening,
			BuildOrder: []store.BuildEvent{{Frame: replay.FrameAt(time.Minute), Kind: "structure", Name: "First Building"}},
			Minutes:    []store.Minute{{Minute: 0, Actions: 100, EffectiveActions: 80}, {Minute: 1, Actions: 200, EffectiveActions: 150}},
		}
	}
	races := []string{string(a.race), string(b.race)}
	if races[0] > races[1] {
		races[0], races[1] = races[1], races[0]
	}
	rec := store.Record{
		Hash: hash, FileName: hash + ".rep", Status: store.StatusOK, Matchup: races[0] + "v" + races[1],
		Replay: &replay.Replay{MapName: mapName, Version: "1.21+", GameType: "Melee", Frames: replay.FrameAt(12 * time.Minute),
			StartTime: time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)},
		Players: []store.Player{player(0, a, b.race), player(1, b, a.race)},
	}
	id, err := s.Save(context.Background(), rec, store.WriteCopy, false)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// getJSON sends a GET, checks the status, and decodes the body into v.
func getJSON(t *testing.T, h http.Handler, target string, wantCode int, v any) {
	t.Helper()
	code, body := do(t, h, http.MethodGet, target, nil, "")
	if code != wantCode {
		t.Fatalf("GET %s: status %d, want %d (body %s)", target, code, wantCode, body)
	}
	if v != nil {
		if err := json.Unmarshal([]byte(body), v); err != nil {
			t.Fatalf("GET %s: decoding %s: %v", target, body, err)
		}
	}
}

// TestAPIAgainstDatabase seeds three games and a failed file, then checks
// every read endpoint against a real database.
func TestAPIAgainstDatabase(t *testing.T) {
	s := storetest.Open(t, 4)
	ctx := context.Background()
	alice := func(res replay.Result) seedPlayer { return seedPlayer{"Alice", replay.Protoss, res, "Forge FE"} }
	r1 := seedGame(t, s, "h1", "Fighting Spirit", alice(replay.Win), seedPlayer{"Bob", replay.Terran, replay.Loss, "1 Rax FE"})
	r2 := seedGame(t, s, "h2", "Circuit Breaker", alice(replay.Loss), seedPlayer{"Carol", replay.Terran, replay.Win, "14 CC"})
	r3 := seedGame(t, s, "h3", "Fighting Spirit", seedPlayer{"bob", replay.Terran, replay.ResultUnknown, "2 Rax"},
		seedPlayer{"Dave", replay.Zerg, replay.ResultUnknown, "12 Hatch"})
	failedID, err := s.Save(ctx, store.Record{Hash: "bad", FileName: "bad.rep", Status: store.StatusFailed, Reason: "invalid replay"}, store.WriteCopy, false)
	if err != nil {
		t.Fatal(err)
	}
	h := New(s, nil, quietLog(), 1).Handler()

	t.Run("list newest first, analyzed only", func(t *testing.T) {
		var got replayList
		getJSON(t, h, "/replays", http.StatusOK, &got)
		if len(got.Items) != 3 || got.Items[0].ID != r3 || got.Items[2].ID != r1 || got.NextCursor != "" {
			t.Fatalf("items = %+v, cursor %q", got.Items, got.NextCursor)
		}
		first := got.Items[2]
		if first.Map != "Fighting Spirit" || first.Matchup != "PvT" || len(first.Players) != 2 ||
			first.Players[0].Opening != "Forge FE" || first.DurationSeconds != replay.FrameAt(12*time.Minute).Seconds() {
			t.Errorf("first game = %+v", first)
		}
	})

	t.Run("pagination", func(t *testing.T) {
		var page1, page2 replayList
		getJSON(t, h, "/replays?limit=2", http.StatusOK, &page1)
		if len(page1.Items) != 2 || page1.NextCursor == "" {
			t.Fatalf("page 1 = %+v", page1)
		}
		getJSON(t, h, "/replays?limit=2&cursor="+page1.NextCursor, http.StatusOK, &page2)
		if len(page2.Items) != 1 || page2.Items[0].ID != r1 || page2.NextCursor != "" {
			t.Errorf("page 2 = %+v", page2)
		}
	})

	t.Run("filters", func(t *testing.T) {
		tests := []struct {
			query string
			want  int
		}{
			{"matchup=PvT", 2},
			{"matchup=TvZ", 1},
			{"matchup=ZvZ", 0},
			{"map=fighting%20spirit", 2},
			{"player=ALICE", 2},
			{"player=Bob", 2}, // "Bob" and "bob" are one player
			{"player=Bob&matchup=TvZ", 1},
		}
		for _, tt := range tests {
			var got replayList
			getJSON(t, h, "/replays?"+tt.query, http.StatusOK, &got)
			if len(got.Items) != tt.want {
				t.Errorf("%s: %d items, want %d", tt.query, len(got.Items), tt.want)
			}
		}
	})

	t.Run("detail", func(t *testing.T) {
		var got replayDetail
		getJSON(t, h, "/replays/"+itoa(r1), http.StatusOK, &got)
		if got.Status != "ok" || got.Map != "Fighting Spirit" || len(got.Players) != 2 ||
			got.Players[1].Name != "Bob" || got.Players[1].OpponentRace != "P" || got.Players[1].Opening != "1 Rax FE" {
			t.Errorf("detail = %+v", got)
		}
		var failed replayDetail
		getJSON(t, h, "/replays/"+itoa(failedID), http.StatusOK, &failed)
		if failed.Status != "failed" || failed.Reason != "invalid replay" || len(failed.Players) != 0 || failed.Map != "" {
			t.Errorf("failed replay detail = %+v", failed)
		}
		getJSON(t, h, "/replays/999999", http.StatusNotFound, nil)
	})

	t.Run("build orders and timeline", func(t *testing.T) {
		var builds struct{ Players []playerBuild }
		getJSON(t, h, "/replays/"+itoa(r2)+"/build-orders", http.StatusOK, &builds)
		if len(builds.Players) != 2 || builds.Players[0].BuildOrder[0].Time != "1:00" || builds.Players[0].Opening != "Forge FE" {
			t.Errorf("build orders = %+v", builds)
		}
		var timeline struct{ Players []playerTimeline }
		getJSON(t, h, "/replays/"+itoa(r2)+"/timeline", http.StatusOK, &timeline)
		if len(timeline.Players) != 2 || len(timeline.Players[1].Minutes) != 2 || timeline.Players[1].Minutes[1] != (minuteJSON{Minute: 1, APM: 200, EAPM: 150}) {
			t.Errorf("timeline = %+v", timeline)
		}
	})

	t.Run("matchup stats", func(t *testing.T) {
		var got struct{ Items []matchupJSON }
		getJSON(t, h, "/stats/matchups", http.StatusOK, &got)
		byName := map[string]matchupJSON{}
		for _, m := range got.Items {
			byName[m.Matchup] = m
		}
		pvt, pvz, tvz := byName["PvT"], byName["PvZ"], byName["TvZ"]
		if len(got.Items) != 3 || pvt.Games != 2 || pvt.Decided != 2 || pvt.Races[0].Wins != 1 || *pvt.Races[1].WinRate != 0.5 {
			t.Errorf("PvT = %+v", pvt)
		}
		if pvz.Games != 0 || pvz.Races[0].WinRate != nil {
			t.Errorf("PvZ with no games = %+v", pvz)
		}
		if tvz.Games != 1 || tvz.Decided != 0 || tvz.Races[0].WinRate != nil {
			t.Errorf("TvZ with an unknown result = %+v", tvz)
		}
	})

	t.Run("opening stats", func(t *testing.T) {
		var got struct {
			Matchup string
			Items   []openingJSON
		}
		getJSON(t, h, "/stats/openings?matchup=PvT", http.StatusOK, &got)
		if len(got.Items) != 3 {
			t.Fatalf("items = %+v", got.Items)
		}
		forge := got.Items[0]
		if forge.Race != "P" || forge.Opening != "Forge FE" || forge.Games != 2 || forge.Wins != 1 || *forge.Share != 1 || *forge.WinRate != 0.5 {
			t.Errorf("Forge FE = %+v", forge)
		}
		if terran := got.Items[1]; terran.Race != "T" || *terran.Share != 0.5 {
			t.Errorf("first Terran opening = %+v", terran)
		}
	})

	t.Run("scouting report", func(t *testing.T) {
		var alice scoutingReport
		getJSON(t, h, "/players/alice/openings?vs=T", http.StatusOK, &alice)
		if alice.Games != 2 || alice.Decided != 2 || alice.Wins != 1 || len(alice.Openings) != 1 ||
			alice.Openings[0].Opening != "Forge FE" || *alice.Openings[0].Share != 1 {
			t.Errorf("alice vs T = %+v", alice)
		}
		var bob scoutingReport
		getJSON(t, h, "/players/BOB/openings?vs=Z", http.StatusOK, &bob)
		if bob.Games != 1 || bob.Decided != 0 || bob.WinRate != nil || bob.Openings[0].Opening != "2 Rax" {
			t.Errorf("bob vs Z = %+v", bob)
		}
		var nobody scoutingReport
		getJSON(t, h, "/players/nobody/openings?vs=P", http.StatusOK, &nobody)
		if nobody.Games != 0 || len(nobody.Openings) != 0 {
			t.Errorf("unknown player = %+v", nobody)
		}
	})

	t.Run("healthz", func(t *testing.T) {
		getJSON(t, h, "/healthz", http.StatusOK, nil)
	})
}

// TestUploadAgainstDatabase uploads through the real ingester and parser:
// a file that is not a replay is 422 and still recorded; with the screp
// sample present, a real replay is 201, the same bytes again are 200, and
// the scouting report then finds the uploaded player.
func TestUploadAgainstDatabase(t *testing.T) {
	s := storetest.Open(t, 4)
	in := pipeline.New(parser.Screp{}, s, quietLog(), pipeline.Config{})
	h := New(s, in, quietLog(), 2).Handler()

	body, ct := multipartFile(t, "file", "notes.rep", []byte("not a replay"))
	if code, resp := do(t, h, http.MethodPost, "/replays", body, ct); code != http.StatusUnprocessableEntity || !strings.Contains(resp, "invalid replay") {
		t.Errorf("garbage upload: %d %s", code, resp)
	}
	counts, err := s.Counts(context.Background())
	if err != nil || counts.Failed != 1 {
		t.Errorf("garbage upload should be recorded as failed: %+v, %v", counts, err)
	}

	data, err := os.ReadFile("../../testdata/replays/screp_shieldbattery_zvt.rep")
	if err != nil {
		t.Skipf("screp sample not present; skipping the real-replay upload: %v", err)
	}
	body, ct = multipartFile(t, "file", "zvt.rep", data)
	code, resp := do(t, h, http.MethodPost, "/replays", body, ct)
	var created uploadResult
	if code != http.StatusCreated || json.Unmarshal([]byte(resp), &created) != nil || created.ID == 0 {
		t.Fatalf("real upload: %d %s", code, resp)
	}
	body, ct = multipartFile(t, "file", "copy.rep", data)
	if code, resp := do(t, h, http.MethodPost, "/replays", body, ct); code != http.StatusOK || !strings.Contains(resp, `"id":`+itoa(created.ID)) {
		t.Errorf("duplicate upload: %d %s", code, resp)
	}
	var report scoutingReport
	getJSON(t, h, "/players/"+url.PathEscape("[z]home")+"/openings?vs=T", http.StatusOK, &report)
	if report.Games != 1 || report.Wins != 0 || report.Openings[0].Opening != "12 Hatch" {
		t.Errorf("scouting report after upload = %+v", report)
	}
}

// itoa formats an ID for a URL.
func itoa(id int64) string { return strconv.FormatInt(id, 10) }
