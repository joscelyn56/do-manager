# CLI

Build: `cd cmd && go build -o ../clean_registry` (or `scripts/build.sh`). `go run . <command>` from the repository
root works too. Code: `cli/cli.go`.

Every command accepts `--config PATH`. Flags may come before or after positional arguments. The API token is read
from `$DIGITALOCEAN_TOKEN` (or the variable named by `token_env`) and never passed as a flag, so it stays out of
shell history. The exception is the legacy interface.

## Setup

| Command | Does |
| --- | --- |
| `init --registry NAME [--keep N] [--threshold P] [--force]` | Create the config (`wait_period` 10m). Refuses to overwrite without `--force`. |
| `cluster add NAME [--namespace NS]... [--no-verify]` | Add or replace a DOKS cluster. With a token set, it's read first and **not saved if it can't be read**. |
| `cluster remove NAME` · `cluster list` | |
| `app add NAME [--no-verify]` | Add an App Platform app, verified the same way. |
| `app remove NAME` · `app list` | |
| `pin add REF [--note TEXT]` | `REPO`, `REPO:TAG`, `REPO@DIGEST` or a full `registry.digitalocean.com/<registry>/…` reference. |
| `pin remove REF` · `pin list` | |

Removing a source prints that its images are no longer protected.

## Schedules

| Command | Does |
| --- | --- |
| `schedule add NAME --cron EXPR [--keep N] [--threshold P] [--gc=false] [--dry-run]` | Add or replace. The cron expression is validated. Only flags you give become overrides. |
| `schedule remove NAME` | |
| `schedule list` | Name, cron, **next run**, resolved settings |
| `daemon` | Run the schedules until stopped. See [Scheduling](scheduling.md). |

## Cleaning

| Command | Does |
| --- | --- |
| `run [--dry-run] [--schedule NAME] [--keep N] [--threshold P] [--gc=false]` | One cleanup now. `--schedule` uses that schedule's settings; other flags override on top. |
| `in-use` | Read every source and list each protected reference and where it's used. Deletes nothing. |

Recommended first run against a real account:

```bash
./clean_registry in-use
./clean_registry run --dry-run
```

## Exit codes

`0` on success (and for `help`), `1` on any error, with `Error: …` on stderr.

## Legacy interface

When the first argument starts with `-`, the original flags apply (`legacy`, `cli/cli.go:573`):

```bash
./clean_registry -token TOKEN -registry NAME -count 3 -percentage 50 -wait 10 -cleanup=true
```

| Flag | Default | Meaning |
| --- | --- | --- |
| `-token` | — | API token (required) |
| `-registry` | — | Registry name (required) |
| `-count` | `3` | Newest tags kept |
| `-percentage` | `50` | Threshold % |
| `-wait` | `10` | Minutes of push quiet before GC (0 disables) |
| `-cleanup` | `true` | Start GC |

`scripts/run.sh TOKEN REGISTRY COUNT PERCENTAGE [WAIT] [CLEANUP]` wraps this. If a config file exists, its
sources are checked too. If not, a warning is printed and only the newest tags are kept, as before.

## Environment interface

`go run main.go` with **no arguments** reads `DIGITALOCEAN_TOKEN`, `REGISTRY`, `MAX_IMAGE_COUNT`,
`PERCENTAGE_THRESHOLD` (all required), `WAIT_PERIOD` (minutes, default 10) and `CLEANUP_ENABLED` (default true),
then behaves like the legacy flags. With arguments, `main.go` runs the CLI.
