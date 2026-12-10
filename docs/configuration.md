# Configuration

The CLI and the daemon read `do-manager.yaml`. The path comes from `--config`, else `$DO_MANAGER_CONFIG`, else
`do-manager.yaml` in the working directory (`ResolveConfigPath`, `manager/config.go:152`). The `init`, `cluster`,
`app`, `pin` and `schedule` commands edit it; editing by hand is fine too.

## Example

```yaml
registry: my-registry
token_env: DIGITALOCEAN_TOKEN
cleanup:
    keep_latest: 3
    percentage_threshold: 0
    wait_period: 10m0s
    garbage_collection: true
    keep_rollback_history: false
    app_deployment_history: 3
    repositories: [my-api]   # clean only these; leave out to clean every repository
sources:
    clusters:
        - name: prod-cluster
          namespaces: [web, workers]
    apps:
        - name: my-website
    pinned:
        - repository: legacy-api
          tag: v1.4
          note: runs on a Droplet
schedules:
    - name: nightly
      cron: 0 3 * * *
    - name: weekly-deep
      cron: CRON_TZ=Europe/London 0 4 * * 0
      keep_latest: 1
    - name: api-hourly
      cron: "@hourly"
      repositories: [web]      # instead of cleanup.repositories
```

## Fields

### Top level

| Field | Default | Meaning |
| --- | --- | --- |
| `registry` | — (required) | DOCR registry name |
| `token_env` | `DIGITALOCEAN_TOKEN` | Name of the env var holding the API token. **The token itself is never stored here.** |

### `cleanup`

| Field | Default | Meaning |
| --- | --- | --- |
| `keep_latest` | `3` | Newest tags kept per repository, in use or not. `0` keeps only in-use tags. |
| `percentage_threshold` | `0` | Delete only when usage of included storage is above this %. `0` = always. 0–100. |
| `wait_period` | `0s` (`init` writes `10m0s`) | No pushes for this long before GC starts; a push meanwhile cancels it. Go duration (`90s`, `10m`, `1h`). |
| `garbage_collection` | `true` | Start GC after a run that deleted something. `false` only deletes tags; use it when DigitalOcean's [automatic garbage collection](cleanup.md#digitaloceans-automatic-garbage-collection) is on. |
| `keep_rollback_history` | `false` | Also protect images of scaled-down Kubernetes ReplicaSets. |
| `app_deployment_history` | `3` | Recent successful App Platform deployments protected per app. |
| `repositories` | all | Clean only these repositories, in every run. A schedule's `repositories` or `run --repo` replaces it. |
| `allow_without_sources` | `false` | Allow deleting when no source is configured. Leave off. |

### `sources`

| Field | Meaning |
| --- | --- |
| `clusters[].name` | DOKS cluster name or ID |
| `clusters[].namespaces` | Only these namespaces; omit for all |
| `apps[].name` | App Platform app name or ID |
| `pinned[].repository` | Repository name inside the registry |
| `pinned[].tag` / `pinned[].digest` | One or the other; neither means every tag |
| `pinned[].note` | Free text shown in `in-use` and the plan |

### `schedules[]`

| Field | Meaning |
| --- | --- |
| `name` | Unique name |
| `cron` | 5-field cron, a descriptor (`@daily`, `@every 6h`), optional `CRON_TZ=Area/City` prefix |
| `keep_latest`, `percentage_threshold`, `garbage_collection` | Override `cleanup` for this schedule only; omit to inherit |
| `repositories` | Clean only these repositories, instead of `cleanup.repositories`; omit to inherit |
| `dry_run` | Report only |

## Loading and validation

`LoadConfig` (`config.go:163`) parses, applies defaults (`applyDefaults`, `:135`), then `Validate`s (`:205`).
Validation reports **all** problems at once: missing registry, negative or out-of-range numbers, a pin with both
tag and digest, duplicate schedule names, blank repository names, invalid cron expressions.

`Save` (`:180`) validates first and then writes through a temp file and `os.Rename`, so a crash never leaves a
half-written config for the daemon to read.

## Resolved run settings

`Settings(schedule)` (`:297`) turns the config into the `RunSettings` a run uses: `cleanup` values, overridden by
the schedule's fields that are set. `clean_registry run` then applies its own flags, but only those actually given.

## Environment variables

| Variable | Read by | Meaning |
| --- | --- | --- |
| `DIGITALOCEAN_TOKEN` | CLI, daemon, `main.go` | API token (or whatever `token_env` names) |
| `DO_MANAGER_CONFIG` | CLI, daemon, legacy entries | Config path |
| `REGISTRY`, `MAX_IMAGE_COUNT`, `PERCENTAGE_THRESHOLD`, `WAIT_PERIOD`, `CLEANUP_ENABLED`, `REPOSITORIES` | `main.go` without arguments | The original env interface; see [CLI](cli.md#environment-interface) |

All are listed with defaults in the repository's `.env.sample`.
