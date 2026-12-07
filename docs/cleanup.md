# Cleanup

How one run decides what to delete and what happens around that decision. Code: `manager/index.go`.

## The decision — `PlanCleanup`

`PlanCleanup(tags, inUse, keepLatest)` (`index.go:27`) is pure: no API calls, no output. It groups the tags by
repository, **sorts each repository's tags newest first by push time** (`UpdatedAt`; ties by tag name, `index.go:41`)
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

`RunCleanup(ctx, cfg, token, settings, out)` (`index.go:113`):

1. **Source gate** (`:115`) — no cluster, app or pin configured and `allow_without_sources` not set → `ErrNoSources`.
2. **Collect in-use** (`:120`) — `CollectInUse` (`:64`) adds pins, then each cluster, then each app, printing how
   many references each contributed. **Any error returns `"…; nothing was deleted"`** (`:122`).
3. **List** — every repository (`ListRepositoriesV2`, page tokens), every tag (100 per page). Usage =
   Σ `compressed_size_bytes` ÷ the subscription tier's `included_storage_bytes`, rounded up (`:149`); a tier with
   no included storage counts as 100%.
4. **Plan** (`:154`) and print it as a table (`REPOSITORY TAG PUSHED ACTION REASON`).
5. **Threshold** (`:162`) — usage ≤ `percentage_threshold` → stop, nothing deleted. `0` means always clean.
6. **Dry run** (`:166`) — stop after printing, report how many would be deleted.
7. **Delete** (`:176`) — tag by tag; a failure is counted and joined into the returned error, the rest continue.
8. **Garbage collection** (`:189`) — only if this run deleted at least one tag. See below.

`Report` returns tags seen, tags to delete, deleted, failed, usage %, and whether GC started.

## Garbage collection

`runGarbageCollection` (`index.go:195`):

1. Disabled (`garbage_collection: false`, `--gc=false`, `-cleanup=false`, `CLEANUP_ENABLED=false`) → say so, stop.
2. A GC is already active → stop.
3. `WaitForQuietPeriod` (`manager.go:156`) — wait until no repository's latest manifest is newer than
   `wait_period`, polling every half period (minimum 30 s). `0` skips the wait. Stops if the context is cancelled. Progress
   lines go to the run's writer (the CLI's output or the daemon's log).
4. Re-check: another run may have started GC during the wait.
5. Start GC of type `untagged manifests and unreferenced blobs`.

GC makes the registry **read-only** while it runs, so pushes fail. That's why it waits for pushes to settle, and
why it never runs when nothing was deleted.

## Failure modes

| Situation | Outcome |
| --- | --- |
| Cluster/app not found, token lacks access, API error while collecting | Error, **nothing deleted** |
| No sources configured | `ErrNoSources`, nothing deleted |
| Listing repositories/tags or reading the subscription fails | Error, nothing deleted |
| Some tag deletions fail | Others still deleted; error lists the failures; GC runs if any succeeded |
| GC can't start | Printed; the run itself succeeds |
