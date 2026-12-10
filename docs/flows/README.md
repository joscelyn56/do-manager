# DO Manager — System Flows

Narrative, end-to-end walkthroughs traced from source with `file:line` references. Each folder holds the
same trio with one shared name — `.md` (readable reference), `.html` (styled, self-contained, prints to PDF,
follows light/dark) and `.excalidraw` (editable diagram, opens at excalidraw.com). The `.md` holds all the
content: read that one; the other two are renderings of it.

| # | Flow | Folder | What it covers |
|---|---|---|---|
| 01 | **Cleanup Run** | [`01-cleanup-run/`](01-cleanup-run/cleanup-run.md) | Four entry points, one spine: source gate → collect in-use → list → plan → threshold/dry-run → delete → garbage collection only after deletions. Anything that can fail runs before the first delete. |
| 02 | **In-Use Detection** | [`02-in-use-detection/`](02-in-use-detection/in-use-detection.md) | Pins, DOKS clusters (short-lived credentials, seven workload kinds, running digests) and App Platform apps (live deployments, pushed digests, rollback history) feed one set keyed by tag, digest and whole repository. |
| 03 | **Scheduled Cleanups** | [`03-scheduled-cleanups/`](03-scheduled-cleanups/scheduled-cleanups.md) | Validated, atomically saved schedules; the daemon's start/SIGHUP/SIGTERM lifecycle; each run takes a no-overlap lock, re-reads the config and runs the flow 01 spine. |

## Relationship to the reference docs

The flat reference docs in [`docs/`](../) remain the exhaustive per-topic reference. These flows are the
narrative layer: they follow what actually happens across a request, and link out rather than duplicate.

## Keeping them current

When code a flow describes changes, update all three files of that flow together and re-check every
`file:line` reference against the current source.
