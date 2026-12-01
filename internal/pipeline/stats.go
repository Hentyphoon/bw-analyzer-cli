package pipeline

import (
	"sync/atomic"
	"time"
)

// stats is shared by every worker of one run. Each counter is an
// independent atomic rather than one mutex-guarded struct: workers bump
// them on every replay, and atomics never make a worker wait for another.
type stats struct {
	seen, ok, failed, skipped, duplicates atomic.Int64
	// Cumulative nanoseconds per stage, summed across workers.
	parse, analyze, persist atomic.Int64
}

// Summary describes one finished ingest run.
type Summary struct {
	Seen       int64 // files a worker started on
	OK         int64
	Failed     int64
	Skipped    int64
	Duplicates int64 // already stored; nothing written
	Wall       time.Duration
	// Cumulative time per stage across all workers. With N workers these
	// can add up to about N times the wall time.
	Parse, Analyze, Persist time.Duration
	// Interrupted is set when the run was cancelled (Ctrl-C) before the
	// directory was finished.
	Interrupted bool
}

// Ingested is the number of replays written: ok, failed, and skipped.
// Duplicates are excluded, since they cost one lookup and no write.
func (s Summary) Ingested() int64 {
	return s.OK + s.Failed + s.Skipped
}

// ReplaysPerSecond is Ingested divided by wall time.
func (s Summary) ReplaysPerSecond() float64 {
	if s.Wall <= 0 {
		return 0
	}
	return float64(s.Ingested()) / s.Wall.Seconds()
}

// summary reads every counter into a Summary for a run that took wall.
func (st *stats) summary(wall time.Duration) Summary {
	return Summary{
		Seen:       st.seen.Load(),
		OK:         st.ok.Load(),
		Failed:     st.failed.Load(),
		Skipped:    st.skipped.Load(),
		Duplicates: st.duplicates.Load(),
		Wall:       wall,
		Parse:      time.Duration(st.parse.Load()),
		Analyze:    time.Duration(st.analyze.Load()),
		Persist:    time.Duration(st.persist.Load()),
	}
}
