package manager

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitalocean/godo"
)

// fakeDO serves the parts of the DigitalOcean API a cleanup uses, plus a
// Kubernetes API for one cluster, and records deletions.
type fakeDO struct {
	t          *testing.T
	kube       *httptest.Server
	kubeStatus int // 0: serve normally; otherwise fail every Kubernetes request with it
	mu         sync.Mutex
	deleted    []string
	gcStarted  bool
}

func (f *fakeDO) json(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(v); err != nil {
		f.t.Error(err)
	}
}

var fakeTags = map[string][]map[string]any{
	"api": {
		{"repository": "api", "tag": "v5", "manifest_digest": "sha256:a5", "compressed_size_bytes": 300, "updated_at": "2026-01-05T00:00:00Z"},
		{"repository": "api", "tag": "v4", "manifest_digest": "sha256:a4", "compressed_size_bytes": 300, "updated_at": "2026-01-04T00:00:00Z"},
		{"repository": "api", "tag": "v3", "manifest_digest": "sha256:a3", "compressed_size_bytes": 300, "updated_at": "2026-01-03T00:00:00Z"},
		{"repository": "api", "tag": "v2", "manifest_digest": "sha256:a2", "compressed_size_bytes": 300, "updated_at": "2026-01-02T00:00:00Z"},
		{"repository": "api", "tag": "v1", "manifest_digest": "sha256:a1", "compressed_size_bytes": 300, "updated_at": "2026-01-01T00:00:00Z"},
	},
	"site": {
		{"repository": "site", "tag": "b", "manifest_digest": "sha256:s2", "compressed_size_bytes": 300, "updated_at": "2026-01-02T00:00:00Z"},
		{"repository": "site", "tag": "a", "manifest_digest": "sha256:s1", "compressed_size_bytes": 300, "updated_at": "2026-01-01T00:00:00Z"},
	},
}

func (f *fakeDO) serveAPI(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Path
	switch {
	case r.Method == http.MethodGet && p == "/v2/kubernetes/clusters":
		f.json(w, map[string]any{"kubernetes_clusters": []map[string]any{{"id": "c-1", "name": "prod"}}, "links": map[string]any{}})
	case r.Method == http.MethodGet && p == "/v2/kubernetes/clusters/c-1/credentials":
		ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: f.kube.Certificate().Raw})
		f.json(w, map[string]any{"server": f.kube.URL, "certificate_authority_data": ca, "token": "kube-token"})
	case r.Method == http.MethodGet && p == "/v2/apps":
		f.json(w, map[string]any{"apps": []map[string]any{{"id": "app-1", "spec": map[string]any{"name": "website"}}}, "links": map[string]any{}})
	case r.Method == http.MethodGet && p == "/v2/apps/app-1":
		f.json(w, map[string]any{"app": map[string]any{"id": "app-1", "spec": map[string]any{"name": "website",
			"services": []map[string]any{{"name": "web", "image": map[string]any{"registry_type": "DOCR", "repository": "site", "tag": "a"}}}}}})
	case r.Method == http.MethodGet && p == "/v2/apps/app-1/deployments":
		f.json(w, map[string]any{"deployments": []any{}})
	case r.Method == http.MethodGet && p == "/v2/registry/reg/repositoriesV2":
		f.json(w, map[string]any{"repositories": []map[string]any{{"name": "api", "tag_count": 5}, {"name": "site", "tag_count": 2}}, "links": map[string]any{}})
	case r.Method == http.MethodGet && strings.HasPrefix(p, "/v2/registry/reg/repositories/") && strings.HasSuffix(p, "/tags"):
		repo := strings.TrimSuffix(strings.TrimPrefix(p, "/v2/registry/reg/repositories/"), "/tags")
		f.json(w, map[string]any{"tags": fakeTags[repo], "links": map[string]any{}})
	case r.Method == http.MethodGet && p == "/v2/registry/subscription":
		f.json(w, map[string]any{"subscription": map[string]any{"tier": map[string]any{"included_storage_bytes": 1000}}})
	case r.Method == http.MethodDelete && strings.HasPrefix(p, "/v2/registry/reg/repositories/"):
		rest := strings.TrimPrefix(p, "/v2/registry/reg/repositories/")
		repo, tagName, _ := strings.Cut(rest, "/tags/")
		f.mu.Lock()
		f.deleted = append(f.deleted, repo+":"+tagName)
		f.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	case r.Method == http.MethodGet && p == "/v2/registry/reg/garbage-collection":
		w.WriteHeader(http.StatusNotFound)
		f.json(w, map[string]any{"id": "not_found", "message": "no active gc"})
	case r.Method == http.MethodPost && p == "/v2/registry/reg/garbage-collection":
		f.gcStarted = true
		f.json(w, map[string]any{"garbage_collection": map[string]any{"status": "requested"}})
	default:
		f.t.Errorf("unexpected API call %s %s", r.Method, r.URL)
		w.WriteHeader(http.StatusNotFound)
	}
}

func (f *fakeDO) serveKube(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer kube-token" {
		f.t.Errorf("kubernetes request without the cluster token: %s", r.URL)
	}
	if f.kubeStatus != 0 {
		w.WriteHeader(f.kubeStatus)
		fmt.Fprint(w, `{"kind":"Status","message":"forbidden"}`)
		return
	}
	items := []any{}
	switch r.URL.Path {
	case "/api/v1/pods":
		// v4 runs; v1 runs under a moved tag, so only its digest identifies it.
		items = append(items, map[string]any{
			"metadata": map[string]any{"name": "api-1", "namespace": "prod"},
			"spec":     map[string]any{"containers": []any{map[string]any{"image": "registry.digitalocean.com/reg/api:v4"}}},
			"status":   map[string]any{"phase": "Running"},
		}, map[string]any{
			"metadata": map[string]any{"name": "api-old", "namespace": "prod"},
			"spec":     map[string]any{"containers": []any{map[string]any{"image": "registry.digitalocean.com/reg/api:stable"}}},
			"status": map[string]any{"phase": "Running", "containerStatuses": []any{map[string]any{
				"image": "registry.digitalocean.com/reg/api:stable", "imageID": "registry.digitalocean.com/reg/api@sha256:a1"}}},
		})
		// Exercise pagination: the first page points at a second, empty one.
		if r.URL.Query().Get("continue") == "" {
			f.json(w, map[string]any{"metadata": map[string]any{"continue": "page2"}, "items": items})
			return
		}
		items = []any{}
	}
	f.json(w, map[string]any{"metadata": map[string]any{}, "items": items})
}

func newFake(t *testing.T) *fakeDO {
	f := &fakeDO{t: t}
	f.kube = httptest.NewTLSServer(http.HandlerFunc(f.serveKube))
	api := httptest.NewServer(http.HandlerFunc(f.serveAPI))
	t.Cleanup(func() { f.kube.Close(); api.Close() })
	old := newGodoClient
	newGodoClient = func(token string) *godo.Client {
		c := old(token)
		c.BaseURL, _ = url.Parse(api.URL + "/")
		return c
	}
	t.Cleanup(func() { newGodoClient = old })
	return f
}

func e2eConfig() *Config {
	c := NewConfig("reg")
	c.Cleanup.KeepLatest = 1
	c.Sources.Clusters = []ClusterSource{{Name: "prod"}}
	c.Sources.Apps = []AppSource{{Name: "website"}}
	return c
}

func TestRunCleanupDeletesOnlyUnusedImages(t *testing.T) {
	f := newFake(t)
	cfg := e2eConfig()
	var out bytes.Buffer
	report, err := RunCleanup(context.Background(), cfg, "tok", cfg.Settings(nil), &out)
	if err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	sort.Strings(f.deleted)
	// api: v5 newest, v4 running, v1 running by digest. site: b newest, a used by the app.
	want := []string{"api:v2", "api:v3"}
	if strings.Join(f.deleted, ",") != strings.Join(want, ",") {
		t.Errorf("deleted %v, want %v\n%s", f.deleted, want, out.String())
	}
	if !f.gcStarted || !report.GCStarted {
		t.Error("garbage collection was not started")
	}
	if report.Deleted != 2 || report.Tags != 7 {
		t.Errorf("report = %+v", report)
	}
}

func TestRunCleanupFailsClosedWhenAClusterCannotBeRead(t *testing.T) {
	f := newFake(t)
	f.kubeStatus = http.StatusForbidden
	cfg := e2eConfig()
	_, err := RunCleanup(context.Background(), cfg, "tok", cfg.Settings(nil), &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "nothing was deleted") {
		t.Fatalf("err = %v", err)
	}
	if len(f.deleted) > 0 || f.gcStarted {
		t.Errorf("deleted %v while a cluster could not be checked", f.deleted)
	}
}

func TestRunCleanupDryRunAndThreshold(t *testing.T) {
	f := newFake(t)
	cfg := e2eConfig()
	settings := cfg.Settings(nil)
	settings.DryRun = true
	var out bytes.Buffer
	report, err := RunCleanup(context.Background(), cfg, "tok", settings, &out)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.deleted) > 0 || report.ToDelete != 2 || !strings.Contains(out.String(), "would be deleted") {
		t.Errorf("dry run: deleted %v, report %+v\n%s", f.deleted, report, out.String())
	}

	// 2100 bytes used of 1000 included is 210%: a 250% threshold is not reached.
	settings = cfg.Settings(nil)
	settings.PercentageThreshold = 250
	if _, err := RunCleanup(context.Background(), cfg, "tok", settings, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if len(f.deleted) > 0 {
		t.Errorf("deleted below the threshold: %v", f.deleted)
	}
}

func TestRunCleanupRefusesWithoutSources(t *testing.T) {
	newFake(t)
	cfg := NewConfig("reg")
	if _, err := RunCleanup(context.Background(), cfg, "tok", cfg.Settings(nil), &bytes.Buffer{}); !errors.Is(err, ErrNoSources) {
		t.Fatalf("err = %v", err)
	}
}

// TestWaitForQuietPeriodWritesToRunWriter checks that the garbage-collection wait
// reports to the run's writer (the daemon's logger, the CLI's output) and not to
// the process's stdout. A cancelled context ends the wait before any API call.
func TestWaitForQuietPeriodWritesToRunWriter(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var out bytes.Buffer
	rm := RegistryManager{waitPeriod: time.Minute}
	if rm.WaitForQuietPeriod(ctx, &out) {
		t.Fatal("WaitForQuietPeriod returned true for a cancelled context")
	}
	if !strings.Contains(out.String(), "Waiting for quiet period") {
		t.Fatalf("expected the wait message on the run's writer, got %q", out.String())
	}
}
