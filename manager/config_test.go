package manager

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestConfigRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.yaml")
	c := NewConfig("reg")
	c.Cleanup.WaitPeriod = 10 * time.Minute
	c.Sources.Clusters = []ClusterSource{{Name: "prod", Namespaces: []string{"web"}}}
	c.Sources.Apps = []AppSource{{Name: "site"}}
	c.Sources.Pinned = []PinnedImage{{Repository: "legacy", Note: "droplet"}}
	keep := 5
	c.Schedules = []Schedule{{Name: "nightly", Cron: "CRON_TZ=Europe/London 0 3 * * *", KeepLatest: &keep, Repositories: []string{"api"}}}
	if err := c.Save(path); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	if !strings.Contains(string(data), "wait_period: 10m0s") {
		t.Errorf("durations should be written readably:\n%s", data)
	}
	got, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if got.Cleanup.WaitPeriod != 10*time.Minute || got.Sources.Clusters[0].Namespaces[0] != "web" || *got.Schedules[0].KeepLatest != 5 {
		t.Errorf("round trip lost data: %+v", got)
	}
	s, _ := got.FindSchedule("nightly")
	st := got.Settings(s)
	if st.KeepLatest != 5 || st.PercentageThreshold != 0 || !st.GarbageCollection || len(st.Repositories) != 1 || st.Repositories[0] != "api" {
		t.Errorf("settings = %+v", st)
	}
}

func TestLoadConfigDefaultsAndDurations(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.yaml")
	os.WriteFile(path, []byte("registry: reg\ncleanup:\n  wait_period: 90s\n"), 0o600)
	c, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if c.Cleanup.WaitPeriod != 90*time.Second || c.Cleanup.KeepLatest != 3 || c.TokenEnv != "DIGITALOCEAN_TOKEN" || !*c.Cleanup.GarbageCollection {
		t.Errorf("defaults not applied: %+v", c)
	}
}

func TestCleanupRepositories(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.yaml")
	os.WriteFile(path, []byte("registry: reg\ncleanup:\n  repositories: [api]\nschedules:\n"+
		"  - {name: inherits, cron: '@daily'}\n  - {name: own, cron: '@daily', repositories: [site, web]}\n"), 0o600)
	c, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	inherits, _ := c.FindSchedule("inherits")
	own, _ := c.FindSchedule("own")
	for _, tc := range []struct {
		schedule *Schedule
		want     string
	}{{nil, "api"}, {inherits, "api"}, {own, "site,web"}} {
		if got := strings.Join(c.Settings(tc.schedule).Repositories, ","); got != tc.want {
			t.Errorf("schedule %+v: repositories = %s, want %s", tc.schedule, got, tc.want)
		}
	}
	c.Cleanup.Repositories = []string{" "}
	if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "cleanup.repositories") {
		t.Errorf("a blank repository was accepted: %v", err)
	}
}

func TestValidate(t *testing.T) {
	c := NewConfig("reg")
	c.Schedules = []Schedule{{Name: "a", Cron: "not cron"}, {Name: "a", Cron: "@daily", Repositories: []string{""}}}
	c.Sources.Pinned = []PinnedImage{{Repository: "x", Tag: "1", Digest: "sha256:1"}}
	err := c.Validate()
	if err == nil {
		t.Fatal("expected errors")
	}
	for _, want := range []string{"invalid cron", "defined twice", "not both", "repository name is empty"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}
	for _, ok := range []string{"0 3 * * *", "@daily", "@every 6h", "CRON_TZ=UTC 30 2 * * 1-5"} {
		if err := ValidateCron(ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
}
