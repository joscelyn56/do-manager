# CLI

Build: `cd cmd && go build -o ../clean_registry` (or `scripts/build.sh`). `go run . <command>` from the repository
root works too. Code: `cli/cli.go`.

Every command accepts `--config PATH`. Flags may come before or after positional arguments. The API token is read
from `$DIGITALOCEAN_TOKEN` (or the variable named by `token_env`) and never passed as a flag, so it stays out of
shell history. The exception is the legacy interface.

## Setup

| Command | Does |
| --- | --- |
| `init --registry NAME [--repo REPO]... [--keep N] [--threshold P] [--force]` | Create the config (`wait_period` 10m). `--repo` sets `cleanup.repositories`. Refuses to overwrite without `--force`. |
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
| `schedule add NAME --cron EXPR [--repo REPO]... [--keep N] [--threshold P] [--gc=false] [--dry-run]` | Add or replace. The cron expression is validated. Only flags you give become overrides; replacing a schedule without `--repo` goes back to `cleanup.repositories` (all if unset). |
| `schedule remove NAME` | |
| `schedule list` | Name, cron, **next run**, repositories cleaned, resolved settings |
| `daemon` | Run the schedules until stopped. See [Scheduling](scheduling.md). |

## Cleaning

| Command | Does |
| --- | --- |
| `run [--repo REPO]... [--dry-run] [--schedule NAME] [--keep N] [--threshold P] [--gc=false]` | One cleanup now. `--schedule` uses that schedule's settings; other flags override on top. Without `--schedule`, GC is left to a configured schedule; `--gc` starts it anyway. |
| `in-use` | Read every source and list each protected reference and where it's used. Deletes nothing. |

`--repo` limits the run to one repository (repeat it for more); without it, the config's `repositories`, or every
repository, is cleaned:

```bash
./clean_registry run --repo my-api --dry-run
./clean_registry run --repo my-api --repo team/web
```

It takes a repository name or a full `registry.digitalocean.com/<registry>/…` reference, with no tag or digest. A
blank value and a bare argument (`run my-api`) are errors, so neither can turn into a cleanup of everything
(`ParseRepos`, `cli/cli.go:183`). See [Cleanup](cleanup.md#cleaning-only-some-repositories).

Recommended first run against a real account:

```bash
./clean_registry in-use
./clean_registry run --dry-run
```

## Exit codes

`0` on success (and for `help`), `1` on any error, with `Error: …` on stderr.

## Legacy interface

When the first argument starts with `-`, the original flags apply (`legacy`, `cli/cli.go:640`):

```bash
./clean_registry -token TOKEN -registry NAME -count 3 -percentage 50 -wait 10 -cleanup=true
```

| Flag | Default | Meaning |
| --- | --- | --- |
| `-token` | — | API token (required) |
| `-registry` | — | Registry name (required) |
| `-count` | `3` | Newest tags kept |
| `-percentage` | `50` | Threshold % |
| `-wait` | `10` | Minutes of push quiet before GC (0 disables); a push meanwhile cancels GC |
| `-cleanup` | `true` | Start GC. `garbage_collection: false` in the config file also turns it off |
| `-repo` | all | Clean only this repository; repeatable or comma-separated. Replaces `cleanup.repositories` |

`scripts/run.sh TOKEN REGISTRY COUNT PERCENTAGE [WAIT] [CLEANUP] [REPOS]` wraps this. If a config file exists, its
sources are checked and its `cleanup.repositories` applies too. If not, a warning is printed and only the newest tags are kept, as before.

## Environment interface

`go run main.go` with **no arguments** reads `DIGITALOCEAN_TOKEN`, `REGISTRY`, `MAX_IMAGE_COUNT`,
`PERCENTAGE_THRESHOLD` (all required), `WAIT_PERIOD` (minutes, default 10), `CLEANUP_ENABLED` (default true) and
`REPOSITORIES` (comma-separated, default all; set but blank is an error),
then behaves like the legacy flags. With arguments, `main.go` runs the CLI.
