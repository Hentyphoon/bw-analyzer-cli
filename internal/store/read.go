package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Hentyphoon/bw-analyzer-cli/internal/replay"
)

// ErrNotFound is returned when no replay has the requested ID.
var ErrNotFound = errors.New("replay not found")

// LoadReplay reads back everything Save wrote for one replay. Players come
// back in the order they were saved, build events by sequence, and minutes
// in order. Floats come back at the REAL (float32) precision they are
// stored with.
func (s *Store) LoadReplay(ctx context.Context, id int64) (Record, error) {
	var (
		rec                                Record
		status                             string
		reason, mapName, version, gameType *string
		matchup                            *string
		frames                             *int32
		playedAt                           *time.Time
	)
	err := s.pool.QueryRow(ctx, `
		SELECT content_hash, file_name, status, status_reason,
			map_name, version, game_type, frames, played_at, matchup
		FROM replays WHERE id = $1`, id,
	).Scan(&rec.Hash, &rec.FileName, &status, &reason,
		&mapName, &version, &gameType, &frames, &playedAt, &matchup)
	if errors.Is(err, pgx.ErrNoRows) {
		return Record{}, ErrNotFound
	}
	if err != nil {
		return Record{}, fmt.Errorf("loading replay %d: %w", id, err)
	}
	rec.Status = Status(status)
	rec.Reason = deref(reason)
	rec.Matchup = deref(matchup)
	if frames != nil {
		r := &replay.Replay{
			MapName:  deref(mapName),
			Version:  deref(version),
			GameType: deref(gameType),
			Frames:   replay.Frame(*frames),
		}
		if playedAt != nil {
			r.StartTime = playedAt.UTC()
		}
		rec.Replay = r
	}

	rows, err := s.pool.Query(ctx, `
		SELECT id, ingame_id, name, race, opponent_race, result, apm, eapm, redundancy, opening
		FROM players WHERE replay_id = $1 ORDER BY id`, id)
	if err != nil {
		return Record{}, fmt.Errorf("loading players: %w", err)
	}
	type playerRow struct {
		id int64
		p  Player
	}
	players, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (playerRow, error) {
		var (
			pr                    playerRow
			ingameID              int16
			race, oppRace, result string
			apm, eapm, redundancy float32
		)
		err := row.Scan(&pr.id, &ingameID, &pr.p.Name, &race, &oppRace, &result,
			&apm, &eapm, &redundancy, &pr.p.Opening)
		pr.p.InGameID = byte(ingameID)
		pr.p.Race, pr.p.OpponentRace = replay.Race(race), replay.Race(oppRace)
		pr.p.Result = replay.Result(result)
		pr.p.APM, pr.p.EAPM, pr.p.Redundancy = float64(apm), float64(eapm), float64(redundancy)
		return pr, err
	})
	if err != nil {
		return Record{}, fmt.Errorf("loading players: %w", err)
	}

	for _, pr := range players {
		p := pr.p
		if p.BuildOrder, err = loadBuildOrder(ctx, s, pr.id); err != nil {
			return Record{}, err
		}
		if p.Minutes, err = loadMinutes(ctx, s, pr.id); err != nil {
			return Record{}, err
		}
		rec.Players = append(rec.Players, p)
	}
	return rec, nil
}

// loadBuildOrder reads one player's build events in sequence order.
func loadBuildOrder(ctx context.Context, s *Store, playerID int64) ([]BuildEvent, error) {
	rows, err := s.pool.Query(ctx,
		"SELECT frame, kind, name FROM build_events WHERE player_id = $1 ORDER BY seq", playerID)
	if err != nil {
		return nil, fmt.Errorf("loading build order: %w", err)
	}
	events, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (BuildEvent, error) {
		var e BuildEvent
		var frame int32
		err := row.Scan(&frame, &e.Kind, &e.Name)
		e.Frame = replay.Frame(frame)
		return e, err
	})
	if err != nil {
		return nil, fmt.Errorf("loading build order: %w", err)
	}
	return events, nil
}

// loadMinutes reads one player's APM curve in minute order.
func loadMinutes(ctx context.Context, s *Store, playerID int64) ([]Minute, error) {
	rows, err := s.pool.Query(ctx,
		"SELECT minute, actions, effective_actions FROM apm_minutes WHERE player_id = $1 ORDER BY minute", playerID)
	if err != nil {
		return nil, fmt.Errorf("loading APM minutes: %w", err)
	}
	minutes, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Minute, error) {
		var m Minute
		var minute, actions, eff int32
		err := row.Scan(&minute, &actions, &eff)
		m.Minute, m.Actions, m.EffectiveActions = int(minute), int(actions), int(eff)
		return m, err
	})
	if err != nil {
		return nil, fmt.Errorf("loading APM minutes: %w", err)
	}
	return minutes, nil
}

// deref returns *s, or "" for a NULL column.
func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// IDByHash returns the ID of the stored replay with this content hash.
func (s *Store) IDByHash(ctx context.Context, hash string) (int64, error) {
	var id int64
	err := s.pool.QueryRow(ctx, "SELECT id FROM replays WHERE content_hash = $1", hash).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, fmt.Errorf("looking up hash: %w", err)
	}
	return id, nil
}
