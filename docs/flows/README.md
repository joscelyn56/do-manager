# DO Manager System Flows

A documentation series that traces DO Manager as a set of end-to-end **flows**. Each one is followed from the
source (entry point → cleanup spine → sources → DO API) with concrete `file:line` references, then written up as a
narrative. **Each flow lives in its own numbered folder** (so they sort `01 → …`), and each folder holds the same
artifacts with one shared basename:

- **`.md`** — the readable reference (traced, with `file:line` anchors)
- **`.html`** — the styled web version (open in a browser; print to PDF for a shareable render; follows light/dark)
- **`.excalidraw`** — an editable diagram (open at [excalidraw.com](https://excalidraw.com) → File → Open, or drag the file in)

The format and design system match the datalyzer project's System Flows series. These flows complement the
reference docs in [`docs/`](../README.md): those catalogue each part in isolation; the flows follow what actually
happens during a run.

## Contents

| # | Flow | Folder | The gist |
| --- | --- | --- | --- |
| 01 | **Cleanup Run** | [`01-cleanup-run/`](01-cleanup-run/cleanup-run.md) | Four entry points, one spine: source gate → collect in-use → list → plan → threshold/dry-run → delete → garbage collection only after deletions. Anything that can fail runs before the first delete. |
| 02 | **In-Use Detection** | [`02-in-use-detection/`](02-in-use-detection/in-use-detection.md) | Pins, DOKS clusters (short-lived credentials, seven workload kinds, running digests) and App Platform apps (live deployments, pushed digests, rollback history) feed one set keyed by tag, digest and whole repository. |
| 03 | **Scheduled Cleanups** | [`03-scheduled-cleanups/`](03-scheduled-cleanups/scheduled-cleanups.md) | Validated, atomically saved schedules; the daemon's start/SIGHUP/SIGTERM lifecycle; each run takes a no-overlap lock, re-reads the config and runs the flow 01 spine. |

## Reading order

01 first: it's the spine the other two plug into. Then 02 for what makes a tag "in use", and 03 for how runs
happen without anyone typing `run`.

## Folder layout

```
docs/flows/
├── README.md                       ← you are here
├── 01-cleanup-run/                 ┐
├── 02-in-use-detection/            ├ each: <slug>.md · <slug>.html · <slug>.excalidraw
├── 03-scheduled-cleanups/          ┘
└── tools/
    ├── flowkit.py                  renderer: spec → .md + .html + .excalidraw
    └── flows.py                    the three flow specs (content + diagram specs)
```

## Editing a flow

**Never edit the generated `.md`, `.html` or `.excalidraw` by hand.** They're rendered together from one spec so
they can't drift apart:

1. Edit the flow's dict in `tools/flows.py`, and re-verify every `file:line` reference you touch against the source.
2. From the repository root: `python3 docs/flows/tools/flowkit.py` (Python 3 standard library only).
3. Review the diff of all three files.

Spec format: `num`, `slug`, `title`, `subtitle`, `accent` (six colours: light accent/ink/soft, dark
accent/ink/soft), `lede`, `meta` (label/value pairs), `sections` (each a `heading` plus `blocks`), and `diagram`.

| Block | Shape | Renders as |
| --- | --- | --- |
| `("p", text)` | paragraph | paragraph |
| `("table", headers, rows)` | | table |
| `("stages", [stage, …], "final"?)` | stage = `no`, `title`, `who`?, `body`, `facts` [(key, value)] | numbered spine (`final` = amber spine) |
| `("callout", text, warn?)` | | highlighted note (`warn` = red bar) |
| `("bullets", [text, …])` | | list |
| `("pre", text, lang?)` | | code block |
| `("e2e", [step, …])` | | one-line end-to-end strip |

Inline text supports `` `code` ``, `**bold**` and `*em*`.

Diagram spec: `title`, `subtitle`, `columns` (names, left to right), `nodes` (`id`, `col`, `label`, `kind` ∈
source · process · store · decision · external · terminal), `edges` (`from`, `to`, `label`?, `dashed`?), `notes`.
Nodes stack in their column in spec order. Edges are routed so they never cross a box: straight between
neighbours, elbows around a column or under all nodes otherwise. The kind → colour palette is shared with the
datalyzer series, so a colour means the same thing in every diagram.

A new flow is a new dict appended to `FLOWS` (next number), an entry in the table above, and a line in the
CLAUDE.md checklist's flow list.
