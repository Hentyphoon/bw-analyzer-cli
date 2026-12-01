# Brood War Replay Analyzer

`bwa` is a Go CLI and HTTP service that ingests StarCraft: Brood War replays,
extracts per-player metrics, stores them in PostgreSQL, and answers one
question well: **what does this opponent open with against my race, and how
often does it win?**

Status: milestone M4 (benchmarks): the benchmark tooling and profiling flags
are built; the throughput results wait on a large replay corpus. `bwa
parse`, `bwa migrate`, `bwa ingest`, and `bwa bench` work; `eval` and
`serve` are stubs until their milestones land.

## Usage

```sh
bwa parse <file> [--json] [--minutes N]
```

`--minutes` limits the build order to the first N game minutes (default 5,
0 for the whole game). Example, trimmed:

```
Map:       Eclipse 1.3
Version:   1.21+ (Top vs Bottom)
Duration:  21:41
Matchup:   TvZ

Team  Race  Result    APM  EAPM  Redundancy  Player
   1  Z     loss      322   257         20%  [z]home
   2  T     win       322   224         31%  IlIIlIlIlIIllII

Build order: [z]home (Z), first 5 minutes
   0:01  Drone
   0:52  Overlord
   1:38  Hatchery
   1:55  Spawning Pool
   2:01  Extractor
   ...
```

Only 1v1 games between two humans lasting at least two minutes are
analyzed; observers don't count, and a player who never ordered a structure
is treated as one. A player who picked Random is listed under the race they
played. Anything else is reported with the reason it was skipped. Files
over 8 MB are refused; real replays are a few hundred kilobytes.

### Storing replays

```sh
export DATABASE_URL=postgres://bwa:bwa@localhost:5432/bwa?sslmode=disable
bwa migrate                      # create or update the schema
bwa ingest <dir> [--workers N] [--write-mode copy|rows] [--timeout 30s] [--force]
                 [--cpuprofile file] [--memprofile file]
```

`ingest` walks `<dir>` (including subdirectories) for `.rep` files and stores
each one once, keyed by the sha256 of its bytes: running it again skips files
already stored, and `--force` replaces them. Files that fail to parse, or
are skipped by the 1v1 filter, are stored with a reason so they are not
retried. Ctrl-C stops it cleanly: each worker finishes the replay it holds.
It ends with a summary (layout only; real figures are in
[docs/benchmarks.md](docs/benchmarks.md) once measured):

```
Ingest summary
  files seen    <n>
  ok            <n>
  failed        <n>
  skipped       <n>
  duplicates    <n>
  wall time     <duration>
  replays/sec   <rate>  (ok + failed + skipped, <n> workers, copy writes)
  stage time, summed across workers:
    parse       <duration>
    analyze     <duration>
    persist     <duration>
```

`--workers` defaults to the number of CPUs. `--write-mode rows` writes one
row per statement and exists to reproduce the unoptimized baseline;
the default, `copy`, streams build orders and APM curves with Postgres
`COPY`. `--cpuprofile` and `--memprofile` write pprof profiles of the run;
read them with `go tool pprof bin/bwa <file>`.

### Benchmarking

```sh
make bench CORPUS=<dir>   # runs: bwa bench <dir> --confirm-truncate
```

`bwa bench` ingests the corpus once per configuration (the `rows`
baseline with 1 worker, then `copy` with 1, 2, 4, 8, and NumCPU workers)
and prints a Markdown report shaped like
[docs/benchmarks.md](docs/benchmarks.md); `make bench` also saves it to
`bench-results.md`. **Before every run it deletes all stored replays** in
`DATABASE_URL`, so point it at a database used only for benchmarks. It
refuses to run without `--confirm-truncate`.

Micro-benchmarks: `go test -run '^$' -bench . -benchmem ./internal/analyze/ ./internal/parser/`.

## Metrics

Brood War counts time in frames; one frame is 42 ms at Fastest speed.

- **APM**: every command the player issued, divided by the minutes up to
  their last command. This is the definition used by the replay library
  (`icza/screp`), and the tests check that the numbers round to its values.
  Dividing by the player's own last command, not the game length, keeps a
  player who leaves early from being diluted.
- **EAPM**: the same, counting only commands the library classifies as
  effective. A command is ineffective when it is, for example, a too-fast
  repetition, a selection changed before it was used, or a unit ordered into
  a full production queue.
- **Redundancy**: the share of a player's commands that were ineffective,
  from 0 to 1.
- **APM curve**: action and effective-action counts for each whole game
  minute.
- **Build order**: the structures, units, and research a player ordered,
  in order. Kinds are `structure` (build commands and building morphs such
  as Lair), `unit` (training and Zerg unit morphs), and `research` (tech and
  upgrades). Commands are de-noised: ineffective ones and names outside the
  race's allowlist are dropped, and repeats of the same structure on the
  same spot, or the same research, within 10 seconds collapse into one.
- **Matchup**: the two race letters sorted and joined with `v`, so both
  players of a game share it: `PvT`, never `TvP`.

## Known limitation

A Brood War replay is a log of player commands, not of game state. Build
orders are reconstructed from the commands that were issued, so an order
that was cancelled, could not be afforded, or failed to place can still
appear. Winners are inferred by the library from who left the game, and are
sometimes unknown.

## Development

Requires Go 1.25+ (the minimum set by screp), Docker (for Postgres), and
`golangci-lint` v2.

```sh
make build        # bin/bwa
make test         # go test -race ./...  (use RACE= without a C compiler)
make lint         # go vet + golangci-lint
make db-up        # start Postgres 16 via docker compose
```

Configuration: `DATABASE_URL` (defaults to the compose database in the
Makefile); everything else is a flag.

Without Docker, a native PostgreSQL 16 or newer works too: create a `bwa`
role owning a `bwa` and a `bwa_test` database.

Store, pipeline, and CLI integration tests run against Postgres when
`TEST_DATABASE_URL` is set and skip otherwise
(`postgres://bwa:bwa@localhost:5432/bwa_test?sslmode=disable` locally). Each test creates and drops
its own schema, so the database can be shared. CI sets it to a Postgres 16
service.

### Sample replays

Nothing under `testdata/` is committed. Tests that read a replay skip
without one, so set up the samples locally to run them:

- `testdata/replays/screp_shieldbattery_zvt.rep`: copy
  `repparser/testdata/shieldbattery_raw_trailing_0x78.rep` from the screp
  module (`go env GOMODCACHE`, then `github.com/icza/screp@v1.13.4`). It is
  screp's public test replay (Apache-2.0), a ShieldBattery ZvT.
- Any other 1v1 replays, for example from the TL.net replay database:
  <https://tl.net/replay/>.

Then generate golden files with
`go test ./cmd/bwa -run TestParseGolden -update`.

Design notes and findings about the replay data are in
[docs/architecture.md](docs/architecture.md). A file-by-file map of the
code, with every function and type, is in
[docs/code-guide.md](docs/code-guide.md).
