# Decisions

Why the plan is the way it is. These were settled with the owner before any code was written.

If you think one is wrong, say so at a milestone review and propose the alternative. Don't change it silently. When you make a new decision during the build, append it to the log at the bottom with the milestone it came from.

## Product

- **Brood War, not StarCraft II.** The owner's choice. The project was first planned around SC2 and then switched, so ignore any SC2 concepts (tracker events, supply snapshots, game loops).
- **The headline feature is an opponent scouting report.** The opening classifier is core, not a stretch goal. It gives the API a purpose beyond storing and listing rows.
- **No supply or economy metrics.** A Brood War replay is a command log with no game state. Recovering supply would mean simulating the game. EAPM and redundancy take that place.
- **Build orders are commands issued, lightly de-noised.** The approximation is accepted and documented, not hidden.
- **1v1 human games of at least two minutes only.** Team games, computer opponents, and instant leaves add noise without helping the scouting question.
- **The classifier is rule-based, not learned.** The labeled set is small and the owner must be able to explain every prediction.
- **Proxy detection uses a relative distance (40% of the distance between starts).** A fixed distance would need tuning per map.

## Engineering

- **Use `icza/screp` instead of writing a decoder.** The time goes into the pipeline, analysis, and API. The parser sits behind an interface so it can be replaced or faked in tests.
- **One binary with subcommands, built in the order parse, ingest, serve.** If time runs out after ingest, the project is still a complete CLI.
- **Standard library first: `net/http`, `flag`, `log/slog`, `testing`.** No Gin, Echo, Cobra, or assertion libraries. The resume is Go-focused, and fewer dependencies means fewer things the owner must explain.
- **A small embedded up-only migrator instead of a migration library.** The schema is four tables.
- **The `rows` write mode stays in the binary.** It makes the unoptimized baseline reproducible from the same build, which is more honest than pointing at an old commit.
- **One transaction per replay.** It keeps failure isolation simple. Batching several replays per transaction is allowed only if profiling shows commit cost dominates and the owner agrees.
- **Hash before parse.** Deduplication is only worth having if it saves the parsing work.
- **Failed and skipped replays are stored as rows.** They are not retried on the next run, and parse-success rates can be queried.
- **`opponent_race` is denormalized onto `players`.** Win-rate queries then need no self-join.
- **A player's identity is their name.** Replays carry no account ID. Name collisions are an accepted limitation.
- **Uploads are synchronous behind a semaphore and return 429 when full.** A job queue would add moving parts for no benefit at this scale.
- **Integration tests use `TEST_DATABASE_URL` rather than testcontainers.** One less dependency, and CI already provides a Postgres service.
- **The per-replay timeout covers database work only.** Library parsing cannot be interrupted, and wrapping it in a goroutine to fake a timeout would leak work.
- **No cloud deployment, dashboards, or metrics endpoint.** They were cut to keep the scope finishable.

## Log

Append new decisions here: milestone, decision, reason.

- M1: keep owner replays and their golden files out of git. They are large, they aren't ours to publish, and the golden files carry player names. Tests that need them skip when they are absent.
- M1: track screp's public ShieldBattery ZvT sample (Apache-2.0) so CI has a real replay to test against.
- M1: the golden test runs end to end through `bwa parse --json` in `cmd/bwa`. That covers the adapter and the CLI's JSON output together.
- M1 (superseded by the M2 Random-race entry below): when a race ID is unknown, map it to `?` and let the 1v1 filter skip the game. Losing a game is better than storing the wrong race.
- M2: APM, EAPM, and redundancy use screp's definitions exactly (divide by the player's last command, not the game length), so tests can assert agreement with the library. Redundancy is stored as a 0 to 1 share, not screp's percent.
- M2: build-order de-noising rules come from the sample data (see `docs/architecture.md`, finding 9). The 10 s repeat window is measured from the previous repeat, so a spam burst collapses fully. A different structure on the same position within 10 s replaces the earlier order. Research repeats within 10 s collapse. Units are never collapsed.
- M2: allowlists are spelled exactly as screp reports names, and a test in `internal/parser` checks every name against screp's tables. That is the only package allowed to import screp, so the check lives there.
- M2: `analyze.Analyze` refuses replays that fail the 1v1 filter, so nothing downstream keys by player ID before the filter has run.
- M2 (superseded by the queue-model entry below): the worker estimate follows the plan as written and is documented as Zerg-only. Whether to correct it for Terran and Protoss is left to the owner before M5.
- M2 (owner approved): replace the plan's worker estimate for Terran and Protoss with a one-at-a-time town hall queue, 300 frames per SCV or Probe. Counting orders put first Pylons and Depots at 11 to 25 workers; the queue model gives 8 or 9 for every sample player, which matches the names players use. Zerg keeps counting drone orders, since larvae already limit them. Supersedes the previous entry that kept the plan's rule as Zerg-only.
- M2 (owner): assume replays are valid Brood War files. Keep the 8 MB size cap, the library's errors, the parser's `recover()`, and the per-replay failure isolation the plan requires, but add no defensive code for corrupt or adversarial data. A review flagged that an implausible game length in a corrupt header could allocate millions of per-minute buckets; that is accepted under this assumption.
- M2: the size cap lives in `internal/replay` (`MaxFileSize`, `ErrTooLarge`) so `bwa parse` and the M3 pipeline share it. The file is read through a limit of the cap plus one byte, so an oversized file is never loaded in full.
- M2 (owner): CLAUDE.md was written from PLAN.md ahead of the build, so some lines describe later steps and may not match the code yet. Leave them as written. Examples at the end of M2: the golden-file command names `./internal/parser/` while the golden test currently lives in `cmd/bwa`, and `make test` lists no `RACE=` override. The one rule the owner changed is replay files; see the next entry.
- M2 (owner): commit nothing under `testdata/`, including screp's public sample and every golden file. Supersedes the M1 entries that tracked the screp sample. Tests that need a replay skip when it is absent, so CI no longer exercises real replays; they run locally. The files were removed from the index only; earlier commits still contain the screp sample and its golden file.
- M2 review fixes: the parser builds its screp config and silenced logger per call instead of keeping them in package-level variables, and `analyze.Analyze` wraps `ErrNot1v1` with the filter's reason. The allowlist and worker-name maps in `analyze/units.go` stay package-level as an accepted exception to "no package-level mutable state": they are lookup tables filled at init and never written, so they are safe to share across goroutines.
- M2 (owner): a player who picked Random is recorded under the race they actually played. When the header race is not T, P, or Z, the adapter uses the race of the player's first structure order; only a player with no structure orders at all stays `?` and is skipped.
- M2 (owner, superseded by the next entry): assume replays are 1v1 games. Observers in `One on One` or `Top vs Bottom` games, which screp does not detect, are not handled; such a game would be skipped as having three players.
- M2 (owner): decide 1v1 by counting the players who actually played, ignoring observers. A human who never ordered a structure is marked an observer, because observers control no units; in the samples both observers ordered 0 structures and every real 1v1 player at least 15. This covers the `One on One` and `Top vs Bottom` games where screp does not look for observers. Two guards: computers are never reclassified (they issue no recorded commands), and nothing changes if fewer than two players would remain. Counting header races alone would not work, since observers have a race too.
- M3: pin `golang.org/x/sync` at v0.22.0. v0.24.0 requires Go 1.26 and would raise the module's minimum; v0.22.0 was already in the graph through screp and has everything `errgroup` needs.
- M3: the pipeline defines its own two-method `Store` interface (`IDByHash`, `Save`), which `*store.Store` satisfies. Unit tests use a fake to check cancellation, failure isolation, and dedup without a database; integration tests use the real store.
- M3: every database error stops the run, including a per-replay timeout. If one replay's write cannot finish in 30 s, the database is in trouble and later writes would fail the same way. Only problems with a replay itself become failed rows.
- M3: a file that cannot be opened or read (permissions) is counted as failed and logged but gets no row: without its bytes there is no hash to key the row by. A file over 8 MB is hashed by streaming and does get a failed row.
- M3: cancellation takes effect between files. Parsing cannot be interrupted, so a worker checks the context before taking each file and otherwise finishes the replay in hand. Its database work runs on `context.WithoutCancel` plus the per-replay timeout, so an in-flight write completes during shutdown. An interrupted run returns its summary and exit code 0, since PLAN.md reserves non-zero exits for fatal errors.
- M3: the pool size equals the worker count. Each worker holds one connection at a time (a dedup lookup, then a save), so no worker waits on the pool.
- M3: replays/sec counts replays written (ok, failed, skipped) per wall-clock second. Duplicates are excluded: they cost one indexed lookup and no write, so counting them would inflate the rate on a re-run.
- M3: integration tests get a private schema per test (`internal/store/storetest`), dropped and recreated at the start. Test packages run in parallel against one database, and separate schemas keep them from seeing each other's rows.
- M3: `opening` is stored as an empty string until the M5 classifier fills it; the column is NOT NULL. (From M5 every `ok` replay gets a label; replays ingested earlier keep the empty string until re-ingested with `--force`.)
- M4 (owner, 2026-12-01): build M4, M5, M6, and M7 back to back without stopping for review between them, each on its own branch stacked on the previous one (`m4-benchmarks`, `m5-classifier`, `m6-api`, `m7-package`), then push the branches and open one pull request per milestone. This overrides "stop for review after each milestone" and "don't push" for this batch only. Results that need the corpus (M4) or `labels.csv` (M5) are left empty rather than estimated.
- M4: the benchmark runner is a `bwa` subcommand rather than a shell script, following the one-binary decision. It drives the same `pipeline.Ingester` as `bwa ingest`, empties the tables through the store (no `psql` needed), and reads the same `Summary`. Because it deletes every stored replay before each run, it refuses to start without `--confirm-truncate`.
- M4: the analysis micro-benchmarks run on a synthetic 20-minute game, so they run everywhere including CI; the parser ones use the screp sample and skip without it.
- M5: the classifier reads proxy positions from the effective build commands (`Placement`), not from build order steps, so `BuildStep` keeps its shape and the build order tests and golden files stay as they were.
- M5: the plan's rules are coded literally, in its order, with "A before B" true when B never happened. Rule-order cases that look wrong on the samples (Nexus before Forge; Gateway, Nexus, Core) are left as written and raised with the owner, because changing a definition is a label-set decision.
- M5: a proxy cannon counts for Cannon Rush only before 4:00 (provisional). Without a limit, later cannons at expansions turned 3 of 7 Protoss Forge FE samples into Cannon Rush.
- M5: the held-out split for classifier accuracy is by file-name hash (30%), not random, so it is reproducible without a seed and both players of a game land on the same side.
- M6: handlers depend on two small interfaces (`api.Store`, `api.Ingester`) rather than the concrete types, so validation and status-code tests run without a database. The integration tests use the real store.
- M6: the upload semaphore is a buffered channel taken with a non-blocking send: a full channel is an immediate 429 rather than a queue (the plan's "synchronous behind a semaphore" decision).
- M6: pagination is keyset on the replay ID, fetching `limit + 1` rows to know whether a next page exists. The cursor is the plain ID: nothing about it is secret, and an opaque encoding would be one more thing to explain.
- M6: `/stats/matchups` always lists PvT, PvZ, and TvZ, with zero games and `null` win rates when empty, so clients need no special case for a missing matchup.
- M6: `bwa serve` sizes the pool at the upload limit plus NumCPU: each upload holds at most one connection, and reads are short.
- M7: the runtime image is `distroless/static:nonroot`: the binary is static, so it needs no C library or shell, and it runs as a non-root user. Migrations run as a one-shot compose service that the app waits on (`service_completed_successfully`), so the app never starts against a missing schema.
- M7: the smoke test uploads screp's public sample from the Go module cache instead of a committed file, keeping the rule that nothing under `testdata/` is committed while still testing a real replay end to end.
