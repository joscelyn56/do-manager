# DO Manager Changelog

## Phase 10 — Agent context & documentation

Brings over the project-documentation setup used in the datalyzer project, scaled to this repository.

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
