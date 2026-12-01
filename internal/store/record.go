package store

import (
	"fmt"

	"github.com/Hentyphoon/bw-analyzer-cli/internal/replay"
)

// Status is the outcome of ingesting one replay file.
type Status string

const (
	StatusOK      Status = "ok"
	StatusFailed  Status = "failed"  // unreadable, too large, or not a replay
	StatusSkipped Status = "skipped" // parsed, but not a 1v1 worth analyzing
)

// Record is everything stored for one replay file. Failed and skipped files
// get a Record too, so they are recognized by hash and not retried.
type Record struct {
	Hash     string
	FileName string
	Status   Status
	Reason   string // why it failed or was skipped; empty when ok

	// Replay supplies the map, version, game type, length, and start time.
	// It is nil when the file could not be parsed.
	Replay *replay.Replay

	// Matchup and Players are set only for StatusOK.
	Matchup string
	Players []Player
}

// Player is one competitor of an analyzed replay.
type Player struct {
	InGameID     byte
	Name         string
	Race         replay.Race
	OpponentRace replay.Race
	Result       replay.Result
	APM          float64
	EAPM         float64
	Redundancy   float64
	// Opening is the classifier's label, such as "12 Hatch". Replays
	// ingested before M5 hold an empty string until re-ingested with --force.
	Opening    string
	BuildOrder []BuildEvent
	Minutes    []Minute
}

// BuildEvent is one build order step. It records an order the player
// issued, not something that finished.
type BuildEvent struct {
	Frame replay.Frame
	Kind  string // "structure", "unit", or "research"
	Name  string
}

// Minute is one bucket of the APM curve.
type Minute struct {
	Minute           int
	Actions          int
	EffectiveActions int
}

// WriteMode selects how the two event tables are written.
type WriteMode string

const (
	// WriteRows inserts one row per statement. It is the unoptimized
	// baseline, kept so benchmarks can reproduce it from the same binary.
	WriteRows WriteMode = "rows"
	// WriteCopy streams build events and APM minutes with COPY.
	WriteCopy WriteMode = "copy"
)

// ParseWriteMode validates a --write-mode flag value.
func ParseWriteMode(s string) (WriteMode, error) {
	switch m := WriteMode(s); m {
	case WriteRows, WriteCopy:
		return m, nil
	}
	return "", fmt.Errorf("unknown write mode %q (want %q or %q)", s, WriteRows, WriteCopy)
}
