# Architecture

DO Manager is a single Go module (`do-manager`) with three packages: `manager` (all behaviour), `cli` (the
command line) and the two `main` packages that start it. Everything a run does goes through one function,
`manager.RunCleanup`.

## Entry points

```mermaid
flowchart LR
    A["main.go<br/>(no args: env vars)"] --> L["manager.RunContainerManager<br/>legacy entry"]
    A2["main.go &lt;args&gt;"] --> C["cli.Main"]
    B["cmd/clean_registry.go"] --> C
    R["scripts/run.sh"] --> B
    C -->|"-token -registry …"| L
    C -->|"run"| RC["manager.RunCleanup"]
    C -->|"daemon"| D["manager.Daemon"]
    D -->|"each due schedule"| RS["manager.RunSchedule"] --> RC
    L --> RC
```

| Entry | How it's configured | Notes |
| --- | --- | --- |
| `go run main.go` (no args) | `DIGITALOCEAN_TOKEN`, `REGISTRY`, `MAX_IMAGE_COUNT`, `PERCENTAGE_THRESHOLD`, `WAIT_PERIOD`, `CLEANUP_ENABLED`, `REPOSITORIES` | Original interface; builds settings then calls `RunContainerManager` (`main.go:83`) |
| `clean_registry -token … -registry …` | Flags | Legacy interface, detected when the first argument starts with `-` (`cli/cli.go:74`) |
| `clean_registry run` | `do-manager.yaml` + `$DIGITALOCEAN_TOKEN` | The current interface |
| `clean_registry daemon` | `do-manager.yaml` schedules | Long-running; see [Scheduling](scheduling.md) |

`RunContainerManager` (`manager/index.go:288`) keeps the legacy entries working: it builds a config from the
arguments, **adds the sources of `do-manager.yaml` if that file exists**, and otherwise allows a run without
sources after printing a warning (the old count-only behaviour).

## The `manager` package

| File | Responsibility |
| --- | --- |
| `index.go` | `RunCleanup` — the cleanup spine; `PlanCleanup` — the pure keep/delete decision; `CollectInUse` — runs every source; `RunContainerManager` — legacy entry |
| `images.go` | `ParseImageRef` (handles `docker-pullable://`, host ports, bare digests); `InUseSet` (per repository: tags, digests, whole-repo pins, each with where it's used) |
| `kubernetes.go` | DOKS source — resolves a cluster, fetches short-lived credentials, lists workloads through a minimal REST client |
| `apps.go` | App Platform source — app spec, live deployments, recent history |
| `config.go` | `Config` model, defaults, `Validate`, atomic `Save`, `Settings(schedule)` → `RunSettings`, `Token()` |
| `scheduler.go` | `Daemon` (robfig/cron) and `RunSchedule` |
| `manager.go` | Registry API calls: list repositories/tags, delete tag, subscription, GC status/start, push quiet-period wait |
| `types.go` | `RegistryManager` (godo client + registry + settings), `Repository`, `RepositoryTag` |

`RegistryManager` is a value type wrapping a `*godo.Client`. It's built by `Initialize`, which calls the package
variable `newGodoClient` (`manager.go:16`). Tests replace that variable to point at a fake API.

## The cleanup spine

```mermaid
flowchart TD
    S{"sources configured?"} -->|no, and not allowed| X["ErrNoSources<br/>nothing deleted"]
    S -->|yes| I["CollectInUse<br/>pins → clusters → apps"]
    I -->|any source error| X2["error<br/>nothing deleted"]
    I --> L["list repositories + tags<br/>usage % vs included storage"]
    L --> P["PlanCleanup<br/>in use? keep · newest N? keep · else delete"]
    P --> T{"usage > threshold<br/>and not dry run?"}
    T -->|no| E["print plan, stop"]
    T -->|yes| D["delete tags"]
    D --> G{"deleted > 0 and GC enabled?"}
    G -->|yes| GC["wait for push quiet period → start GC"]
    G -->|no| E2["done"]
```

Detail: [Cleanup](cleanup.md); narrative with line references: [flow 01](flows/01-cleanup-run/cleanup-run.md).

## Design decisions

- **Fail closed.** A partial picture of what's in use is worse than none: an unreadable cluster would make every
  image it runs look unused. Any source error aborts before deletion.
- **Digests, not just tags.** Tags move (`latest`, `stable`, CI re-tags). A running pod is matched by the manifest
  digest its container runtime reports, so moving a tag never exposes the image actually running.
- **No client-go.** Reading a handful of workload kinds needs a few JSON fields; a ~150-line REST client keeps
  the dependency tree to godo, cron and yaml.
- **`PlanCleanup` is pure.** All I/O happens before and after it, so the decision itself is unit-tested directly.
- **Garbage collection only after deletions.** GC makes the registry read-only for its duration.
- **Token by reference.** The config stores the *name* of the env var holding the token (`token_env`), never the
  token, so the file can be committed or put in a ConfigMap.

## Dependencies

`github.com/digitalocean/godo` (DO API), `github.com/robfig/cron/v3` (schedules), `gopkg.in/yaml.v3` (config).
Module `go 1.23.0`, built with toolchain `go1.27.5`.

## Open follow-ups

Not started:

- A source for Droplets running Docker (today: pin their images by hand).
- Non-DOKS Kubernetes clusters (kubeconfig / bearer token); today only DOKS, via the DO API.
