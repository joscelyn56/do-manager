# DO Manager
This is a tool that enables you automate digitalocean container registry cleanup to create more memory space.
It deletes old images from the registry, deletes the manifests for the images, and starts the garbage collection process to clear and reset the container registry available memory hence saving you extra expenses.

It only deletes images that are **not in use**. You tell it where your images run — DigitalOcean Kubernetes clusters, App Platform apps, and anything else you pin by hand — and before every cleanup it checks them and keeps every image they use. Cleanups can run once, or on cron schedules you set.

## Scenarios
>This is perfect if you push updates constantly to the digitalocean container registry, and you need to manage the registry garbage collection process automatically. This can be setup to run automatically as part of your CI/CD process, or on a schedule.

## Quick start

```bash
cd cmd && go build -o ../clean_registry && cd ..
export DIGITALOCEAN_TOKEN=your-api-token

./clean_registry init --registry my-registry --keep 3
./clean_registry cluster add prod-cluster          # a DigitalOcean Kubernetes cluster, by name or ID
./clean_registry app add my-website                # an App Platform app, by name or ID
./clean_registry pin add legacy-api:v1.4 --note "runs on a Droplet"

./clean_registry in-use                            # see what is protected, and why
./clean_registry run --dry-run                     # see what would be deleted
./clean_registry run                               # clean now
./clean_registry run --repo my-api                 # clean only one repository (image)

./clean_registry schedule add nightly --cron "0 3 * * *"
./clean_registry daemon                            # runs the schedules until stopped
```

## How it decides what to delete

For every repository in the registry, a tag is **kept** when:

- it is one of the `keep_latest` newest tags (so an image you just pushed and haven't deployed yet is safe), or
- it is in use by a configured source, by tag **or by manifest digest**. A pod still running an old image after its tag moved to a newer build is matched by digest, so that image is kept.

Everything else is deleted, as long as the registry is over `percentage_threshold`. Garbage collection then starts, but only if something was deleted, because garbage collection makes the registry read-only while it runs.

Before starting, it waits `wait_period` (10 minutes by default). **If an image is pushed during the wait, garbage collection is cancelled and the run finishes successfully**, since the run that push leads to will start it.

**If the config file has a schedule, only scheduled runs start garbage collection**; other runs just delete tags. Use `run --gc` to start it anyway. Schedules that are dry runs or have garbage collection off don't count.

If a garbage collection is already running, the run only deletes tags and doesn't start another. If you turned on DigitalOcean's **automatic garbage collection** for the registry, set `garbage_collection: false` (or `--gc=false`, `-cleanup=false`, `CLEANUP_ENABLED=false`) so runs only delete tags; DigitalOcean's API doesn't report that setting, so it can't be detected.

To clean one image instead of the whole registry, name its repository: `run --repo my-api` (repeat `--repo` for more). To always clean only certain images, list them under `cleanup.repositories` in the config file. In-use checks still apply, and a name that isn't in the registry deletes nothing.

**It fails closed.** If any cluster or app can't be checked (wrong name, token without access, API down), the run stops and deletes nothing. It also refuses to delete anything while no cluster, app or pinned image is configured, unless you set `cleanup.allow_without_sources: true`.

### What each source protects

| Source | Protected images |
|---|---|
| `cluster add NAME [--namespace NS]...` | Images of running pods (including the exact digest each container runs), Deployments and StatefulSets (even scaled to zero), DaemonSets, CronJobs, active Jobs and ReplicaSets with replicas. Old, scaled-down ReplicaSets (`kubectl rollout undo` history) count only with `keep_rollback_history: true`. Without `--namespace`, every namespace is checked. |
| `app add NAME` | The images in the app spec; its active, pending and in-progress deployments, including the digest pulled on a registry push; and its last `app_deployment_history` successful deployments, so a rollback has an image. |
| `pin add REPO[:TAG\|@DIGEST]` | Anything this tool can't see, such as a Droplet running `docker compose`. A bare `REPO` keeps every tag in it. |

Only images from the configured registry (`registry.digitalocean.com/<registry>/...`) count. Images from Docker Hub, GHCR and other registries are ignored.

### API token

The token is read from `DIGITALOCEAN_TOKEN` (or the variable named by `token_env`) and is never written to the config file. With a custom-scoped token it needs registry read, update and delete access, Kubernetes read and cluster-access permission (to read workloads), and App Platform read.

## Scheduled cleanups

```bash
./clean_registry schedule add nightly --cron "0 3 * * *"
./clean_registry schedule add weekly-deep --cron "CRON_TZ=Europe/London 0 4 * * 0" --keep 1 --threshold 0
./clean_registry schedule add report --cron @hourly --dry-run
./clean_registry schedule add api-hourly --cron @hourly --repo my-api   # only this repository
./clean_registry schedule list                     # shows the next run of each
./clean_registry schedule remove report
```

`--cron` takes a 5-field cron expression, a descriptor (`@daily`, `@hourly`, `@every 6h`), and an optional `CRON_TZ=` prefix; times are UTC otherwise. `--repo`, `--keep`, `--threshold`, `--gc=false` and `--dry-run` override the `cleanup` settings for that schedule only.

Schedules run while `./clean_registry daemon` is running. Run it as a long-lived service: a systemd unit, a container, or a single-replica Deployment in one of your clusters. Runs never overlap: if one is still going when the next is due, the next is skipped. Each run re-reads the config file, so source and setting changes apply at the next run. After adding or removing schedules, restart the daemon or send it `SIGHUP`.

To use the system crontab instead of the daemon, call a schedule's settings directly:

```cron
0 3 * * * cd /opt/do-manager && DIGITALOCEAN_TOKEN=... ./clean_registry run --schedule nightly >> cleanup.log 2>&1
```

## Configuration file

The commands above edit `do-manager.yaml` (or the file given with `--config`, or in `$DO_MANAGER_CONFIG`). You can also edit it by hand:

```yaml
registry: my-registry
token_env: DIGITALOCEAN_TOKEN
cleanup:
    keep_latest: 3                 # newest tags kept in every repository
    percentage_threshold: 0        # % of included storage used before deleting; 0 = always
    wait_period: 10m0s             # no pushes for this long before garbage collection starts
    garbage_collection: true       # false: only delete tags (e.g. automatic garbage collection is on)
    keep_rollback_history: false   # also keep images of old Kubernetes ReplicaSets
    app_deployment_history: 3      # recent App Platform deployments kept per app
    repositories: [my-api]         # optional: clean only these; leave out to clean every repository
sources:
    clusters:
        - name: prod-cluster
          namespaces: [web, workers]   # optional; all namespaces if left out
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
      repositories: [web]      # optional; uses cleanup.repositories if left out
```

## Original interface

The scripts and flags below still work. When a config file exists, they also check its clusters, apps and pinned images, and clean only its `cleanup.repositories` if set. Without one, they print a warning and keep only the newest tags, as before. One change: garbage collection now starts only when a run deleted something and no schedule is configured to do it.

## Pre-requisites
**Golang installation**

Ensure you have golang installed

**Give Bash Scripts Permission**

Give executable permission to the bash scripts
```bash
chmod 755 build.sh
chmod 755 run.sh
```

## Automated
**Build executable script**

run the command below to build the go program and creates an executable file.
<br>
```bash
./build.sh
```

**Run executable script**

run the command below to run the executable file.

```bash
./run.sh args1 args2 args3 args4 args5 args6 args7
```
> The arguments to be specified are defined below:\
**args1** - *digitalocean api token*\
**args2** - *container registry name*\
**args3** - *the minimum number of images to be left in your registry*\
**args4** - *the maximum percentage of memory used before cleaning can occur*\
**args5** *(optional)* - *minutes to wait for push activity to settle before triggering garbage collection (default: 10, set to 0 to disable)*\
**args6** *(optional)* - *enable the garbage collection step after tag deletion (default: true). Set to `false` to only delete tags: for teams with a high deployment rate, or when DigitalOcean's automatic garbage collection is on*\
**args7** *(optional)* - *the image (repository) to clean; separate several with commas (default: all). Give args5 and args6 too when using it*

# Manual
<!-- blank line -->
>There are two ways to run this program manually, either via the main golang program file or via the cli golang program file.

**Via the main go file**

Export the following variables to your environment:
```bash
export DIGITALOCEAN_TOKEN={Digitalocean api token}
export REGISTRY={Digitalocean container registry name}
export MAX_IMAGE_COUNT={Maximum number of images allowed to be left after cleaning}
export PERCENTAGE_THRESHOLD={Percentage threshold of memory used before cleaning can occur}
export WAIT_PERIOD={Minutes to wait for push activity to settle before triggering garbage collection — optional, default 10, set to 0 to disable}
export CLEANUP_ENABLED={true|false — optional, default true. Set to false to only delete tags: for teams with a high deployment rate, or when DigitalOcean's automatic garbage collection is on}
export REPOSITORIES={Image (repository) to clean, e.g. my-api; separate several with commas — optional. Leave it unset to clean every image}
```

Run go program
```bash
go run main.go
```

**Via the CLI go file**

Navigate to CMD directory
```bash
cd cmd
```

Run go program
```bash
go run clean_registry.go -token {Digitalocean api token} -registry {Digitalocean container registry name} -count {the minimum number of images to be left in your registry} -percentage {the maximum percentage of memory used before cleaning can occur} -wait {minutes to wait for push activity to settle before triggering garbage collection (optional, default 10, 0 to disable)} -cleanup={true|false — optional, default true, set to false to only delete tags, e.g. when DigitalOcean's automatic garbage collection is on} -repo {image (repository) to clean, separate several with commas — optional, leave the flag out to clean every image}
```

## License

Released under the [MIT License](LICENSE).
