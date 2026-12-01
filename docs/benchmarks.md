# Benchmarks

Every number in this file comes from a run in this repository, with the command and environment recorded beside it. Empty cells mean "not measured yet". Never fill one with an estimate.

## Environment

| | |
|---|---|
| Date of run | |
| CPU model and core count | |
| RAM | |
| Disk type | |
| OS | |
| Go version | |
| PostgreSQL version | |
| Postgres location (same machine or remote) | |
| Git commit | |

## Corpus

| | |
|---|---|
| Source | |
| Files | |
| Total size | |
| Ingested ok | |
| Skipped (not 1v1, too short) | |
| Failed to parse | |

## Ingest throughput

Command: `make bench CORPUS=<dir>`

| Run | Workers | Write mode | Wall time | Replays/sec | Speedup vs baseline |
|---|---|---|---|---|---|
| Baseline | 1 | rows | | | 1.0x |
| + COPY | 1 | copy | | | |
| + workers | 2 | copy | | | |
| + workers | 4 | copy | | | |
| + workers | 8 | copy | | | |
| + workers | NumCPU | copy | | | |

**Headline figures** (the best measured run, and the configuration that produced it):

- Peak throughput:
- Best speedup over baseline:

## Where the time goes

Cumulative time per stage, from the `bwa ingest` summary.

| Run | Parse | Analyze | Persist |
|---|---|---|---|
| Baseline | | | |
| Best configuration | | | |

What this implies for worker count and for the next optimization:

## Profiling finding

Command used to capture the profile:

- **Hotspot found:**
- **Change made:**
- **Before:**
- **After:**
- **If no change was practical, why:**

## Micro-benchmarks

Command: `go test -run '^$' -bench . -benchmem ./internal/analyze/ ./internal/parser/`

Run on 2026-12-01 at commit `b9ca41c`: AMD Ryzen 5 5500 (6 cores, 6 logical
CPUs reported), 32 GB RAM, Windows 11 Home, Go 1.27.4, default benchmark
time, one run each. No database is involved.

The `internal/analyze` benchmarks use a synthetic 20-minute 1v1 built in
`bench_test.go` (about 450 APM per player and a production command every
2.5 s, with spam-clicked structures). The `internal/parser` ones use the
screp sample replay (21:41 game, 125 KB), so they skip where it is absent.

| Benchmark | ns/op | B/op | allocs/op |
|---|---|---|---|
| `BenchmarkPlayerActivity` (one player) | 42,622 | 512 | 1 |
| `BenchmarkBuildOrder` (one player) | 130,104 | 102,248 | 23 |
| `BenchmarkWorkersBefore` (one estimate, end of game) | 4,466 | 0 | 0 |
| `BenchmarkAnalyze` (whole replay, both players) | 301,684 | 179,284 | 53 |
| `BenchmarkParseSample` (screp decode of the sample) | 8,708,457 | 2,986,188 | 31,756 |
| `BenchmarkParseAndAnalyzeSample` (decode plus analysis) | 9,796,972 | 3,080,945 | 31,806 |

What this shows: on the sample replay, decoding takes about 8.7 ms and
our analysis about 1.1 ms more, so parsing is roughly 90% of a worker's
CPU work. The analysis functions are not where ingest time will go.

## Classifier evaluation

Command: `bwa eval --labels labels.csv --dir <dir> --set holdout`

How the labels are split: `bwa eval --set` puts each labeled replay file
in the held-out set when the FNV-1a hash of its lower-cased name, modulo
100, is below 30 (`analyze.InHoldout`), so about 30% of files are held out
and both players of a game stay together. Tune rules with `--set tune` and
report the score from `--set holdout`.

| | |
|---|---|
| Labeled replays in total | |
| Used for tuning rules | |
| Held out for this score | |
| Overall accuracy on held-out set | |
| Accuracy, Terran | |
| Accuracy, Protoss | |
| Accuracy, Zerg | |

Confusion matrix:

```
(paste bwa eval output here)
```

## Parse success by version

| Version range | Files | Parsed ok | Failed | Most common failure reason |
|---|---|---|---|---|
| | | | | |

## What did not help

Optimizations that were tried and gave no measurable gain. Record them here instead of leaving them out.

- None recorded yet.
