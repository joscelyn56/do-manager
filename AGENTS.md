# DO Manager Project

Cleans a DigitalOcean Container Registry (DOCR): deletes the tags that no cluster, app or pinned reference uses,
then starts registry garbage collection. Runs once (CLI, CI step, env-driven `main.go`) or on cron schedules
(`daemon`). Keep this file current (checklist at the end); history is in `CHANGES.md`, detail in `docs/`.

## Where to look
| Task | Read first |
|---|---|
| Change what gets kept or deleted | `manager/index.go` (`PlanCleanup`, `RunCleanup`), `docs/cleanup.md` |
| Add or change an in-use source | `manager/index.go:65` (`CollectInUse`), `manager/images.go`, `docs/sources.md` |
| Kubernetes / App Platform reading | `manager/kubernetes.go` (`kubeResources`, `collectKubeObject`), `manager/apps.go` |
| Registry API calls / garbage collection | `manager/manager.go`, `index.go` (`runGarbageCollection`) |
| Config fields, defaults, validation | `manager/config.go`, `docs/configuration.md` |
| CLI commands and flags | `cli/cli.go`, `docs/cli.md` |
| Schedules and the daemon | `manager/scheduler.go`, `docs/scheduling.md` |
| Legacy flags / env-driven run | `main.go`, `index.go:288` (`RunContainerManager`), `scripts/` |
| Deploy, token scopes, env vars | `docs/deployment.md`, `.env.sample` |
| End-to-end narrative | `docs/flows/` — 01 cleanup run, 02 in-use detection, 03 scheduled cleanups |

## Project Structure
- Go `1.23.0` language, built with toolchain `1.27.5`. `main.go` (env-driven run; CLI when given arguments), `cmd/clean_registry.go` (CLI binary),
  `cli/cli.go` (all commands + legacy flags), `manager/` (all behaviour, one package), `scripts/` (legacy wrappers)

## Architecture

### Cleanup spine (`manager/index.go:RunCleanup`)
1. **Source gate** — `ErrNoSources` when no cluster/app/pin is configured, unless `cleanup.allow_without_sources` (`index.go:118`)
2. **Collect in-use** — pins → clusters → apps into one `InUseSet`; any source error aborts before deleting (`index.go:123-125`)
3. **List** repositories and tags (paginated); usage % from compressed sizes
4. **Plan** — `PlanCleanup` sorts each repo's tags (only those named by `--repo`, else schedule, else `cleanup.repositories`, if set) newest-first itself: keep in-use, else the `keep_latest` newest, else delete
5. **Threshold / dry-run** — nothing deleted at or below `percentage_threshold` or in dry-run (plan still printed)
6. **Delete** tags one by one; failures are collected, not fatal
7. **Garbage collection** — `collectGarbage`: needs a deletion (or, in scheduled runs, leftovers); left to a schedule if one collects; not if one is active or unknown → wait (a new push ends it, run succeeds) → re-check → start

### In-use detection (detail: `docs/sources.md`)
- `InUseSet` (`images.go`) keys each repo by `tags`, `digests`, `all` (whole-repo pin); `Lookup` matches by **name or
  manifest digest**. Only `registry.digitalocean.com/<registry>/…` refs count
- Sources: DOKS clusters (short-lived DO credentials → minimal REST client, 7 workload kinds + running `imageID`s),
  App Platform apps (spec, live deployments, recent history, pushed digests), pins (`repo:tag`, `repo@digest`, `repo`)

### Configuration, scheduling, CLI (detail: `docs/configuration.md`, `docs/scheduling.md`, `docs/cli.md`)
- Config: `--config` → `$DO_MANAGER_CONFIG` → `do-manager.yaml`; saved atomically after validation
- Daemon: SIGHUP rebuilds schedules (keeps old on error); `TryLock` means **runs never overlap** (a due run is
  skipped); each run re-reads the config, so only schedule add/remove needs SIGHUP or restart
- CLI: a first argument starting with `-` is the legacy interface; overrides apply only for flags actually given

## Key Constraints

### Safety (mandatory)
- **Fail closed.** If any source cannot be read, the run deletes nothing — never warn-and-continue
- **Never delete without sources** unless `allow_without_sources` (or the legacy path with no config file, which warns)
- **Narrowing never widens.** An unknown, blank or misplaced repository name errors; it never means "all"
- **Match by digest as well as tag.** A new source plugs into `CollectInUse`, records resolved digests when the
  platform exposes them, and returns an error rather than a partial set
- **`PlanCleanup` stays pure** (no I/O) and sorts by push time itself — the unit-tested heart of the tool
- **GC only after deletions** (or leftovers, in scheduled runs, at most every 20 h) — garbage collection makes the registry read-only. DO's automatic GC can't be detected; `garbage_collection: false` covers it
- **The token is never written to the config file** — only the env var name (`token_env`)

### Compatibility
- `scripts/run.sh`, the legacy `-token -registry -count -percentage -wait -cleanup -repo` flags and env-driven
  `go run main.go` keep working (`RunContainerManager`); with a config file present they also apply its sources and `cleanup.repositories`
- Stay within the Go 1.23 stdlib. Security updates to Go move the toolchain pins together: `go.mod` (`toolchain`),
  `scripts/build.sh` (`GO_VERSION`), the Dockerfile example in `docs/deployment.md`

### Dependencies
- Only `digitalocean/godo`, `robfig/cron/v3`, `gopkg.in/yaml.v3`. **No client-go** — extend `kubeObject` /
  `kubeResources` in `kubernetes.go` instead

### Testing seams
- `newGodoClient` (`manager.go:16`) is a package var so tests point godo at an `httptest` fake DO API
- `cleanup_e2e_test.go`: `RunCleanup` against fake DO + TLS Kubernetes APIs, asserting the exact DELETE calls

### Environment variables
`DIGITALOCEAN_TOKEN` (or the var named by `token_env`) for everything; `DO_MANAGER_CONFIG` for the CLI/daemon;
`REGISTRY`, `MAX_IMAGE_COUNT`, `PERCENTAGE_THRESHOLD`, `WAIT_PERIOD`, `CLEANUP_ENABLED`, `REPOSITORIES` for argument-less
`main.go`. Table: `docs/configuration.md`.

## Key Patterns
- Receiver name `registryManager` on `RegistryManager` methods
- Wrap errors with context (`fmt.Errorf("checking cluster %s: %w", …)`); multi-failure paths use `errors.Join`
- User-facing output goes to the `io.Writer` passed in (`out`), not stdout, so tests can capture it
- Tables use `text/tabwriter`

## Build Verification
- Build: `go build ./... && (cd cmd && go build -o ../clean_registry)`
- Vet: `go vet ./...` · Format: `gofmt -l .` must print nothing
- Tests (quiet): `go test -race ./... 2>&1 | grep -v '^ok'` — no output means pass; no network or Docker needed.
  One package: `go test -race ./manager -run TestName`
- Smoke: `./clean_registry help`; on a real account only `in-use` / `run --dry-run`, never a real `run`

## Context rules
- Use "Where to look" first; search (grep) and read by line range before opening whole files.
- `docs/flows/`: read a flow's `.md` only. Never read its `.html` or `.excalidraw` (generated, large).
- `CHANGES.md`: read only the top entry unless asked for history.
- Summarise command output; quote only failing lines. One task per session.

## Necessary Actions — MANDATORY CHECKLIST (after every fix, feature or refactor)
1. **Comment the changes** — doc comments on exported identifiers; WHY comments on safety choices (fail-closed, digests).
2. **Tests** — add or update tests (pure-function or `cleanup_e2e_test.go`); run the full Build Verification list.
3. **Update AGENTS.md Architecture** — new files, sources, commands, config fields, spine steps.
4. **Update AGENTS.md Key Constraints** — new safety rules, env vars, dependencies, compatibility promises, test seams.
5. **Update CHANGES.md** — `## Phase N — Title` (next number), newest first, directly under `# DO Manager Changelog`.
6. **Update docs/** — `architecture`, `cli`, `configuration`, `cleanup`, `sources`, `scheduling`, `deployment`
   (`.md`), for fixes and refactors too when behaviour changes. New topic → new file + line in `docs/README.md`.
7. **Update docs/flows/** — `01-cleanup-run`, `02-in-use-detection`, `03-scheduled-cleanups`. When a change touches
   a flow's subject or moves code it cites, update all three files of that flow together and re-verify every
   `file:line` reference. A new flow gets a numbered folder and a row in `docs/flows/README.md`.
8. **Update README.md** (commands, config, setup) and **`.env.sample`** (every new env var, commented, with default).
9. **Save to memory** — decisions and feedback the code and git history don't show (never in the repo).
10. **Commits** — only when explicitly asked for that commit; plain descriptive messages, no phase labels, no
    `Co-Authored-By` or other AI-attribution trailers.
11. **Keep the context lean** — AGENTS.md within budget (detail to docs/), "Where to look" covers new areas,
    CHANGES.md archived to `docs/changes/` past ~300 lines.
