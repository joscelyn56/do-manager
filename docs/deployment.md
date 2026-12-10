# Deployment

DO Manager is one static binary plus a YAML file. Pick how runs are triggered:

| Mode | Use when |
| --- | --- |
| CI step (`run`) | Clean after each deploy pipeline |
| System crontab (`run --schedule`) | A machine you already run cron on |
| `daemon` as a service | Several schedules, no overlap, SIGHUP reloads |

## API token

Create a token under **API → Tokens** in the DigitalOcean control panel. A full-access token works. For a
custom-scoped token, it needs to:

- **Container registry** — read, update and delete (list, delete tags, start garbage collection)
- **Kubernetes** — read, plus permission to access clusters (to fetch short-lived cluster credentials)
- **App Platform** — read

Check these against DigitalOcean's current scope list when creating the token. The cluster credentials it obtains
can do more than read. The tool itself only sends `GET` requests to clusters, and the credentials expire after
10 minutes.

## In CI

```yaml
# e.g. GitHub Actions, after the deploy job
- run: |
    cd cmd && go build -o ../clean_registry && cd ..
    ./clean_registry run --config deploy/do-manager.yaml
  env:
    DIGITALOCEAN_TOKEN: ${{ secrets.DIGITALOCEAN_TOKEN }}
```

Commit the config: it holds no secrets. If it contains schedules, CI runs only delete tags and leave garbage
collection to the daemon, so make sure the daemon is running. Run cleanup **after** the deploy has rolled out, so the new image is in
use (`keep_latest` covers it anyway).

## As a systemd service (example)

```ini
# /etc/systemd/system/do-manager.service
[Unit]
Description=DO Manager registry cleanup schedules
After=network-online.target

[Service]
WorkingDirectory=/opt/do-manager
ExecStart=/opt/do-manager/clean_registry daemon --config /opt/do-manager/do-manager.yaml
ExecReload=/bin/kill -HUP $MAINPID
EnvironmentFile=/opt/do-manager/token.env
Restart=on-failure
DynamicUser=yes

[Install]
WantedBy=multi-user.target
```

`systemctl reload do-manager` picks up schedule changes.

## In a container (example)

No Dockerfile ships with the repository. A minimal one:

```dockerfile
FROM golang:1.27.5 AS build
WORKDIR /src
COPY . .
RUN CGO_ENABLED=0 go build -o /clean_registry ./cmd

FROM gcr.io/distroless/static
COPY --from=build /clean_registry /clean_registry
ENTRYPOINT ["/clean_registry"]
CMD ["daemon", "--config", "/config/do-manager.yaml"]
```

## In a Kubernetes cluster (example)

Run one replica. Two daemons would both run every schedule. Mount the config from a ConfigMap; the daemon only
reads it. Edit the ConfigMap rather than using `cluster add`, which writes the file.

```yaml
apiVersion: apps/v1
kind: Deployment
metadata: { name: do-manager }
spec:
  replicas: 1
  strategy: { type: Recreate }
  selector: { matchLabels: { app: do-manager } }
  template:
    metadata: { labels: { app: do-manager } }
    spec:
      containers:
        - name: do-manager
          image: registry.digitalocean.com/my-registry/do-manager:latest
          env:
            - name: DIGITALOCEAN_TOKEN
              valueFrom: { secretKeyRef: { name: do-manager, key: token } }
          volumeMounts: [{ name: config, mountPath: /config }]
      volumes:
        - name: config
          configMap: { name: do-manager }
```

If the do-manager image lives in the registry it cleans, it's protected like any other image once its cluster
is a source.
