# Scheduling

Code: `manager/scheduler.go`.

## Defining schedules

```bash
clean_registry schedule add nightly --cron "0 3 * * *"
clean_registry schedule add weekly-deep --cron "CRON_TZ=Europe/London 0 4 * * 0" --keep 1 --threshold 0
clean_registry schedule add report --cron @hourly --dry-run
clean_registry schedule add api-hourly --cron @hourly --repo my-api
```

Cron syntax is robfig/cron's standard parser (`cron.ParseStandard`):

| Form | Example |
| --- | --- |
| 5 fields: minute hour day-of-month month day-of-week | `30 2 * * 1-5` |
| Descriptor | `@hourly`, `@daily`, `@weekly`, `@monthly`, `@yearly` |
| Interval | `@every 6h`, `@every 90m` |
| Time zone prefix | `CRON_TZ=America/New_York 0 3 * * *` (otherwise the daemon's local time; UTC in most containers) |

A schedule's `keep_latest`, `percentage_threshold`, `garbage_collection` and `dry_run` override `cleanup` for its
runs only, and `repositories` (`--repo`, repeatable) limits it to those repositories instead
of `cleanup.repositories`. `schedule list` shows each schedule's next run and resolved settings.

## Schedules and garbage collection

Once a schedule exists, other runs delete tags but leave garbage collection to it, unless the schedule is a dry run
or has it turned off. See [Cleanup](cleanup.md#with-a-schedule-configured).

## The daemon

```bash
DIGITALOCEAN_TOKEN=… ./clean_registry daemon
```

`Daemon.Run` (`scheduler.go:31`):

- **Start** — loads the config, refuses to start with no schedules or no token, registers each schedule, logs the
  next run times.
- **Each due schedule** — `runSchedule` (`:92`) takes a mutex with `TryLock` (`:93`). If a cleanup is already
  running (a GC quiet-period wait can take a while), the due run is **skipped and logged**, never queued and never
  run concurrently. Otherwise `RunSchedule` (`:107`) **re-reads the config file** and runs the cleanup with that
  schedule's settings.
- **SIGHUP** — rebuilds the schedules from the config. If the new config is invalid, the old schedules keep
  running and the error is logged.
- **SIGINT / SIGTERM** — stops scheduling and waits for a running cleanup to finish.

Because each run re-reads the file, `cluster add`, `pin add` and edits to `cleanup` apply at the next run with no
restart. Adding or removing schedules needs `kill -HUP <pid>` or a restart.

A failed run is logged (`[nightly] failed: …`) and the daemon keeps going. Because runs fail closed, a cluster
that's temporarily unreachable means that run deletes nothing.

## System crontab instead

```cron
0 3 * * * cd /opt/do-manager && DIGITALOCEAN_TOKEN=… ./clean_registry run --schedule nightly >> cleanup.log 2>&1
```

`run --schedule NAME` applies the schedule's settings without the daemon. Nothing stops two crontab entries from
overlapping, so space them out or wrap them in `flock`.
