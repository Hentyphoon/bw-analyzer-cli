package main

import (
	"errors"
	"flag"
	"io"
	"log/slog"
	"runtime"
	"time"

	"github.com/Hentyphoon/bw-analyzer-cli/internal/parser"
	"github.com/Hentyphoon/bw-analyzer-cli/internal/pipeline"
	"github.com/Hentyphoon/bw-analyzer-cli/internal/store"
)

// runIngest implements bwa ingest: it checks the flags, opens the database,
// runs the pipeline over one directory, and prints the summary.
func runIngest(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("ingest", flag.ContinueOnError)
	fs.SetOutput(stderr)
	workers := fs.Int("workers", runtime.NumCPU(), "number of concurrent workers")
	writeMode := fs.String("write-mode", string(store.WriteCopy), "how event rows are written: copy or rows (the unoptimized baseline)")
	timeout := fs.Duration("timeout", 30*time.Second, "time limit for one replay's database work")
	force := fs.Bool("force", false, "re-ingest replays whose hash is already stored")
	cpuProfile := fs.String("cpuprofile", "", "write a CPU profile of the run to this file")
	memProfile := fs.String("memprofile", "", "write a heap profile, taken at the end of the run, to this file")
	fs.Usage = func() {
		printf(stderr, "Usage: bwa ingest <dir> [--workers N] [--write-mode copy|rows] [--timeout 30s] [--force]\n"+
			"                  [--cpuprofile file] [--memprofile file]\n\n"+
			"Ingests every .rep file under dir into the database in %s.\n\nFlags:\n", databaseURLEnv)
		fs.PrintDefaults()
	}
	dirs, err := parseInterspersed(fs, args)
	if errors.Is(err, flag.ErrHelp) {
		return exitOK
	}
	if err != nil {
		return exitUsage
	}
	if len(dirs) != 1 || *workers < 1 || *timeout <= 0 {
		fs.Usage()
		return exitUsage
	}
	mode, err := store.ParseWriteMode(*writeMode)
	if err != nil {
		printf(stderr, "bwa ingest: %v\n", err)
		return exitUsage
	}
	url, err := databaseURL()
	if err != nil {
		printf(stderr, "bwa ingest: %v\n", err)
		return exitUsage
	}

	ctx, stop := signalContext()
	defer stop()
	// One connection per worker: a worker holds at most one at a time, so
	// no worker ever waits on the pool.
	s, err := store.Open(ctx, url, int32(*workers))
	if err != nil {
		printf(stderr, "bwa ingest: %v\n", err)
		return exitFatal
	}
	defer s.Close()

	log := slog.New(slog.NewTextHandler(stderr, nil))
	in := pipeline.New(parser.Screp{}, s, log, pipeline.Config{
		Workers:   *workers,
		WriteMode: mode,
		Timeout:   *timeout,
		Force:     *force,
	})
	stopProfiles, err := startProfiles(*cpuProfile, *memProfile)
	if err != nil {
		printf(stderr, "bwa ingest: %v\n", err)
		return exitFatal
	}
	sum, err := in.Run(ctx, dirs[0])
	profErr := stopProfiles()
	printSummary(stdout, sum, in.Workers(), mode)
	if err != nil {
		printf(stderr, "bwa ingest: %v\n", err)
		return exitFatal
	}
	if profErr != nil {
		printf(stderr, "bwa ingest: %v\n", profErr)
		return exitFatal
	}
	return exitOK
}

// printSummary prints the summary bwa ingest shows at the end of a run,
// including after an interruption or a fatal error.
func printSummary(w io.Writer, s pipeline.Summary, workers int, mode store.WriteMode) {
	title := "Ingest summary"
	if s.Interrupted {
		title += " (interrupted: workers finished their current replay and stopped)"
	}
	printf(w, "%s\n", title)
	printf(w, "  files seen    %d\n", s.Seen)
	printf(w, "  ok            %d\n", s.OK)
	printf(w, "  failed        %d\n", s.Failed)
	printf(w, "  skipped       %d\n", s.Skipped)
	printf(w, "  duplicates    %d\n", s.Duplicates)
	printf(w, "  wall time     %s\n", s.Wall.Round(time.Millisecond))
	printf(w, "  replays/sec   %.1f  (ok + failed + skipped, %d workers, %s writes)\n", s.ReplaysPerSecond(), workers, mode)
	printf(w, "  stage time, summed across workers:\n")
	printf(w, "    parse       %s\n", s.Parse.Round(time.Millisecond))
	printf(w, "    analyze     %s\n", s.Analyze.Round(time.Millisecond))
	printf(w, "    persist     %s\n", s.Persist.Round(time.Millisecond))
}
