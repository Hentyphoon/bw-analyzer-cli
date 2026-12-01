# Architecture

## Packages

| Package | Role | May import |
|---|---|---|
| `internal/replay` | Domain types | nothing internal |
| `internal/analyze` | Pure analysis functions | `replay` |
| `internal/parser` | `Parser` interface and screp adapter | `replay` |
| `internal/store` | pgx repository and migrator | `replay` |
| `internal/pipeline` | Concurrent ingest | all of the above |
| `internal/api` | HTTP handlers and middleware | all of the above |
| `cmd/bwa` | Subcommand dispatch | all of the above |

## Analysis (`internal/analyze`)

Every function is pure: it takes `replay` types and returns results, with
no I/O. `Analyze` runs everything for one replay. It refuses replays that
fail the 1v1 filter, because computer players share player ID 255 and
keying by ID is only safe for two humans.

### APM, EAPM, and redundancy

The definitions are screp's, so the totals can be checked against it.
`internal/parser/analyze_test.go` asserts that, for every sample replay,
our APM and EAPM round to screp's integers and our redundancy matches.

- **Counted commands.** Every command the library attributes to a player
  listed in the header. Observer chat uses IDs 128 and up and is excluded.
- **Effective.** `IneffKind == IneffKindEffective`. screp's heuristics flag
  unit-queue overflow, too-fast cancels, too-fast repetition, too-fast
  reselection, repetition, and repeated hotkey assignment.
- **Divisor.** Minutes up to the player's own last command, not the game
  length. Commands with a frame outside the game are counted but ignored
  for the last-command frame and the curve, as screp does.
- **Curve.** One bucket per whole game minute from minute 0 to the end of
  the game, including empty minutes, so both players' curves line up.

Trade-offs. APM rewards spam, which is why EAPM exists; EAPM in turn depends
on heuristics that do not know game state, so a legitimate burst of clicks
can be marked ineffective and real waste can pass. Dividing by the last
command keeps early leavers comparable but makes APM of a player who
stopped acting (idle while losing) look higher than their game average.
Across the 20 players in the 10 1v1 samples, APM ranges from 168 to 407
and redundancy from 0.05 to 0.46.

### Build orders

A build order is a list of commands the player issued, not of things that
finished. Steps come from production commands in order:

1. Drop commands screp marks ineffective.
2. Drop names not on the race's allowlist (`analyze/units.go`). The names
   are spelled exactly as screp reports them, and a test checks each one
   against screp's tables so a typo cannot silently drop a unit.
3. Collapse a structure ordered again on the same position within 10
   seconds into the first order. The gap is measured from the previous
   repeat, so a long burst of clicks collapses fully.
4. When a different structure is ordered on the same position within 10
   seconds, keep only the later order: the worker was re-sent.
5. Collapse the same research ordered again within 10 seconds.

Units are never collapsed. Training several of the same unit is normal, and
screp already marks orders into a full queue as ineffective.

Why these rules, from the samples (see finding 9 below): repeats of the
same structure on one tile cluster within 10 seconds of each other, while
later repeats are minutes apart and are mostly Hatcheries, Nexuses, Cannons,
and Creep Colonies, which look like rebuilds. One Evolution Chamber was
replaced by a Spawning Pool on the same tile 1.9 seconds later, which would
mislead the opening classifier. Research is spammed heavily: 127 effective
repeats of the same research within 10 seconds, such as Psionic Storm
clicked 0.2 seconds apart. Across the 10 1v1 samples, the 9,698 production
commands of the 20 players reduce to 8,309 steps (85.7% kept).

### Worker estimate

`WorkersBefore` estimates a player's worker count just before a frame: the
four starting workers plus every worker whose production started before
that frame. It ignores workers that died and Zerg drones that became
structures, which matches how players name openings ("9 Pool" is a Spawning
Pool ordered at 9 workers).

When production starts depends on the race:

- **Zerg.** A Drone starts when it is ordered. Each one uses up a larva, so
  drone orders already come at the pace they can be made.
- **Terran and Protoss.** A Command Center or Nexus builds one worker at a
  time, and an SCV or Probe takes 300 frames (about 12.6 s at Fastest).
  Players queue several at once, and orders they cannot afford are still
  recorded, so counting orders overcounts badly. Instead each order starts
  when it arrives or when the previous worker finishes, whichever is later.

The plan's original rule (four plus every worker ordered) was tried first.
Results for the 10 Terran and Protoss players (7 Protoss, 3 Terran) in the
10 1v1 samples, at each player's first structures. The third Terran opened
Command Center first, so only two Barracks openings appear:

| First structure | Count of orders | Queue model | Name players use |
|---|---|---|---|
| Pylon (7 players) | 11 to 25 | 8 | 8 Pylon |
| Supply Depot (3 players) | 16 to 21 | 8 or 9 | 9 Depot |
| Gateway (2 players) | 15 to 27 | 10 | 10 Gate |
| Barracks (2 players) | 25 to 30 | 11 | 11 Rax |
| Forge (4 players) | 19 to 33 | 11 or 12 | 11/12 Forge |

A test in `internal/parser` pins the screp sample's Terran at 9 workers
for the first Supply Depot and 11 for the first Barracks.

Zerg, checked the same way on the 10 Zerg players in the samples: the first
Overlord comes at 9 workers for 9 of them ("9 Overlord"), and a Spawning
Pool ordered after it at 9 for all four who did that ("Overpool"). A
Hatchery ordered before the Pool comes at 11 for all five who did that,
where players call the opening "12 Hatch". No drone is lost: in the two of
those games with no ineffective drone orders the count is still 11, and the
12th drone is ordered right after the Hatchery. The difference is timing.
A build command is recorded when the drone is sent, and the walk to the
natural expansion takes several seconds, while players count at placement.
A Pool in the main has a short walk, so its count matches. The drone orders
screp marks ineffective are same-second double taps that an early economy
cannot pay for. This does not affect the classifier: "12 Hatch" in
`PLAN.md` section 8 is defined by order (Hatchery before Pool), not by a
count.

Limits. The 300-frame build time comes from Brood War's unit data, not from
screp, which carries no build times. The model assumes a single town hall:
once an expansion finishes, two queues run in parallel and the estimate runs
low. Openings are decided before that. An order the player could not afford
still enters the modeled queue; the exact opening counts above suggest this
rarely matters early on.

### Opening classifier

`Classify` labels one player's opening from their de-noised build order.
Each race has one `switch` in `classify.go` whose cases are the rules of
PLAN.md section 8, top to bottom, first match wins: the order of the cases
is part of each definition (4 Pool is checked before 12 Hatch, so a 5-worker
pool with an early Hatchery is still a 4 Pool). Every label is a constant in
`openings.go`, so hand labels can be checked against the list.

Rules compare when things were first, or second, ordered. An order that
never happened gets the frame `never`, which sorts after every real frame,
so "Hatchery before Spawning Pool" is true when the player made a Hatchery
and no Pool. "Second Command Center" in the plan means the first one
ordered, since everyone starts with one.

Proxies need positions, which build order steps do not carry, so the
classifier also gets every effective build command with its position
(`Placement`) and both start locations. A structure is a proxy when it is
farther from its owner's start than 40% of the start-to-start distance. A
share works on any map size; in the samples the natural expansion sits at
25 to 28%. When either start location is missing, nothing is a proxy.

Because build orders cover the whole game, a proxy check without a time
limit finds expansions: Forge FE players' cannons at a third base sit past
40%. So a proxy Gateway counts only before 2:30 (the plan's limit) and a
proxy cannon only before 4:00 (added, provisional).

`bwa eval` scores the rules against hand labels. To report accuracy on
labels the rules were not tuned on, `--set holdout` keeps the 30% of files
whose name hash falls in the held-out range, and `--set tune` the rest.

## Storage (`internal/store`)

The schema is PLAN.md section 9, in `migrations/0001_init.sql`. It is
embedded in the binary by the `migrations` package and applied by
`Store.Migrate`: one transaction, under a Postgres advisory lock, recording
each applied file in `schema_migrations`. DDL in Postgres is transactional,
so a failed migration leaves nothing half-applied.

`Store.Save` writes one replay in one transaction: the `replays` row, its
two `players` rows, then each player's build events and APM minutes. The
event tables hold most of the rows, so they are where the two write modes
differ: `rows` sends one `INSERT` per row, `copy` streams them with
`COPY` (`pgx.CopyFrom`). Failed and skipped files get a `replays` row with
a reason and no players, so they are recognized by hash and not retried.

Duplicates are settled in two places. The pipeline looks the hash up
before parsing, so a re-run costs one indexed lookup per file. If two
workers race on identical bytes, the unique constraint on `content_hash`
lets one insert win (`ON CONFLICT DO NOTHING`) and the other gets
`ErrDuplicate`. With `--force`, `Save` deletes the old replay in the same
transaction and its rows cascade away.

## Ingest pipeline (`internal/pipeline`)

```
walk dir --> channel (cap 2 x workers) --> N workers --> Postgres
```

**Why a bounded pool.** One goroutine per file would hold every replay in
memory at once and open as many database transactions as there are files.
A fixed number of workers bounds both. The default is `runtime.NumCPU()`,
since parsing and analysis are CPU work. Workers also wait on database
round trips, so more workers than cores might help; M4's worker-scaling
runs will measure it rather than assume it. The connection pool has one connection per worker, because each
worker holds at most one at a time.

**Backpressure.** The producer walks the directory and sends paths into a
channel with room for 2 x workers. When the workers fall behind, the
channel fills and the producer blocks on its next send. The walk never runs
far ahead of the work, so memory stays flat for a directory of any size.

**Failure isolation.** Each file goes through: read (refusing over 8 MB),
hash, dedup lookup, parse, 1v1 filter, analyze, save. Parse and analyze run
under `recover()`, so a panic in the library or in our code becomes a failed
row, as does any parse error. A worker returns an error only for database
trouble, which is fatal: the errgroup cancels its context, the producer and
other workers stop, and `bwa ingest` exits non-zero after printing the
summary.

**Shutdown, step by step.** Ctrl-C or SIGTERM cancels the root context
(`signal.NotifyContext`).

1. The producer's blocked send sees the cancellation and returns.
2. Each worker finishes the replay in hand. Parsing cannot be interrupted,
   so cancellation takes effect between files: a worker checks the context
   before taking the next path.
3. The replay in hand is saved on a context made with
   `context.WithoutCancel` plus the `--timeout` deadline, so a write under
   way is not torn down half-done but cannot hang forever either.
4. The errgroup's `Wait` returns, and `bwa ingest` prints the summary marked
   interrupted and exits 0. PLAN.md reserves non-zero exits for fatal
   errors.

A unit test cancels a run while a worker is inside `Parse` and checks that
exactly that replay is saved, with a live context, and nothing after it.

**Stage timing.** Workers add the time spent in parse, analyze, and persist
to atomic counters. Atomics, not a mutex, because every worker updates them
on every replay and they are independent of each other. The totals are
summed across workers, so with N workers they can reach N times the wall
time.

## HTTP API (`internal/api`)

`bwa serve` runs the routes in `server.go` on the standard library's
`http.ServeMux`, using Go 1.22 method and wildcard patterns
(`GET /replays/{id}`). Handlers depend on two small interfaces, `Store`
for reads and `Ingester` for uploads, which `*store.Store` and
`*pipeline.Ingester` satisfy; the validation tests use fakes and the
integration tests the real database.

**Uploads** go through `Ingester.IngestBytes`, the same per-replay steps as
`bwa ingest`, so a replay is stored the same way whichever path it came
in. The handler runs in the request's own goroutine (net/http starts one
per request); there is no job queue. A buffered channel with one slot per
allowed upload is the semaphore: a handler takes a slot with a
non-blocking send, and when none is free it answers 429 at once instead of
queueing the client. The request body is capped with
`http.MaxBytesReader` at 8 MB plus room for the form.

**Middleware.** Request logging wraps panic recovery, so a recovered panic
is logged with its 500. Recovery answers with a JSON error rather than
letting net/http drop the connection.

**Pagination** is keyset, not offset: `cursor` is the smallest replay ID
on the previous page and the next query asks for `id < cursor`. A deep
page costs the same index scan as the first, and new ingests cannot shift
the pages a client is walking. The handler asks for `limit + 1` rows; if
the extra one arrives, there is a next page.

**Statistics.** Matchup stats count each game once, from the player whose
race sorts first (`race < opponent_race`), so no self-join is needed; the
second race's wins are the decided games the first race did not win.
`opponent_race` on `players` is what makes the scouting report a single
indexed query: `lower(name) = lower($1) AND opponent_race = $2`, grouped
by opening.

**Graceful shutdown.** `api.Serve` runs two goroutines in an errgroup: one
calls `http.Server.Serve`, the other waits for the context (cancelled on
SIGINT or SIGTERM) and calls `Shutdown` with a fresh 10-second deadline.
`Shutdown` stops accepting connections and waits for requests in flight.
If serving fails first, the errgroup's context wakes the second goroutine,
so neither leaks. The server also sets read-header, read, write, and idle
timeouts so a stalled client cannot hold a connection forever.

## Replay data findings

Checked against screp v1.13.4. Each finding says where it comes from:
**source** means read in the library code, and **sample** means observed in a
replay. Findings marked **open** could not be settled with the samples on hand.

**Sample set (11 replays).** screp's public ShieldBattery ZvT sample plus
10 owner replays from TL.net. All are local only; nothing under `testdata/`
is committed. Versions: 5 pre-1.18 (`-1.16`), 1 from 1.18 to 1.20,
5 from 1.21 onward. Game types: 5 Use Map Settings, 4 Top vs Bottom
(ShieldBattery), 2 One on One. All three races appear. 10 are 1v1 games;
two of those have one observer each. 1 is a 2v2 game, which the filter
skips. Lengths range from 10 to 61 minutes.

| # | Question | Finding | Basis |
|---|---|---|---|
| 1 | Is `Computed` filled automatically? | No. `ParseConfig` never calls `Compute()`; the adapter calls it. `Compute` also sets every command's `IneffKind`, assigns teams from alliance commands, flags observers, and infers the winner. | source |
| 2 | Sections needed | `Commands` (APM, build orders, teams, winners) and `MapData` (start locations: `Compute` only sets `StartLocation` when `MapData` was parsed). `MapGraphics` and `Debug` stay off. | source |
| 3 | Effectiveness and APM | A command is effective when `IneffKind == IneffKindEffective` (0). The library counts every command whose player ID belongs to a header player, so observer chat (ID 128 and up) is excluded. APM = commands ÷ minutes up to that player's **last command frame**, not the game length, rounded to an integer. The adapter keeps the same set of commands; a test checks that the per-player totals equal `CmdCount` and `EffectiveCmdCount`. | source, sample |
| 4 | Coordinate units | Different. `BuildCmd.Pos` is in **tiles** (sample: x from 0 to 127 on a 128-wide map). `StartLocation` is in **pixels** (sample: 3776 = 118 × 32). The adapter multiplies build positions by 32, so `replay.Point` is always pixels. Which tile of the footprint the build position refers to is unverified; at the 40% proxy threshold the difference does not matter. | source, sample |
| 5 | Name strings | Names come from the `repcmd` tables (`Units`, `Techs`, `Upgrades`). The samples contain 133 distinct production names, including 42 build targets and 5 building morphs (Lair, Hive, Greater Spire, Sunken Colony, Spore Colony). Watch for: `Queens Nest` has no apostrophe; Terran add-ons (`ComSat`, `Machine Shop`, `Control Tower`, and so on) arrive as build commands; some units carry a suffix, e.g. `Siege Tank (Tank Mode)`; the Firebat is `Firebat` (`Gui Motang (Firebat)` is the campaign hero). The M2 allowlists in `analyze/units.go` use these exact strings, checked against screp's tables by a test. |  source, sample |
| 6 | Random race | **Resolved by owner decision: record the race played.** The header's race byte is read by screp's `RaceByID`, which knows 0 (Zerg), 1 (Terran), 2 (Protoss). All 32 player slots in the samples hold one of those, but no sample is known to include a Random pick, so whether the header stores the pick (6) or the race played is still unobserved. Either way the adapter records the race played: if the header race is anything else, it takes the race of the player's first structure order (`repcmd.RaceOfUnitID`, which covers structures only). A test rewrites the sample Terran's header race to 6 and checks it is still recorded as Terran. | source, sample |
| 7 | Human vs computer, observers | Human means `Player.Type` is `PlayerTypeHuman`; all computers share ID 255. screp detects observers **only for Melee and UMS game types**: a human with APM < 25 and fewer than 5 build commands. It never checks `One on One` or the `Top vs Bottom` that ShieldBattery 1v1s report. **Resolved (owner decision):** the adapter also marks as an observer any human who never ordered a structure, unless fewer than two players would remain; computers are never reclassified. Samples: both observers (UMS games, already flagged by screp) ordered 0 structures, and every real 1v1 player ordered at least 15. In the 2v2 sample, one player with 0 structure orders is now an observer; the game is still skipped, with three players left. A test adds an idle human to the Top vs Bottom sample and checks the game is kept as a 1v1. | source, sample |
| 8 | Winner coverage | Inferred as "largest remaining team wins" from Leave Game commands, plus a virtual leave for the replay saver, who is identified from chat. Samples: 11 of 11 known, across all three version ranges and all three game types. The M4 corpus will give a real rate. | source, sample |
| 9 | Repeated build commands | Repeats are only partly marked ineffective. In the sample, a Supply Depot at the same tile was ordered at frames 3256, 3262, 3361, and 3516; only 3262 is marked ineffective (repetition). Separately, an Evolution Chamber and then a Spawning Pool were ordered on the same tile 46 frames apart, a changed mind that also shows up. Train spam beyond the queue is marked `unit queue overflow`. Across all samples: 1567 build commands, 77 marked ineffective. Among the effective ones, the same player ordered the same structure on the same tile again 50 times within 10 seconds and 77 times after more than 10 seconds; a different structure followed on the same tile 8 times. So dropping ineffective commands is not enough, and M2 needs the same-structure, same-position collapse from section 7. Gaps from the previous same-structure, same-tile order: 23 within 2 s, 15 at 2 to 5 s, 12 at 5 to 10 s, 10 at 10 to 20 s, 17 at 20 to 60 s, 28 at 1 to 5 min, 22 over 5 min. Repeats past 10 s are mostly Hatchery (19), Photon Cannon (18), Creep Colony (13), Nexus (8), and Extractor (6), which look like rebuilds, so M2 kept the 10 s window. Of the 8 different-structure cases, only one (Evolution Chamber, then Spawning Pool 1.9 s later) is within 10 s; the rest are minutes apart. | sample |

Other notes:

- **Train vs. unit morph.** Both decode to `*repcmd.TrainCmd`. The command type (`Train` vs. `Unit Morph`) distinguishes them, so the domain keeps separate kinds.
- **Parse errors.** Commands that fail to parse are kept out of `Cmds` and listed in `ParseErrCmds`. Each one may hide further commands in the same block. The count is surfaced as `Replay.ParseErrors`.
- **Map names.** The header copy is truncated to 26 bytes, so the adapter prefers `MapData.Name` and strips control characters, which map makers use for colors.
- **Start time.** Stored as seconds since the epoch, converted to UTC.
- **Game type is not a 1v1 signal.** ShieldBattery records 1v1s as `Top vs Bottom`, so the filter looks only at players, never at game type.
