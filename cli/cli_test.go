package cli

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"do-manager/manager"
)

func runCLI(t *testing.T, args ...string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	err := run(args, &out)
	return out.String(), err
}

func TestParsePin(t *testing.T) {
	cases := map[string]manager.PinnedImage{
		"api":            {Repository: "api"},
		"api:v1":         {Repository: "api", Tag: "v1"},
		"team/api:v1":    {Repository: "team/api", Tag: "v1"},
		"api@sha256:abc": {Repository: "api", Digest: "sha256:abc"},
		"registry.digitalocean.com/reg/team/api:v2": {Repository: "team/api", Tag: "v2"},
	}
	for in, want := range cases {
		got, err := parsePin("reg", in)
		if err != nil || got != want {
			t.Errorf("parsePin(%q) = %+v, %v; want %+v", in, got, err, want)
		}
	}
	if _, err := parsePin("reg", "registry.digitalocean.com/other/api:v1"); err == nil {
		t.Error("an image from another registry was accepted")
	}
}

func TestSetUpCommands(t *testing.T) {
	t.Setenv("DIGITALOCEAN_TOKEN", "")
	cfgPath := filepath.Join(t.TempDir(), "do-manager.yaml")
	c := "--config=" + cfgPath

	steps := [][]string{
		{"init", "--registry", "reg", "--keep", "4", c},
		{"cluster", "add", "prod", "--namespace", "web", "--namespace", "jobs", c},
		{"app", "add", "website", c},
		{"pin", "add", "legacy", "--note", "droplet", c},
		{"pin", "add", "api:v1", c},
		{"schedule", "add", "nightly", "--cron", "0 3 * * *", "--keep", "5", c},
		{"schedule", "add", "hourly-report", "--cron", "@hourly", "--dry-run", c},
	}
	for _, s := range steps {
		if out, err := runCLI(t, s...); err != nil {
			t.Fatalf("%v: %v\n%s", s, err, out)
		}
	}
	cfg, err := manager.LoadConfig(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Cleanup.KeepLatest != 4 || len(cfg.Sources.Clusters) != 1 || len(cfg.Sources.Clusters[0].Namespaces) != 2 ||
		len(cfg.Sources.Apps) != 1 || len(cfg.Sources.Pinned) != 2 || len(cfg.Schedules) != 2 {
		t.Fatalf("config = %+v", cfg)
	}
	if s, _ := cfg.FindSchedule("nightly"); *s.KeepLatest != 5 || s.PercentageThreshold != nil || s.GarbageCollection != nil {
		t.Errorf("only flags that were given should override: %+v", s)
	}

	out, _ := runCLI(t, "schedule", "list", c)
	if !strings.Contains(out, "nightly") || !strings.Contains(out, "keep 5") || !strings.Contains(out, "dry-run true") {
		t.Errorf("schedule list:\n%s", out)
	}
	out, _ = runCLI(t, "pin", "list", c)
	if !strings.Contains(out, "legacy (every tag)  # droplet") {
		t.Errorf("pin list:\n%s", out)
	}

	if _, err := runCLI(t, "schedule", "add", "bad", "--cron", "every day", c); err == nil {
		t.Error("an invalid cron expression was accepted")
	}
	if _, err := runCLI(t, "init", "--registry", "reg", c); err == nil {
		t.Error("init overwrote an existing config")
	}

	for _, s := range [][]string{
		{"cluster", "remove", "prod", c}, {"app", "remove", "website", c},
		{"pin", "remove", "api:v1", c}, {"schedule", "remove", "nightly", c},
	} {
		if out, err := runCLI(t, s...); err != nil {
			t.Fatalf("%v: %v\n%s", s, err, out)
		}
	}
	if _, err := runCLI(t, "cluster", "remove", "prod", c); err == nil {
		t.Error("removing a missing cluster should fail")
	}
	cfg, _ = manager.LoadConfig(cfgPath)
	if len(cfg.Sources.Clusters) != 0 || len(cfg.Sources.Apps) != 0 || len(cfg.Sources.Pinned) != 1 || len(cfg.Schedules) != 1 {
		t.Errorf("after removals: %+v", cfg)
	}
}

func TestRunNeedsToken(t *testing.T) {
	t.Setenv("DIGITALOCEAN_TOKEN", "")
	cfgPath := filepath.Join(t.TempDir(), "c.yaml")
	runCLI(t, "init", "--registry", "reg", "--config", cfgPath)
	if _, err := runCLI(t, "run", "--config", cfgPath); err == nil || !strings.Contains(err.Error(), "DIGITALOCEAN_TOKEN") {
		t.Errorf("err = %v", err)
	}
}

func TestRepoFlag(t *testing.T) {
	t.Setenv("DIGITALOCEAN_TOKEN", "")
	cfgPath := filepath.Join(t.TempDir(), "c.yaml")
	c := "--config=" + cfgPath
	runCLI(t, "init", "--registry", "reg", c)

	out, err := runCLI(t, "schedule", "add", "api-only", "--cron", "@daily", "--repo", "api",
		"--repo", "registry.digitalocean.com/reg/team/web", "--repo", "api", c)
	if err != nil || !strings.Contains(out, "only api, team/web") {
		t.Fatalf("%v\n%s", err, out)
	}
	cfg, _ := manager.LoadConfig(cfgPath)
	if s, _ := cfg.FindSchedule("api-only"); strings.Join(s.Repositories, ",") != "api,team/web" {
		t.Errorf("repositories = %v", s.Repositories)
	}
	if out, _ := runCLI(t, "schedule", "list", c); !strings.Contains(out, "only api, team/web, keep 3") {
		t.Errorf("schedule list:\n%s", out)
	}

	// Each of these could otherwise clean more than was meant.
	for args, want := range map[string]string{
		"--repo=":       "name is empty",
		"--repo=api:v1": "without a tag",
		"--repo=api,":   "name is empty",
		"--repo=registry.digitalocean.com/other/api": "not in registry",
		"api": "use --repo api",
	} {
		if _, err := runCLI(t, "run", args, c); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("run %s: err = %v, want %q", args, err, want)
		}
	}
	if _, err := runCLI(t, "run", "--repo", "api", c); err == nil || !strings.Contains(err.Error(), "DIGITALOCEAN_TOKEN") {
		t.Errorf("a valid --repo should get as far as the token check, got %v", err)
	}

	p2 := filepath.Join(t.TempDir(), "c2.yaml")
	c2 := "--config=" + p2
	runCLI(t, "init", "--registry", "reg", "--repo", "api", c2)
	cfg, err = manager.LoadConfig(p2)
	if err != nil || strings.Join(cfg.Cleanup.Repositories, ",") != "api" {
		t.Errorf("init --repo: %+v, %v", cfg, err)
	}
	if out, _ := runCLI(t, "schedule", "add", "s", "--cron", "@daily", c2); !strings.Contains(out, "cleaning only api") {
		t.Errorf("a schedule should inherit cleanup.repositories:\n%s", out)
	}
}

func TestLegacyRepoFlag(t *testing.T) {
	for _, extra := range [][]string{{"-repo="}, {"-repo=api:v1"}, {"-cleanup", "false", "-repo", "api"}} {
		// Must fail before any API call: each could otherwise clean more than was meant.
		if _, err := runCLI(t, append([]string{"-token=t", "-registry=reg"}, extra...)...); err == nil {
			t.Errorf("%v was accepted", extra)
		}
	}
	got, err := ParseRepos("reg", []string{"api, team/web", "api"})
	if err != nil || strings.Join(got, "|") != "api|team/web" {
		t.Errorf("ParseRepos = %v, %v", got, err)
	}
}
