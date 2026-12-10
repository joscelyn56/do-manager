# Scheduled Cleanups — schedule definition, the daemon, and a scheduled run

A schedule is a named cron expression with optional overrides, saved in `do-manager.yaml`. The **daemon** turns the file's schedules into robfig/cron entries and, when one fires, **re-reads the file** and runs the same cleanup spine as `clean_registry run` — never two at once.

- **Source:** `manager/scheduler.go` · `manager/config.go` · `cli/cli.go`
- **Branch:** develop
- **Entry:** `Daemon.Run` (`scheduler.go:31`)

**Diagram:** [scheduled-cleanups.excalidraw](scheduled-cleanups.excalidraw) (open at excalidraw.com) · **Styled page:** [scheduled-cleanups.html](scheduled-cleanups.html)

---

## Defining a schedule

### 1 · `schedule add NAME --cron EXPR [overrides]`

The expression is checked with robfig/cron's standard parser (5 fields, descriptors, `@every`, `CRON_TZ=`). Only override flags actually given are stored, so an unset flag keeps inheriting from `cleanup`. A schedule with the same name is replaced.

- **Code:** `cmdSchedule` `cli.go:542` · `ValidateCron` `config.go:271` (call `cli.go:585`) · `fs.Visit` `cli.go:593`

### 2 · Validated, atomic save

`Save` validates the whole config (duplicate names, every cron expression) and writes a temp file then renames it, so the daemon never reads a half-written file.

- **Code:** `Save` `config.go:180` · `Validate` `:205` (schedules `:247-251`)
- **Writes:** `do-manager.yaml`

### 3 · `schedule list`

Shows each schedule's next run and its resolved settings.

- **Code:** `cli.go:573`

---

## Daemon lifecycle

### 1 · Start

SIGINT/SIGTERM become context cancellation. `load` reads the config, refuses to start with no schedules or no token, registers each schedule and logs the next run times.

- **Code:** `Run` `scheduler.go:31` (`NotifyContext` `:35`, `load` `:39`) · `load` `:65` (no schedules `:70`, token `:73`, `AddFunc` `:79`, start `:83`)

### 2 · SIGHUP — reload schedules

Build a new cron from the file; if that fails, keep the old schedules and log the error; otherwise stop the old cron.

- **Code:** `scheduler.go:44` · `:53-60`

### 3 · SIGINT / SIGTERM — stop

Stop scheduling and wait for a running cleanup to return. The cancelled context also ends a garbage-collection quiet-period wait.

- **Code:** `scheduler.go:49-52`

---

## A scheduled run

### 1 · Cron fires — *per schedule*

The entry calls `runSchedule(name)`.

- **Code:** `scheduler.go:79` → `runSchedule` `:92`

### 2 · No overlap

`TryLock` on the daemon's mutex. If another cleanup holds it, this run is skipped and logged (`[name] skipped: another cleanup is still running`), never queued.

- **Code:** `scheduler.go:93-95`

### 3 · Re-read the config

`RunSchedule` loads the file again and finds the schedule by name, so source and setting edits made since the daemon started apply now.

- **Code:** `RunSchedule` `scheduler.go:107` · `FindSchedule` `:112` · token `:116`

### 4 · Resolve settings

`cleanup` values, then the schedule's non-nil `keep_latest`, `percentage_threshold`, `garbage_collection`, and its `dry_run` and `repositories`.

- **Code:** `Settings` `config.go:297` (overrides `:308-325`)

### 5 · Run the spine

`RunCleanup` with the daemon's context (flow 01). With a schedule in the file, other runs leave garbage collection to it, so a scheduled run that deletes nothing still collects leftovers (flow 01). The result is logged as `[name] finished` or `[name] failed: …`; the daemon keeps running either way.

- **Code:** `scheduler.go:121` · log `:103` (finished) / `:100` (failed)

---

## Override reference

`clean_registry run --schedule NAME` applies a schedule's settings without the daemon — the system crontab route. Flags given on top override the schedule.

| Setting | From `cleanup` | Schedule override | `run` flag |
|---|---|---|---|
| Newest tags kept | `keep_latest` | `keep_latest` | `--keep` |
| Threshold % | `percentage_threshold` | `percentage_threshold` | `--threshold` |
| Garbage collection | `garbage_collection` | `garbage_collection` | `--gc` |
| Repositories cleaned | `repositories` (unset: all) | `repositories` | `--repo` |
| Report only | — | `dry_run` | `--dry-run` |
| Quiet period, rollback history, app history | yes | — | — |

---

## Caveats worth knowing

- **Schedule changes need SIGHUP or a restart; everything else doesn't.** Each run re-reads sources and settings, but the set of cron entries is built only at start and on SIGHUP.
- **Run one daemon per registry.** The no-overlap lock is in memory; two daemons both run every schedule.
- **A skipped run is not retried.** A long garbage-collection wait can make the next due run skip; space schedules accordingly.
- **Times without `CRON_TZ=` use the daemon's local time zone —** usually UTC in containers.
- **System crontab has no overlap guard;** wrap entries in `flock` if they can overlap.

---

## One-line end-to-end · nightly at 03:00

```
cron fires 0 3 * * * → runSchedule → TryLock → RunSchedule re-reads yaml → Settings(nightly) → RunCleanup → log [nightly] finished → Unlock
```
