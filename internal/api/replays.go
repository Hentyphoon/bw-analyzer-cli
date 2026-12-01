package api

import (
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Hentyphoon/bw-analyzer-cli/internal/replay"
	"github.com/Hentyphoon/bw-analyzer-cli/internal/store"
)

// maxUploadBody caps an upload request: the largest replay plus room for
// the multipart form around it.
const maxUploadBody = replay.MaxFileSize + 1<<20

// uploadResult is the response to an accepted upload.
type uploadResult struct {
	ID     int64  `json:"id"`
	Status string `json:"status"` // "ok" for a new replay, "duplicate" for a known one
}

// uploadReplay handles POST /replays: a multipart form with the replay in
// a field named "file". It answers 201 with the new ID, 200 with the
// existing ID when the same bytes were stored before, 422 when the file is
// not a readable replay or not a 1v1 (it is still recorded, as bwa ingest
// would), and 429 when the upload limit is reached.
func (s *Server) uploadReplay(w http.ResponseWriter, r *http.Request) {
	select {
	case s.uploads <- struct{}{}:
		defer func() { <-s.uploads }()
	default:
		writeError(w, http.StatusTooManyRequests, "too many uploads in progress; try again shortly")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxUploadBody)
	if err := r.ParseMultipartForm(maxUploadBody); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeError(w, http.StatusRequestEntityTooLarge, "upload too large: replays are at most 8 MB")
			return
		}
		writeError(w, http.StatusBadRequest, "expected a multipart form with the replay in a field named file")
		return
	}
	defer func() { _ = r.MultipartForm.RemoveAll() }() // temporary files, if any were made

	file, header, err := r.FormFile("file")
	if err != nil {
		writeError(w, http.StatusBadRequest, "expected a multipart form with the replay in a field named file")
		return
	}
	defer func() { _ = file.Close() }() // read-only: a close error loses nothing
	data, err := io.ReadAll(file)
	if err != nil {
		writeError(w, http.StatusBadRequest, "could not read the uploaded file")
		return
	}

	name := filepath.Base(header.Filename)
	if name == "." || name == string(filepath.Separator) {
		name = "upload.rep"
	}
	res, err := s.ingester.IngestBytes(r.Context(), name, data)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	switch {
	case res.Duplicate:
		writeJSON(w, http.StatusOK, uploadResult{ID: res.ID, Status: "duplicate"})
	case res.Status == store.StatusOK:
		writeJSON(w, http.StatusCreated, uploadResult{ID: res.ID, Status: string(res.Status)})
	default:
		writeError(w, http.StatusUnprocessableEntity, "replay "+string(res.Status)+": "+res.Reason)
	}
}

// replayItem is one replay in the list.
type replayItem struct {
	ID              int64        `json:"id"`
	FileName        string       `json:"file_name"`
	Map             string       `json:"map"`
	Matchup         string       `json:"matchup"`
	PlayedAt        *time.Time   `json:"played_at,omitempty"`
	DurationSeconds float64      `json:"duration_seconds"`
	Players         []playerItem `json:"players"`
}

// playerItem is one player of a listed replay.
type playerItem struct {
	Name    string `json:"name"`
	Race    string `json:"race"`
	Result  string `json:"result"`
	Opening string `json:"opening"`
}

// replayList is a page of replays. NextCursor is omitted on the last page.
type replayList struct {
	Items      []replayItem `json:"items"`
	NextCursor string       `json:"next_cursor,omitempty"`
}

// listReplays handles GET /replays with the optional filters matchup, map,
// and player, and keyset pagination through limit and cursor.
func (s *Server) listReplays(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, err := parseLimit(q.Get("limit"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	cursor, err := parseCursor(q.Get("cursor"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	matchup := q.Get("matchup")
	if err := checkMatchup(matchup, false); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	// Ask for one extra row: if it comes back, there is a next page.
	list, err := s.store.ListReplays(r.Context(), store.ReplayFilter{
		Matchup:  matchup,
		Map:      strings.TrimSpace(q.Get("map")),
		Player:   strings.TrimSpace(q.Get("player")),
		BeforeID: cursor,
		Limit:    limit + 1,
	})
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	out := replayList{Items: []replayItem{}}
	if len(list) > limit {
		list = list[:limit]
		out.NextCursor = strconv.FormatInt(list[limit-1].ID, 10)
	}
	for _, rs := range list {
		item := replayItem{
			ID: rs.ID, FileName: rs.FileName, Map: rs.MapName, Matchup: rs.Matchup,
			DurationSeconds: rs.Frames.Seconds(), Players: []playerItem{},
		}
		if !rs.PlayedAt.IsZero() {
			item.PlayedAt = &rs.PlayedAt
		}
		for _, p := range rs.Players {
			item.Players = append(item.Players, playerItem{
				Name: p.Name, Race: string(p.Race), Result: string(p.Result), Opening: p.Opening,
			})
		}
		out.Items = append(out.Items, item)
	}
	writeJSON(w, http.StatusOK, out)
}

// replayDetail is one replay with its players' metrics. Failed and skipped
// replays have a reason and no players; the game fields are omitted for a
// file that never parsed.
type replayDetail struct {
	ID              int64          `json:"id"`
	FileName        string         `json:"file_name"`
	Status          string         `json:"status"`
	Reason          string         `json:"status_reason,omitempty"`
	Map             string         `json:"map,omitempty"`
	Version         string         `json:"version,omitempty"`
	GameType        string         `json:"game_type,omitempty"`
	Matchup         string         `json:"matchup,omitempty"`
	PlayedAt        *time.Time     `json:"played_at,omitempty"`
	DurationSeconds float64        `json:"duration_seconds,omitempty"`
	Players         []playerDetail `json:"players"`
}

// playerDetail is one player's metrics.
type playerDetail struct {
	Name         string  `json:"name"`
	Race         string  `json:"race"`
	OpponentRace string  `json:"opponent_race"`
	Result       string  `json:"result"`
	APM          float64 `json:"apm"`
	EAPM         float64 `json:"eapm"`
	Redundancy   float64 `json:"redundancy"`
	Opening      string  `json:"opening"`
}

// loadReplay reads the {id} path value and loads that replay, answering
// 400 or 404 itself. ok is false when it has already answered.
func (s *Server) loadReplay(w http.ResponseWriter, r *http.Request) (id int64, rec store.Record, ok bool) {
	id, err := parseID(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return 0, store.Record{}, false
	}
	rec, err = s.store.LoadReplay(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "no replay with id "+strconv.FormatInt(id, 10))
		return 0, store.Record{}, false
	}
	if err != nil {
		s.serverError(w, r, err)
		return 0, store.Record{}, false
	}
	return id, rec, true
}

// getReplay handles GET /replays/{id}.
func (s *Server) getReplay(w http.ResponseWriter, r *http.Request) {
	id, rec, ok := s.loadReplay(w, r)
	if !ok {
		return
	}
	out := replayDetail{
		ID: id, FileName: rec.FileName, Status: string(rec.Status), Reason: rec.Reason,
		Matchup: rec.Matchup, Players: []playerDetail{},
	}
	if g := rec.Replay; g != nil {
		out.Map, out.Version, out.GameType = g.MapName, g.Version, g.GameType
		out.DurationSeconds = g.Frames.Seconds()
		if !g.StartTime.IsZero() {
			out.PlayedAt = &g.StartTime
		}
	}
	for _, p := range rec.Players {
		out.Players = append(out.Players, playerDetail{
			Name: p.Name, Race: string(p.Race), OpponentRace: string(p.OpponentRace), Result: string(p.Result),
			APM: p.APM, EAPM: p.EAPM, Redundancy: p.Redundancy, Opening: p.Opening,
		})
	}
	writeJSON(w, http.StatusOK, out)
}

// buildStep is one build order entry. Time is the game time as m:ss.
type buildStep struct {
	Time  string `json:"time"`
	Frame int32  `json:"frame"`
	Kind  string `json:"kind"`
	Name  string `json:"name"`
}

// playerBuild is one player's build order.
type playerBuild struct {
	Name       string      `json:"name"`
	Race       string      `json:"race"`
	Opening    string      `json:"opening"`
	BuildOrder []buildStep `json:"build_order"`
}

// getBuildOrders handles GET /replays/{id}/build-orders. A build order
// lists commands the player issued, not things that finished.
func (s *Server) getBuildOrders(w http.ResponseWriter, r *http.Request) {
	id, rec, ok := s.loadReplay(w, r)
	if !ok {
		return
	}
	players := []playerBuild{}
	for _, p := range rec.Players {
		pb := playerBuild{Name: p.Name, Race: string(p.Race), Opening: p.Opening, BuildOrder: []buildStep{}}
		for _, e := range p.BuildOrder {
			pb.BuildOrder = append(pb.BuildOrder, buildStep{Time: e.Frame.String(), Frame: int32(e.Frame), Kind: e.Kind, Name: e.Name})
		}
		players = append(players, pb)
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "players": players})
}

// minuteJSON is one minute of the APM curve. Each bucket is one minute, so
// its action counts are that minute's APM and EAPM.
type minuteJSON struct {
	Minute int `json:"minute"`
	APM    int `json:"apm"`
	EAPM   int `json:"eapm"`
}

// playerTimeline is one player's APM curve.
type playerTimeline struct {
	Name    string       `json:"name"`
	Race    string       `json:"race"`
	Minutes []minuteJSON `json:"minutes"`
}

// getTimeline handles GET /replays/{id}/timeline.
func (s *Server) getTimeline(w http.ResponseWriter, r *http.Request) {
	id, rec, ok := s.loadReplay(w, r)
	if !ok {
		return
	}
	players := []playerTimeline{}
	for _, p := range rec.Players {
		pt := playerTimeline{Name: p.Name, Race: string(p.Race), Minutes: []minuteJSON{}}
		for _, m := range p.Minutes {
			pt.Minutes = append(pt.Minutes, minuteJSON{Minute: m.Minute, APM: m.Actions, EAPM: m.EffectiveActions})
		}
		players = append(players, pt)
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "players": players})
}
