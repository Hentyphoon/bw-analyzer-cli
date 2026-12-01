package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/Hentyphoon/bw-analyzer-cli/internal/replay"
	"github.com/Hentyphoon/bw-analyzer-cli/internal/store"
)

// errorBody is the JSON shape of every error response.
type errorBody struct {
	Error string `json:"error"`
}

// writeJSON writes v as JSON with the given status. The status is sent
// before encoding, so an encoding failure can only be logged by the caller;
// the response types here are plain structs that always encode.
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v) // a write error means the client went away
}

// writeError writes {"error": msg} with the given status.
func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, errorBody{Error: msg})
}

// serverError logs an unexpected error and answers 500 without exposing it.
func (s *Server) serverError(w http.ResponseWriter, r *http.Request, err error) {
	s.log.Error("request failed", "method", r.Method, "path", r.URL.Path, "err", err)
	writeError(w, http.StatusInternalServerError, "internal error")
}

// Paging limits for list endpoints (PLAN.md section 11).
const (
	defaultLimit = 20
	maxLimit     = 100
)

// validMatchups are the six matchup names, races sorted alphabetically.
var validMatchups = []string{"PvP", "PvT", "PvZ", "TvT", "TvZ", "ZvZ"}

// The parse and check helpers below validate request input. Their errors
// are written for the client, and handlers answer them with 400.

// parseID reads a positive integer ID from a path value.
func parseID(s string) (int64, error) {
	id, err := strconv.ParseInt(s, 10, 64)
	if err != nil || id <= 0 {
		return 0, fmt.Errorf("invalid replay id %q: want a positive integer", s)
	}
	return id, nil
}

// parseLimit reads the limit query parameter: defaultLimit when absent,
// otherwise an integer from 1 to maxLimit.
func parseLimit(s string) (int, error) {
	if s == "" {
		return defaultLimit, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 || n > maxLimit {
		return 0, fmt.Errorf("invalid limit %q: want an integer from 1 to %d", s, maxLimit)
	}
	return n, nil
}

// parseCursor reads the cursor query parameter: the ID of the last item on
// the previous page, or 0 for the first page.
func parseCursor(s string) (int64, error) {
	if s == "" {
		return 0, nil
	}
	id, err := strconv.ParseInt(s, 10, 64)
	if err != nil || id <= 0 {
		return 0, fmt.Errorf("invalid cursor %q", s)
	}
	return id, nil
}

// checkMatchup accepts one of the six matchup names, or "" when optional.
func checkMatchup(s string, required bool) error {
	if s == "" && !required {
		return nil
	}
	if !slices.Contains(validMatchups, s) {
		return fmt.Errorf("invalid matchup %q: want one of %s", s, strings.Join(validMatchups, ", "))
	}
	return nil
}

// parseRace reads a race letter: T, P, or Z.
func parseRace(s string) (replay.Race, error) {
	switch r := replay.Race(s); r {
	case replay.Terran, replay.Protoss, replay.Zerg:
		return r, nil
	}
	return "", fmt.Errorf("invalid race %q: want T, P, or Z", s)
}

// tallyJSON is a win-loss tally as the API reports it. WinRate is wins over
// games with a known result, and null when there are none.
type tallyJSON struct {
	Games   int64    `json:"games"`
	Decided int64    `json:"games_with_result"`
	Wins    int64    `json:"wins"`
	WinRate *float64 `json:"win_rate"`
}

// newTally converts a store tally, computing the win rate.
func newTally(t store.Tally) tallyJSON {
	return tallyJSON{Games: t.Games, Decided: t.Decided, Wins: t.Wins, WinRate: rate(t.Wins, t.Decided)}
}

// rate returns part over whole, or nil when whole is 0.
func rate(part, whole int64) *float64 {
	if whole == 0 {
		return nil
	}
	r := float64(part) / float64(whole)
	return &r
}
