# Cleanup

How one run decides what to delete and what happens around that decision. Code: `manager/index.go`.

## The decision — `PlanCleanup`

`PlanCleanup(tags, inUse, keepLatest)` (`index.go:28`) is pure: no API calls, no output. It groups the tags by
repository, **sorts each repository's tags newest first by push time** (`UpdatedAt`; ties by tag name, `index.go:42`)
and walks them in order:

| Check (in order) | Decision | Reason shown |
| --- | --- | --- |
| `inUse.Lookup(tag)` matches by tag name, manifest digest, or a whole-repo pin | keep | `in use: <where>; <where>` |
| position < `keep_latest` | keep | `one of the N newest` |
| otherwise | **delete** | `not in use` |

In-use is checked first so the reason names where an image is used even when it's also among the newest.
In-use tags don't count toward `keep_latest`: with `keep_latest: 3` and two old tags in use, five tags remain.

`keep_latest` exists for images that are pushed but not deployed *yet* (a deploy in progress, a release
candidate). `keep_latest: 0` is allowed: then only in-use tags survive.

### Why digests matter

Deleting a tag removes only the name. The manifest it pointed to is removed by the next garbage collection
**if no other tag points to it**. Suppose a pod runs `api:stable`, and `stable` has since moved to a newer build.
The image actually running is the old manifest, which may now be reachable only through an old tag such as
`api:build-41`. Kubernetes sources record the digest the container runtime reports (`imageID`), and `Lookup`
matches `build-41` by that digest, so it's kept. Without this, the next node restart or reschedule of that pod
would fail to pull.

## The run — `RunCleanup`

`RunCleanup(ctx, cfg, token, settings, out)` (`index.go:116`):

1. **Source gate** (`:118`) — no cluster, app or pin configured and `allow_without_sources` not set → `ErrNoSources`.
2. **Collect in-use** (`:123`) — `CollectInUse` (`:65`) adds pins, then each cluster, then each app, printing how
   many references each contributed. **Any error returns `"…; nothing was deleted"`** (`:125`).
3. **List** — every repository (`ListRepositoriesV2`, page tokens), every tag (100 per page). Usage =
   Σ `compressed_size_bytes` ÷ the subscription tier's `included_storage_bytes`, rounded up (`:156`); a tier with
   no included storage counts as 100%.
4. **Plan** (`:164`) and print it as a table (`REPOSITORY TAG PUSHED ACTION REASON`).
5. **Threshold** (`:172`) — usage ≤ `percentage_threshold` → stop, nothing deleted. `0` means always clean.
6. **Dry run** (`:179`) — stop after printing, report how many would be deleted.
7. **Delete** (`:196`) — tag by tag; a failure is counted and joined into the returned error, the rest continue.
8. **Garbage collection** — `collectGarbage` (`:219`): if this run deleted a tag, or is a scheduled run finding
   leftovers. See below.

`Report` returns tags seen, tags to delete, deleted, failed, usage %, and whether GC started.

## Cleaning only some repositories

`cleanup.repositories` in the config file limits every run, including the legacy interface
(where `-repo` or `REPOSITORIES` replaces it). A schedule's
`repositories` replaces it for that schedule, and `run --repo NAME` (repeatable) replaces both. The result is `RunSettings.Repositories`. Only those
repositories' tags reach `PlanCleanup` (`filterTags`, `index.go:339`), so only they are printed and deleted. Empty
means every repository. The rest of the run doesn't change:

- **Every source is still checked**, and the run still fails closed if one can't be read.
- **The threshold still uses the whole registry's usage.** With a threshold set, add `--threshold 0` to clean one
  repository regardless.
- **A name the registry doesn't have is an error, and nothing is deleted** (`checkRepositories`, `index.go:325`), so
  a typo can't be mistaken for a clean run.
- **Garbage collection is always registry-wide**, because DigitalOcean offers nothing narrower. It also removes
  manifests left untagged in other repositories; use `--gc=false` to leave that to a later run.

## Garbage collection

`runGarbageCollection` (`index.go:242`):

1. Disabled (`garbage_collection: false`, `--gc=false`, `-cleanup=false`, `CLEANUP_ENABLED=false`) → say so, stop.
2. A GC is already active, or the API can't say (anything but a 404) → stop. `RunCleanup` also checks before
   deleting: if a GC is running then, it only deletes, even if that GC ends meanwhile.
3. `WaitForQuietPeriod` (`manager.go:169`) — wait `wait_period`, checking for pushes every half period (at most
   30 s apart). **A push during the wait ends it: no GC, and the run completes successfully**, because the run that
   push leads to will start GC. Pushes from before the wait don't count. A failed check is retried, and GC never
   starts without a successful last check. `0` skips the wait. Progress lines go to the run's writer.
4. Re-check, the same way: another run may have started GC during the wait.
5. Start GC of type `untagged manifests and unreferenced blobs`.

GC makes the registry **read-only** while it runs, so pushes fail. That's why it waits for pushes to settle, and
why it doesn't run when there is nothing to collect.

### With a schedule configured

If the config file has a schedule that collects (not `dry_run`, and garbage collection on), **only scheduled runs
start GC**. Other runs (`run`, the legacy interface) delete tags and leave it to the schedule. `run --gc` starts it
anyway. This goes by the config file; nothing checks that the daemon is running.

The schedule may then find nothing left to delete, so a scheduled run that deletes nothing (or stops at the
threshold) still collects when the registry holds untagged manifests and no GC was started in the last 20 hours
(`needsLeftoverGC`, `manager.go:224`). The time limit is there because multi-platform images always show untagged
manifests that GC rightly keeps; without it, an hourly schedule would make the registry read-only every hour.

### DigitalOcean's automatic garbage collection

DigitalOcean can also collect garbage itself (a control-panel opt-in, in public preview when this was written).
Its API doesn't report whether that is on, so this tool can't detect it. Set `garbage_collection: false` and runs
only delete tags. In the legacy interface, `false` in the config file wins over the flag's default of `true`.
DigitalOcean documents it as removing unreferenced *layers* and doesn't say whether it removes untagged manifests;
if storage doesn't drop, start a manual collection now and then.

## Failure modes

| Situation | Outcome |
| --- | --- |
| Cluster/app not found, token lacks access, API error while collecting | Error, **nothing deleted** |
| No sources configured | `ErrNoSources`, nothing deleted |
| Listing repositories/tags or reading the subscription fails | Error, nothing deleted |
| `--repo` / `repositories` names a repository that doesn't exist | Error, nothing deleted |
| Some tag deletions fail | Others still deleted; error lists the failures; GC runs if any succeeded |
| An image is pushed during the GC wait | No GC; the run succeeds |
| GC can't start | Printed; the run itself succeeds |
