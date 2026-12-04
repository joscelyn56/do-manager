# Sources

A **source** is a place images from the registry run. Before every cleanup, each configured source is read into
one `InUseSet` (`manager/images.go`). A tag that matches anything in it is kept.

## The in-use set

Per repository, `InUseSet` records three things, each with the set of places that use it:

- **tags** — `api:v4`
- **digests** — `api@sha256:…`
- **all** — a whole repository pinned by hand

`Lookup(tag)` (`images.go:154`) matches on any of the three and returns the sorted list of places.

`AddImage(image, imageID, where)` (`images.go:126`) takes an image as written in a spec plus, optionally, the
resolved reference a container runtime reports:

- Only references to `registry.digitalocean.com/<registry>/…` count (`DOCRRepository`). Docker Hub, GHCR, other
  DOCR registries are ignored.
- No tag and no digest means `latest`.
- A `@sha256:` in either reference is recorded as a digest. A bare `sha256:…` imageID is attributed to the image's
  repository.
- `docker-pullable://`, `docker://`, `containerd://` prefixes are stripped; a `host:port` is not mistaken for a tag.

## DigitalOcean Kubernetes clusters

```bash
clean_registry cluster add prod-cluster                      # all namespaces
clean_registry cluster add prod-cluster --namespace web --namespace jobs
```

How it's read (`manager/kubernetes.go`):

1. The cluster is found by **name or ID** in the account (`resolveClusterID`).
2. `Kubernetes.GetCredentials` returns the API server URL, its CA, and a token valid for **600 seconds**
   (`kubernetes.go:267`). No kubeconfig is needed or written.
3. A minimal client (`newKubeClient`) trusts only the cluster CA and sends the bearer token (or a client
   certificate when the credentials carry one). Requests are read-only `GET`s with `limit=500` and `continue`
   pagination.
4. For each namespace (or all), these kinds are listed:

| Kind | Counted when | What's recorded |
| --- | --- | --- |
| Pod | not `Succeeded`/`Failed` | containers, init and ephemeral containers; **each container status's `imageID` digest** |
| Deployment, StatefulSet, DaemonSet | always (incl. scaled to zero) | pod template images |
| ReplicaSet | replicas > 0, or always with `keep_rollback_history` | pod template images |
| Job | not completed and not `Complete`/`Failed` | pod template images |
| CronJob | always | job template images |

Every recorded reference says where it came from: `cluster prod: web/Deployment/api`.

**Why scaled-to-zero Deployments count:** scaling up must not fail on a missing image.
**Why old ReplicaSets don't by default:** each holds a previous rollout (up to `revisionHistoryLimit`, default 10)
and would pin most of a repository. Turn on `keep_rollback_history` if you rely on `kubectl rollout undo`.

## App Platform apps

```bash
clean_registry app add my-website
```

How it's read (`manager/apps.go`):

1. The app is found by **name or ID** (`resolveApp`), then fetched in full (`Apps.Get`, `apps.go:104`).
2. From the app spec and from its **active, in-progress and pending** deployments' specs: every service, worker
   and job image with `registry_type: DOCR` (tag, digest, or `latest`).
3. A deployment caused by a registry push carries the exact pushed digest (`cause_details.docr_push`); that digest
   is recorded, so the running image stays protected after the tag moves.
4. The last `app_deployment_history` deployments (default 3) that didn't fail or get cancelled, so a rollback
   still has its image. Three times that many are fetched to skip over failed ones.

## Pinned images

```bash
clean_registry pin add legacy-api:v1.4 --note "runs on a Droplet"
clean_registry pin add api@sha256:4f…
clean_registry pin add old-reports                           # every tag in the repository
clean_registry pin add registry.digitalocean.com/my-registry/api:v2   # full references work too
```

For anything the tool can't inspect: Droplets, other clouds, local development, images referenced from outside
DigitalOcean. A full reference to another registry is rejected.

## Adding a source

New sources go into `CollectInUse` (`manager/index.go:64`). The rules:

- Return an **error** if the source can't be read completely. Never a partial set.
- Record **digests** whenever the platform exposes what is actually running.
- Name the place in `where` precisely enough to act on (`cluster X: ns/Kind/name`).
- Cover it in `sources_test.go` (pure collection from fixtures) and, if it needs API calls, in
  `cleanup_e2e_test.go`'s fake API.
