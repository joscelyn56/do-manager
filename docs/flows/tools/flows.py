"""System Flows specs for DO Manager. Rendered by flowkit.py into .md/.html/.excalidraw.

Every `file:line` reference here was traced against the source; re-verify them
whenever the code they point at changes (CLAUDE.md checklist item 7).
"""

TEAL = ("#0f766e", "#0b5850", "#d9ede9", "#2dd4bf", "#5fe6d4", "#16302b")
INDIGO = ("#4338ca", "#3730a3", "#e0e7ff", "#818cf8", "#a5b4fc", "#1e1b4b")
AMBER = ("#b45309", "#92400e", "#fef3c7", "#fbbf24", "#fcd34d", "#2a2213")

# ------------------------------------------------------------------ 01 cleanup run

CLEANUP_RUN = {
    "num": "01",
    "slug": "cleanup-run",
    "title": "Cleanup Run",
    "subtitle": "from entry point to garbage collection",
    "accent": TEAL,
    "lede": "Every cleanup — a CLI `run`, a scheduled run, a legacy `-token` call, an env-driven `main.go` — "
            "rides **one spine**, `manager.RunCleanup`: gate on sources → collect what's in use → list the "
            "registry → plan → threshold / dry-run → delete → garbage-collect. The safety property lives in the "
            "ordering: **everything that could make an image look unused is read before the first delete**, and "
            "any failure up to that point ends the run with nothing deleted.",
    "meta": [("Source", "`manager/index.go` · `manager/manager.go` · `cli/cli.go` · `main.go`"),
             ("Branch", "develop"),
             ("Entry", "`RunCleanup` (`index.go:113`)")],
    "sections": [
        {"heading": "Four ways in, one spine", "blocks": [
            ("p", "Every entry point ends in `RunCleanup`. They differ only in where the settings come from."),
            ("table", ["Entry", "Settings from", "Path to the spine"], [
                ["`clean_registry run`", "`do-manager.yaml` + run flags (only those given, `fs.Visit` `cli.go:193`)",
                 "`cmdRun` `cli.go:170` → `RunCleanup`"],
                ["`daemon` schedule", "`do-manager.yaml` re-read each run + schedule overrides",
                 "`runSchedule` → `RunSchedule` `scheduler.go:107` → `RunCleanup` `:121` (flow 03)"],
                ["`clean_registry -token …`", "legacy flags (first arg starts with `-`, `cli.go:70`)",
                 "`legacy` `cli.go:573` → `RunContainerManager` `index.go:241`"],
                ["`go run main.go`", "env vars (`REGISTRY`, `MAX_IMAGE_COUNT`, …)",
                 "`main.go:74` → `RunContainerManager`"],
            ]),
            ("p", "`RunContainerManager` builds a config from its arguments and, if `do-manager.yaml` exists, takes "
                  "its sources (`index.go:244`). Without one it sets `AllowWithoutSources` after a warning "
                  "(`:260`) — the old keep-the-newest-N behaviour."),
        ]},
        {"heading": "The spine", "blocks": [
            ("stages", [
                {"no": 1, "title": "Source gate", "who": "before any API call",
                 "body": "No cluster, app or pin configured, and `allow_without_sources` not set → return "
                         "`ErrNoSources`. With nothing to check against, every tag beyond the newest N would look "
                         "unused.",
                 "facts": [("Code", "`index.go:115` · `HasSources` `config.go:262`"),
                           ("Writes", "nothing")]},
                {"no": 2, "title": "Collect in-use", "who": "fail closed",
                 "body": "`CollectInUse` fills one `InUseSet` from pins, then each cluster, then each app (flow 02). "
                         "The first source error returns `\"…; nothing was deleted\"`. A partial set is never used.",
                 "facts": [("Code", "`index.go:120-122` · `CollectInUse` `:64`"),
                           ("Reads", "DO Kubernetes + Apps APIs, each cluster's API server")]},
                {"no": 3, "title": "List the registry",
                 "body": "Every repository (`ListRepositoriesV2`, page-token pagination), every tag (100 per page). "
                         "Usage = Σ `compressed_size_bytes` ÷ the tier's `included_storage_bytes`, rounded up; no "
                         "included storage counts as 100%.",
                 "facts": [("Code", "`index.go:125-150` · `ListRepositories` `manager.go:62` · `ListTags` `:90` · "
                                    "`GetAllocatedSubscriptionMemory` `:50`")]},
                {"no": 4, "title": "Plan", "who": "pure",
                 "body": "`PlanCleanup` sorts each repository's tags newest first by push time itself, then keeps "
                         "in-use tags, keeps the `keep_latest` newest, and marks the rest for deletion. The plan is "
                         "printed as a table with a reason per tag.",
                 "facts": [("Code", "`index.go:154` · `PlanCleanup` `:27` (sort `:41`, in-use `:50`, newest `:52`) · "
                                    "`printPlan` `:221`")]},
                {"no": 5, "title": "Threshold", "who": "may stop here",
                 "body": "Usage at or below `percentage_threshold` → stop; nothing deleted. `0` always proceeds.",
                 "facts": [("Code", "`index.go:162`")]},
                {"no": 6, "title": "Dry run", "who": "may stop here",
                 "body": "Report how many tags would be deleted and stop.",
                 "facts": [("Code", "`index.go:166`")]},
                {"no": 7, "title": "Delete",
                 "body": "Tag by tag. A failed deletion is counted and joined into the returned error; the others "
                         "continue. Deleting a tag removes only the name — the manifest goes at the next garbage "
                         "collection, and only if no other tag points at it.",
                 "facts": [("Code", "`index.go:176` · `DeleteTag` `manager.go:28` (204/200 expected)"),
                           ("Writes", "`DELETE /v2/registry/{registry}/repositories/{repo}/tags/{tag}`")]},
            ]),
        ]},
        {"heading": "Garbage collection — only after deletions", "blocks": [
            ("p", "Garbage collection makes the registry **read-only** while it runs. So it starts only when this run "
                  "deleted at least one tag (`index.go:189`), and only after pushes have settled."),
            ("stages", [
                {"no": "G1", "title": "Enabled?",
                 "body": "`garbage_collection: false` (or `--gc=false`, `-cleanup=false`, `CLEANUP_ENABLED=false`) → "
                         "say so and stop. Deleted tags then free space at the next collection.",
                 "facts": [("Code", "`runGarbageCollection` `index.go:195`")]},
                {"no": "G2", "title": "Already running?",
                 "body": "An active garbage collection → stop.",
                 "facts": [("Code", "`index.go:200` · `GetActiveGarbageCollection` `manager.go:39`")]},
                {"no": "G3", "title": "Wait for a push quiet period", "who": "can take a while",
                 "body": "Poll every half `wait_period` (minimum 30 s) until no repository's latest manifest is newer "
                         "than `wait_period`. `0` skips. Returns false if the context is cancelled (daemon stopping).",
                 "facts": [("Code", "`index.go:204` · `WaitForQuietPeriod` `manager.go:150` · "
                                    "`HasRecentPushActivity` `:122`")]},
                {"no": "G4", "title": "Re-check", "body": "Another run may have started garbage collection during the wait.",
                 "facts": [("Code", "`index.go:208`")]},
                {"no": "G5", "title": "Start",
                 "body": "Type `untagged manifests and unreferenced blobs`. A failure to start is printed; the run "
                         "itself still succeeds.",
                 "facts": [("Code", "`index.go:212` · `StartGarbageCollection` `manager.go:181`")]},
            ], "final"),
        ]},
        {"heading": "Decision reference", "blocks": [
            ("table", ["Check, in order", "Decision", "Reason printed"], [
                ["Matches the in-use set by tag, manifest digest, or whole-repo pin", "keep", "`in use: <where>; …`"],
                ["Among the `keep_latest` newest (by push time)", "keep", "`one of the N newest`"],
                ["Otherwise", "**delete**", "`not in use`"],
            ]),
            ("table", ["Report field", "Meaning"], [
                ["`Tags`", "tags seen across all repositories"],
                ["`ToDelete`", "tags the plan marked for deletion"],
                ["`Deleted` / `Failed`", "deletions that succeeded / failed"],
                ["`UsagePercent`", "registry usage, rounded up"],
                ["`GCStarted`", "this run started a garbage collection"],
            ]),
        ]},
        {"heading": "Caveats worth knowing", "blocks": [
            ("callout", "**The ordering is the safety property.** Collecting in-use images before listing and "
                        "deleting means a source failure can only ever cost a skipped run, never a deleted image. Any "
                        "new step that can fail belongs before step 7.", True),
            ("bullets", [
                "**In-use tags don't count toward `keep_latest`.** Two old in-use tags plus `keep_latest: 3` leaves five.",
                "**The plan is computed even when nothing will be deleted** (below threshold, dry run), so the output "
                "always shows what *would* happen.",
                "**`WaitForQuietPeriod` prints to stdout**, not the run's writer — under the daemon those lines go to "
                "the process's stdout rather than the logger.",
                "**Legacy entries without a config file still delete by count only**, after a warning. That keeps "
                "`scripts/run.sh` working; adding a `do-manager.yaml` next to it turns protection on.",
            ]),
        ]},
        {"heading": "One-line end-to-end · clean_registry run", "blocks": [
            ("e2e", ["**cmdRun**", "LoadConfig + flags", "**RunCleanup**", "source gate", "**CollectInUse** (pins · clusters · apps)",
                     "list repos + tags · usage %", "**PlanCleanup**", "threshold / dry-run", "DeleteTag ×N",
                     "quiet period", "**StartGarbageCollection**"]),
        ]},
    ],
    "diagram": {
        "title": "Cleanup Run: entry points → RunCleanup spine → garbage collection",
        "subtitle": "manager/index.go — everything that could make an image look unused is read before the first delete",
        "columns": ["Entry", "Gate & collect", "Plan", "Act", "Garbage collection"],
        "nodes": [
            {"id": "run", "col": 0, "label": "clean_registry run (cmdRun)", "kind": "source"},
            {"id": "sched", "col": 0, "label": "daemon → RunSchedule", "kind": "source"},
            {"id": "legacy", "col": 0, "label": "legacy flags / main.go env → RunContainerManager", "kind": "source"},
            {"id": "gate", "col": 1, "label": "Sources configured? (index.go:115)", "kind": "decision"},
            {"id": "nosrc", "col": 1, "label": "ErrNoSources — nothing deleted", "kind": "terminal"},
            {"id": "collect", "col": 1, "label": "CollectInUse: pins → clusters → apps", "kind": "process"},
            {"id": "srcerr", "col": 1, "label": "source error → nothing deleted", "kind": "terminal"},
            {"id": "do", "col": 2, "label": "DO registry API: repositories, tags, subscription", "kind": "external"},
            {"id": "usage", "col": 2, "label": "usage % = compressed bytes ÷ included storage", "kind": "process"},
            {"id": "plan", "col": 2, "label": "PlanCleanup: in use? keep · newest N? keep · else delete", "kind": "process"},
            {"id": "thr", "col": 3, "label": "usage > threshold and not dry run?", "kind": "decision"},
            {"id": "stop", "col": 3, "label": "print plan, stop", "kind": "terminal"},
            {"id": "del", "col": 3, "label": "DeleteTag for each 'delete'", "kind": "store"},
            {"id": "gcq", "col": 4, "label": "deleted > 0 and GC enabled?", "kind": "decision"},
            {"id": "active", "col": 4, "label": "GC already active? → stop", "kind": "decision"},
            {"id": "quiet", "col": 4, "label": "WaitForQuietPeriod (no pushes for wait_period)", "kind": "process"},
            {"id": "gc", "col": 4, "label": "StartGarbageCollection (registry read-only)", "kind": "external"},
        ],
        "edges": [
            {"from": "run", "to": "gate"}, {"from": "sched", "to": "gate"}, {"from": "legacy", "to": "gate"},
            {"from": "gate", "to": "nosrc", "label": "no"}, {"from": "gate", "to": "collect", "label": "yes"},
            {"from": "collect", "to": "srcerr", "dashed": True},
            {"from": "collect", "to": "do"}, {"from": "do", "to": "usage"}, {"from": "usage", "to": "plan"},
            {"from": "plan", "to": "thr"}, {"from": "thr", "to": "stop", "label": "no"},
            {"from": "thr", "to": "del", "label": "yes"}, {"from": "del", "to": "gcq"},
            {"from": "gcq", "to": "active", "label": "yes"}, {"from": "active", "to": "quiet"},
            {"from": "quiet", "to": "gc"},
        ],
        "notes": ["Steps 1–3 can only end the run with nothing deleted; deletion is step 7.",
                  "GC runs only after a run that deleted something: it makes the registry read-only."],
    },
}

# ------------------------------------------------------------------ 02 in-use detection

IN_USE = {
    "num": "02",
    "slug": "in-use-detection",
    "title": "In-Use Detection",
    "subtitle": "how sources become the set of protected images",
    "accent": INDIGO,
    "lede": "Before a run deletes anything it asks every configured **source** — pinned images, DigitalOcean "
            "Kubernetes clusters, App Platform apps — what they use, and records the answers in one `InUseSet`. "
            "The set keys each repository by **tag**, by **manifest digest**, and by **whole-repository pin**, so a "
            "tag survives if anything refers to it by name *or* runs the manifest behind it.",
    "meta": [("Source", "`manager/images.go` · `manager/kubernetes.go` · `manager/apps.go` · `manager/index.go`"),
             ("Branch", "develop"),
             ("Entry", "`CollectInUse` (`index.go:64`)")],
    "sections": [
        {"heading": "The in-use set", "blocks": [
            ("table", ["Kept per repository", "Filled by", "Matches a tag when"], [
                ["`tags` → places", "`AddTag` `images.go:107`", "the tag name is equal"],
                ["`digests` → places", "`AddDigest` `images.go:115`", "the tag's `ManifestDigest` is equal"],
                ["`all` → places", "`AddRepository` `images.go:99`", "always (whole repository pinned)"],
            ]),
            ("p", "`AddImage(image, imageID, where)` (`images.go:126`) is how specs enter the set. Only references to "
                  "`registry.digitalocean.com/<registry>/…` count (`DOCRRepository` `:55`). An image with neither tag "
                  "nor digest is `latest` (`:134`). A digest in either reference is recorded, and a bare `sha256:` "
                  "imageID is attributed to the image's repository (`:147`). `ParseImageRef` (`:23`) strips "
                  "`docker-pullable://` and similar prefixes and doesn't mistake a `host:port` for a tag."),
        ]},
        {"heading": "Collection order", "blocks": [
            ("stages", [
                {"no": 1, "title": "Pinned images", "who": "no I/O",
                 "body": "Each pin becomes a digest, a tag, or a whole-repository entry. `where` is `pinned` or "
                         "`pinned (<note>)`.",
                 "facts": [("Code", "`index.go:66-78`")]},
                {"no": 2, "title": "Each cluster",
                 "body": "`CollectClusterImages`. An error returns `checking cluster <name>: …` and the caller "
                         "deletes nothing. Prints how many references the cluster added.",
                 "facts": [("Code", "`index.go:80-86` · `kubernetes.go:261`")]},
                {"no": 3, "title": "Each app",
                 "body": "`CollectAppImages`, with the same error handling.",
                 "facts": [("Code", "`index.go:87-93` · `apps.go:98`")]},
            ]),
        ]},
        {"heading": "Kubernetes clusters", "blocks": [
            ("stages", [
                {"no": "K1", "title": "Resolve the cluster",
                 "body": "Page through the account's clusters; match by ID or name.",
                 "facts": [("Code", "`resolveClusterID` `kubernetes.go:241`")]},
                {"no": "K2", "title": "Short-lived credentials", "who": "600 s",
                 "body": "`Kubernetes.GetCredentials` returns the API server, its CA and a token. Nothing is written "
                         "to disk; no kubeconfig is involved.",
                 "facts": [("Code", "`kubernetes.go:267`")]},
                {"no": "K3", "title": "Minimal read-only client",
                 "body": "Trusts only the cluster CA; bearer token, or a client certificate when present; 60 s "
                         "timeout; honours `HTTPS_PROXY`.",
                 "facts": [("Code", "`newKubeClient` `kubernetes.go:149` (CA `:156`, cert `:159`)")]},
                {"no": "K4", "title": "List workloads", "who": "per namespace × kind",
                 "body": "`GET` with `limit=500` and `continue` until the last page, for pods, Deployments, "
                         "StatefulSets, DaemonSets, ReplicaSets, Jobs, CronJobs. Namespaces default to all. Any "
                         "non-200 is an error.",
                 "facts": [("Code", "`collectCluster` `kubernetes.go:221` · `list` `:176` (query `:184`, auth `:193`) · "
                                    "`kubeResources` `:26`")]},
                {"no": "K5", "title": "Record each object",
                 "body": "Pods: skip `Succeeded`/`Failed`; record containers, init and ephemeral containers, **and "
                         "each container status's `imageID` digest**. ReplicaSets at zero replicas only with "
                         "`keep_rollback_history`. Completed Jobs skipped. CronJobs via the job template. Everything "
                         "else via the pod template — including Deployments scaled to zero.",
                 "facts": [("Code", "`collectKubeObject` `kubernetes.go:104` (pods `:108`, ReplicaSet `:119`, Job `:123`, "
                                    "CronJob `:131`)"),
                           ("Where", "`cluster <name>: <ns>/<Kind>/<name>`")]},
            ]),
        ]},
        {"heading": "App Platform apps", "blocks": [
            ("stages", [
                {"no": "A1", "title": "Resolve and fetch",
                 "body": "Find the app by ID or spec name, then `Apps.Get` it — the list endpoint can omit fields.",
                 "facts": [("Code", "`resolveApp` `apps.go:78` · `Apps.Get` `:104`")]},
                {"no": "A2", "title": "Spec images",
                 "body": "Services, workers and jobs whose image has `registry_type: DOCR`: digest, else tag, else "
                         "`latest`.",
                 "facts": [("Code", "`addAppSpec` `apps.go:24` · `addImageSpec` `:10`")]},
                {"no": "A3", "title": "Live deployments",
                 "body": "Active, in-progress and pending deployments' specs. A deployment caused by a registry push "
                         "also records the **exact pushed digest** from `cause_details.docr_push`.",
                 "facts": [("Code", "`collectApp` `apps.go:55` · `addAppDeployment` `:41` (push digest `:46`)")]},
                {"no": "A4", "title": "Rollback history",
                 "body": "The newest `app_deployment_history` deployments that are not `ERROR` or `CANCELED`. Three "
                         "times as many are fetched so failed ones don't use up the window.",
                 "facts": [("Code", "`apps.go:70` · `ListDeployments` `:111`")]},
            ]),
        ]},
        {"heading": "Matching a tag", "blocks": [
            ("p", "`Lookup(tag)` (`images.go:154`) unions the places from the repository's whole-repo pins (`:160`), "
                  "the tag name, and — when the tag has a digest — the digest (`:166`). Any hit keeps the tag, and the "
                  "sorted places become the plan's reason."),
            ("table", ["Running", "Registry tags", "Kept because"], [
                ["pod spec `api:stable`, imageID `api@sha256:a1`", "`stable` → `sha256:a9`, `build-41` → `sha256:a1`",
                 "`stable` by name; `build-41` by digest"],
                ["Deployment scaled to 0, `worker:v3`", "`v3`", "pod template counts at any replica count"],
                ["App on `site:latest`, last push `sha256:s7`", "`latest` → `sha256:s8`, `old` → `sha256:s7`",
                 "`latest` by name; `old` by pushed digest"],
            ]),
        ]},
        {"heading": "Caveats worth knowing", "blocks": [
            ("callout", "**A new source must return an error, not a partial set.** The cleanup spine trusts the set "
                        "completely: anything missing from it is deletable.", True),
            ("bullets", [
                "**Only DOKS clusters** are supported, because credentials come from the DO API. Other clusters, "
                "Droplets and anything outside DigitalOcean need pins.",
                "**Old ReplicaSets are off by default.** Each one holds a previous rollout (up to "
                "`revisionHistoryLimit`, default 10), so turning on `keep_rollback_history` can pin most of a "
                "repository.",
                "**App Platform only exposes digests for push-triggered deployments.** A manual redeploy of a moving "
                "tag is protected by tag and by the recent deployment history, not by digest.",
                "**The cluster credentials are broader than the tool needs**; the client only sends `GET`s, and the "
                "token expires after 10 minutes.",
            ]),
        ]},
        {"heading": "One-line end-to-end · one cluster", "blocks": [
            ("e2e", ["**CollectInUse**", "resolveClusterID", "**GetCredentials** (600 s)", "newKubeClient (cluster CA)",
                     "GET pods · deployments · … (limit 500, continue)", "**collectKubeObject**",
                     "AddImage(image, imageID)", "**InUseSet** tags + digests"]),
        ]},
    ],
    "diagram": {
        "title": "In-Use Detection: sources → InUseSet → Lookup",
        "subtitle": "manager/{images,kubernetes,apps}.go — a tag is kept if anything uses its name or its manifest",
        "columns": ["Sources", "Read", "Extract", "In-use set", "Decision"],
        "nodes": [
            {"id": "pins", "col": 0, "label": "Pinned images (config)", "kind": "source"},
            {"id": "doks", "col": 0, "label": "DOKS cluster (name or ID)", "kind": "source"},
            {"id": "app", "col": 0, "label": "App Platform app (name or ID)", "kind": "source"},
            {"id": "creds", "col": 1, "label": "DO API GetCredentials (600 s token + CA)", "kind": "external"},
            {"id": "kapi", "col": 1, "label": "Kubernetes API: GET 7 kinds, limit 500 + continue", "kind": "external"},
            {"id": "aapi", "col": 1, "label": "DO Apps API: Get + ListDeployments", "kind": "external"},
            {"id": "pods", "col": 2, "label": "Pods: specs + containerStatuses imageID", "kind": "process"},
            {"id": "wl", "col": 2, "label": "Deployments, StatefulSets, DaemonSets, CronJobs, active Jobs, RS > 0", "kind": "process"},
            {"id": "spec", "col": 2, "label": "App spec + live deployments (DOCR images)", "kind": "process"},
            {"id": "push", "col": 2, "label": "docr_push cause → pushed digest", "kind": "process"},
            {"id": "tags", "col": 3, "label": "tags: repo:tag → places", "kind": "store"},
            {"id": "digs", "col": 3, "label": "digests: repo@sha256 → places", "kind": "store"},
            {"id": "all", "col": 3, "label": "all: whole repository → places", "kind": "store"},
            {"id": "lookup", "col": 4, "label": "Lookup(tag): name, digest or repo pin?", "kind": "decision"},
            {"id": "keep", "col": 4, "label": "keep — reason lists places", "kind": "terminal"},
        ],
        "edges": [
            {"from": "doks", "to": "creds"}, {"from": "creds", "to": "kapi"},
            {"from": "kapi", "to": "pods"}, {"from": "kapi", "to": "wl"},
            {"from": "app", "to": "aapi"}, {"from": "aapi", "to": "spec"}, {"from": "aapi", "to": "push"},
            {"from": "pods", "to": "tags"}, {"from": "pods", "to": "digs", "label": "imageID"},
            {"from": "wl", "to": "tags"}, {"from": "spec", "to": "tags"}, {"from": "push", "to": "digs"},
            {"from": "pins", "to": "all", "dashed": True},
            {"from": "tags", "to": "lookup"}, {"from": "digs", "to": "lookup"}, {"from": "all", "to": "lookup"},
            {"from": "lookup", "to": "keep", "label": "match"},
        ],
        "notes": ["Pins can also be repo:tag or repo@digest (into tags / digests).",
                  "Any source error aborts the run: the set is used only when complete."],
    },
}

# ------------------------------------------------------------------ 03 scheduled cleanups

SCHEDULED = {
    "num": "03",
    "slug": "scheduled-cleanups",
    "title": "Scheduled Cleanups",
    "subtitle": "schedule definition, the daemon, and a scheduled run",
    "accent": AMBER,
    "lede": "A schedule is a named cron expression with optional overrides, saved in `do-manager.yaml`. The "
            "**daemon** turns the file's schedules into robfig/cron entries and, when one fires, **re-reads the "
            "file** and runs the same cleanup spine as `clean_registry run` — never two at once.",
    "meta": [("Source", "`manager/scheduler.go` · `manager/config.go` · `cli/cli.go`"),
             ("Branch", "develop"),
             ("Entry", "`Daemon.Run` (`scheduler.go:31`)")],
    "sections": [
        {"heading": "Defining a schedule", "blocks": [
            ("stages", [
                {"no": 1, "title": "`schedule add NAME --cron EXPR [overrides]`",
                 "body": "The expression is checked with robfig/cron's standard parser (5 fields, descriptors, "
                         "`@every`, `CRON_TZ=`). Only override flags actually given are stored, so an unset flag "
                         "keeps inheriting from `cleanup`. A schedule with the same name is replaced.",
                 "facts": [("Code", "`cmdSchedule` `cli.go:481` · `ValidateCron` `config.go:251` (call `cli.go:522`) · "
                                    "`fs.Visit` `cli.go:526`")]},
                {"no": 2, "title": "Validated, atomic save",
                 "body": "`Save` validates the whole config (duplicate names, every cron expression) and writes a temp "
                         "file then renames it, so the daemon never reads a half-written file.",
                 "facts": [("Code", "`Save` `config.go:170` · `Validate` `:195` (schedules `:232-236`)"),
                           ("Writes", "`do-manager.yaml`")]},
                {"no": 3, "title": "`schedule list`",
                 "body": "Shows each schedule's next run and its resolved settings.",
                 "facts": [("Code", "`cli.go:510`")]},
            ]),
        ]},
        {"heading": "Daemon lifecycle", "blocks": [
            ("stages", [
                {"no": "D1", "title": "Start",
                 "body": "SIGINT/SIGTERM become context cancellation. `load` reads the config, refuses to start with "
                         "no schedules or no token, registers each schedule and logs the next run times.",
                 "facts": [("Code", "`Run` `scheduler.go:31` (`NotifyContext` `:35`, `load` `:39`) · `load` `:65` "
                                    "(no schedules `:70`, token `:73`, `AddFunc` `:79`, start `:83`)")]},
                {"no": "D2", "title": "SIGHUP — reload schedules",
                 "body": "Build a new cron from the file; if that fails, keep the old schedules and log the error; "
                         "otherwise stop the old cron.",
                 "facts": [("Code", "`scheduler.go:44` · `:53-60`")]},
                {"no": "D3", "title": "SIGINT / SIGTERM — stop",
                 "body": "Stop scheduling and wait for a running cleanup to return. The cancelled context also ends a "
                         "garbage-collection quiet-period wait.",
                 "facts": [("Code", "`scheduler.go:49-52`")]},
            ]),
        ]},
        {"heading": "A scheduled run", "blocks": [
            ("stages", [
                {"no": "S1", "title": "Cron fires", "who": "per schedule",
                 "body": "The entry calls `runSchedule(name)`.",
                 "facts": [("Code", "`scheduler.go:79` → `runSchedule` `:92`")]},
                {"no": "S2", "title": "No overlap",
                 "body": "`TryLock` on the daemon's mutex. If another cleanup holds it, this run is skipped and logged "
                         "(`[name] skipped: another cleanup is still running`), never queued.",
                 "facts": [("Code", "`scheduler.go:93-95`")]},
                {"no": "S3", "title": "Re-read the config",
                 "body": "`RunSchedule` loads the file again and finds the schedule by name, so source and setting "
                         "edits made since the daemon started apply now.",
                 "facts": [("Code", "`RunSchedule` `scheduler.go:107` · `FindSchedule` `:112` · token `:116`")]},
                {"no": "S4", "title": "Resolve settings",
                 "body": "`cleanup` values, then the schedule's non-nil `keep_latest`, `percentage_threshold`, "
                         "`garbage_collection`, and its `dry_run`.",
                 "facts": [("Code", "`Settings` `config.go:277` (overrides `:287-297`)")]},
                {"no": "S5", "title": "Run the spine",
                 "body": "`RunCleanup` with the daemon's context (flow 01). The result is logged as `[name] finished` "
                         "or `[name] failed: …`; the daemon keeps running either way.",
                 "facts": [("Code", "`scheduler.go:121` · log `:100` / `:103`")]},
            ], "final"),
        ]},
        {"heading": "Override reference", "blocks": [
            ("table", ["Setting", "From `cleanup`", "Schedule override", "`run` flag"], [
                ["Newest tags kept", "`keep_latest`", "`keep_latest`", "`--keep`"],
                ["Threshold %", "`percentage_threshold`", "`percentage_threshold`", "`--threshold`"],
                ["Garbage collection", "`garbage_collection`", "`garbage_collection`", "`--gc`"],
                ["Report only", "—", "`dry_run`", "`--dry-run`"],
                ["Quiet period, rollback history, app history", "yes", "—", "—"],
            ]),
            ("p", "`clean_registry run --schedule NAME` applies a schedule's settings without the daemon — the system "
                  "crontab route. Flags given on top override the schedule."),
        ]},
        {"heading": "Caveats worth knowing", "blocks": [
            ("callout", "**Schedule changes need SIGHUP or a restart; everything else doesn't.** Each run re-reads "
                        "sources and settings, but the set of cron entries is built only at start and on SIGHUP."),
            ("bullets", [
                "**Run one daemon per registry.** The no-overlap lock is in memory; two daemons both run every schedule.",
                "**A skipped run is not retried.** A long garbage-collection wait can make the next due run skip; "
                "space schedules accordingly.",
                "**Times without `CRON_TZ=` use the daemon's local time zone** — usually UTC in containers.",
                "**System crontab has no overlap guard**; wrap entries in `flock` if they can overlap.",
            ]),
        ]},
        {"heading": "One-line end-to-end · nightly at 03:00", "blocks": [
            ("e2e", ["**cron** fires `0 3 * * *`", "runSchedule", "**TryLock**", "RunSchedule re-reads yaml",
                     "Settings(nightly)", "**RunCleanup**", "log `[nightly] finished`", "Unlock"]),
        ]},
    ],
    "diagram": {
        "title": "Scheduled Cleanups: config → daemon → no-overlap run",
        "subtitle": "manager/scheduler.go — the config is re-read on every run; schedules reload on SIGHUP",
        "columns": ["Define", "Daemon", "Each run", "Cleanup"],
        "nodes": [
            {"id": "add", "col": 0, "label": "schedule add NAME --cron EXPR", "kind": "source"},
            {"id": "val", "col": 0, "label": "ValidateCron + Validate (all errors)", "kind": "decision"},
            {"id": "yaml", "col": 0, "label": "do-manager.yaml (atomic save)", "kind": "store"},
            {"id": "start", "col": 1, "label": "Daemon.Run: load schedules, need token", "kind": "process"},
            {"id": "cron", "col": 1, "label": "robfig/cron entries", "kind": "process"},
            {"id": "hup", "col": 1, "label": "SIGHUP: rebuild (keep old on error)", "kind": "external"},
            {"id": "term", "col": 1, "label": "SIGINT/SIGTERM: stop, wait for run", "kind": "terminal"},
            {"id": "lock", "col": 2, "label": "TryLock — busy? skip + log", "kind": "decision"},
            {"id": "reread", "col": 2, "label": "RunSchedule: re-read yaml, find schedule", "kind": "process"},
            {"id": "settings", "col": 2, "label": "Settings: cleanup + overrides", "kind": "process"},
            {"id": "spine", "col": 3, "label": "RunCleanup (flow 01)", "kind": "process"},
            {"id": "log", "col": 3, "label": "log finished / failed; daemon continues", "kind": "terminal"},
        ],
        "edges": [
            {"from": "add", "to": "val"}, {"from": "val", "to": "yaml"},
            {"from": "yaml", "to": "start"}, {"from": "start", "to": "cron"},
            {"from": "hup", "to": "cron", "dashed": True},
            {"from": "cron", "to": "lock", "label": "fires"},
            {"from": "lock", "to": "reread", "label": "free"}, {"from": "reread", "to": "settings"},
            {"from": "settings", "to": "spine"}, {"from": "spine", "to": "log"},
            {"from": "yaml", "to": "reread", "dashed": True, "label": "each run"},
        ],
        "notes": ["Runs never overlap: a due run while another runs is skipped, not queued.",
                  "Source and setting edits apply at the next run; schedule edits need SIGHUP."],
    },
}

FLOWS = [CLEANUP_RUN, IN_USE, SCHEDULED]
