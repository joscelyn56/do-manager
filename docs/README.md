# DO Manager Documentation

DO Manager keeps a **DigitalOcean Container Registry** small and cheap without breaking what's running. It deletes
the tags that no DigitalOcean Kubernetes cluster, App Platform app or pinned reference uses, keeps the newest
few per repository, then starts registry garbage collection. It runs once (CLI, CI step) or on cron schedules.

## Quick Links

| Document | What You'll Learn |
|----------|-------------------|
| [Architecture](architecture.md) | Packages, entry points, the cleanup spine, and how the pieces connect |
| [CLI](cli.md) | Every command and flag, including the legacy flag interface |
| [Configuration](configuration.md) | `do-manager.yaml` field by field, defaults, validation, env vars |
| [Cleanup](cleanup.md) | How a run decides what to delete, the threshold, dry runs, garbage collection |
| [Sources](sources.md) | What each source (Kubernetes, App Platform, pins) protects, and how |
| [Scheduling](scheduling.md) | Cron schedules, the daemon, overlap, reloads, system crontab |
| [Deployment](deployment.md) | Running it in CI, as a service, in a container or in a cluster; token scopes |

> **System Flows series** — [`flows/`](flows/README.md) is a complementary **narrative** layer: end-to-end flows
> (a cleanup run, in-use detection, scheduled cleanups), each traced from source with `file:line` references and
> shipping a readable `.md`, a styled `.html` (print → PDF), and an editable `.excalidraw` diagram. The reference
> docs above catalogue each part in isolation; the flows follow what actually happens during a run.

## Project Structure

```
do-manager/
├── LICENSE                 # MIT
├── main.go                 # Env-driven single run; with arguments, hands over to the CLI
├── cmd/
│   └── clean_registry.go   # CLI binary entry point (built as ./clean_registry)
├── cli/
│   └── cli.go              # All commands + the legacy -token/-registry flags
├── manager/                # All behaviour
│   ├── index.go            # RunCleanup (cleanup spine), PlanCleanup, CollectInUse, RunContainerManager
│   ├── images.go           # Image reference parsing, InUseSet
│   ├── kubernetes.go       # DOKS source (DO API credentials + minimal Kubernetes REST client)
│   ├── apps.go             # App Platform source
│   ├── config.go           # do-manager.yaml model, defaults, validation, RunSettings
│   ├── scheduler.go        # Daemon (cron) + RunSchedule
│   ├── manager.go          # DO registry API calls, GC quiet-period wait
│   └── types.go            # RegistryManager, Repository, RepositoryTag
├── scripts/                # build.sh, run.sh (legacy wrappers)
└── docs/                   # You are here
```

## Reading order

New to the code: [Architecture](architecture.md) → [Cleanup](cleanup.md) → [Sources](sources.md) → flow
[01 Cleanup Run](flows/01-cleanup-run/cleanup-run.md). Operating it: [CLI](cli.md) →
[Configuration](configuration.md) → [Scheduling](scheduling.md) → [Deployment](deployment.md).
