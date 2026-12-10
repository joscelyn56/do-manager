# Cleanup Run — from entry point to garbage collection

Every cleanup — a CLI `run`, a scheduled run, a legacy `-token` call, an env-driven `main.go` — rides **one spine**, `manager.RunCleanup`: gate on sources → collect what's in use → list the registry → plan → threshold / dry-run → delete → garbage-collect. The safety property lives in the ordering: **everything that could make an image look unused is read before the first delete**, and any failure up to that point ends the run with nothing deleted.

- **Source:** `manager/index.go` · `manager/manager.go` · `cli/cli.go` · `main.go`
- **Branch:** develop
- **Entry:** `RunCleanup` (`index.go:116`)

**Diagram:** [cleanup-run.excalidraw](cleanup-run.excalidraw) (open at excalidraw.com) · **Styled page:** [cleanup-run.html](cleanup-run.html)

---

## Four ways in, one spine

Every entry point ends in `RunCleanup`. They differ only in where the settings come from. `RunContainerManager` builds a config from its arguments and, if `do-manager.yaml` exists, takes its sources and `cleanup.repositories` (`index.go:292`). Without one it sets `AllowWithoutSources` after a warning (`:317`) — the old keep-the-newest-N behaviour.

| Entry | Settings from | Path to the spine |
|---|---|---|
| `clean_registry run` | `do-manager.yaml` + run flags (only those given, `fs.Visit` `cli.go:248`) | `cmdRun` `cli.go:214` → `RunCleanup` |
| `daemon` schedule | `do-manager.yaml` re-read each run + schedule overrides | `runSchedule` → `RunSchedule` `scheduler.go:107` → `RunCleanup` `:121` (flow 03) |
| `clean_registry -token …` | legacy flags, including `-repo` (first arg starts with `-`, `cli.go:74`) | `legacy` `cli.go:640` → `RunContainerManager` `index.go:288` |
| `go run main.go` | env vars (`REGISTRY`, `MAX_IMAGE_COUNT`, `REPOSITORIES`, …) | `main.go:83` → `RunContainerManager` |

---

## The spine

### 1 · Source gate — *before any API call*

No cluster, app or pin configured, and `allow_without_sources` not set → return `ErrNoSources`. With nothing to check against, every tag beyond the newest N would look unused.

- **Code:** `index.go:118` · `HasSources` `config.go:282`
- **Writes:** nothing

### 2 · Collect in-use — *fail closed*

`CollectInUse` fills one `InUseSet` from pins, then each cluster, then each app (flow 02). The first source error returns `"…; nothing was deleted"`. A partial set is never used.

- **Code:** `index.go:123-125` · `CollectInUse` `:65`
- **Reads:** DO Kubernetes + Apps APIs, each cluster's API server

### 3 · List the registry

Every repository (`ListRepositoriesV2`, page-token pagination), every tag (100 per page). Usage = Σ `compressed_size_bytes` ÷ the tier's `included_storage_bytes`, rounded up; no included storage counts as 100%. A `--repo` name the registry doesn't have ends the run here.

- **Code:** `index.go:128-157` · `ListRepositories` `manager.go:71` · `checkRepositories` `index.go:133` · `ListTags` `manager.go:99` · `GetAllocatedSubscriptionMemory` `:59`

### 4 · Plan — *pure*

With `--repo`, a schedule's `repositories` or `cleanup.repositories`, only those repositories' tags are planned. `PlanCleanup` sorts each repository's tags newest first by push time itself, then keeps in-use tags, keeps the `keep_latest` newest, and marks the rest for deletion. The plan is printed as a table with a reason per tag.

- **Code:** `index.go:164` · `filterTags` `:339` · `PlanCleanup` `:28` (sort `:42`, in-use `:51`, newest `:53`) · `printPlan` `:268`

### 5 · Threshold — *may stop here*

Usage at or below `percentage_threshold` → stop; nothing deleted. `0` always proceeds.

- **Code:** `index.go:172`

### 6 · Dry run — *may stop here*

Report how many tags would be deleted and stop.

- **Code:** `index.go:179`

### 7 · Delete

Tag by tag. A failed deletion is counted and joined into the returned error; the others continue. Deleting a tag removes only the name — the manifest goes at the next garbage collection, and only if no other tag points at it.

- **Code:** `index.go:196` · `DeleteTag` `manager.go:31` (204/200 expected)
- **Writes:** `DELETE /v2/registry/{registry}/repositories/{repo}/tags/{tag}`

---

## Garbage collection — only after deletions

Garbage collection makes the registry **read-only** while it runs. If the config file has a schedule that collects, other runs leave it to that schedule. Otherwise it starts only when this run deleted at least one tag, or a scheduled run finds untagged manifests and no collection in the last 20 hours (`needsLeftoverGC` `manager.go:224`) (`collectGarbage` `index.go:219`), and only after pushes have settled.

### 1 · Enabled?

`garbage_collection: false` (or `--gc=false`, `-cleanup=false`, `CLEANUP_ENABLED=false`) → say so and stop. Deleted tags then free space at the next collection.

- **Code:** `runGarbageCollection` `index.go:242`

### 2 · Already running?

An active garbage collection, or an API error that leaves it unknown → stop. `RunCleanup` also checks before the first delete: if one is running then, the run only deletes.

- **Code:** `index.go:247` · `GetActiveGarbageCollection` `manager.go:45`

### 3 · Wait for a push quiet period — *can take a while*

Wait `wait_period`, checking for pushes every half period (at most 30 s apart). A push since the wait began ends it: no garbage collection, and the run succeeds, because the run that push leads to will start it. `0` skips. Also ends if the context is cancelled (daemon stopping).

- **Code:** `index.go:251` · `WaitForQuietPeriod` `manager.go:169` · `latestPush` `:131`

### 4 · Re-check

Another run may have started garbage collection during the wait. Only a clear "none" (404) goes on.

- **Code:** `index.go:255`

### 5 · Start

Type `untagged manifests and unreferenced blobs`. A failure to start is printed; the run itself still succeeds.

- **Code:** `index.go:259` · `StartGarbageCollection` `manager.go:259`

---

## Decision reference

| Check, in order | Decision | Reason printed |
|---|---|---|
| Matches the in-use set by tag, manifest digest, or whole-repo pin | keep | `in use: <where>; …` |
| Among the `keep_latest` newest (by push time) | keep | `one of the N newest` |
| Otherwise | **delete** | `not in use` |

---

## Report fields

| Report field | Meaning |
|---|---|
| `Tags` | tags seen across all repositories, including ones `--repo` leaves out |
| `ToDelete` | tags the plan marked for deletion |
| `Deleted` / `Failed` | deletions that succeeded / failed |
| `UsagePercent` | registry usage, rounded up |
| `GCStarted` | this run started a garbage collection |

---

## Caveats worth knowing

- ⚠️ **The ordering is the safety property.** Collecting in-use images before listing and deleting means a source failure can only ever cost a skipped run, never a deleted image. Any new step that can fail belongs before step 7.
- **In-use tags don't count toward `keep_latest`.** Two old in-use tags plus `keep_latest: 3` leaves five.
- **The plan is computed even when nothing will be deleted** (below threshold, dry run), so the output always shows what *would* happen.
- **Legacy entries without a config file still delete by count only,** after a warning. That keeps `scripts/run.sh` working; adding a `do-manager.yaml` next to it turns protection on.

---

## One-line end-to-end · clean_registry run

```
cmdRun → LoadConfig + flags → RunCleanup → source gate → CollectInUse (pins · clusters · apps) → list repos + tags · usage % → PlanCleanup → threshold / dry-run → DeleteTag ×N → quiet period → StartGarbageCollection
```
