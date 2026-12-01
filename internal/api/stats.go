package api

import (
	"net/http"
	"strings"

	"github.com/Hentyphoon/bw-analyzer-cli/internal/replay"
	"github.com/Hentyphoon/bw-analyzer-cli/internal/store"
)

// healthz handles GET /healthz: 200 when the database answers a ping,
// 503 when it does not.
func (s *Server) healthz(w http.ResponseWriter, r *http.Request) {
	if err := s.store.Ping(r.Context()); err != nil {
		s.log.Warn("health check: database unreachable", "err", err)
		writeError(w, http.StatusServiceUnavailable, "database unreachable")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// nonMirror are the race pairings /stats/matchups reports, races sorted.
var nonMirror = [][2]replay.Race{
	{replay.Protoss, replay.Terran},
	{replay.Protoss, replay.Zerg},
	{replay.Terran, replay.Zerg},
}

// raceRecord is one race's side of a matchup.
type raceRecord struct {
	Race    string   `json:"race"`
	Wins    int64    `json:"wins"`
	WinRate *float64 `json:"win_rate"`
}

// matchupJSON is one non-mirror matchup. Win rates are over games with a
// known result.
type matchupJSON struct {
	Matchup string       `json:"matchup"`
	Games   int64        `json:"games"`
	Decided int64        `json:"games_with_result"`
	Races   []raceRecord `json:"races"`
}

// matchupStats handles GET /stats/matchups: games and each race's win rate
// in PvT, PvZ, and TvZ, including matchups with no games yet.
func (s *Server) matchupStats(w http.ResponseWriter, r *http.Request) {
	stats, err := s.store.MatchupStats(r.Context())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	byPair := map[[2]replay.Race]store.Tally{}
	for _, m := range stats {
		byPair[[2]replay.Race{m.First, m.Second}] = m.Tally
	}
	items := []matchupJSON{}
	for _, pair := range nonMirror {
		t := byPair[pair]
		// Every decided game is a win for one side, so the second race's
		// wins are the decided games the first race did not win.
		items = append(items, matchupJSON{
			Matchup: string(pair[0]) + "v" + string(pair[1]),
			Games:   t.Games,
			Decided: t.Decided,
			Races: []raceRecord{
				{Race: string(pair[0]), Wins: t.Wins, WinRate: rate(t.Wins, t.Decided)},
				{Race: string(pair[1]), Wins: t.Decided - t.Wins, WinRate: rate(t.Decided-t.Wins, t.Decided)},
			},
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// openingJSON is one opening's frequency and record. Share is this
// opening's games over all games its race played in the matchup (or, in a
// scouting report, over all of the player's games).
type openingJSON struct {
	Race    string   `json:"race"`
	Opening string   `json:"opening"`
	Share   *float64 `json:"share"`
	tallyJSON
}

// openingItems converts opening tallies, computing each share against the
// total games of the same race in the list.
func openingItems(stats []store.OpeningStat) []openingJSON {
	totals := map[replay.Race]int64{}
	for _, o := range stats {
		totals[o.Race] += o.Games
	}
	items := []openingJSON{}
	for _, o := range stats {
		items = append(items, openingJSON{
			Race: string(o.Race), Opening: o.Opening,
			Share: rate(o.Games, totals[o.Race]), tallyJSON: newTally(o.Tally),
		})
	}
	return items
}

// openingStats handles GET /stats/openings?matchup=TvZ: how often each
// opening is played in a matchup and how often it wins, by race.
func (s *Server) openingStats(w http.ResponseWriter, r *http.Request) {
	matchup := r.URL.Query().Get("matchup")
	if err := checkMatchup(matchup, true); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	stats, err := s.store.OpeningStats(r.Context(), matchup)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"matchup": matchup, "items": openingItems(stats)})
}

// scoutingReport is the answer to "what does this player open with against
// my race, and how often does it win?".
type scoutingReport struct {
	Player string `json:"player"`
	Vs     string `json:"vs"`
	tallyJSON
	Openings []openingJSON `json:"openings"`
}

// playerOpenings handles GET /players/{name}/openings?vs=Z: the player's
// openings against that race, most common first. The name is matched
// ignoring letter case; an unknown player gets an empty report.
func (s *Server) playerOpenings(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(r.PathValue("name"))
	if name == "" {
		writeError(w, http.StatusBadRequest, "player name is empty")
		return
	}
	vs, err := parseRace(r.URL.Query().Get("vs"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "vs: "+err.Error())
		return
	}
	stats, err := s.store.PlayerOpenings(r.Context(), name, vs)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	var total store.Tally
	for _, o := range stats {
		total.Games += o.Games
		total.Decided += o.Decided
		total.Wins += o.Wins
	}
	// A player can play more than one race, so the share here is over all
	// of their games against vs, not per race.
	items := openingItems(stats)
	for i := range items {
		items[i].Share = rate(stats[i].Games, total.Games)
	}
	writeJSON(w, http.StatusOK, scoutingReport{
		Player: name, Vs: string(vs), tallyJSON: newTally(total), Openings: items,
	})
}
