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
	"path/filepath"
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
	pushAt     int // the repository listing from which a new push shows; 0: never
	listings   int
	failList   int  // the repository listing that fails; 0: none
	untagged   bool // the api repository has an untagged manifest
	lastGC     time.Time
	gcStatuses []int // answers to successive garbage-collection checks; then 404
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
		f.listings++
		if f.listings == f.failList {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		pushed := "2026-01-05T00:00:00Z"
		if f.pushAt > 0 && f.listings >= f.pushAt {
			pushed = "2026-01-06T00:00:00Z"
		}
		f.json(w, map[string]any{"repositories": []map[string]any{{"name": "api", "tag_count": 5, "latest_manifest": map[string]any{"updated_at": pushed}}, {"name": "site", "tag_count": 2}}, "links": map[string]any{}})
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
	case r.Method == http.MethodGet && strings.HasSuffix(p, "/digests"):
		m := map[string]any{"digest": "sha256:a5", "tags": []string{"v5"}}
		if f.untagged && strings.Contains(p, "/api/") {
			m["tags"] = []string{}
		}
		f.json(w, map[string]any{"manifests": []map[string]any{m}, "links": map[string]any{}})
	case r.Method == http.MethodGet && p == "/v2/registry/reg/garbage-collections":
		list := []map[string]any{}
		if !f.lastGC.IsZero() {
			list = append(list, map[string]any{"status": "succeeded", "created_at": f.lastGC})
		}
		f.json(w, map[string]any{"garbage_collections": list})
	case r.Method == http.MethodGet && p == "/v2/registry/reg/garbage-collection":
		status := http.StatusNotFound
		if len(f.gcStatuses) > 0 {
			status, f.gcStatuses = f.gcStatuses[0], f.gcStatuses[1:]
		}
		w.WriteHeader(status)
		if status == http.StatusOK {
			f.json(w, map[string]any{"garbage_collection": map[string]any{"status": "scanning manifests"}})
			return
		}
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

func TestRunCleanupOnlyNamedRepositories(t *testing.T) {
	for _, c := range []struct {
		repos []string
		want  string
	}{
		{[]string{"api"}, "api:v2,api:v3"},
		{[]string{"site"}, "site:b"},
		{[]string{"api", "site"}, "api:v2,api:v3,site:b"},
	} {
		f := newFake(t)
		cfg := e2eConfig()
		// Only site:a is used by the app, so with keep_latest 0 site:b is deletable as well
		// and a run that ignored the filter would show up here.
		settings := cfg.Settings(&Schedule{Name: "s", Repositories: c.repos})
		settings.KeepLatest = 0
		cfg.Sources.Pinned = []PinnedImage{{Repository: "api", Tag: "v5"}}
		var out bytes.Buffer
		report, err := RunCleanup(context.Background(), cfg, "tok", settings, &out)
		if err != nil {
			t.Fatal(err)
		}
		sort.Strings(f.deleted)
		if got := strings.Join(f.deleted, ","); got != c.want {
			t.Errorf("%v: deleted %s, want %s\n%s", c.repos, got, c.want, out.String())
		}
		// Usage is still the whole registry's: 2100 of 1000 bytes.
		if report.UsagePercent != 210 || !f.gcStarted {
			t.Errorf("%v: report = %+v, gc %t", c.repos, report, f.gcStarted)
		}
	}
}

// The legacy entry point must honour cleanup.repositories too, or it would clean
// repositories the config file leaves out.
func TestRunContainerManagerHonoursConfiguredRepositories(t *testing.T) {
	f := newFake(t)
	cfg := e2eConfig()
	cfg.Cleanup.Repositories = []string{"site"}
	path := filepath.Join(t.TempDir(), "c.yaml")
	if err := cfg.Save(path); err != nil {
		t.Fatal(err)
	}
	t.Setenv(ConfigPathEnv, path)
	RunContainerManager(context.Background(), "tok", "reg", 0, 0, 0, false, nil)
	if got := strings.Join(f.deleted, ","); got != "site:b" {
		t.Errorf("deleted %q, want only site:b", got)
	}

	// Repositories passed in replace the configured ones.
	f.deleted = nil
	RunContainerManager(context.Background(), "tok", "reg", 1, 0, 0, false, []string{"api"})
	sort.Strings(f.deleted)
	if got := strings.Join(f.deleted, ","); got != "api:v2,api:v3" {
		t.Errorf("deleted %q, want only api tags", got)
	}
}

func TestRunContainerManagerHonoursGarbageCollectionOff(t *testing.T) {
	f := newFake(t)
	cfg := e2eConfig()
	off := false
	cfg.Cleanup.GarbageCollection = &off
	path := filepath.Join(t.TempDir(), "c.yaml")
	if err := cfg.Save(path); err != nil {
		t.Fatal(err)
	}
	t.Setenv(ConfigPathEnv, path)
	RunContainerManager(context.Background(), "tok", "reg", 1, 0, 0, true, nil)
	if len(f.deleted) != 2 || f.gcStarted {
		t.Errorf("deleted %v, gc started %t; want deletes only", f.deleted, f.gcStarted)
	}
}

// With garbage collection already running, or its state unreadable, a run deletes only.
func TestRunCleanupDeletesOnlyWhenGarbageCollectionMayBeActive(t *testing.T) {
	for name, statuses := range map[string][]int{
		"active, finishing during the deletes": {200},
		"becomes active during the deletes":    {404, 200},
		"becomes active during the wait":       {404, 404, 200},
		"state unreadable":                     {404, 403},
	} {
		f := newFake(t)
		f.gcStatuses = statuses
		cfg := e2eConfig()
		report, err := RunCleanup(context.Background(), cfg, "tok", cfg.Settings(nil), &bytes.Buffer{})
		if err != nil || len(f.deleted) != 2 || f.gcStarted || report.GCStarted {
			t.Errorf("%s: err %v, deleted %v, gc started %t", name, err, f.deleted, f.gcStarted)
		}
	}
}

func TestRunCleanupUnknownRepositoryDeletesNothing(t *testing.T) {
	f := newFake(t)
	cfg := e2eConfig()
	settings := cfg.Settings(nil)
	settings.Repositories = []string{"api", "apii"}
	_, err := RunCleanup(context.Background(), cfg, "tok", settings, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), `"apii"`) || strings.Contains(err.Error(), `"api"`) {
		t.Errorf("err = %v", err)
	}
	if len(f.deleted) > 0 {
		t.Errorf("deleted %v", f.deleted)
	}
}

func TestRunCleanupNamedRepositoryStillFailsClosed(t *testing.T) {
	f := newFake(t)
	f.kubeStatus = http.StatusForbidden
	cfg := e2eConfig()
	settings := cfg.Settings(nil)
	settings.Repositories = []string{"site"}
	if _, err := RunCleanup(context.Background(), cfg, "tok", settings, &bytes.Buffer{}); err == nil || len(f.deleted) > 0 {
		t.Errorf("err = %v, deleted %v", err, f.deleted)
	}
}

func TestRunCleanupRefusesWithoutSources(t *testing.T) {
	newFake(t)
	cfg := NewConfig("reg")
	if _, err := RunCleanup(context.Background(), cfg, "tok", cfg.Settings(nil), &bytes.Buffer{}); !errors.Is(err, ErrNoSources) {
		t.Fatalf("err = %v", err)
	}
}

// Listing 1 is the cleanup's own, 2 the start of the wait, 3 onwards the checks.
func TestQuietPeriodStopsOnNewPush(t *testing.T) {
	for name, tc := range map[string]struct {
		pushAt, failList int
		want             bool
	}{
		"no push":                         {0, 0, true},
		"push before the wait":            {2, 0, true},
		"push during the wait":            {3, 0, false},
		"push at the end of the wait":     {4, 0, false},
		"a failed check then a push":      {4, 3, false},
		"a failed first check, no push":   {0, 2, true},
		"a failed last check, then clear": {0, 4, true},
	} {
		f := newFake(t)
		f.pushAt, f.failList = tc.pushAt, tc.failList
		cfg := e2eConfig()
		cfg.Cleanup.WaitPeriod = 60 * time.Millisecond
		var out bytes.Buffer
		report, err := RunCleanup(context.Background(), cfg, "tok", cfg.Settings(nil), &out)
		if err != nil || report.Deleted != 2 || f.gcStarted != tc.want {
			t.Errorf("%s: err %v, report %+v, gc started %t, want %t\n%s", name, err, report, f.gcStarted, tc.want, out.String())
		}
	}
}

func TestGarbageCollectionIsLeftToASchedule(t *testing.T) {
	off := false
	for name, tc := range map[string]struct {
		schedule Schedule
		want     bool
	}{
		"schedule that collects":            {Schedule{Name: "s", Cron: "@daily"}, false},
		"schedule with collection off":      {Schedule{Name: "s", Cron: "@daily", GarbageCollection: &off}, true},
		"schedule that only does a dry run": {Schedule{Name: "s", Cron: "@daily", DryRun: true}, true},
	} {
		cfg := e2eConfig()
		cfg.Schedules = []Schedule{tc.schedule}
		path := filepath.Join(t.TempDir(), "c.yaml")
		if err := cfg.Save(path); err != nil {
			t.Fatal(err)
		}
		t.Setenv(ConfigPathEnv, path)

		f := newFake(t)
		if _, err := RunCleanup(context.Background(), cfg, "tok", cfg.Settings(nil), &bytes.Buffer{}); err != nil {
			t.Fatal(err)
		}
		if len(f.deleted) != 2 || f.gcStarted != tc.want {
			t.Errorf("%s: deleted %v, gc started %t, want %t", name, f.deleted, f.gcStarted, tc.want)
		}

		f = newFake(t)
		RunContainerManager(context.Background(), "tok", "reg", 1, 0, 0, true, nil)
		if len(f.deleted) != 2 || f.gcStarted != tc.want {
			t.Errorf("%s, legacy: deleted %v, gc started %t, want %t", name, f.deleted, f.gcStarted, tc.want)
		}
	}

	// The scheduled run itself does collect.
	f := newFake(t)
	cfg := e2eConfig()
	if _, err := RunCleanup(context.Background(), cfg, "tok", cfg.Settings(&Schedule{Name: "s"}), &bytes.Buffer{}); err != nil || !f.gcStarted {
		t.Errorf("a scheduled run did not collect: %v", err)
	}
}

// A scheduled run that deletes nothing still collects what earlier runs left to it.
func TestScheduledRunCollectsLeftovers(t *testing.T) {
	for name, tc := range map[string]struct {
		scheduled, untagged, belowThreshold, dryRun bool
		lastGC                                      time.Duration
		want                                        bool
	}{
		"leftovers":                   {scheduled: true, untagged: true, want: true},
		"leftovers, below threshold":  {scheduled: true, untagged: true, belowThreshold: true, want: true},
		"leftovers, old collection":   {scheduled: true, untagged: true, lastGC: 24 * time.Hour, want: true},
		"leftovers, recent one":       {scheduled: true, untagged: true, lastGC: time.Hour},
		"no leftovers":                {scheduled: true},
		"leftovers, not scheduled":    {untagged: true},
		"leftovers, dry run":          {scheduled: true, untagged: true, dryRun: true},
		"leftovers, below, a dry run": {scheduled: true, untagged: true, belowThreshold: true, dryRun: true},
	} {
		f := newFake(t)
		f.untagged = tc.untagged
		if tc.lastGC > 0 {
			f.lastGC = time.Now().Add(-tc.lastGC)
		}
		cfg := e2eConfig()
		var s *Schedule
		if tc.scheduled {
			s = &Schedule{Name: "s", DryRun: tc.dryRun}
		}
		settings := cfg.Settings(s)
		settings.KeepLatest = 100 // nothing to delete
		if tc.belowThreshold {
			settings.PercentageThreshold = 250
		}
		_, err := RunCleanup(context.Background(), cfg, "tok", settings, &bytes.Buffer{})
		if err != nil || len(f.deleted) > 0 || f.gcStarted != tc.want {
			t.Errorf("%s: err %v, deleted %v, gc started %t, want %t", name, err, f.deleted, f.gcStarted, tc.want)
		}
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
