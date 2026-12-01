package main

import (
	"errors"
	"flag"
	"io"
	"log/slog"
	"runtime"
	"runtime/debug"
	"slices"
	"time"

	"github.com/Hentyphoon/bw-analyzer-cli/internal/parser"
	"github.com/Hentyphoon/bw-analyzer-cli/internal/pipeline"
	"github.com/Hentyphoon/bw-analyzer-cli/internal/store"
)

// benchRun is one configuration of the benchmark matrix (PLAN.md section 13).
type benchRun struct {
	name    string
	workers int
	mode    store.WriteMode
}

// benchResult is one finished run of the matrix.
type benchResult struct {
	benchRun
	sum pipeline.Summary
}

// benchEnv describes where the benchmark ran. CPU model, RAM, and disk are
// not portable to read from Go, so the report leaves them for the person
// who ran it to fill in.
type benchEnv struct {
	date      time.Time
	goVersion string
	osArch    string
	numCPU    int
	postgres  string
	commit    string
}

// benchMatrix returns the runs in the order PLAN.md lists them: the
// unoptimized baseline, COPY alone, then COPY with more workers. A worker
// count equal to an earlier one (NumCPU is often 8) is not run twice.
func benchMatrix(numCPU int) []benchRun {
	runs := []benchRun{
		{"Baseline", 1, store.WriteRows},
		{"+ COPY", 1, store.WriteCopy},
	}
	seen := []int{1}
	for _, w := range []int{2, 4, 8, numCPU} {
		if slices.Contains(seen, w) {
			continue
		}
		seen = append(seen, w)
		runs = append(runs, benchRun{"+ workers", w, store.WriteCopy})
	}
	return runs
}

// runBench implements bwa bench: it ingests the same corpus once per
// configuration of the matrix, emptying the tables before each run, and
// prints a Markdown report shaped like docs/benchmarks.md.
func runBench(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("bench", flag.ContinueOnError)
	fs.SetOutput(stderr)
	confirm := fs.Bool("confirm-truncate", false, "required: confirms that every stored replay in the database may be deleted")
	timeout := fs.Duration("timeout", 30*time.Second, "time limit for one replay's database work")
	fs.Usage = func() {
		printf(stderr, "Usage: bwa bench <dir> --confirm-truncate [--timeout 30s]\n\n"+
			"Ingests dir once per benchmark configuration and prints a Markdown report.\n"+
			"Before every run it DELETES ALL STORED REPLAYS in the database in %s,\n"+
			"so point it at a database used only for benchmarks.\n\nFlags:\n", databaseURLEnv)
		fs.PrintDefaults()
	}
	dirs, err := parseInterspersed(fs, args)
	if errors.Is(err, flag.ErrHelp) {
		return exitOK
	}
	if err != nil {
		return exitUsage
	}
	if len(dirs) != 1 || *timeout <= 0 {
		fs.Usage()
		return exitUsage
	}
	if !*confirm {
		printf(stderr, "bwa bench: refusing to run without --confirm-truncate: it deletes every stored replay\n")
		return exitUsage
	}
	url, err := databaseURL()
	if err != nil {
		printf(stderr, "bwa bench: %v\n", err)
		return exitUsage
	}

	runs := benchMatrix(runtime.NumCPU())
	maxWorkers := 0
	for _, r := range runs {
		maxWorkers = max(maxWorkers, r.workers)
	}

	ctx, stop := signalContext()
	defer stop()
	// The largest run needs one connection per worker; smaller runs use
	// part of the same pool.
	s, err := store.Open(ctx, url, int32(maxWorkers))
	if err != nil {
		printf(stderr, "bwa bench: %v\n", err)
		return exitFatal
	}
	defer s.Close()
	if _, err := s.Migrate(ctx); err != nil {
		printf(stderr, "bwa bench: %v\n", err)
		return exitFatal
	}
	env := benchEnv{
		date:      time.Now(),
		goVersion: runtime.Version(),
		osArch:    runtime.GOOS + "/" + runtime.GOARCH,
		numCPU:    runtime.NumCPU(),
		commit:    buildCommit(),
	}
	if env.postgres, err = s.ServerVersion(ctx); err != nil {
		printf(stderr, "bwa bench: %v\n", err)
		return exitFatal
	}

	// Only errors are logged: a large corpus produces one warning per
	// failed replay, which would bury the progress lines.
	log := slog.New(slog.NewTextHandler(stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	var results []benchResult
	for _, r := range runs {
		if err := s.Truncate(ctx); err != nil {
			printf(stderr, "bwa bench: %v\n", err)
			return exitFatal
		}
		in := pipeline.New(parser.Screp{}, s, log, pipeline.Config{
			Workers: r.workers, WriteMode: r.mode, Timeout: *timeout,
		})
		sum, err := in.Run(ctx, dirs[0])
		if err != nil {
			printf(stderr, "bwa bench: %s, %d workers, %s: %v\n", r.name, r.workers, r.mode, err)
			return exitFatal
		}
		if sum.Interrupted {
			// A partial run would understate that configuration, so it is
			// dropped; the runs that finished are still reported.
			printf(stderr, "bwa bench: interrupted during %s, %d workers; reporting the finished runs only\n", r.name, r.workers)
			break
		}
		printf(stderr, "%-10s %2d workers  %-4s  %s  %.1f replays/sec\n",
			r.name, r.workers, r.mode, sum.Wall.Round(time.Millisecond), sum.ReplaysPerSecond())
		results = append(results, benchResult{r, sum})
	}
	writeBenchReport(stdout, env, dirs[0], results)
	return exitOK
}

// buildCommit returns the git commit the binary was built from, with
// "-dirty" when the working tree had uncommitted changes, or "unknown"
// when the build carries no version control information (go run does not).
func buildCommit() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "unknown"
	}
	var rev, dirty string
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			rev = s.Value
		case "vcs.modified":
			if s.Value == "true" {
				dirty = "-dirty"
			}
		}
	}
	if rev == "" {
		return "unknown"
	}
	return rev[:min(len(rev), 12)] + dirty
}

// writeBenchReport prints the results as Markdown sections matching
// docs/benchmarks.md, ready to paste into it. Speedups are relative to the
// first run, the baseline.
func writeBenchReport(w io.Writer, env benchEnv, dir string, results []benchResult) {
	printf(w, "## Environment\n\n| | |\n|---|---|\n")
	printf(w, "| Date of run | %s |\n", env.date.Format("2006-01-02 15:04 MST"))
	printf(w, "| CPU model and core count | (fill in) %d logical CPUs |\n", env.numCPU)
	printf(w, "| RAM | (fill in) |\n| Disk type | (fill in) |\n")
	printf(w, "| OS | %s |\n", env.osArch)
	printf(w, "| Go version | %s |\n", env.goVersion)
	printf(w, "| PostgreSQL version | %s |\n", env.postgres)
	printf(w, "| Postgres location (same machine or remote) | (fill in) |\n")
	printf(w, "| Git commit | %s |\n", env.commit)

	if len(results) == 0 {
		printf(w, "\nNo run finished.\n")
		return
	}
	base := results[0].sum
	printf(w, "\n## Corpus\n\n| | |\n|---|---|\n")
	printf(w, "| Source | %s |\n", dir)
	printf(w, "| Files | %d |\n", base.Seen)
	printf(w, "| Ingested ok | %d |\n", base.OK)
	printf(w, "| Skipped (not 1v1, too short) | %d |\n", base.Skipped)
	printf(w, "| Failed to parse | %d |\n", base.Failed)

	printf(w, "\n## Ingest throughput\n\nCommand: `make bench CORPUS=%s`\n\n", dir)
	printf(w, "| Run | Workers | Write mode | Wall time | Replays/sec | Speedup vs baseline |\n")
	printf(w, "|---|---|---|---|---|---|\n")
	for _, r := range results {
		speedup := float64(base.Wall) / float64(r.sum.Wall)
		printf(w, "| %s | %d | %s | %s | %.1f | %.1fx |\n",
			r.name, r.workers, r.mode, r.sum.Wall.Round(time.Millisecond), r.sum.ReplaysPerSecond(), speedup)
	}

	printf(w, "\n## Where the time goes\n\nCumulative time per stage, summed across workers.\n\n")
	printf(w, "| Run | Workers | Write mode | Parse | Analyze | Persist |\n|---|---|---|---|---|---|\n")
	for _, r := range results {
		printf(w, "| %s | %d | %s | %s | %s | %s |\n", r.name, r.workers, r.mode,
			r.sum.Parse.Round(time.Millisecond), r.sum.Analyze.Round(time.Millisecond), r.sum.Persist.Round(time.Millisecond))
	}
}
