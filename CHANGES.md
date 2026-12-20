# DO Manager Changelog

## Phase 17 — MIT license

- **The repository is public but had no license**, so nobody else had permission to use the code. Added `LICENSE`
  (MIT) and a License section in the README. No code changes.

## Phase 16 — A push cancels the garbage-collection wait; schedules own garbage collection

- **A push during the wait kept the run alive, waiting for quiet again.** It now ends the wait: no GC, and the run
  succeeds, since the run that push leads to will start GC. Only pushes after the wait began count, compared by
  the registry's own clock; the wait is now always the full `wait_period`.
- **With a schedule that collects, other runs only delete tags** (`RunSettings.DeferGarbageCollection`); `run --gc`
  overrides. Schedules that are dry runs or have GC off don't count, nor do another registry's.
- **Scheduled runs also collect leftovers.** A schedule usually finds nothing to delete after other runs have, so
  it would never have collected. It now does when untagged manifests exist and no GC started in 20 hours.
- **Docs:** README, AGENTS.md, `cleanup`, `cli`, `configuration`, `deployment`, `scheduling`; flows 01–03.
  **Tests:** `TestQuietPeriodStopsOnNewPush`, `TestGarbageCollectionIsLeftToASchedule`,
  `TestScheduledRunCollectsLeftovers`. **Files:** `manager/index.go`, `manager/manager.go`,
  `manager/config.go`, `cli/cli.go`.

## Phase 15 — Repository selection in manual runs; delete only when garbage collection is active

- **The original interface couldn't pick repositories.** Added `-repo`, `REPOSITORIES` (env-driven `main.go`) and a
  seventh `run.sh` argument; each replaces `cleanup.repositories`. Blank values are errors.
- **A run could start GC right after one it overlapped had ended**, and treated any API error as "no GC active". It
  now checks before deleting and only deletes if one is running, and starts one only on a clear "none" (404).
- **`garbage_collection: false` in the config file was ignored by the original interface**; it now applies. Use it
  with DigitalOcean's automatic garbage collection, which the API doesn't report and so can't be detected.
- **Docs:** README, `.env.sample`, AGENTS.md, `cleanup`, `cli`, `configuration`, `architecture`; flows 01–03.
  **Tests:** `TestLegacyRepoFlag`, `TestRunContainerManagerHonours…`,
  `TestRunCleanupDeletesOnlyWhenGarbageCollectionMayBeActive`. **Files:** `manager/index.go`,
  `manager/manager.go`, `cli/cli.go`, `main.go`, `scripts/run.sh`.

## Phase 14 — Clean only chosen repositories

- **Every cleanup covered the whole registry**, so one image's tags couldn't be cleared on their own. `run` and
  `schedule add` now take `--repo REPO` (repeatable). In the config file, `cleanup.repositories` (set by
  `init --repo`) limits every run, legacy entries included, and a schedule's `repositories` replaces it. With
  none set, all repositories are cleaned as before.
- **Same safety rules:** all sources are still read and the run fails closed; the threshold still uses
  registry-wide usage. An unknown repository stops the run before deleting; a blank `--repo`, a tag or digest in
  it, and a bare argument (`run my-api`, previously ignored and so a full cleanup) are errors.
- `schedule list` and `schedule add` print which repositories are cleaned.
- **Docs:** `cleanup`, `cli`, `configuration`, `scheduling`, README, AGENTS.md; flows 01–03 (line references, and
  the filter in 01 and 03). **Tests:** `TestRunCleanupOnlyNamedRepositories`, `…UnknownRepositoryDeletesNothing`,
  `…NamedRepositoryStillFailsClosed`, `TestRepoFlag`, `TestCleanupRepositories`, `TestRunContainerManagerHonoursConfiguredRepositories`, config round trip and validation. **Files:**
  `manager/index.go`, `manager/config.go`, `cli/cli.go`.

## Phase 13 — Go 1.27.5 security update

- **The build pinned Go 1.23.4, which no longer gets security fixes**: `govulncheck` found 43 known standard-library
  vulnerabilities in code this project calls. Go 1.27.5 (2026-12-08) also fixes six newer CVEs (CVE-2026-97044,
  97047, 97048, 97049, 97050, 97053) that the vulnerability database did not list yet.
- **Fix:** toolchain `go1.23.4` → `go1.27.5` in `go.mod`, `GO_VERSION` in `scripts/build.sh`, and the Dockerfile
  example (`docs/deployment.md`). The language version stays `go 1.23.0`. No code changes.
- `scripts/build.sh` installs Go only when none is found, and the `golang` Docker images ignore the `toolchain`
  line, so the image tag has to be updated by hand.
- **Docs:** `AGENTS.md`, `docs/architecture.md`. **Tests:** existing suite, plus a `govulncheck` scan on Go 1.27.5.

## Phase 12 — Garbage-collection wait reports to the run's output

- **`WaitForQuietPeriod` printed straight to stdout**, so under the daemon its progress lines ("Waiting for quiet
  period…", "Recent push activity detected…") bypassed the daemon's logger and the `[schedule]` prefix, and tests
  couldn't capture them. It now takes the run's `io.Writer` (`WaitForQuietPeriod(ctx, out)`), and
  `runGarbageCollection` passes the writer it already had. A nil writer falls back to stdout. Behaviour is
  otherwise unchanged. This closes the last of that open follow-up.
- **Flows:** the flow 01 caveat about stdout is removed and its `manager.go` line references are updated. Five
  caveats across the three flows rendered with a stray space before punctuation ("**Title** , rest"), left over
  from the Phase 11 conversion; fixed.
- **Docs:** `docs/cleanup.md` says where the progress lines go; the follow-up is dropped from
  `docs/architecture.md`; `manager.go` line references updated there and in `AGENTS.md`. The Phase 10 entry
  below no longer names another project.
- **Tests:** `TestWaitForQuietPeriodWritesToRunWriter` (`manager/cleanup_e2e_test.go`). **Files:**
  `manager/manager.go`, `manager/index.go`.

## Phase 11 — Agent-neutral instructions and a leaner session context

The agent instructions lived in `CLAUDE.md` (~3,100 tokens, loaded on every turn), which only one coding agent
reads, and nothing told agents to skip the large generated flow renderings (~50,000 tokens across six files).
The flow generator and its specs were committed under `docs/flows/tools/`.

- **`AGENTS.md`** (new) — the instructions in the agent-neutral location, restructured and trimmed to ~2,000
  tokens: a "Where to look" table, the cleanup spine, in-use detection and scheduling in brief (detail points to
  `docs/`), the safety/compatibility/dependency constraints unchanged, quiet test commands, context rules (read
  only a flow's `.md`; read only the top CHANGES.md entry), and the post-change checklist (now 11 items, with a
  "keep the context lean" item; README and `.env.sample` share one item). `CLAUDE.md` now contains only
  `@AGENTS.md`.
- **Roadmap** — the open follow-ups (Droplet source, non-DOKS clusters, `WaitForQuietPeriod` writing to stdout)
  moved from `CLAUDE.md` to a new "Open follow-ups" section in `docs/architecture.md`.
- **`docs/flows/`** — the three flows were regenerated from the same content. Each `.excalidraw` now carries its
  own spec, so `docs/flows/tools/` (generator and specs) is removed. Every `file:line` reference was re-checked
  against the current source; one wording fix in flow 03 (log line `:103` is "finished", `:100` is "failed").
  Diagram labels are wrapped onto several lines; flow 01's gate and act columns were reordered so arrows no
  longer overlap. `docs/flows/README.md` is regenerated as a plain index (the "Editing a flow" section that
  described the removed tools is gone).
- No code changes. **Files:** `AGENTS.md`, `CLAUDE.md`, `CHANGES.md`, `docs/architecture.md`, `docs/flows/**`.

## Phase 10 — Agent context & documentation

Adds agent context and reference documentation, scaled to this repository.

- **`CLAUDE.md`** (new) — lean operational reference loaded every session: project structure, the cleanup spine,
  in-use detection, configuration, scheduling and CLI architecture, mandatory safety/compatibility/dependency
  constraints, env vars, build verification, and the **mandatory post-change checklist** (comments, CLAUDE.md,
  CHANGES.md, docs/, docs/flows/, README, `.env.sample`, memory, commit-message rules).
- **`CHANGES.md`** (this file) — phase-numbered history reconstructed from the git log (Phases 1–9) plus this
  entry; newest first, every entry numbered.
- **`docs/`** (new) — reference set with an index: `README.md`, `architecture.md`, `cli.md`, `configuration.md`,
  `cleanup.md`, `sources.md`, `scheduling.md`, `deployment.md`.
- **`docs/flows/`** (new) — System Flows series, one numbered folder per end-to-end flow, each with a traced
  `.md` (`file:line` references), a self-contained styled `.html`, and an editable `.excalidraw` diagram:
  01 cleanup-run, 02 in-use-detection, 03 scheduled-cleanups. Index in `docs/flows/README.md`.
- **`.env.sample`** (new) — every environment variable the env-driven `main.go` and the CLI read.
- No code changes.

## Phase 9 — Only delete images that are not in use; scheduled cleanups

Cleanup used to keep only the N newest tags per repository, so it could delete an image a cluster was still
running. It now checks where images run before deleting anything.

- **Sources** — DigitalOcean Kubernetes clusters (`manager/kubernetes.go`: credentials from the DO API, a minimal
  read-only REST client; pods with their running digests, Deployments incl. scaled to zero, StatefulSets,
  DaemonSets, CronJobs, active Jobs, ReplicaSets with replicas, optional rollback history), App Platform apps
  (`manager/apps.go`: spec, active/pending/in-progress deployments with the pushed digest, recent successful
  history), and pinned images (`repo:tag`, `repo@digest`, or a whole repository).
- **Decision** — `PlanCleanup` (`manager/index.go`, pure): keep a tag in use by tag **or manifest digest**, else
  keep the `keep_latest` newest (sorted by push time, not API order), else delete.
- **Fails closed** — any unreadable source aborts the run before deleting; no configured source refuses to delete
  unless `allow_without_sources`.
- **Config** — `do-manager.yaml` (`manager/config.go`): registry, `token_env` (token never stored), cleanup
  settings, sources, schedules; validated, atomically saved.
- **CLI** (`cli/cli.go`, new package) — `init`, `run [--dry-run] [--schedule]`, `in-use`, `daemon`,
  `cluster|app|pin|schedule add/remove/list`. `cluster add` / `app add` verify the source is readable.
- **Scheduling** — `manager/scheduler.go`: `Daemon` on robfig/cron v3 (5-field, descriptors, `CRON_TZ=`),
  runs never overlap, SIGHUP reloads, each run re-reads the config; `run --schedule NAME` for system crontab.
- **Fixes** — repository/tag listing replaced: the channel-based versions blocked forever on an API error
  (unbuffered error channel read only at the end) or re-requested the same page forever; `DeleteTag` checks the
  status code instead of the status string; push-activity check uses `LatestManifest` across all pages.
- **Behaviour change** — garbage collection starts only when a run deleted something (it makes the registry
  read-only; an hourly schedule would otherwise lock it every hour).
- **Compatibility** — legacy flags, `scripts/run.sh` and env-driven `main.go` keep working; with a config file they
  also apply its sources, without one they warn and keep the old count-only behaviour.
- **Dependencies** — `github.com/robfig/cron/v3`, `gopkg.in/yaml.v3`. No client-go.
- **Tests** — `manager/{images,sources,config,scheduler}_test.go`, `manager/cleanup_e2e_test.go` (fake DO API + fake
  TLS Kubernetes API, asserts the exact DELETE calls, fail-closed, dry-run, threshold), `cli/cli_test.go`.
  Mutation-checked: disabling digest matching makes the e2e test fail on a running image being deleted.

## Phase 8 — Garbage collection can be turned off

- `-cleanup=false` / `CLEANUP_ENABLED=false` skips the garbage collection step while still pruning tags, for
  teams that push so often that GC's read-only window gets in the way. `RunContainerManager` gains `cleanupEnabled`.
- README documents the new argument.

## Phase 7 — Garbage collection waits for a push quiet period

- Starting GC while deployments were still pushing broke those pushes (the registry goes read-only). GC now waits
  until nothing has been pushed for the wait period (`-wait` / `WAIT_PERIOD`, minutes, default 10, 0 disables),
  polling at half the period (minimum 30 s): `HasRecentPushActivity`, `WaitForQuietPeriod`.
- GC status is re-checked after the wait, in case another run started one meanwhile.

## Phase 6 — Repository listing moves to the V2 API; Go 1.23

- `ListRepositories` → `ListRepositoriesV2` (`TokenListOptions`); godo v1.87.0 → v1.151.0; `go 1.23.0` with
  toolchain `go1.23.4`; `scripts/build.sh` installs Go 1.23.4.

## Phase 5 — Don't start garbage collection while one is running

- Checks for an active garbage collection first (`GetActiveGarbageCollection`) and only starts one when none is
  running; removes the unused list-all-GCs helper. Go 1.16 → 1.18, godo v1.61.0 → v1.87.0.

## Phase 4 — One cleanup function for the CLI and env entry points

- The cleanup flow was duplicated in `main.go` and `cmd/clean_registry.go`; moved into `manager/index.go`
  (`RunContainerManager`), called by both.

## Phase 3 — Garbage collection runs after tag deletion

- GC was only started when more than one tag had been deleted in that run; it now starts after the deletion step
  regardless, and the number of deleted tags is printed.

## Phase 2 — Configurable thresholds, pagination, install scripts

- Maximum image count and memory-percentage threshold become arguments (CLI flags, env vars, `run.sh`).
- Pagination for repositories, repository tags and garbage collections (previously only the first page).
- Wait group around tag listing; scripts moved to `scripts/` with Go auto-install in `build.sh`; `structs.go` →
  `types.go`; Go 1.16.

## Phase 1 — Registry cleanup tool

- Initial tool: list repositories and tags, compute registry usage against the subscription's included storage,
  delete tags beyond the newest N, start garbage collection (`untagged manifests and unreferenced blobs`).
- Context passed as an argument; Go module set up; logging; `build.sh` / `run.sh`; README; fix for garbage
  collection not starting (deletion moved out of a goroutine so the count was known before deciding on GC).
