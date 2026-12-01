# Brood War Replay Analyzer

`bwa` is a Go CLI and HTTP service that ingests StarCraft: Brood War replays,
extracts per-player metrics, stores them in PostgreSQL, and answers one
question well: **what does this opponent open with against my race, and how
often does it win?**

Status: every milestone is built (M7, packaging, is the last). Two results
are still to be measured: ingest throughput (M4) needs a large replay
corpus, and classifier accuracy (M5) needs hand labels.

## Quick start

With Docker:

```sh
docker compose up --build       # Postgres, migrations, then the API on :8080
curl -F file=@game.rep localhost:8080/replays
curl 'localhost:8080/players/<name>/openings?vs=Z'
```

`make smoke` does exactly this with screp's public sample replay and checks
every answer; CI runs it on each push.

Without Docker (Go 1.25+ and PostgreSQL 16+):

```sh
make build
export DATABASE_URL=postgres://bwa:bwa@localhost:5432/bwa?sslmode=disable
bin/bwa migrate
bin/bwa ingest <dir of .rep files>
bin/bwa serve
```

## How it works

```
bwa ingest <dir>:  walk dir -> channel (2 x workers) -> N workers -> Postgres
POST /replays:     request goroutine (semaphore, 429 when full) -------^
each replay:       read (8 MB cap) -> sha256 -> skip if stored -> parse (screp)
                   -> 1v1 filter -> analyze (APM, EAPM, build order, opening)
                   -> save in one transaction (COPY for the event rows)
```

One binary, `bwa`, with subcommands. `internal/replay` holds the domain
types; `internal/parser` is the only package that uses the replay library
(`icza/screp`) and `internal/store` the only one that uses the database
driver (`pgx`); `internal/analyze` is pure functions; `internal/pipeline`
runs the bounded worker pool; `internal/api` serves HTTP on the standard
library. Design and data findings: [docs/architecture.md](docs/architecture.md).
A file-by-file map: [docs/code-guide.md](docs/code-guide.md).

## Benchmarks

Not measured yet: the throughput table waits on a 10,000-replay corpus and
the classifier score on hand labels. The tooling is in place
(`make bench CORPUS=<dir>`, `bwa eval --set holdout`), and the analysis
micro-benchmarks are recorded. Every figure, with its command and hardware,
goes in [docs/benchmarks.md](docs/benchmarks.md); none appears here until a
run produces it.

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
Opening: 12 Hatch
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

## REST API

```sh
bwa serve [--addr :8080] [--max-upload-concurrency 4] [--timeout 30s]
```

| Method and path | What it returns |
|---|---|
| `GET /healthz` | `{"status":"ok"}`, or 503 when the database does not answer |
| `POST /replays` | Upload one replay as multipart field `file`. 201 with the new ID, 200 with the existing ID for a file already stored, 422 if it is not a readable 1v1 replay, 413 over 8 MB, 429 when `--max-upload-concurrency` uploads are already running |
| `GET /replays` | Analyzed replays, newest first. Filters `matchup`, `map`, `player`; `limit` (default 20, max 100) and `cursor` |
| `GET /replays/{id}` | One replay with both players' APM, EAPM, redundancy, opening, and result |
| `GET /replays/{id}/build-orders` | Both players' build orders |
| `GET /replays/{id}/timeline` | Both players' APM and EAPM per minute |
| `GET /stats/matchups` | Games and each race's win rate in PvT, PvZ, and TvZ |
| `GET /stats/openings?matchup=TvZ` | How often each opening is played in a matchup, and its win rate |
| `GET /players/{name}/openings?vs=Z` | Scouting report: a player's openings against a race, most common first |

The scouting question the project exists for, asked about the Zerg in
screp's public sample replay (real output from 2026-12-01, `bwa serve` after
`bwa ingest testdata/replays`; one game shows the shape, not a statistic):

```sh
curl 'localhost:8080/players/%5Bz%5Dhome/openings?vs=T'
```

```json
{"player":"[z]home","vs":"T","games":1,"games_with_result":1,"wins":0,"win_rate":0,
 "openings":[{"race":"Z","opening":"12 Hatch","share":1,"games":1,"games_with_result":1,"wins":0,"win_rate":0}]}
```

Conventions: JSON everywhere; errors are `{"error":"message"}` with the
matching status, and invalid parameters are 400. Player names match
ignoring letter case. Win rates are wins over games with a known result
and are `null` when there are none; every response with a win rate also
reports `games` and `games_with_result`. Lists page by keyset: pass the
`next_cursor` from one page as `cursor` for the next; it is absent on the
last page. Uploads run the same steps as `bwa ingest`, so a rejected file
is still recorded with its reason. On Ctrl-C or SIGTERM the server stops
accepting connections and gives requests in flight up to 10 seconds.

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
- **Opening**: a label from the rule-based classifier below.

## Openings

Each player's build order is labeled by rules checked top to bottom, first
match wins (`internal/analyze/classify.go`; every label is defined in
`openings.go`). Worker counts are the estimate described in
[docs/architecture.md](docs/architecture.md). A structure is a *proxy*
when it is farther from the player's start than 40% of the distance
between the two starts.

| Race | Labels, in rule order |
|---|---|
| Zerg | 4 Pool, 12 Hatch, Overpool, 9 Pool, 12 Pool |
| Terran | BBS, 14 CC, 2 Rax, 1 Rax FE, 2 Fact, 1-1-1, 1 Fact FE |
| Protoss | Cannon Rush, Proxy Gateway, Forge FE, Nexus First, 2 Gate, 1 Gate FE, Robo, Citadel, Stargate |

Anything else is `Other`. The rules are in `PLAN.md` section 8, with one
change: a proxy cannon counts for Cannon Rush only before 4:00, since a
whole-game build order otherwise picks up cannons at later expansions.

```sh
bwa eval --labels labels.csv --dir <replay dir> [--set all|tune|holdout]
```

`labels.csv` has the columns `file,player,label`, with labels spelled
exactly as above. `bwa eval` needs no database: it parses each replay,
classifies the named player, and prints overall accuracy, accuracy per
race, and a confusion matrix per race. `--set holdout` scores only the 30%
of replay files held out from rule tuning (chosen by a hash of the file
name), and `--set tune` the rest. The reported accuracy, once measured, is
in [docs/benchmarks.md](docs/benchmarks.md).

## Known limitation

A Brood War replay is a log of player commands, not of game state. Build
orders are reconstructed from the commands that were issued, so an order
that was cancelled, could not be afforded, or failed to place can still
appear. Winners are inferred by the library from who left the game, and are
sometimes unknown.

## Development

Requires Go 1.25+ (the minimum set by screp), Docker (for Postgres and
the image), and `golangci-lint` v2.

```sh
make build        # bin/bwa
make test         # go test -race ./...  (use RACE= without a C compiler)
make lint         # go vet + golangci-lint
make db-up        # start only Postgres 16 via docker compose
make smoke        # build the image, run the stack, upload and query a replay
```

The image is a two-stage build: the Go toolchain compiles a static binary
(`CGO_ENABLED=0`), which is copied alone into `distroless/static` running
as a non-root user. `docker compose up` starts Postgres, runs `bwa migrate`
once, then starts `bwa serve`; on `docker compose stop` the server gets
SIGTERM and drains requests for up to 10 seconds.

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
