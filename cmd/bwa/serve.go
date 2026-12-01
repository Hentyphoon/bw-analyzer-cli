package main

import (
	"errors"
	"flag"
	"io"
	"log/slog"
	"net"
	"runtime"
	"time"

	"github.com/Hentyphoon/bw-analyzer-cli/internal/api"
	"github.com/Hentyphoon/bw-analyzer-cli/internal/parser"
	"github.com/Hentyphoon/bw-analyzer-cli/internal/pipeline"
	"github.com/Hentyphoon/bw-analyzer-cli/internal/store"
)

// runServe implements bwa serve: it opens the database, starts the HTTP
// API, and on Ctrl-C or SIGTERM shuts down gracefully, letting requests in
// flight finish for up to api.ShutdownTimeout.
func runServe(args []string, _, stderr io.Writer) int {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.SetOutput(stderr)
	addr := fs.String("addr", ":8080", "address to listen on")
	maxUploads := fs.Int("max-upload-concurrency", 4, "uploads processed at once; more get 429")
	timeout := fs.Duration("timeout", 30*time.Second, "time limit for one upload's database work")
	fs.Usage = func() {
		printf(stderr, "Usage: bwa serve [--addr :8080] [--max-upload-concurrency 4] [--timeout 30s]\n\n"+
			"Serves the REST API over the database in %s.\n\nFlags:\n", databaseURLEnv)
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		return exitUsage
	}
	if fs.NArg() != 0 || *maxUploads < 1 || *timeout <= 0 {
		fs.Usage()
		return exitUsage
	}
	url, err := databaseURL()
	if err != nil {
		printf(stderr, "bwa serve: %v\n", err)
		return exitUsage
	}

	ctx, stop := signalContext()
	defer stop()
	// Each upload holds at most one connection; the rest of the pool
	// serves reads, which are short.
	s, err := store.Open(ctx, url, int32(*maxUploads+runtime.NumCPU()))
	if err != nil {
		printf(stderr, "bwa serve: %v\n", err)
		return exitFatal
	}
	defer s.Close()

	log := slog.New(slog.NewTextHandler(stderr, nil))
	in := pipeline.New(parser.Screp{}, s, log, pipeline.Config{Timeout: *timeout})
	srv := api.New(s, in, log, *maxUploads)

	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		printf(stderr, "bwa serve: %v\n", err)
		return exitFatal
	}
	log.Info("listening", "addr", ln.Addr().String(), "max_uploads", *maxUploads)
	if err := api.Serve(ctx, ln, srv.Handler(), log); err != nil {
		printf(stderr, "bwa serve: %v\n", err)
		return exitFatal
	}
	log.Info("stopped")
	return exitOK
}
