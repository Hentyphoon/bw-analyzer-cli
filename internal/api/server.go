package api

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/Hentyphoon/bw-analyzer-cli/internal/pipeline"
	"github.com/Hentyphoon/bw-analyzer-cli/internal/replay"
	"github.com/Hentyphoon/bw-analyzer-cli/internal/store"
)

// Store is what the API reads from the database. *store.Store implements
// it; tests of request validation use a fake.
type Store interface {
	Ping(ctx context.Context) error
	ListReplays(ctx context.Context, f store.ReplayFilter) ([]store.ReplaySummary, error)
	LoadReplay(ctx context.Context, id int64) (store.Record, error)
	MatchupStats(ctx context.Context) ([]store.MatchupStat, error)
	OpeningStats(ctx context.Context, matchup string) ([]store.OpeningStat, error)
	PlayerOpenings(ctx context.Context, name string, vs replay.Race) ([]store.OpeningStat, error)
}

// Ingester stores one uploaded replay. *pipeline.Ingester implements it,
// so an upload goes through exactly the same steps as bwa ingest.
type Ingester interface {
	IngestBytes(ctx context.Context, fileName string, data []byte) (pipeline.Result, error)
}

// Server holds the API's dependencies. Build one with New and serve
// Handler().
type Server struct {
	store    Store
	ingester Ingester
	log      *slog.Logger
	// uploads is a semaphore with one slot per upload allowed at once.
	// Parsing is CPU work and each upload holds a replay in memory and a
	// database connection, so the number in flight is capped. A full
	// semaphore answers 429 at once rather than queueing: a client waiting
	// on an unknown queue is worse than one told to retry.
	uploads chan struct{}
}

// New returns a Server that allows at most maxUploads uploads at once.
func New(s Store, in Ingester, log *slog.Logger, maxUploads int) *Server {
	return &Server{store: s, ingester: in, log: log, uploads: make(chan struct{}, max(1, maxUploads))}
}

// Handler returns the routed API wrapped in its middleware: request
// logging on the outside, so it also logs the 500s that panic recovery
// produces.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.healthz)
	mux.HandleFunc("POST /replays", s.uploadReplay)
	mux.HandleFunc("GET /replays", s.listReplays)
	mux.HandleFunc("GET /replays/{id}", s.getReplay)
	mux.HandleFunc("GET /replays/{id}/build-orders", s.getBuildOrders)
	mux.HandleFunc("GET /replays/{id}/timeline", s.getTimeline)
	mux.HandleFunc("GET /stats/matchups", s.matchupStats)
	mux.HandleFunc("GET /stats/openings", s.openingStats)
	mux.HandleFunc("GET /players/{name}/openings", s.playerOpenings)
	return s.logRequests(s.recoverPanics(mux))
}

// ShutdownTimeout is how long Serve waits for requests in flight to finish
// after it is told to stop.
const ShutdownTimeout = 10 * time.Second

// Serve answers requests on ln until ctx is cancelled (bwa serve cancels
// it on SIGINT or SIGTERM), then shuts down gracefully: it stops accepting
// connections and waits up to ShutdownTimeout for requests in flight. It
// returns nil after a clean shutdown.
//
// The timeouts stop a slow or stalled client from holding a connection
// forever. The write timeout is long enough for an upload to be parsed and
// saved.
func Serve(ctx context.Context, ln net.Listener, h http.Handler, log *slog.Logger) error {
	srv := &http.Server{
		Handler:           h,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelWarn),
	}

	// Two goroutines, both owned by the errgroup: one serves, one waits
	// for the stop signal and shuts the server down. If serving fails
	// first (the listener breaks), gctx is cancelled, so the second one
	// does not wait forever.
	g, gctx := errgroup.WithContext(ctx)
	g.Go(func() error {
		if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	})
	g.Go(func() error {
		<-gctx.Done()
		log.Info("shutting down", "timeout", ShutdownTimeout)
		// The shutdown deadline is new: ctx is already cancelled.
		shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), ShutdownTimeout)
		defer cancel()
		return srv.Shutdown(shutdownCtx)
	})
	return g.Wait()
}
