# Cleanup Run — from entry point to garbage collection

Every cleanup — a CLI `run`, a scheduled run, a legacy `-token` call, an env-driven `main.go` — rides **one spine**,
`manager.RunCleanup`: gate on sources → collect what's in use → list the registry → plan → threshold / dry-run →
delete → garbage-collect. The safety property lives in the ordering: **everything that could make an image look
unused is read before the first delete**, and any failure up to that point ends the run with nothing deleted.

- **Source:** `manager/index.go` · `manager/manager.go` · `cli/cli.go` · `main.go`
- **Branch:** develop
- **Entry:** `RunCleanup` (`index.go:113`)

Diagram: [`cleanup-run.excalidraw`](cleanup-run.excalidraw) · styled page: [`cleanup-run.html`](cleanup-run.html)

## Four ways in, one spine

Every entry point ends in `RunCleanup`. They differ only in where the settings come from.

| Entry | Settings from | Path to the spine |
| --- | --- | --- |
| `clean_registry run` | `do-manager.yaml` + run flags (only those given, `fs.Visit` `cli.go:193`) | `cmdRun` `cli.go:170` → `RunCleanup` |
| `daemon` schedule | `do-manager.yaml` re-read each run + schedule overrides | `runSchedule` → `RunSchedule` `scheduler.go:107` → `RunCleanup` `:121` (flow 03) |
| `clean_registry -token …` | legacy flags (first arg starts with `-`, `cli.go:70`) | `legacy` `cli.go:573` → `RunContainerManager` `index.go:241` |
| `go run main.go` | env vars (`REGISTRY`, `MAX_IMAGE_COUNT`, …) | `main.go:74` → `RunContainerManager` |

`RunContainerManager` builds a config from its arguments and, if `do-manager.yaml` exists, takes its sources
(`index.go:244`). Without one it sets `AllowWithoutSources` after a warning (`:260`) — the old keep-the-newest-N
behaviour.

---

## The spine

### 1 · Source gate — *before any API call*

No cluster, app or pin configured, and `allow_without_sources` not set → return `ErrNoSources`. With nothing to
check against, every tag beyond the newest N would look unused.

- **Code:** `index.go:115` · `HasSources` `config.go:262`
- **Writes:** nothing

### 2 · Collect in-use — *fail closed*

`CollectInUse` fills one `InUseSet` from pins, then each cluster, then each app (flow 02). The first source error
returns `"…; nothing was deleted"`. A partial set is never used.

- **Code:** `index.go:120-122` · `CollectInUse` `:64`
- **Reads:** DO Kubernetes + Apps APIs, each cluster's API server

### 3 · List the registry

Every repository (`ListRepositoriesV2`, page-token pagination), every tag (100 per page). Usage = Σ
`compressed_size_bytes` ÷ the tier's `included_storage_bytes`, rounded up; no included storage counts as 100%.

- **Code:** `index.go:125-150` · `ListRepositories` `manager.go:62` · `ListTags` `:90` ·
`GetAllocatedSubscriptionMemory` `:50`

### 4 · Plan — *pure*

`PlanCleanup` sorts each repository's tags newest first by push time itself, then keeps in-use tags, keeps the
`keep_latest` newest, and marks the rest for deletion. The plan is printed as a table with a reason per tag.

- **Code:** `index.go:154` · `PlanCleanup` `:27` (sort `:41`, in-use `:50`, newest `:52`) · `printPlan` `:221`

### 5 · Threshold — *may stop here*

Usage at or below `percentage_threshold` → stop; nothing deleted. `0` always proceeds.

- **Code:** `index.go:162`

### 6 · Dry run — *may stop here*

Report how many tags would be deleted and stop.

- **Code:** `index.go:166`

### 7 · Delete

Tag by tag. A failed deletion is counted and joined into the returned error; the others continue. Deleting a tag
removes only the name — the manifest goes at the next garbage collection, and only if no other tag points at it.

- **Code:** `index.go:176` · `DeleteTag` `manager.go:28` (204/200 expected)
- **Writes:** `DELETE /v2/registry/{registry}/repositories/{repo}/tags/{tag}`

---

## Garbage collection — only after deletions

Garbage collection makes the registry **read-only** while it runs. So it starts only when this run deleted at least
one tag (`index.go:189`), and only after pushes have settled.

### G1 · Enabled?

`garbage_collection: false` (or `--gc=false`, `-cleanup=false`, `CLEANUP_ENABLED=false`) → say so and stop. Deleted
tags then free space at the next collection.

- **Code:** `runGarbageCollection` `index.go:195`

### G2 · Already running?

An active garbage collection → stop.

- **Code:** `index.go:200` · `GetActiveGarbageCollection` `manager.go:39`

### G3 · Wait for a push quiet period — *can take a while*

Poll every half `wait_period` (minimum 30 s) until no repository's latest manifest is newer than `wait_period`. `0`
skips. Returns false if the context is cancelled (daemon stopping).

- **Code:** `index.go:204` · `WaitForQuietPeriod` `manager.go:150` · `HasRecentPushActivity` `:122`

### G4 · Re-check

Another run may have started garbage collection during the wait.

- **Code:** `index.go:208`

### G5 · Start

Type `untagged manifests and unreferenced blobs`. A failure to start is printed; the run itself still succeeds.

- **Code:** `index.go:212` · `StartGarbageCollection` `manager.go:181`

---

## Decision reference

| Check, in order | Decision | Reason printed |
| --- | --- | --- |
| Matches the in-use set by tag, manifest digest, or whole-repo pin | keep | `in use: <where>; …` |
| Among the `keep_latest` newest (by push time) | keep | `one of the N newest` |
| Otherwise | **delete** | `not in use` |

| Report field | Meaning |
| --- | --- |
| `Tags` | tags seen across all repositories |
| `ToDelete` | tags the plan marked for deletion |
| `Deleted` / `Failed` | deletions that succeeded / failed |
| `UsagePercent` | registry usage, rounded up |
| `GCStarted` | this run started a garbage collection |

---

## Caveats worth knowing

> **The ordering is the safety property.** Collecting in-use images before listing and deleting means a source
> failure can only ever cost a skipped run, never a deleted image. Any new step that can fail belongs before step
> 7.

- **In-use tags don't count toward `keep_latest`.** Two old in-use tags plus `keep_latest: 3` leaves five.
- **The plan is computed even when nothing will be deleted** (below threshold, dry run), so the output always shows
  what *would* happen.
- **`WaitForQuietPeriod` prints to stdout**, not the run's writer — under the daemon those lines go to the process's
  stdout rather than the logger.
- **Legacy entries without a config file still delete by count only**, after a warning. That keeps `scripts/run.sh`
  working; adding a `do-manager.yaml` next to it turns protection on.

---

## One-line end-to-end · clean_registry run

**cmdRun** → LoadConfig + flags → **RunCleanup** → source gate → **CollectInUse** (pins · clusters · apps) → list
repos + tags · usage % → **PlanCleanup** → threshold / dry-run → DeleteTag ×N → quiet period →
**StartGarbageCollection**
