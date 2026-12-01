package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// ErrDuplicate is returned by Save when the replay's hash is already
// stored and replace is false.
var ErrDuplicate = errors.New("replay already stored")

// HasHash reports whether a replay with this content hash is stored.
func (s *Store) HasHash(ctx context.Context, hash string) (bool, error) {
	var exists bool
	err := s.pool.QueryRow(ctx,
		"SELECT EXISTS (SELECT 1 FROM replays WHERE content_hash = $1)", hash,
	).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("checking hash: %w", err)
	}
	return exists, nil
}

// Save writes one replay and everything under it in a single transaction,
// and returns the new replay ID. With replace, any stored replay with the
// same hash is deleted first (its rows cascade). Without it, a stored hash
// gives ErrDuplicate: the unique constraint on content_hash settles the
// race where two workers save the same file at once.
func (s *Store) Save(ctx context.Context, rec Record, mode WriteMode, replace bool) (int64, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("starting transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }() // no-op after a successful Commit

	if replace {
		if _, err := tx.Exec(ctx, "DELETE FROM replays WHERE content_hash = $1", rec.Hash); err != nil {
			return 0, fmt.Errorf("deleting old replay: %w", err)
		}
	}

	replayID, err := insertReplay(ctx, tx, rec)
	if err != nil {
		return 0, err
	}
	for _, p := range rec.Players {
		playerID, err := insertPlayer(ctx, tx, replayID, p)
		if err != nil {
			return 0, err
		}
		if err := writeEvents(ctx, tx, mode, playerID, p); err != nil {
			return 0, err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("committing replay: %w", err)
	}
	return replayID, nil
}

// insertReplay inserts the replays row and returns its ID, or ErrDuplicate
// when the hash is already stored.
func insertReplay(ctx context.Context, tx pgx.Tx, rec Record) (int64, error) {
	// Columns describing the game stay NULL for a file that never parsed.
	var mapName, version, gameType, matchup, reason, playedAt, frames any
	if r := rec.Replay; r != nil {
		mapName, version, gameType, frames = r.MapName, r.Version, r.GameType, int32(r.Frames)
		if !r.StartTime.IsZero() {
			playedAt = r.StartTime
		}
	}
	if rec.Matchup != "" {
		matchup = rec.Matchup
	}
	if rec.Reason != "" {
		reason = rec.Reason
	}

	var id int64
	err := tx.QueryRow(ctx, `
		INSERT INTO replays (content_hash, file_name, status, status_reason,
			map_name, version, game_type, frames, played_at, matchup)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		ON CONFLICT (content_hash) DO NOTHING
		RETURNING id`,
		rec.Hash, rec.FileName, string(rec.Status), reason,
		mapName, version, gameType, frames, playedAt, matchup,
	).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrDuplicate // the conflict clause inserted nothing
	}
	if err != nil {
		return 0, fmt.Errorf("inserting replay: %w", err)
	}
	return id, nil
}

// insertPlayer inserts one players row and returns its ID.
func insertPlayer(ctx context.Context, tx pgx.Tx, replayID int64, p Player) (int64, error) {
	var id int64
	err := tx.QueryRow(ctx, `
		INSERT INTO players (replay_id, ingame_id, name, race, opponent_race,
			result, apm, eapm, redundancy, opening)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		RETURNING id`,
		replayID, int16(p.InGameID), p.Name, string(p.Race), string(p.OpponentRace),
		string(p.Result), float32(p.APM), float32(p.EAPM), float32(p.Redundancy), p.Opening,
	).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("inserting player %q: %w", p.Name, err)
	}
	return id, nil
}

// writeEvents writes a player's build order and APM curve, which are most
// of the rows in a replay: a few hundred build events and one row per game
// minute, against one replay row and two player rows.
func writeEvents(ctx context.Context, tx pgx.Tx, mode WriteMode, playerID int64, p Player) error {
	events := make([][]any, len(p.BuildOrder))
	for i, e := range p.BuildOrder {
		events[i] = []any{playerID, int32(i), int32(e.Frame), e.Kind, e.Name}
	}
	minutes := make([][]any, len(p.Minutes))
	for i, m := range p.Minutes {
		minutes[i] = []any{playerID, int32(m.Minute), int32(m.Actions), int32(m.EffectiveActions)}
	}

	switch mode {
	case WriteCopy:
		// COPY streams all rows in one round trip instead of one per row.
		if _, err := tx.CopyFrom(ctx, pgx.Identifier{"build_events"},
			[]string{"player_id", "seq", "frame", "kind", "name"}, pgx.CopyFromRows(events)); err != nil {
			return fmt.Errorf("copying build events: %w", err)
		}
		if _, err := tx.CopyFrom(ctx, pgx.Identifier{"apm_minutes"},
			[]string{"player_id", "minute", "actions", "effective_actions"}, pgx.CopyFromRows(minutes)); err != nil {
			return fmt.Errorf("copying APM minutes: %w", err)
		}
	case WriteRows:
		for _, row := range events {
			if _, err := tx.Exec(ctx,
				"INSERT INTO build_events (player_id, seq, frame, kind, name) VALUES ($1, $2, $3, $4, $5)",
				row...); err != nil {
				return fmt.Errorf("inserting build event: %w", err)
			}
		}
		for _, row := range minutes {
			if _, err := tx.Exec(ctx,
				"INSERT INTO apm_minutes (player_id, minute, actions, effective_actions) VALUES ($1, $2, $3, $4)",
				row...); err != nil {
				return fmt.Errorf("inserting APM minute: %w", err)
			}
		}
	default:
		return fmt.Errorf("unknown write mode %q", mode)
	}
	return nil
}

// Counts is the number of rows in each table.
type Counts struct {
	Replays, Players, BuildEvents, APMMinutes int64
	OK, Failed, Skipped                       int64 // replays by status
}

// Counts returns current row counts. Tests use it to check that a second
// ingest of the same files adds nothing.
func (s *Store) Counts(ctx context.Context) (Counts, error) {
	var c Counts
	err := s.pool.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM replays),
		(SELECT count(*) FROM players),
		(SELECT count(*) FROM build_events),
		(SELECT count(*) FROM apm_minutes),
		(SELECT count(*) FROM replays WHERE status = 'ok'),
		(SELECT count(*) FROM replays WHERE status = 'failed'),
		(SELECT count(*) FROM replays WHERE status = 'skipped')`,
	).Scan(&c.Replays, &c.Players, &c.BuildEvents, &c.APMMinutes, &c.OK, &c.Failed, &c.Skipped)
	if err != nil {
		return Counts{}, fmt.Errorf("counting rows: %w", err)
	}
	return c, nil
}
