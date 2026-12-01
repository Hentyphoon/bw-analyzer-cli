# Code guide

A file-by-file map of the code: what each file is for and what every
function and type in it does. It describes the code as of the latest milestone branch. Keep it
current: when a file, function, or type is added, renamed, or removed,
update its row here in the same commit.

For why the code is shaped this way, see `docs/architecture.md` and
`docs/decisions.md`. For the plan, see `PLAN.md`.

## How the pieces fit

```
cmd/bwa            the bwa binary: reads flags, calls into internal/, prints results
  │
  ├─ internal/api        HTTP API for bwa serve: reads from store, uploads through pipeline
  ├─ internal/pipeline   concurrent ingest: walks a directory, runs N workers
  │     │
  │     ├─ internal/parser    replay bytes  → replay.Replay   (only place screp is used)
  │     ├─ internal/analyze   replay.Replay → metrics and build orders (pure, no I/O)
  │     └─ internal/store     records → PostgreSQL            (only place pgx is used)
  │
  └─ internal/replay     domain types shared by everything; imports nothing internal

migrations/        SQL schema files, embedded into the binary
```

One replay's path through `bwa ingest`: `pipeline` reads the file and
hashes it, asks `store` whether that hash is already saved, calls
`parser` to decode it, applies the 1v1 filter from `replay`, calls
`analyze` for metrics, and hands the result to `store` to save in one
transaction.

A good reading order for someone new: `internal/replay`, then
`internal/analyze`, `internal/parser`, `internal/store`,
`internal/pipeline`, and finally `cmd/bwa`.

Unexported (lowercase) names are private to their package. They are
listed here anyway, because that is where most of the logic lives.

---

## `cmd/bwa`: the command-line program

Package `main`. The only package that prints to stdout. Every
subcommand is a function `run<Name>(args, stdout, stderr) int` that
parses its own flags and returns an exit code: 0 ok, 1 fatal, 2 usage
error. Taking the output streams as parameters lets tests run commands
and inspect their output.

### `main.go`: subcommand dispatch

| Name | Kind | What it does |
|---|---|---|
| `exitOK`, `exitFatal`, `exitUsage` | constants | The three exit codes: 0, 1, 2. |
| `command` | struct | One subcommand: its name, a one-line summary, and its run function. |
| `commands` | variable | The list of all subcommands: `parse`, `ingest`, `eval`, `serve`, `migrate`, `bench`. |
| `main` | func | Entry point. Calls `run` with the real arguments and exits with its code. |
| `run` | func | Looks at the first argument and calls the matching subcommand, or prints help or an error. |
| `usage` | func | Prints the list of subcommands. |
| `printf` | func | `fmt.Fprintf` that deliberately ignores write errors to the terminal. |
| `sprintf` | func | `fmt.Sprintf`, named to match `printf`. |

### `parse.go`: `bwa parse <file>`

Prints one replay's summary, players, APM, and build orders as text or
JSON. Used to inspect a replay by hand and to produce golden files.

| Name | Kind | What it does |
|---|---|---|
| `parseOutput` | struct | The `--json` output and golden-file format: file, map, version, duration, matchup or skip reason, players. |
| `playerOutput` | struct | One player in that output: the parsed player, command counts, and (for 1v1 players) their analysis. |
| `playerAnalysis` | struct | One player's APM, EAPM, redundancy, opening, per-minute curve, and build order. |
| `stepOutput` | struct | One build order step plus its time as `m:ss`. |
| `runParse` | func | Implements `bwa parse`: reads flags, reads and parses the file, prints text or JSON. |
| `summarize` | func | Turns a parsed replay into a `parseOutput`, running the analysis if it is a 1v1 and cutting build orders at `--minutes`. |
| `printText` | func | Prints the human-readable version, with an `Opening:` line above each build order. |
| `readReplayFile` | func | Reads a file, refusing anything over 8 MB without loading it in full. |
| `parseInterspersed` | func | Lets flags come after the file name (`bwa parse x.rep --json`), which the `flag` package doesn't allow by itself. |

### `ingest.go`: `bwa ingest <dir>`

| Name | Kind | What it does |
|---|---|---|
| `runIngest` | func | Implements `bwa ingest`: checks flags (`--workers`, `--write-mode`, `--timeout`, `--force`, `--cpuprofile`, `--memprofile`), opens the database with one connection per worker, runs the pipeline under the profilers, prints the summary. |
| `printSummary` | func | Prints the run summary: counts per outcome, wall time, replays/sec, and time spent in each stage. |

### `eval.go`: `bwa eval --labels labels.csv --dir <dir>`

Scores the opening classifier against hand labels. Needs no database.

| Name | Kind | What it does |
|---|---|---|
| `labelRow` | struct | One CSV row: file, player, label, and its line number. |
| `evalSets` | variable | The accepted `--set` values: `all`, `tune`, `holdout`. |
| `runEval` | func | Implements `bwa eval`: reads the labels, classifies each labeled player, reports rows it cannot score, prints the evaluation. |
| `inEvalSet` | func | Whether a labeled file belongs to the chosen `--set`. |
| `analyzedFile` | struct | The analysis of one labeled replay, or the error that prevented it. |
| `analyzeFile` | func | Reads, parses, and analyzes one replay. Each file is analyzed once even when several rows name it. |
| `findPlayer` | func | Finds a competitor by name, ignoring letter case. |
| `readLabels` | func | Reads the CSV, skipping a `file,player,label` header and requiring three fields per row. |
| `printEvaluation` | func | Prints overall and per-race accuracy and one confusion matrix per race. |
| `confusionLabels` | func | The labels a race's matrix shows: its own in rule order, plus any other label that occurs. |
| `formatScore` | func | A score as `85.0% (17 of 20)`. |

### `profile.go`: pprof profiles for `bwa ingest`

| Name | Kind | What it does |
|---|---|---|
| `startProfiles` | func | Starts a CPU profile if a path is given and returns a `stop` function that ends it and writes a heap profile if that path is given. Wraps only the ingest run. |
| `writeHeapProfile` | func | Runs a garbage collection, then writes the live heap to a file. |

### `bench.go`: `bwa bench <dir> --confirm-truncate`

Runs the benchmark matrix from PLAN.md section 13. Deletes every stored
replay before each run, so it refuses to start without `--confirm-truncate`.

| Name | Kind | What it does |
|---|---|---|
| `benchRun` | struct | One configuration: name, worker count, write mode. |
| `benchResult` | struct | A configuration plus the `pipeline.Summary` of its run. |
| `benchEnv` | struct | Date, Go version, OS, CPU count, Postgres version, git commit. |
| `benchMatrix` | func | The runs in order: `rows` baseline with 1 worker, `copy` with 1, then 2, 4, 8, and NumCPU workers, skipping a repeated count. |
| `runBench` | func | Implements `bwa bench`: for each run, empties the tables, ingests the corpus, prints a progress line; then prints the report. |
| `buildCommit` | func | The git commit embedded in the binary by `go build`. |
| `writeBenchReport` | func | Prints the environment, corpus, throughput (with speedup over the baseline), and stage-time tables as Markdown shaped like `docs/benchmarks.md`. |

### `serve.go`: `bwa serve`

| Name | Kind | What it does |
|---|---|---|
| `runServe` | func | Implements `bwa serve`: checks flags (`--addr`, `--max-upload-concurrency`, `--timeout`), opens the database (pool = upload limit + NumCPU), builds the API, listens, and serves until Ctrl-C or SIGTERM. |

### `db.go`: database setup shared by commands, and `bwa migrate`

| Name | Kind | What it does |
|---|---|---|
| `databaseURLEnv` | constant | `"DATABASE_URL"`, the only setting read from the environment. |
| `errNoDatabaseURL` | variable | The error when `DATABASE_URL` is not set. |
| `databaseURL` | func | Returns the value of `DATABASE_URL`, or that error. |
| `signalContext` | func | Returns a context that is cancelled on Ctrl-C or SIGTERM. Long-running commands use it so they can stop cleanly. |
| `runMigrate` | func | Implements `bwa migrate`: applies pending migrations and prints each one applied. |

### Tests in `cmd/bwa`

| File | Name | What it checks |
|---|---|---|
| `main_test.go` | `TestRunDispatch` | Each argument reaches the right subcommand, help, or error, with the right exit code. |
| | `TestUsageListsEveryCommand` | The help text mentions every subcommand. |
| `parse_test.go` | `update` | The `-update` flag: rewrite golden files instead of comparing. |
| | `requireSample` | Helper: skips the test when the screp sample replay is missing. |
| | `TestParseGolden` | `bwa parse --json` output for every sample replay matches its golden file. |
| | `TestParseBuildOrderMinutes` | `--minutes 5` cuts build orders at five minutes; `--minutes 0` keeps the whole game. |
| | `cliCase`, `runCLICases` | Helper: one command line and the output it should produce, and a loop that runs them. |
| | `TestParseSampleOutput` | Specific lines of `bwa parse` output on the screp sample. |
| | `TestParseCommand` | Usage errors, a missing or garbage file, and the 8 MB cap. Runs without sample replays. |
| `bench_test.go` | `TestBenchMatrix` | Run order and that NumCPU equal to a listed count is not run twice. |
| | `TestWriteBenchReport` | The report's tables and the speedup column. |
| | `TestBenchUsage` | `bwa bench` refuses to run without a directory or `--confirm-truncate`. |
| | `TestBenchAndProfiles` | A real `bwa bench` run, and `bwa ingest` writing both profiles. Needs `TEST_DATABASE_URL`. |
| `eval_test.go` | `writeLabels` | Helper: writes a labels CSV to a temp dir. |
| | `TestEvalUsage` | Flag errors and unreadable or malformed labels files. |
| | `TestEvalNothingScorable` | Unknown labels and missing replays are reported by line; nothing scorable is an error. |
| | `TestEvalSample` | A scored run on the screp sample: one right, one wrong, one unknown player. |
| | `TestInEvalSet` | `tune` and `holdout` split every file; `all` keeps them all. |
| `serve_test.go` | `TestServeUsage` | Bad flags and a missing `DATABASE_URL` are usage errors. |
| `ingest_test.go` | `TestIngestAndMigrateUsage` | Bad flags and a missing `DATABASE_URL` give a usage error before any database work. |
| | `TestMigrateAndIngest` | Runs the real `migrate` and `ingest` commands twice against a test database. Needs `TEST_DATABASE_URL`. |

---

## `internal/replay`: domain types

The shared vocabulary of the project. Imports no other package of the
project, and nothing from screp or pgx, so every other package can
depend on it.

### `replay.go`: the replay model

| Name | Kind | What it does |
|---|---|---|
| `Replay` | struct | One parsed replay: hash, file name, map, version, game type, length in frames, start time, players, every action, every production command, and the count of commands that failed to parse. |
| `Race` | string type | `Terran` (`"T"`), `Protoss` (`"P"`), `Zerg` (`"Z"`), or `RaceUnknown` (`"?"`). |
| `Result` | string type | `Win`, `Loss`, or `ResultUnknown`. |
| `Point` | struct | A map position in pixels (one tile is 32 pixels). |
| `Player` | struct | One participant: in-game ID, name, race, team, whether human, whether observer, result, start position. |
| `Action` | struct | One command a player issued: frame, player ID, and whether screp counts it as effective. Used for APM. |
| `ProductionKind` | string type | What a production command orders: build, train, unit morph, building morph, tech, or upgrade. |
| `ProductionCmd` | struct | A command that orders a structure, unit, tech, or upgrade. Records the order, not whether it finished. |
| `MaxFileSize` | constant | 8 MB, the largest replay file accepted. |
| `ErrTooLarge` | variable | The error for a file over `MaxFileSize`. |
| `ContentHash` | func | SHA-256 of the file bytes as hex. A replay's identity. |

### `frame.go`: game time

Brood War counts time in frames (42 ms each at Fastest speed). Every
conversion between frames and real time goes through this file.

| Name | Kind | What it does |
|---|---|---|
| `Frame` | int32 type | A game frame. |
| `FrameDuration` | constant | 42 ms. |
| `FramesPerMinute` | constant | Whole frames in one game minute (1428). |
| `FrameAt` | func | The first frame at or after a duration. |
| `Frame.Duration` | method | Game time at this frame. |
| `Frame.Seconds` | method | Game time in seconds. |
| `Frame.Minute` | method | The whole minute this frame falls in, from 0. |
| `Frame.Minutes` | method | Game time in fractional minutes. |
| `Frame.String` | method | Formats as `m:ss`, or `h:mm:ss` past an hour. |

### `filter.go`: the 1v1 filter

| Name | Kind | What it does |
|---|---|---|
| `MinDuration` | constant | 2 minutes, the shortest game kept. |
| `Replay.SkipReason` | method | Returns `""` for a 1v1 between two humans on different teams with known races lasting at least 2 minutes; otherwise a short reason such as `"not 1v1: 3 non-observer players"`. |
| `Replay.Competitors` | method | The players who are not observers. |

### `replay_test.go`

`TestFrameConversions`, `TestFrameMinute`, and `TestFrameAt` check the
frame helpers at their edges. `TestSkipReason` checks every reason the
filter gives. `TestContentHash` checks the hash against a known value.

---

## `internal/analyze`: metrics and build orders

Pure functions: they take `replay` types and return results, with no
file, network, or database access. That makes them easy to test with
hand-built games.

### `doc.go`

The package comment only.

### `analyze.go`: the entry point

| Name | Kind | What it does |
|---|---|---|
| `ErrNot1v1` | variable | Returned by `Analyze` for a game that fails the 1v1 filter. |
| `Report` | struct | The analysis of one replay: matchup and one `PlayerReport` per competitor. |
| `PlayerReport` | struct | One player: the player, the opponent's race, activity (APM and so on), build order, and opening. |
| `Analyze` | func | Runs everything for one replay, including the opening classifier. Applies the 1v1 filter first, because computer players share an ID and per-player results are only safe for two humans. |
| `Matchup` | func | Names a race pairing with the letters sorted, so both players share it: `TvZ`, never `ZvT`. |

### `activity.go`: APM, EAPM, redundancy

| Name | Kind | What it does |
|---|---|---|
| `Activity` | struct | One player's totals, APM, EAPM, redundancy, and per-minute buckets. |
| `Minute` | struct | Action and effective-action counts for one game minute. |
| `PlayerActivity` | func | Computes `Activity` for one player in one loop over the actions. APM divides by minutes up to the player's last command, matching screp. |

### `buildorder.go`: build orders and the worker estimate

| Name | Kind | What it does |
|---|---|---|
| `BuildStep` | struct | One build order entry: frame, kind, name. Something ordered, not necessarily finished. |
| `RepeatWindow` | constant | 10 seconds: how close two matching orders must be to count as a repeat. |
| `BuildOrder` | func | Builds a player's de-noised build order: drops ineffective and off-allowlist orders, collapses repeated structures and research spam, keeps the later order when a structure is replaced on the same spot. |
| `Until` | func | The steps ordered before a given frame. Used to cut a build order at N minutes. |
| `StartingWorkers` | constant | 4, the workers every race starts with. |
| `WorkerBuildFrames` | constant | 300 frames, how long an SCV or Probe takes to build. |
| `WorkersBefore` | func | Estimates the worker count just before a frame. Zerg counts drone orders; Terran and Protoss model the town hall as a one-at-a-time queue. |

### `openings.go`: the opening labels

| Name | Kind | What it does |
|---|---|---|
| `Opening` | string type | A classifier label. |
| `FourPool` to `Stargate`, and `Other` | constants | Every label, defined in this one file: 5 Zerg, 7 Terran, 9 Protoss, and `Other`. |
| `openingsByRace` | variable | Each race's labels in rule order, then `Other`. Read-only. |
| `OpeningsFor` | func | A copy of one race's labels in rule order. |
| `ParseOpening` | func | Looks up a label by its exact name; used to check hand labels. |

### `classify.go`: the opening rules

| Name | Kind | What it does |
|---|---|---|
| `ProxyShare` | constant | 0.4: a structure is a proxy past this share of the start-to-start distance. |
| `ProxyGatewayBy` | constant | 2:30, the latest a proxy Gateway counts. |
| `ProxyCannonBy` | constant | 4:00, the latest a proxy cannon counts (added; see `docs/progress.md`). |
| `Placement` | struct | One effective build command with its position, for proxy checks. |
| `OpeningInput` | struct | What the classifier looks at: race, build order, placements, both start locations. |
| `never` | constant | The frame of an order that never happened; sorts after every real frame. |
| `techStructures` | variable | Robotics Facility, Citadel of Adun, Stargate. |
| `Classify` | func | Labels one player's opening; calls the race's rules. |
| `classifyZerg`, `classifyTerran`, `classifyProtoss` | funcs | One `switch` per race: the rules in order, first match wins. |
| `nth` | func | Frame of the nth order of a name, or `never`. |
| `firstTech` | func | Frame and name of the first Protoss tech structure. |
| `hasProxy` | func | Whether a structure was ordered as a proxy before a frame. |
| `isProxy` | func | Whether a position is past the proxy distance. Exactly 40% is not a proxy. |
| `distance` | func | Straight-line distance in pixels. |
| `placements` | func | A player's effective build commands with positions, from the replay. |

### `eval.go`: scoring the classifier

| Name | Kind | What it does |
|---|---|---|
| `EvalCase` | struct | One labeled player: race, hand label, classifier label. |
| `Score` | struct | Total and correct counts. |
| `Score.Accuracy` | method | Correct over total, 0 when empty. |
| `Evaluation` | struct | Overall score, score per race, and confusion counts per race. |
| `Evaluate` | func | Scores a list of cases. |
| `HoldoutPercent` | constant | 30: share of labeled files held out from tuning. |
| `InHoldout` | func | Whether a file is in the held-out set, by a hash of its lower-cased name. |

### `units.go`: allowlists

| Name | Kind | What it does |
|---|---|---|
| `StepKind` | string type | `Structure`, `Unit`, or `Research`. |
| `allowed` | variable | Per race, every name a player can order and its kind. Names not listed are dropped from build orders. Read-only after startup, so safe to share between goroutines. |
| `workerNames` | variable | `SCV`, `Probe`, `Drone`. |
| `kinds` | func | Builds one race's allowlist from its three name lists. |
| `kindOf` | func | Looks up a name's kind for a race, and whether it is allowed at all. |
| `AllowedNames` | func | The sorted allowlist for a race. Exists so a test in `internal/parser` can check every name against screp. |

### Tests in `internal/analyze`

| File | Name | What it checks |
|---|---|---|
| `activity_test.go` | `at`, `act` | Helpers: a frame from minutes and seconds; one action. |
| | `TestPlayerActivity` | Counts, APM, EAPM, redundancy, and the minute curve on hand-built games. |
| `buildorder_test.go` | `zerg`, `terran`, `tile`, `build`, `prod`, `ineffective`, `step` | Helpers for building test games and expected results. |
| | `TestBuildOrder` | Each de-noising rule, one case per rule. |
| | `TestWorkersBefore` | The Zerg worker count. |
| | `TestWorkersBeforeQueue` | The one-at-a-time queue for SCVs and Probes. |
| | `TestUntil` | Cutting a build order at a frame. |
| | `TestMatchup` | Both race orders give the same matchup name. |
| | `TestAnalyze` | `Analyze` accepts a 1v1 (with or without an observer) and refuses anything else. |
| `classify_test.go` | `steps`, `repeat`, `seq`, `one` | Helpers that write a build order as a list of names. |
| | `TestClassifyZerg`, `TestClassifyTerran`, `TestClassifyProtoss` | Every rule, rule-order conflicts, worker-count boundaries, the proxy boundary, and the proxy time limits. |
| | `TestClassifyUnknownRace` | A race without rules is `Other`. |
| | `TestOpeningLabels` | Every race ends with `Other`, no label repeats, `ParseOpening` round-trips. |
| | `TestAnalyzeFillsOpening` | `Analyze` classifies both players using the opponent's start for proxies. |
| `eval_test.go` | `TestEvaluate` | Overall and per-race scores and confusion counts. |
| | `TestInHoldout` | The split ignores case and holds out about 30%. |
| `bench_test.go` | `benchReplay` | Builds a synthetic busy 20-minute 1v1 for the benchmarks. |
| | `BenchmarkPlayerActivity`, `BenchmarkBuildOrder`, `BenchmarkWorkersBefore`, `BenchmarkAnalyze` | Speed and allocations of each analysis function. Results are in `docs/benchmarks.md`. |

---

## `internal/parser`: decoding replay files

The only package that imports screp. It converts screp's types into
`replay` types, so the rest of the code never sees screp.

### `parser.go`

| Name | Kind | What it does |
|---|---|---|
| `Parser` | interface | `Parse(data []byte) (*replay.Replay, error)`. The pipeline depends on this, so tests can pass in a fake. |
| `ErrInvalid` | variable | Wrapped by every error for input that is not a readable replay. |
| `Screp` | struct | The real `Parser`, backed by screp. Has no fields; `Screp{}` is ready to use and safe to share. |
| `screpConfig` | func | Tells screp what to decode (commands and map data) and silences its log output. |
| `Screp.Parse` | method | Decodes the bytes, calls screp's `Compute` (which fills in winners, teams, and effectiveness), and converts the result. A `recover` turns any panic into an error. |
| `convert` | func | Maps screp's replay onto `replay.Replay`: header fields, players, every player command as an `Action`, and production commands. |
| `production` | func | Converts the command types that order something (build, train, morph, tech, upgrade) into a `ProductionCmd`. Converts build positions from tiles to pixels. |
| `unitName` | func | A unit's name, or `""` if screp gave none. |
| `race` | func | Converts screp's race to `replay.Race`. |
| `raceFromBuilds` | func | The race of a player's first structure order. Used when the header race is not T, P, or Z (such as Random). |
| `markNonBuildersAsObservers` | func | Marks humans who never ordered a structure as observers, because screp doesn't detect observers in every game type. Leaves computers alone, and changes nothing if fewer than two players would remain. |
| `result` | func | Win, loss, or unknown for one player, from screp's winning team. |
| `mapName` | func | The full map name, preferring map data over the 26-byte header copy and stripping color control characters. |

### Tests in `internal/parser`

These read real replays from `testdata/replays/` and skip when it is
empty, as in CI.

| File | Name | What it checks |
|---|---|---|
| `parser_test.go` | `sampleFile`, `readSample` | The screp sample replay's path, and a helper that reads it or skips. |
| | `TestParseInvalidInput` | Empty, garbage, and truncated input returns an error wrapping `ErrInvalid`. |
| | `TestParseAllSampleReplays` | Every sample replay parses. |
| | `TestActionCountsMatchLibrary` | The adapter keeps exactly the commands screp counts for APM and EAPM. |
| | `TestParseSample` | Hand-checked facts about the screp sample: map, players, races, winner. |
| | `TestRaceFromBuilds` | The fallback race comes from the player's own first structure. |
| | `TestRandomRaceRecordedAsPlayed` | A Random header race is recorded as the race played. |
| | `TestMarkNonBuildersAsObservers` | Which players become observers. |
| | `TestObserverInTopVsBottomGame` | An idle human added to a ShieldBattery game doesn't stop it counting as a 1v1. |
| `bench_test.go` | `BenchmarkParseSample`, `BenchmarkParseAndAnalyzeSample` | Speed of decoding the screp sample, alone and with analysis. |
| `analyze_test.go` | `TestActivityMatchesLibrary` | Our APM, EAPM, and redundancy equal screp's on every sample. |
| | `TestWorkerEstimateOnSample` | The worker estimate gives 9 Depot and 11 Barracks for the sample's Terran. |
| | `TestAllowlistNamesExistInLibrary` | Every allowlist name exists in screp, so a typo can't silently drop a unit. |
| | `TestOpeningsOnSample` | The sample's Zerg is 12 Hatch and its Terran 1 Rax FE. |

---

## `internal/store`: PostgreSQL

The only package that imports pgx. Holds the connection pool, the
migrator, and the code that writes and reads replays.

### `store.go`: the connection pool

| Name | Kind | What it does |
|---|---|---|
| `Store` | struct | Wraps a pgx connection pool. Safe to share between all ingest workers. |
| `Open` | func | Connects, sets the pool size, and checks the connection with a ping. |
| `Store.Close` | method | Closes every connection. |
| `Store.Ping` | method | Checks the database is reachable. |
| `Store.MaxConns` | method | The pool size. |
| `Store.ServerVersion` | method | The Postgres server version, for benchmark reports. |
| `Store.Truncate` | method | Deletes every stored replay and resets the ID sequences, keeping the schema. Used by `bwa bench` before each run. |

### `record.go`: what gets stored

| Name | Kind | What it does |
|---|---|---|
| `Status` | string type | `StatusOK`, `StatusFailed`, or `StatusSkipped`. |
| `Record` | struct | Everything stored for one file: hash, file name, status, reason, game details, matchup, players. Failed and skipped files get one too. |
| `Player` | struct | One player row (including the opening label) plus their build order and minute curve. |
| `BuildEvent` | struct | One build order step as stored. |
| `Minute` | struct | One APM bucket as stored. |
| `WriteMode` | string type | `WriteRows` (one `INSERT` per row, the slow baseline) or `WriteCopy` (`COPY`, one round trip). |
| `ParseWriteMode` | func | Checks a `--write-mode` value. |

### `write.go`: saving

| Name | Kind | What it does |
|---|---|---|
| `ErrDuplicate` | variable | Returned by `Save` when the hash is already stored. |
| `Store.HasHash` | method | Whether a replay with this hash is stored. |
| `Store.Save` | method | Writes one replay and everything under it in one transaction. With `replace`, deletes the old copy first. |
| `insertReplay` | func | Inserts the `replays` row; returns `ErrDuplicate` if another worker stored the same hash first. |
| `insertPlayer` | func | Inserts one `players` row. |
| `writeEvents` | func | Writes a player's build events and APM minutes, with `COPY` or row by row depending on the write mode. |
| `Counts` | struct | Row counts per table and per status. |
| `Store.Counts` | method | Returns those counts. Tests use it to check that a second ingest adds nothing. |

### `read.go`: reading back

| Name | Kind | What it does |
|---|---|---|
| `ErrNotFound` | variable | No replay with that ID or hash. |
| `Store.LoadReplay` | method | Reads back everything `Save` wrote for one replay. |
| `loadBuildOrder` | func | One player's build events, in order. |
| `loadMinutes` | func | One player's APM curve, in order. |
| `deref` | func | A nullable text column as a string. |
| `Store.IDByHash` | method | The ID of the replay with this hash. The pipeline's duplicate check. |

### `query.go`: reads for the API

| Name | Kind | What it does |
|---|---|---|
| `ReplayFilter` | struct | Matchup, map, player filters, the keyset cursor (`BeforeID`), and the limit. |
| `ReplaySummary` | struct | One listed replay: ID, file, map, matchup, length, date, players. |
| `PlayerSummary` | struct | One listed player: name, race, result, opening. |
| `Store.ListReplays` | method | Analyzed replays matching a filter, newest first, with their players fetched in one extra query. |
| `Tally` | struct | Games, games with a known result, and wins. |
| `MatchupStat` | struct | A non-mirror race pairing and its tally, from the first race's side. |
| `Store.MatchupStats` | method | Tallies per non-mirror matchup, counting each game once from the race that sorts first. |
| `OpeningStat` | struct | A race, an opening, and its tally. |
| `Store.OpeningStats` | method | Openings played in one matchup, by race, most played first. |
| `Store.PlayerOpenings` | method | The scouting query: one player's openings against a race. |
| `collectOpeningStats` | func | Reads rows of race, opening, and tally. |

### `migrate.go`: the migrator

| Name | Kind | What it does |
|---|---|---|
| `migrateLockID` | constant | Key for a Postgres advisory lock, so two `bwa migrate` runs can't apply the same file twice. |
| `Store.Migrate` | method | Applies every embedded `.sql` file not yet recorded in `schema_migrations`, in name order, in one transaction. |
| `appliedVersions` | func | The migrations already recorded. |

### `storetest/storetest.go`: test helper package

Used by integration tests in other packages. Each test gets its own
Postgres schema so tests can run in parallel against one database.

| Name | Kind | What it does |
|---|---|---|
| `EnvVar` | constant | `"TEST_DATABASE_URL"`. |
| `Open` | func | A migrated `Store` in a fresh schema named after the test; closed when the test ends. |
| `OpenURL` | func | `Open` without migrations; also returns the connection string. |
| `RequireDB` | func | Skips the test unless `TEST_DATABASE_URL` is set. |
| `lookupEnv` | func | Reads `TEST_DATABASE_URL` or skips. |
| `schemaName` | func | Turns a test name into a valid schema name. |

### `store_test.go`

Needs `TEST_DATABASE_URL`. `okRecord` builds a sample record.
`TestMigrateIsIdempotent` checks a second migrate does nothing.
`TestSaveAndLoad` saves ok, failed, and skipped records in both write
modes and reads them back unchanged. `TestSaveDuplicateAndReplace`
checks `ErrDuplicate` and `--force` replacement. `TestParseWriteMode`
checks flag values.

---

## `internal/pipeline`: concurrent ingest

Runs `bwa ingest`: one producer goroutine walks the directory and sends
file paths into a buffered channel; N worker goroutines take paths and
process one replay each. See `docs/architecture.md` for the shutdown
sequence step by step.

### `pipeline.go`: running a batch

| Name | Kind | What it does |
|---|---|---|
| `Store` | interface | The two store methods the pipeline needs (`IDByHash`, `Save`). The real `*store.Store` satisfies it; tests use a fake. |
| `Config` | struct | Worker count, write mode, per-replay database timeout, and force. |
| `Ingester` | struct | Holds the parser, store, logger, and config. Shared by every worker and, in M6, by HTTP uploads. |
| `New` | func | Creates an `Ingester`, filling in defaults (NumCPU workers, 30 s timeout, `copy` writes). |
| `Ingester.Workers` | method | The worker count after defaults. |
| `Ingester.Run` | method | Ingests a whole directory: starts the producer and workers in an errgroup, waits for them, returns the summary. Ctrl-C gives a summary marked interrupted; a database error stops the run. |

### `ingest.go`: one replay

| Name | Kind | What it does |
|---|---|---|
| `Result` | struct | The outcome for one replay: ID, status, reason, or duplicate. |
| `Ingester.IngestBytes` | method | Ingests one replay already in memory. The entry point for M6 uploads. |
| `Ingester.ingestFile` | method | What a worker does with one path: read and hash, then `ingest`. |
| `readFile` | func | Reads a file and hashes it. An oversized file is hashed by streaming, never loaded. |
| `Ingester.ingest` | method | The shared per-replay steps: duplicate check, parse and analyze (`build`), save, count the outcome. |
| `Ingester.build` | method | Parses, filters, and analyzes into a `Record`. A panic here becomes a failed record. No database access. |
| `toStorePlayer` | func | Converts one player's analysis into the store's shape. |
| `Ingester.dbContext` | method | A context for one replay's database work that ignores Ctrl-C but times out, so a save in progress finishes. |
| `Ingester.lookup` | method | Duplicate check by hash; 0 means not stored. |
| `Ingester.save` | method | Saves a record on that context. |
| `walk` | func | The producer: walks the directory and sends each `.rep` path, blocking when the channel is full and stopping on cancellation. |
| `isReplay` | func | Whether a path ends in `.rep`, in any case. |

### `stats.go`: counting

| Name | Kind | What it does |
|---|---|---|
| `stats` | struct | Atomic counters shared by all workers: files seen, ok, failed, skipped, duplicates, and time per stage. |
| `Summary` | struct | The finished run's numbers. |
| `Summary.Ingested` | method | Replays written: ok + failed + skipped. |
| `Summary.ReplaysPerSecond` | method | `Ingested` divided by wall time. |
| `stats.summary` | method | Reads every counter into a `Summary`. |

### Tests in `internal/pipeline`

| File | Name | What it checks |
|---|---|---|
| `fakes_test.go` | `fakeParser` | Fake parser that picks the outcome from the file's first bytes: `ok`, `2v2`, `bad`, `panic`, or `block` (waits until a test releases it). |
| | `fakeReplay` | Builds a 10-minute game with n players. |
| | `fakeStore`, `saveCall`, `newFakeStore` | In-memory store that records every `Save` call. |
| | `writeFiles`, `quietLog` | Helpers: create test files; a logger that discards output. |
| `pipeline_test.go` | `mixedDir` | A directory with every outcome, a subdirectory, an upper-case `.REP`, and a non-replay file. |
| | `TestRunRecordsEveryOutcome` | Every outcome is counted and stored with its reason, with 1 and 4 workers. |
| | `TestRunTwiceWritesNothingNew` | A second run finds only duplicates. |
| | `TestRunForceReplaces` | `Force` re-ingests everything. |
| | `TestRunWriteModeIsPassedThrough` | The write mode reaches `Save`. |
| | `TestRunStopsOnFatalStoreError` | A database error stops the run. |
| | `TestRunMissingDirectory` | A missing directory is an error. |
| | `TestRunCancelFinishesReplayInHand` | Cancelling mid-parse still saves that replay and nothing after it. |
| | `TestIngestBytes` | The upload path for new, duplicate, bad, 2v2, and oversized input. |
| | `TestSummaryRate` | Replays/sec excludes duplicates. |
| `integration_test.go` | `TestIngestTwiceSameCounts` | With a real database: a second ingest adds no rows. |
| | `TestWriteModesStoreIdenticalRows` | `rows` and `copy` store identical data. |
| | `TestIngestSampleReplaysTwice` | The real parser over the local sample replays. |
| | `sampleReplayDir`, `hasSampleReplays`, `replayDirOrSkip`, `loadAll` | Helpers for finding sample replays and reading back what was stored. |

---

## `internal/api`: the HTTP API

Handlers for `bwa serve`, on the standard library's `http.ServeMux`. Every
error is `{"error": "..."}` with a matching status.

### `server.go`: routes, dependencies, and serving

| Name | Kind | What it does |
|---|---|---|
| `Store` | interface | The reads the API needs. `*store.Store` implements it. |
| `Ingester` | interface | `IngestBytes`, for uploads. `*pipeline.Ingester` implements it. |
| `Server` | struct | The store, ingester, logger, and the upload semaphore (a buffered channel). |
| `New` | func | Builds a `Server` with a given upload limit. |
| `Server.Handler` | method | Registers every route and wraps them in logging and panic recovery. |
| `ShutdownTimeout` | constant | 10 s for requests in flight after a stop signal. |
| `Serve` | func | Serves on a listener until the context is cancelled, then shuts down gracefully. Two goroutines in an errgroup: one serves, one waits and calls `Shutdown`. |

### `middleware.go`

| Name | Kind | What it does |
|---|---|---|
| `statusRecorder` | struct | Wraps the response writer to remember the status code. |
| `statusRecorder.WriteHeader` | method | Records the status, then writes it. |
| `Server.logRequests` | method | Logs method, path, status, and duration for every request. |
| `Server.recoverPanics` | method | Turns a handler panic into a logged 500 with a JSON body. |

### `respond.go`: JSON and validation helpers

| Name | Kind | What it does |
|---|---|---|
| `errorBody` | struct | `{"error": "..."}`. |
| `writeJSON`, `writeError` | funcs | Write a JSON body, or an error body, with a status. |
| `Server.serverError` | method | Logs an unexpected error and answers 500 without exposing it. |
| `defaultLimit`, `maxLimit` | constants | 20 and 100 items per page. |
| `validMatchups` | variable | The six matchup names. |
| `parseID`, `parseLimit`, `parseCursor`, `checkMatchup`, `parseRace` | funcs | Validate request input; their errors become 400 messages. |
| `tallyJSON`, `newTally` | struct, func | A tally with its win rate, as the API reports it. |
| `rate` | func | A ratio, or `nil` (JSON `null`) when the divisor is 0. |

### `replays.go`: replay endpoints

| Name | Kind | What it does |
|---|---|---|
| `maxUploadBody` | constant | 8 MB plus room for the multipart form. |
| `uploadResult` | struct | The ID and `ok` or `duplicate`. |
| `Server.uploadReplay` | method | `POST /replays`: takes a semaphore slot or answers 429, caps the body, ingests, maps the outcome to 201, 200, or 422. |
| `replayItem`, `playerItem`, `replayList` | structs | The list response and its page cursor. |
| `Server.listReplays` | method | `GET /replays`: validates, asks the store for `limit + 1` rows, sets `next_cursor`. |
| `replayDetail`, `playerDetail` | structs | One replay with its players' metrics. |
| `Server.loadReplay` | method | Reads `{id}` and loads the replay, answering 400 or 404 itself. |
| `Server.getReplay` | method | `GET /replays/{id}`. |
| `buildStep`, `playerBuild` | structs | Build order output. |
| `Server.getBuildOrders` | method | `GET /replays/{id}/build-orders`. |
| `minuteJSON`, `playerTimeline` | structs | APM curve output. |
| `Server.getTimeline` | method | `GET /replays/{id}/timeline`. |

### `stats.go`: statistics and scouting

| Name | Kind | What it does |
|---|---|---|
| `Server.healthz` | method | `GET /healthz`: 200 when the database answers, 503 when not. |
| `nonMirror` | variable | PvT, PvZ, TvZ. |
| `raceRecord`, `matchupJSON` | structs | A matchup with each race's wins and win rate. |
| `Server.matchupStats` | method | `GET /stats/matchups`, always listing all three non-mirror matchups. |
| `openingJSON`, `openingItems` | struct, func | An opening's share and record; shares are per race. |
| `Server.openingStats` | method | `GET /stats/openings?matchup=`. |
| `scoutingReport` | struct | A player's total record against a race and their openings. |
| `Server.playerOpenings` | method | `GET /players/{name}/openings?vs=`. |

### Tests in `internal/api`

| File | Name | What it checks |
|---|---|---|
| `api_test.go` | `fakeStore`, `fakeIngester` | Fakes for the two interfaces. |
| | `do`, `multipartFile`, `quietLog` | Helpers: send a request; build an upload body; discard logs. |
| | `TestValidation` | Every bad parameter is a 400 naming the problem. |
| | `TestNotFoundAndHealth` | 404 for an unknown replay; healthz 200 and 503. |
| | `TestPanicRecovery` | A panic becomes a JSON 500 and the server keeps working. |
| | `TestListPaging` | `limit + 1` is requested and the extra row becomes `next_cursor`; filters are trimmed and passed on. |
| | `TestUploadStatus` | 201, 200, 422, and 500 for each upload outcome. |
| | `TestUploadBadRequests` | Missing file field, non-multipart body, and an oversized body (413). |
| | `TestUploadLimit` | A second upload gets 429 while the only slot is held, and the slot frees afterwards. |
| | `TestServeShutsDownGracefully` | Cancelling `Serve` lets a request in flight finish, then returns nil. |
| `integration_test.go` | `seedGame`, `getJSON`, `itoa` | Helpers: save an analyzed game; GET and decode. |
| | `TestAPIAgainstDatabase` | Every read endpoint against seeded games: order, pagination, filters, detail, build orders, timeline, stats, scouting. Needs `TEST_DATABASE_URL`. |
| | `TestUploadAgainstDatabase` | Real uploads through the parser: garbage is 422 and recorded; the sample is 201, then 200; the scouting report finds its player. |

## `migrations/`

| File | What it is |
|---|---|
| `migrations.go` | `FS`, an `embed.FS` holding every `.sql` file, so the binary carries its schema. |
| `0001_init.sql` | The four tables: `replays`, `players`, `build_events`, `apm_minutes`, with their indexes. |

---

## Other files

| File | What it is |
|---|---|
| `Makefile` | `build`, `test`, `vet`, `lint`, `db-up`, `db-down`, `migrate`, `bench` (`make bench CORPUS=<dir>`; deletes stored replays), `smoke` (Docker end-to-end check), `clean`. `RACE=` turns off the race detector on machines without a C compiler. |
| `Dockerfile` | Two stages: build a static `bwa` with Go, copy it alone into `distroless/static:nonroot`. Default command `serve --addr :8080`. |
| `.dockerignore` | Keeps `.git`, `testdata`, `bin`, and docs out of the build context. |
| `docker-compose.yml` | `postgres`; `migrate`, which runs once; and `app`, which serves on :8080 after migrate succeeds. `make db-up` starts only `postgres`. |
| `scripts/smoke.sh` | `make smoke`: brings the stack up, uploads screp's public sample (201, then 200), rejects a non-replay (422), checks the scouting report and matchup stats, tears down. |
| `.github/workflows/ci.yml` | CI on every push: a `test` job (build, vet, golangci-lint, `go test -race` against a Postgres service) and a `smoke` job (`make smoke`). |
| `go.mod`, `go.sum` | Module definition and dependency checksums. |
| `.gitattributes` | LF line endings; `.rep` files treated as binary. |
| `PLAN.md` | The spec. |
| `docs/` | `progress.md` (status), `architecture.md` (design and data findings), `decisions.md` (why), `goals.md` (what the project must prove), `benchmarks.md` (results, from M4), and this file. |
| `testdata/` | Local sample replays and golden files. Never committed. |
