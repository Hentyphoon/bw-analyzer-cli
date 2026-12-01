# Progress

Read this first each session. Update it whenever a step finishes.

## Current state

- **Current milestone:** M7 Package, awaiting review; M4 to M7 all built, on stacked branches with one pull request each (owner decision, 2026-12-01; see `docs/decisions.md`). M4's results wait on the corpus and M5's accuracy on `labels.csv`.
- **Last updated:** 2026-12-01
- **Next step:** owner reviews the M4 to M7 pull requests in order (each is based on the previous branch), and checks that CI's smoke job passes on `m7-package`. Then run `make bench CORPUS=<dir>` on the large corpus and fill in `docs/benchmarks.md`, including the profiling finding; review the label set and label about 100 replays for `bwa eval --set holdout`.

## Owner prerequisites

The owner ticks these. Stop and ask if one is needed and still unticked.

- [x] 5 to 10 sample 1v1 replays in `testdata/replays/`, all three races, at least one pre-1.18 and one Remastered (needed for M1). 10 owner replays from TL.net plus screp's public sample, all local only; see `docs/architecture.md`.
- [x] Local Postgres for integration tests: role `bwa` (password `bwa`) owning databases `bwa` and `bwa_test` on the native PostgreSQL 18 service (needed for M3). On 2026-12-01 that service was no longer on this machine: the local PostgreSQL 17 cluster under `%LOCALAPPDATA%\PostgreSQL\data` has no `bwa` role. The M4 to M7 tests ran against a throwaway PostgreSQL 17.12 cluster created for the session on port 5433 (`postgres://bwa@localhost:5433/bwa_test`). Recreate the `bwa` role before running integration tests locally again.
- [ ] Large benchmark corpus available locally, target 10,000 replays (needed for M4)
- [ ] Label set in `PLAN.md` section 8 reviewed (needed for M5)
- [ ] `labels.csv` with about 100 hand-labeled replays (needed for M5)

## Milestones

Status is one of: not started, in progress, awaiting review, done.

| Milestone | Status | Notes |
|---|---|---|
| M0 Scaffold | done | `4191db8`. Module layout, flag-based subcommand dispatch with stubs, Makefile, Postgres 16 compose, GitHub Actions CI (build, vet, golangci-lint, `go test -race`). Module renamed in `5df7203`. |
| M1 Parse | done | `16a4a04`, `345eb0c`. Domain types, frame helpers, content hash, 1v1 filter, screp adapter, `bwa parse <file> [--json]`, golden test. Findings for all nine unconfirmed library items are in `docs/architecture.md`. Two remain open with safe fallbacks (Random race, and observers in non-melee games). |
| M2 Analyze | done | `271d27a`, `4caa697`, `485eb7b`, plus docs, the worker queue model, the 8 MB size cap in `bwa parse`, and review fixes. CI passed on `8ecf9a2` (build, vet, golangci-lint, `go test -race`), with the replay-dependent tests skipped there because `testdata/` is not committed. APM, EAPM, redundancy, per-minute curves, de-noised build orders with per-race allowlists, worker estimate, matchup, and `Analyze` for one replay. `bwa parse` prints APM, EAPM, redundancy, and build orders (`--minutes`, default 5). Tests cover the section 12 edge cases; computed APM, EAPM, and redundancy agree with screp on all 11 samples. |
| M3 Store and ingest | awaiting review | `4d33280` store (embedded migration `0001_init`, up-only migrator, `Save` with `rows` and `copy` modes, `LoadReplay`, `Counts`), `612d9b1` pipeline (producer, bounded channel, errgroup workers, dedup, failure isolation, cancellation, stage timing), `a8cdaf7` `bwa migrate` and `bwa ingest`. Done-when checks, run locally on 2026-10-13 against a native PostgreSQL 18 (no Docker on this machine): all tests pass with `TEST_DATABASE_URL` set, none skipped; `bwa ingest testdata/replays` twice gives the same row counts (11 replays: 10 ok, 1 skipped; 20 players, 8,309 build events, 588 APM minutes; the second run reports 11 duplicates and writes nothing); a Ctrl-Break (Windows' Ctrl-C equivalent for a background process) 1.5 s into a 660-file run printed the interrupted summary, exited 0, and left only complete replays. Not yet run: the race detector, which needs CI. |
| M4 Benchmarks | in progress | Branch `m4-benchmarks`. `--cpuprofile` and `--memprofile` on `bwa ingest`; `bwa bench` plus `make bench CORPUS=<dir>` run the section 13 matrix and print a report shaped like `docs/benchmarks.md`; `go test -bench` micro-benchmarks for analysis and parsing, with results recorded. Checked on the 11 samples (bench report and both profiles produced; those numbers are too small to record). Not done: the done-when needs the 10,000-replay corpus for the throughput table and the profiling finding. |
| M5 Classifier | in progress | Branch `m5-classifier`. Every label in `analyze/openings.go`, rules in `analyze/classify.go` (PLAN.md section 8, plus the 4:00 proxy cannon limit), `opening` filled at ingest and shown by `bwa parse`, `bwa eval` with overall and per-race accuracy, per-race confusion matrices, and a `--set tune|holdout` split. Rule tests cover every rule, rule-order conflicts, and the proxy boundary. On the 11 samples every player gets a plausible label (5 Forge FE, 2 Stargate, 5 12 Hatch, 4 Overpool, 1 12 Pool, 2 1 Rax FE, 1 14 CC). Not done: the done-when needs your `labels.csv` for accuracy, and the label set in section 8 is not reviewed yet. |
| M6 API | awaiting review | Branch `m6-api`. `bwa serve` with every section 11 endpoint, validation (400), keyset pagination, upload semaphore (429), body cap (413), request logging, panic recovery, server timeouts, and graceful shutdown with a 10 s deadline. Done-when checks, run 2026-12-01 against the scratch PostgreSQL 17.12: API tests pass (validation, upload codes, panic recovery, paging, shutdown with a request in flight, and every endpoint against a real database); with the 11 samples ingested, the scouting endpoint returned the right openings and records over live HTTP, and uploading the screp sample again returned 200 with its existing ID. |
| M7 Package | awaiting review | Branch `m7-package`. Two-stage `Dockerfile` (static binary on `distroless/static:nonroot`), compose with `postgres`, a one-shot `migrate`, and `app`; `scripts/smoke.sh` (`make smoke`) brings the stack up from a clean checkout, uploads screp's public sample from the Go module cache (201, then 200 as a duplicate), rejects a non-replay (422), and checks the scouting report and matchup stats; a CI job runs it on every push. README has the quick start, architecture summary, metric definitions, the known limitation, and the benchmark status. Not run locally: this machine has no Docker, so the done-when check is the CI smoke job. |

## Deviations from the plan

Anything built differently from `PLAN.md`, with the reason. One line each, prefixed with the milestone.

- M7: the done-when (`docker compose up`, then an upload and a query) is checked by `scripts/smoke.sh` in a CI job rather than by hand, because this machine has no Docker. The script also runs locally with `make smoke`.
- M7: README benchmark highlights say "not measured yet" with a link, since no corpus run exists; no target figures are quoted.
- M6: `bwa serve` also takes `--timeout` (per-upload database work, as in `bwa ingest`). An upload over the body cap answers 413, which section 11 does not list.
- M6: `GET /replays` lists analyzed (`ok`) replays only; failed and skipped files are reachable by ID. An unknown player's scouting report is a 200 with zero games rather than a 404.
- M5: a proxy Photon Cannon counts for Cannon Rush only before 4:00 (`analyze.ProxyCannonBy`). Section 8 sets no limit; without one, 3 of the 7 Protoss sample players, all Forge FE, read as Cannon Rush because of later cannons at expansions. Provisional until checked against labels.
- M5: `bwa eval` takes `--set all|tune|holdout` (not in section 5) so accuracy can be reported on labels not used for tuning, as `docs/goals.md` requires. It prints one confusion matrix per race rather than one for all labels, to keep each readable.
- M5: `bwa parse` prints each player's opening (an `Opening:` line, and `opening` in `--json`). The golden files gain that field; regenerated locally and checked that nothing else changed.
- M4: the benchmark runner is a subcommand, `bwa bench <dir> --confirm-truncate`, which `make bench` calls. Section 5 lists no such command; it keeps one binary and needs no `psql` to empty the tables.
- M4: `bwa bench` leaves CPU model, RAM, disk, and Postgres location as "(fill in)" in its report; Go cannot read them portably.
- M3: `bwa ingest` does not take `--cpuprofile` and `--memprofile` yet; they arrive with M4, which owns profiling.
- M3: `--workers 0` is a usage error rather than "use the default"; leaving the flag out gives `runtime.NumCPU()`.
- M3: the store has a read path (`LoadReplay`, `IDByHash`, `Counts`) before M6, so tests can check that both write modes store identical rows by reading them back.
- M2: `replay.ProductionCmd` carries an `Effective` flag and `replay.Player` carries `Human` and `Observer` (added in M1), which the plan's domain model does not list. De-noising and the 1v1 filter need them.
- M2: de-noising goes beyond section 7's starting point, based on the samples. The 10 s window is measured from the previous repeat, not the first order. A different structure ordered on the same position within 10 s replaces the earlier one. Research repeated within 10 s collapses too.
- M2: the result (`win`/`loss`/`unknown`) is computed in the parser adapter, not in `internal/analyze`, because it needs only the library's winner team and each player's team.
- M2: the worker estimate models SCV and Probe production as a one-at-a-time town hall queue (300 frames per worker) instead of section 7's "four plus worker orders issued", which overcounts Terran and Protoss by 3 to 30. Zerg keeps the plan's rule.
- M2: a human who never ordered a structure is marked an observer, on top of screp's own detection, so observers in `One on One` and `Top vs Bottom` games no longer turn a 1v1 into a skipped three-player game (owner decision).
- M2: a header race other than T, P, or Z (such as a Random pick) is replaced by the race of the player's first structure order, instead of being skipped as "unknown race" (owner decision).
- M2: `bwa parse` has a `--minutes` flag (not in section 5) that limits the build order, default 5. It keeps the golden files readable.
- M1: `go.mod` requires Go 1.25 instead of 1.24, because screp v1.13.4 requires it.
- M2: nothing under `testdata/` is committed, not even screp's public sample (owner decision). Tests that read a replay skip without one, so CI checks the code with hand-built data only: 8 tests skip there, including the golden test, the library-agreement tests, and the `bwa parse` output checks. They run locally.
- M0: the Makefile has a `RACE ?= -race` override (`make test RACE=`) for machines without cgo and a C compiler, such as this Windows box.

## Surprises in the replay data

Anything unexpected found in real replays. These feed `docs/architecture.md` and the owner's interview answers.

- M5: build orders cover the whole game, so rules that look for "a proxy" anything with no time limit catch expansions: Forge FE players' cannons at a third base sit past 40% of the start-to-start distance. The natural expansion sits at 25 to 28% in the samples, so the 40% threshold itself holds up.
- M1: build positions are in tiles, but start locations are in pixels. The adapter multiplies build positions by 32.
- M1: ShieldBattery records 1v1 games as `Top vs Bottom`, so game type can't be used as a 1v1 signal.
- M1: screp's `ineffective` flag catches only some repeated build commands. 50 same-structure, same-tile repeats within 10 seconds were still marked effective, so M2 needs its own collapse step.
- M1: the map name in the header is truncated to 26 bytes. `MapData.Name` has the full name, with color control characters that have to be stripped.
- M2: research is spammed far more than structures. 127 effective repeats of the same research within 10 s, such as Psionic Storm clicked 0.2 s apart.
- M2: counting worker orders badly overcounts Terran and Protoss workers. Players queue workers, and orders they cannot afford are still recorded. The screp sample's Terran has 17 effective SCV orders by 0:39 (850 minerals' worth, from a 50-mineral start). Modeling the town hall as a one-at-a-time queue gives the standard opening counts (8 Pylon, 9 Depot, 10 Gate, 11 Rax) for every sample player.
- M2: worker counts are taken when a build command is issued, not when the structure is placed. For an expansion the drone or probe walks for several seconds first, so a "12 Hatch" shows as 11 workers in all five samples. Main-base structures match their names exactly (9 Overlord, Overpool at 9). The classifier's "12 Hatch" rule is order-based, so this does not misclassify.
- M1: screp only fills `Computed` (winner, teams, observers, ineffective flags) after an explicit `Compute()` call.

## Notes for M3

From the M2 review; all three are done in M3.

- Done: the pipeline uses `replay.MaxFileSize`. An oversized file is hashed by streaming, never loaded, and stored as failed with "replay file too large".
- Done: the skip reason stored is `Replay.SkipReason()`, not parsed from the error.
- Done: parse and analyze run under a `recover()` in the pipeline, so a panic becomes a failed row. Persist is not wrapped: pgx returns errors rather than panicking, and a database error is fatal anyway.

## Questions for the owner

Open questions that block or affect upcoming work. Remove each one when answered and record the answer in `docs/decisions.md`.

- M5: review the label set in PLAN.md section 8 before labeling (prerequisite). Two rule-order cases from the samples to decide on: (1) a Protoss who orders Nexus, then Forge, then Gateway matches Forge FE before Nexus First is checked; (2) Gateway, Nexus, then Cybernetics Core fails 1 Gate FE (which wants the Core before the Nexus) and is labeled by its first tech structure (two Protoss samples come out Stargate this way). Both are coded as written and pinned by tests.
- M5: confirm the 4:00 limit on proxy cannons, or pick another, once labels exist.
