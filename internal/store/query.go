package store

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Hentyphoon/bw-analyzer-cli/internal/replay"
)

// ReplayFilter narrows ListReplays. Empty fields match everything.
type ReplayFilter struct {
	Matchup string // exact, such as "PvT"
	Map     string // full map name, compared ignoring letter case
	Player  string // a player in the game, compared ignoring letter case
	// BeforeID is the keyset cursor: only replays with a smaller ID are
	// returned. 0 starts from the newest.
	BeforeID int64
	Limit    int
}

// ReplaySummary is one analyzed replay in a list.
type ReplaySummary struct {
	ID       int64
	FileName string
	MapName  string
	Matchup  string
	Frames   replay.Frame
	PlayedAt time.Time // zero when the replay has no start time
	Players  []PlayerSummary
}

// PlayerSummary is one player of a listed replay.
type PlayerSummary struct {
	Name    string
	Race    replay.Race
	Result  replay.Result
	Opening string
}

// ListReplays returns analyzed (status ok) replays matching f, newest
// first, at most f.Limit of them.
//
// Pagination is by keyset, not offset: the caller passes the smallest ID
// it has seen as BeforeID. A page then costs an index range scan however
// deep it is, and rows ingested meanwhile cannot shift later pages.
func (s *Store) ListReplays(ctx context.Context, f ReplayFilter) ([]ReplaySummary, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, file_name, COALESCE(map_name, ''), COALESCE(matchup, ''),
			COALESCE(frames, 0), played_at
		FROM replays r
		WHERE status = 'ok'
			AND ($1 = '' OR matchup = $1)
			AND ($2 = '' OR lower(map_name) = lower($2))
			AND ($3 = '' OR EXISTS (
				SELECT 1 FROM players p WHERE p.replay_id = r.id AND lower(p.name) = lower($3)))
			AND ($4::bigint = 0 OR id < $4)
		ORDER BY id DESC
		LIMIT $5`,
		f.Matchup, f.Map, f.Player, f.BeforeID, f.Limit)
	if err != nil {
		return nil, fmt.Errorf("listing replays: %w", err)
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (ReplaySummary, error) {
		var (
			rs       ReplaySummary
			frames   int32
			playedAt *time.Time
		)
		err := row.Scan(&rs.ID, &rs.FileName, &rs.MapName, &rs.Matchup, &frames, &playedAt)
		rs.Frames = replay.Frame(frames)
		if playedAt != nil {
			rs.PlayedAt = playedAt.UTC()
		}
		return rs, err
	})
	if err != nil {
		return nil, fmt.Errorf("listing replays: %w", err)
	}
	if len(list) == 0 {
		return list, nil
	}

	// One query for the players of the whole page, not one per replay.
	ids := make([]int64, len(list))
	index := make(map[int64]int, len(list))
	for i, rs := range list {
		ids[i] = rs.ID
		index[rs.ID] = i
	}
	prows, err := s.pool.Query(ctx, `
		SELECT replay_id, name, race, result, opening
		FROM players WHERE replay_id = ANY($1) ORDER BY id`, ids)
	if err != nil {
		return nil, fmt.Errorf("listing players: %w", err)
	}
	var (
		replayID              int64
		ps                    PlayerSummary
		race, result, opening string
	)
	_, err = pgx.ForEachRow(prows, []any{&replayID, &ps.Name, &race, &result, &opening}, func() error {
		ps.Race, ps.Result, ps.Opening = replay.Race(race), replay.Result(result), opening
		i := index[replayID]
		list[i].Players = append(list[i].Players, ps)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("listing players: %w", err)
	}
	return list, nil
}

// Tally counts games, games with a known result, and wins. Win rates divide
// by Decided: games with an unknown result count toward Games only.
type Tally struct {
	Games, Decided, Wins int64
}

// MatchupStat is the tally of one non-mirror race pairing, seen from the
// race that comes first alphabetically: Wins are that race's wins.
type MatchupStat struct {
	First, Second replay.Race // First < Second, such as P and T for PvT
	Tally
}

// MatchupStats tallies every non-mirror matchup that has games.
func (s *Store) MatchupStats(ctx context.Context) ([]MatchupStat, error) {
	// Each game has one player whose race sorts before the opponent's;
	// counting only that player counts every game once, from that side.
	rows, err := s.pool.Query(ctx, `
		SELECT race, opponent_race, count(*),
			count(*) FILTER (WHERE result <> 'unknown'),
			count(*) FILTER (WHERE result = 'win')
		FROM players
		WHERE race < opponent_race
		GROUP BY race, opponent_race
		ORDER BY race, opponent_race`)
	if err != nil {
		return nil, fmt.Errorf("matchup stats: %w", err)
	}
	stats, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (MatchupStat, error) {
		var m MatchupStat
		var first, second string
		err := row.Scan(&first, &second, &m.Games, &m.Decided, &m.Wins)
		m.First, m.Second = replay.Race(first), replay.Race(second)
		return m, err
	})
	if err != nil {
		return nil, fmt.Errorf("matchup stats: %w", err)
	}
	return stats, nil
}

// OpeningStat is the tally of one opening played by one race.
type OpeningStat struct {
	Race    replay.Race
	Opening string
	Tally
}

// OpeningStats tallies every opening played in one matchup, such as "TvZ",
// grouped by the race that played it, most played first within each race.
func (s *Store) OpeningStats(ctx context.Context, matchup string) ([]OpeningStat, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT p.race, p.opening, count(*),
			count(*) FILTER (WHERE p.result <> 'unknown'),
			count(*) FILTER (WHERE p.result = 'win')
		FROM players p JOIN replays r ON r.id = p.replay_id
		WHERE r.matchup = $1
		GROUP BY p.race, p.opening
		ORDER BY p.race, count(*) DESC, p.opening`, matchup)
	if err != nil {
		return nil, fmt.Errorf("opening stats: %w", err)
	}
	return collectOpeningStats(rows)
}

// PlayerOpenings is the scouting report: the openings a player (by name,
// ignoring letter case) used against one race, most played first.
func (s *Store) PlayerOpenings(ctx context.Context, name string, vs replay.Race) ([]OpeningStat, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT race, opening, count(*),
			count(*) FILTER (WHERE result <> 'unknown'),
			count(*) FILTER (WHERE result = 'win')
		FROM players
		WHERE lower(name) = lower($1) AND opponent_race = $2
		GROUP BY race, opening
		ORDER BY count(*) DESC, race, opening`, name, string(vs))
	if err != nil {
		return nil, fmt.Errorf("player openings: %w", err)
	}
	return collectOpeningStats(rows)
}

// collectOpeningStats reads rows of (race, opening, games, decided, wins).
func collectOpeningStats(rows pgx.Rows) ([]OpeningStat, error) {
	stats, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (OpeningStat, error) {
		var o OpeningStat
		var race string
		err := row.Scan(&race, &o.Opening, &o.Games, &o.Decided, &o.Wins)
		o.Race = replay.Race(race)
		return o, err
	})
	if err != nil {
		return nil, fmt.Errorf("reading opening stats: %w", err)
	}
	return stats, nil
}
