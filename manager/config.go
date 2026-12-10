package manager

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/robfig/cron/v3"
	"gopkg.in/yaml.v3"
)

// DefaultConfigPath is used when no --config flag or DO_MANAGER_CONFIG variable is given.
const DefaultConfigPath = "do-manager.yaml"

// ConfigPathEnv names the environment variable that points at the config file.
const ConfigPathEnv = "DO_MANAGER_CONFIG"

// Config is the on-disk configuration: which registry to clean, how to clean it,
// where to look for images that are in use, and when to run.
//
// The DigitalOcean API token is never stored in this file. TokenEnv names the
// environment variable that holds it (DIGITALOCEAN_TOKEN by default).
type Config struct {
	Registry  string        `yaml:"registry"`
	TokenEnv  string        `yaml:"token_env,omitempty"`
	Cleanup   CleanupConfig `yaml:"cleanup"`
	Sources   Sources       `yaml:"sources"`
	Schedules []Schedule    `yaml:"schedules,omitempty"`
}

type CleanupConfig struct {
	// KeepLatest is how many of the newest tags to keep in every repository,
	// whether or not they are in use. In-use tags are always kept on top of these.
	KeepLatest int `yaml:"keep_latest"`
	// PercentageThreshold is the share of included registry storage that must be
	// used before tags are deleted. 0 means always clean.
	PercentageThreshold int `yaml:"percentage_threshold"`
	// WaitPeriod is how long no image may have been pushed before garbage
	// collection starts. 0 starts it straight away.
	WaitPeriod time.Duration `yaml:"wait_period"`
	// GarbageCollection starts registry garbage collection after tags are deleted.
	GarbageCollection *bool `yaml:"garbage_collection,omitempty"`
	// KeepRollbackHistory also protects images of scaled-down Kubernetes
	// ReplicaSets, so `kubectl rollout undo` keeps working.
	KeepRollbackHistory bool `yaml:"keep_rollback_history"`
	// AppDeploymentHistory is how many recent App Platform deployments per app
	// have their images protected, so a rollback has an image to go back to.
	AppDeploymentHistory int `yaml:"app_deployment_history"`
	// AllowWithoutSources lets a run delete tags when no cluster, app or pinned
	// image is configured. Off by default, so a missing config can't wipe images.
	AllowWithoutSources bool `yaml:"allow_without_sources,omitempty"`
	// Repositories limits every cleanup to these repositories. Empty cleans all of them.
	Repositories []string `yaml:"repositories,omitempty"`
}

// Sources are the places checked for images that are in use.
type Sources struct {
	Clusters []ClusterSource `yaml:"clusters,omitempty"`
	Apps     []AppSource     `yaml:"apps,omitempty"`
	Pinned   []PinnedImage   `yaml:"pinned,omitempty"`
}

// ClusterSource is a DigitalOcean Kubernetes cluster, by name or ID.
type ClusterSource struct {
	Name string `yaml:"name"`
	// Namespaces limits the check to these namespaces. Empty checks all of them.
	Namespaces []string `yaml:"namespaces,omitempty"`
}

// AppSource is a DigitalOcean App Platform app, by name or ID.
type AppSource struct {
	Name string `yaml:"name"`
}

// PinnedImage is an image used somewhere this tool can't inspect
// (a Droplet, another cloud), kept by hand.
type PinnedImage struct {
	Repository string `yaml:"repository"`
	Tag        string `yaml:"tag,omitempty"`
	Digest     string `yaml:"digest,omitempty"`
	Note       string `yaml:"note,omitempty"`
}

func (p PinnedImage) String() string {
	switch {
	case p.Digest != "":
		return p.Repository + "@" + p.Digest
	case p.Tag != "":
		return p.Repository + ":" + p.Tag
	}
	return p.Repository
}

// Schedule runs a cleanup on a cron expression. Fields left empty use the
// values under `cleanup`.
type Schedule struct {
	Name                string `yaml:"name"`
	Cron                string `yaml:"cron"`
	KeepLatest          *int   `yaml:"keep_latest,omitempty"`
	PercentageThreshold *int   `yaml:"percentage_threshold,omitempty"`
	GarbageCollection   *bool  `yaml:"garbage_collection,omitempty"`
	DryRun              bool   `yaml:"dry_run,omitempty"`
	// Repositories limits this schedule to these repositories, instead of cleanup.repositories.
	Repositories []string `yaml:"repositories,omitempty"`
}

// RunSettings are the resolved settings for one cleanup run.
type RunSettings struct {
	KeepLatest           int
	PercentageThreshold  int
	WaitPeriod           time.Duration
	GarbageCollection    bool
	KeepRollbackHistory  bool
	AppDeploymentHistory int
	AllowWithoutSources  bool
	DryRun               bool
	// Scheduled marks a run that uses a schedule's settings.
	Scheduled bool
	// DeferGarbageCollection leaves garbage collection to a configured schedule.
	DeferGarbageCollection bool
	// Repositories are the only repositories the run may delete tags from. Empty means all of them.
	Repositories []string
}

// NewConfig returns a config for registry with the default cleanup settings.
func NewConfig(registry string) *Config {
	c := &Config{Registry: registry}
	c.applyDefaults()
	return c
}

func (c *Config) applyDefaults() {
	if c.TokenEnv == "" {
		c.TokenEnv = "DIGITALOCEAN_TOKEN"
	}
	if c.Cleanup.KeepLatest == 0 {
		c.Cleanup.KeepLatest = 3
	}
	if c.Cleanup.GarbageCollection == nil {
		t := true
		c.Cleanup.GarbageCollection = &t
	}
	if c.Cleanup.AppDeploymentHistory == 0 {
		c.Cleanup.AppDeploymentHistory = 3
	}
}

// ResolveConfigPath picks the config path: the flag, then DO_MANAGER_CONFIG, then the default.
func ResolveConfigPath(flagValue string) string {
	if flagValue != "" {
		return flagValue
	}
	if p := os.Getenv(ConfigPathEnv); p != "" {
		return p
	}
	return DefaultConfigPath
}

// LoadConfig reads and validates the config at path.
func LoadConfig(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	c := &Config{}
	if err := yaml.Unmarshal(data, c); err != nil {
		return nil, fmt.Errorf("reading %s: %w", path, err)
	}
	c.applyDefaults()
	if err := c.Validate(); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return c, nil
}

// Save validates the config and writes it to path atomically.
func (c *Config) Save(path string) error {
	if err := c.Validate(); err != nil {
		return err
	}
	data, err := yaml.Marshal(c)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".do-manager-*.yaml")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// Validate checks the config for mistakes that would make a run unsafe or fail.
func (c *Config) Validate() error {
	var errs []error
	if c.Registry == "" {
		errs = append(errs, errors.New("registry is required"))
	}
	if c.Cleanup.KeepLatest < 0 {
		errs = append(errs, errors.New("cleanup.keep_latest cannot be negative"))
	}
	if c.Cleanup.PercentageThreshold < 0 || c.Cleanup.PercentageThreshold > 100 {
		errs = append(errs, errors.New("cleanup.percentage_threshold must be between 0 and 100"))
	}
	if c.Cleanup.WaitPeriod < 0 {
		errs = append(errs, errors.New("cleanup.wait_period cannot be negative"))
	}
	for _, r := range c.Cleanup.Repositories {
		if strings.TrimSpace(r) == "" {
			errs = append(errs, errors.New("cleanup.repositories: a repository name is empty"))
		}
	}
	seen := map[string]bool{}
	for _, cl := range c.Sources.Clusters {
		if cl.Name == "" {
			errs = append(errs, errors.New("every cluster needs a name"))
		}
	}
	for _, a := range c.Sources.Apps {
		if a.Name == "" {
			errs = append(errs, errors.New("every app needs a name"))
		}
	}
	for _, p := range c.Sources.Pinned {
		if p.Repository == "" {
			errs = append(errs, errors.New("every pinned image needs a repository"))
		}
		if p.Tag != "" && p.Digest != "" {
			errs = append(errs, fmt.Errorf("pinned image %s: give a tag or a digest, not both", p.Repository))
		}
	}
	for _, s := range c.Schedules {
		if s.Name == "" {
			errs = append(errs, errors.New("every schedule needs a name"))
		}
		if seen[s.Name] {
			errs = append(errs, fmt.Errorf("schedule %q is defined twice", s.Name))
		}
		seen[s.Name] = true
		if err := ValidateCron(s.Cron); err != nil {
			errs = append(errs, fmt.Errorf("schedule %q: %w", s.Name, err))
		}
		if s.KeepLatest != nil && *s.KeepLatest < 0 {
			errs = append(errs, fmt.Errorf("schedule %q: keep_latest cannot be negative", s.Name))
		}
		if s.PercentageThreshold != nil && (*s.PercentageThreshold < 0 || *s.PercentageThreshold > 100) {
			errs = append(errs, fmt.Errorf("schedule %q: percentage_threshold must be between 0 and 100", s.Name))
		}
		for _, r := range s.Repositories {
			if strings.TrimSpace(r) == "" {
				errs = append(errs, fmt.Errorf("schedule %q: a repository name is empty", s.Name))
			}
		}
	}
	return errors.Join(errs...)
}

// ValidateCron accepts standard 5-field cron expressions, descriptors such as
// @daily or @every 6h, and an optional CRON_TZ=Area/City prefix.
func ValidateCron(expr string) error {
	if strings.TrimSpace(expr) == "" {
		return errors.New("cron expression is empty")
	}
	if _, err := cron.ParseStandard(expr); err != nil {
		return fmt.Errorf("invalid cron expression %q: %w", expr, err)
	}
	return nil
}

// HasSources reports whether any place to look for in-use images is configured.
func (c *Config) HasSources() bool {
	return len(c.Sources.Clusters)+len(c.Sources.Apps)+len(c.Sources.Pinned) > 0
}

// FindSchedule returns the schedule called name.
func (c *Config) FindSchedule(name string) (*Schedule, bool) {
	for i := range c.Schedules {
		if c.Schedules[i].Name == name {
			return &c.Schedules[i], true
		}
	}
	return nil, false
}

// Settings resolves the run settings, applying the overrides of schedule s if given.
func (c *Config) Settings(s *Schedule) RunSettings {
	r := RunSettings{
		KeepLatest:           c.Cleanup.KeepLatest,
		PercentageThreshold:  c.Cleanup.PercentageThreshold,
		WaitPeriod:           c.Cleanup.WaitPeriod,
		GarbageCollection:    c.Cleanup.GarbageCollection == nil || *c.Cleanup.GarbageCollection,
		KeepRollbackHistory:  c.Cleanup.KeepRollbackHistory,
		AppDeploymentHistory: c.Cleanup.AppDeploymentHistory,
		AllowWithoutSources:  c.Cleanup.AllowWithoutSources,
		Repositories:         c.Cleanup.Repositories,
	}
	if s == nil {
		r.DeferGarbageCollection = c.scheduleCollectsGarbage()
	} else {
		r.Scheduled = true
		if s.KeepLatest != nil {
			r.KeepLatest = *s.KeepLatest
		}
		if s.PercentageThreshold != nil {
			r.PercentageThreshold = *s.PercentageThreshold
		}
		if s.GarbageCollection != nil {
			r.GarbageCollection = *s.GarbageCollection
		}
		r.DryRun = s.DryRun
		if len(s.Repositories) > 0 {
			r.Repositories = s.Repositories
		}
	}
	return r
}

// scheduleCollectsGarbage reports whether any schedule starts garbage collection.
func (c *Config) scheduleCollectsGarbage() bool {
	for i := range c.Schedules {
		if st := c.Settings(&c.Schedules[i]); st.GarbageCollection && !st.DryRun {
			return true
		}
	}
	return false
}

// Token reads the API token from the environment variable the config names.
func (c *Config) Token() (string, error) {
	name := c.TokenEnv
	if name == "" {
		name = "DIGITALOCEAN_TOKEN"
	}
	t := os.Getenv(name)
	if t == "" {
		return "", fmt.Errorf("the DigitalOcean API token is not set: export %s", name)
	}
	return t, nil
}
