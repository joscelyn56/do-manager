# In-Use Detection — how sources become the set of protected images

Before a run deletes anything it asks every configured **source** — pinned images, DigitalOcean Kubernetes clusters,
App Platform apps — what they use, and records the answers in one `InUseSet`. The set keys each repository by
**tag**, by **manifest digest**, and by **whole-repository pin**, so a tag survives if anything refers to it by name
*or* runs the manifest behind it.

- **Source:** `manager/images.go` · `manager/kubernetes.go` · `manager/apps.go` · `manager/index.go`
- **Branch:** develop
- **Entry:** `CollectInUse` (`index.go:64`)

Diagram: [`in-use-detection.excalidraw`](in-use-detection.excalidraw) · styled page: [`in-use-detection.html`](in-use-detection.html)

## The in-use set

| Kept per repository | Filled by | Matches a tag when |
| --- | --- | --- |
| `tags` → places | `AddTag` `images.go:107` | the tag name is equal |
| `digests` → places | `AddDigest` `images.go:115` | the tag's `ManifestDigest` is equal |
| `all` → places | `AddRepository` `images.go:99` | always (whole repository pinned) |

`AddImage(image, imageID, where)` (`images.go:126`) is how specs enter the set. Only references to
`registry.digitalocean.com/<registry>/…` count (`DOCRRepository` `:55`). An image with neither tag nor digest is
`latest` (`:134`). A digest in either reference is recorded, and a bare `sha256:` imageID is attributed to the
image's repository (`:147`). `ParseImageRef` (`:23`) strips `docker-pullable://` and similar prefixes and doesn't
mistake a `host:port` for a tag.

---

## Collection order

### 1 · Pinned images — *no I/O*

Each pin becomes a digest, a tag, or a whole-repository entry. `where` is `pinned` or `pinned (<note>)`.

- **Code:** `index.go:66-78`

### 2 · Each cluster

`CollectClusterImages`. An error returns `checking cluster <name>: …` and the caller deletes nothing. Prints how
many references the cluster added.

- **Code:** `index.go:80-86` · `kubernetes.go:261`

### 3 · Each app

`CollectAppImages`, with the same error handling.

- **Code:** `index.go:87-93` · `apps.go:98`

---

## Kubernetes clusters

### K1 · Resolve the cluster

Page through the account's clusters; match by ID or name.

- **Code:** `resolveClusterID` `kubernetes.go:241`

### K2 · Short-lived credentials — *600 s*

`Kubernetes.GetCredentials` returns the API server, its CA and a token. Nothing is written to disk; no kubeconfig is
involved.

- **Code:** `kubernetes.go:267`

### K3 · Minimal read-only client

Trusts only the cluster CA; bearer token, or a client certificate when present; 60 s timeout; honours `HTTPS_PROXY`.

- **Code:** `newKubeClient` `kubernetes.go:149` (CA `:156`, cert `:159`)

### K4 · List workloads — *per namespace × kind*

`GET` with `limit=500` and `continue` until the last page, for pods, Deployments, StatefulSets, DaemonSets,
ReplicaSets, Jobs, CronJobs. Namespaces default to all. Any non-200 is an error.

- **Code:** `collectCluster` `kubernetes.go:221` · `list` `:176` (query `:184`, auth `:193`) · `kubeResources` `:26`

### K5 · Record each object

Pods: skip `Succeeded`/`Failed`; record containers, init and ephemeral containers, **and each container status's
`imageID` digest**. ReplicaSets at zero replicas only with `keep_rollback_history`. Completed Jobs skipped. CronJobs
via the job template. Everything else via the pod template — including Deployments scaled to zero.

- **Code:** `collectKubeObject` `kubernetes.go:104` (pods `:108`, ReplicaSet `:119`, Job `:123`, CronJob `:131`)
- **Where:** `cluster <name>: <ns>/<Kind>/<name>`

---

## App Platform apps

### A1 · Resolve and fetch

Find the app by ID or spec name, then `Apps.Get` it — the list endpoint can omit fields.

- **Code:** `resolveApp` `apps.go:78` · `Apps.Get` `:104`

### A2 · Spec images

Services, workers and jobs whose image has `registry_type: DOCR`: digest, else tag, else `latest`.

- **Code:** `addAppSpec` `apps.go:24` · `addImageSpec` `:10`

### A3 · Live deployments

Active, in-progress and pending deployments' specs. A deployment caused by a registry push also records the **exact
pushed digest** from `cause_details.docr_push`.

- **Code:** `collectApp` `apps.go:55` · `addAppDeployment` `:41` (push digest `:46`)

### A4 · Rollback history

The newest `app_deployment_history` deployments that are not `ERROR` or `CANCELED`. Three times as many are fetched
so failed ones don't use up the window.

- **Code:** `apps.go:70` · `ListDeployments` `:111`

---

## Matching a tag

`Lookup(tag)` (`images.go:154`) unions the places from the repository's whole-repo pins (`:160`), the tag name, and
— when the tag has a digest — the digest (`:166`). Any hit keeps the tag, and the sorted places become the plan's
reason.

| Running | Registry tags | Kept because |
| --- | --- | --- |
| pod spec `api:stable`, imageID `api@sha256:a1` | `stable` → `sha256:a9`, `build-41` → `sha256:a1` | `stable` by name; `build-41` by digest |
| Deployment scaled to 0, `worker:v3` | `v3` | pod template counts at any replica count |
| App on `site:latest`, last push `sha256:s7` | `latest` → `sha256:s8`, `old` → `sha256:s7` | `latest` by name; `old` by pushed digest |

---

## Caveats worth knowing

> **A new source must return an error, not a partial set.** The cleanup spine trusts the set completely: anything
> missing from it is deletable.

- **Only DOKS clusters** are supported, because credentials come from the DO API. Other clusters, Droplets and
  anything outside DigitalOcean need pins.
- **Old ReplicaSets are off by default.** Each one holds a previous rollout (up to `revisionHistoryLimit`, default
  10), so turning on `keep_rollback_history` can pin most of a repository.
- **App Platform only exposes digests for push-triggered deployments.** A manual redeploy of a moving tag is
  protected by tag and by the recent deployment history, not by digest.
- **The cluster credentials are broader than the tool needs**; the client only sends `GET`s, and the token expires
  after 10 minutes.

---

## One-line end-to-end · one cluster

**CollectInUse** → resolveClusterID → **GetCredentials** (600 s) → newKubeClient (cluster CA) → GET pods ·
deployments · … (limit 500, continue) → **collectKubeObject** → AddImage(image, imageID) → **InUseSet** tags +
digests
