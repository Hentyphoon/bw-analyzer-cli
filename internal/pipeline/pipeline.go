// Package pipeline runs concurrent ingest: one producer walks a directory
// and N workers read, parse, analyze, and persist each replay.
//
//	walk dir --> bounded channel (cap 2 x workers) --> N workers --> Postgres
package pipeline

import (
	"context"
	"fmt"
	"log/slog"
	"runtime"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/Hentyphoon/bw-analyzer-cli/internal/parser"
	"github.com/Hentyphoon/bw-analyzer-cli/internal/store"
)

// Store is what the pipeline needs from persistence. *store.Store
// implements it; tests substitute a fake to exercise cancellation and
// failure isolation without a database.
type Store interface {
	IDByHash(ctx context.Context, hash string) (int64, error)
	Save(ctx context.Context, rec store.Record, mode store.WriteMode, replace bool) (int64, error)
}

// Config controls one ingest run.
type Config struct {
	// Workers is the number of concurrent workers; 0 means runtime.NumCPU().
	Workers int
	// WriteMode selects rows (baseline) or copy for the event tables.
	WriteMode store.WriteMode
	// Timeout bounds the database work for one replay; 0 means 30 s.
	Timeout time.Duration
	// Force re-ingests replays whose hash is already stored.
	Force bool
}

// Ingester turns replay files into stored records. It is safe for
// concurrent use: Run's workers and API uploads share one Ingester.
type Ingester struct {
	parser parser.Parser
	store  Store
	log    *slog.Logger
	cfg    Config
}

// New returns an Ingester. Zero values in cfg get their defaults.
func New(p parser.Parser, s Store, log *slog.Logger, cfg Config) *Ingester {
	if cfg.Workers <= 0 {
		cfg.Workers = runtime.NumCPU()
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 30 * time.Second
	}
	if cfg.WriteMode == "" {
		cfg.WriteMode = store.WriteCopy
	}
	return &Ingester{parser: p, store: s, log: log, cfg: cfg}
}

// Workers reports the worker count Run uses, after defaults.
func (in *Ingester) Workers() int { return in.cfg.Workers }

// Run ingests every .rep file under dir and returns a summary.
//
// Concurrency, step by step:
//
//   - One producer goroutine walks dir and sends paths into a channel that
//     holds 2 x Workers paths. When the workers fall behind, the channel
//     fills and the producer blocks on its next send. That is the
//     backpressure: the walk never runs far ahead of the work, so memory
//     stays flat however large the directory is.
//   - Workers goroutines take paths from the channel, one replay at a
//     time. A bounded pool, rather than one goroutine per file, keeps the
//     number of replays in memory and database connections in use fixed.
//   - All goroutines belong to an errgroup. A worker returns an error only
//     for a fatal condition such as a lost database; a bad replay is
//     recorded as failed and the worker moves on. The first fatal error
//     cancels the group's context, which stops the producer and the
//     other workers.
//   - When ctx is cancelled (Ctrl-C), the producer stops sending and each
//     worker finishes the replay it holds, then exits without taking
//     another. Run then returns the summary with Interrupted set and no
//     error: an interrupted run is not a failure.
func (in *Ingester) Run(ctx context.Context, dir string) (Summary, error) {
	start := time.Now()
	st := &stats{}
	g, gctx := errgroup.WithContext(ctx)
	paths := make(chan string, 2*in.cfg.Workers)

	g.Go(func() error {
		defer close(paths) // lets workers' range loops end once the walk is done
		return walk(gctx, in.log, dir, paths)
	})
	for range in.cfg.Workers {
		g.Go(func() error {
			for path := range paths {
				// Between files is where cancellation takes effect: parsing
				// a replay cannot be interrupted, so a worker finishes the
				// one in hand and then stops here.
				if gctx.Err() != nil {
					return nil
				}
				if err := in.ingestFile(gctx, path, st); err != nil {
					return err
				}
			}
			return nil
		})
	}
	err := g.Wait()

	sum := st.summary(time.Since(start))
	if ctx.Err() != nil {
		// Cancelled from outside: the producer's context.Canceled is
		// expected, not fatal.
		sum.Interrupted = true
		return sum, nil
	}
	if err != nil {
		return sum, fmt.Errorf("ingest stopped: %w", err)
	}
	return sum, nil
}
