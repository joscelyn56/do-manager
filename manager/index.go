package manager

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"os"
	"sort"
	"strings"
	"text/tabwriter"
	"time"
)

// Decision is what a cleanup does with one tag.
type Decision struct {
	Tag    RepositoryTag
	Delete bool
	Reason string
}

// PlanCleanup decides, per repository, which tags to delete. A tag is kept when it
// is one of the keepLatest newest tags of its repository, or when it is in use by
// name or by manifest digest. Everything else is deleted.
func PlanCleanup(tags []RepositoryTag, inUse *InUseSet, keepLatest int) []Decision {
	byRepo := map[string][]RepositoryTag{}
	for _, t := range tags {
		byRepo[t.Repository] = append(byRepo[t.Repository], t)
	}
	repos := make([]string, 0, len(byRepo))
	for r := range byRepo {
		repos = append(repos, r)
	}
	sort.Strings(repos)

	var out []Decision
	for _, repo := range repos {
		list := byRepo[repo]
		sort.SliceStable(list, func(i, j int) bool {
			if !list[i].UpdatedAt.Equal(list[j].UpdatedAt) {
				return list[i].UpdatedAt.After(list[j].UpdatedAt)
			}
			return list[i].Tag < list[j].Tag
		})
		for i, t := range list {
			used, where := inUse.Lookup(t)
			switch {
			case used:
				out = append(out, Decision{t, false, "in use: " + strings.Join(where, "; ")})
			case i < keepLatest:
				out = append(out, Decision{t, false, fmt.Sprintf("one of the %d newest", keepLatest)})
			default:
				out = append(out, Decision{t, true, "not in use"})
			}
		}
	}
	return out
}

// CollectInUse gathers the images in use from every configured source. It fails
// if any source can't be read, so a partial view never leads to deleting an image.
func (registryManager RegistryManager) CollectInUse(ctx context.Context, cfg *Config, settings RunSettings, out io.Writer) (*InUseSet, error) {
	set := NewInUseSet(cfg.Registry)
	for _, p := range cfg.Sources.Pinned {
		where := "pinned"
		if p.Note != "" {
			where = "pinned (" + p.Note + ")"
		}
		switch {
		case p.Digest != "":
			set.AddDigest(p.Repository, p.Digest, where)
		case p.Tag != "":
			set.AddTag(p.Repository, p.Tag, where)
		default:
			set.AddRepository(p.Repository, where)
		}
	}
	for _, c := range cfg.Sources.Clusters {
		before := set.Len()
		if err := registryManager.CollectClusterImages(ctx, set, c, settings.KeepRollbackHistory); err != nil {
			return nil, fmt.Errorf("checking cluster %s: %w", c.Name, err)
		}
		fmt.Fprintf(out, "Checked cluster %s: %d image references from this registry\n", c.Name, set.Len()-before)
	}
	for _, a := range cfg.Sources.Apps {
		before := set.Len()
		if err := registryManager.CollectAppImages(ctx, set, a, settings.AppDeploymentHistory); err != nil {
			return nil, fmt.Errorf("checking app %s: %w", a.Name, err)
		}
		fmt.Fprintf(out, "Checked app %s: %d image references from this registry\n", a.Name, set.Len()-before)
	}
	return set, nil
}

// Report summarises a cleanup run.
type Report struct {
	Tags         int
	ToDelete     int
	Deleted      int
	Failed       int
	UsagePercent float64
	GCStarted    bool
}

// ErrNoSources is returned when a run would delete tags without anything to check them against.
var ErrNoSources = errors.New("no clusters, apps or pinned images are configured, so there is no way to tell which images are in use; " +
	"add one with `cluster add`, `app add` or `pin add`, or set cleanup.allow_without_sources: true")

// RunCleanup deletes the tags of cfg.Registry that are not in use and not among
// the newest, then starts garbage collection if anything was deleted.
func RunCleanup(ctx context.Context, cfg *Config, token string, settings RunSettings, out io.Writer) (Report, error) {
	var report Report
	if !cfg.HasSources() && !settings.AllowWithoutSources {
		return report, ErrNoSources
	}
	rm := Initialize(token, cfg.Registry, settings.KeepLatest, settings.WaitPeriod)

	inUse, err := rm.CollectInUse(ctx, cfg, settings, out)
	if err != nil {
		return report, fmt.Errorf("%w; nothing was deleted", err)
	}

	repositories, err := rm.ListRepositories(ctx)
	if err != nil {
		return report, err
	}
	var tags []RepositoryTag
	var used float64
	for _, r := range repositories {
		t, err := rm.ListTags(ctx, r.Name)
		if err != nil {
			return report, err
		}
		for _, tag := range t {
			used += float64(tag.CompressedSizeBytes)
		}
		tags = append(tags, t...)
	}
	report.Tags = len(tags)

	allocated, err := rm.GetAllocatedSubscriptionMemory(ctx)
	if err != nil {
		return report, fmt.Errorf("reading registry subscription: %w", err)
	}
	report.UsagePercent = 100
	if allocated > 0 {
		report.UsagePercent = math.Ceil(used / allocated * 100)
	}
	fmt.Fprintf(out, "Registry %s: %d repositories, %d tags, %.0f%% of included storage used\n",
		cfg.Registry, len(repositories), len(tags), report.UsagePercent)

	plan := PlanCleanup(tags, inUse, settings.KeepLatest)
	printPlan(out, plan)
	for _, d := range plan {
		if d.Delete {
			report.ToDelete++
		}
	}

	if report.UsagePercent <= float64(settings.PercentageThreshold) {
		fmt.Fprintf(out, "Usage is at or below the %d%% threshold; nothing deleted.\n", settings.PercentageThreshold)
		return report, nil
	}
	if settings.DryRun {
		fmt.Fprintf(out, "Dry run: %d tags would be deleted.\n", report.ToDelete)
		return report, nil
	}

	var errs []error
	for _, d := range plan {
		if !d.Delete {
			continue
		}
		if err := rm.DeleteTag(ctx, d.Tag.Repository, d.Tag.Tag); err != nil {
			report.Failed++
			errs = append(errs, fmt.Errorf("deleting %s:%s: %w", d.Tag.Repository, d.Tag.Tag, err))
			continue
		}
		report.Deleted++
	}
	fmt.Fprintf(out, "%d tags were deleted", report.Deleted)
	if report.Failed > 0 {
		fmt.Fprintf(out, ", %d could not be deleted", report.Failed)
	}
	fmt.Fprintln(out)

	if report.Deleted > 0 {
		report.GCStarted = runGarbageCollection(ctx, rm, settings.GarbageCollection, out)
	}
	return report, errors.Join(errs...)
}

func runGarbageCollection(ctx context.Context, rm RegistryManager, enabled bool, out io.Writer) bool {
	if !enabled {
		fmt.Fprintln(out, "Garbage collection is disabled; deleted tags free their space at the next garbage collection.")
		return false
	}
	if rm.GetActiveGarbageCollection(ctx) == "Active" {
		fmt.Fprintln(out, "Garbage collection is already active")
		return false
	}
	if !rm.WaitForQuietPeriod(ctx, out) {
		return false
	}
	// Re-check after waiting: another run may have started it.
	if rm.GetActiveGarbageCollection(ctx) == "Active" {
		fmt.Fprintln(out, "Garbage collection was started by another process")
		return false
	}
	status, err := rm.StartGarbageCollection(ctx)
	if err != nil {
		fmt.Fprintf(out, "Could not start garbage collection: %v\n", err)
		return false
	}
	fmt.Fprintf(out, "Your current garbage collection status is %s\n", status)
	return true
}

func printPlan(out io.Writer, plan []Decision) {
	if len(plan) == 0 {
		return
	}
	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "REPOSITORY\tTAG\tPUSHED\tACTION\tREASON")
	for _, d := range plan {
		action := "keep"
		if d.Delete {
			action = "delete"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", d.Tag.Repository, d.Tag.Tag, d.Tag.UpdatedAt.Format(time.DateTime), action, d.Reason)
	}
	w.Flush()
}

// RunContainerManager keeps the original entry point working: it cleans
// registryName with the given settings. When a config file exists its clusters,
// apps and pinned images are checked; without one, the old count-only behaviour
// runs, with a warning.
func RunContainerManager(ctx context.Context, apiToken string, registryName string, count int, percentageThreshold int, waitPeriod time.Duration, cleanupEnabled bool) {
	cfg := NewConfig(registryName)
	path := ResolveConfigPath("")
	if loaded, err := LoadConfig(path); err == nil {
		cfg.Sources = loaded.Sources
		cfg.Cleanup.KeepRollbackHistory = loaded.Cleanup.KeepRollbackHistory
		cfg.Cleanup.AppDeploymentHistory = loaded.Cleanup.AppDeploymentHistory
	} else if !errors.Is(err, os.ErrNotExist) {
		log.Fatal(err)
	}
	cfg.Cleanup.KeepLatest = count
	cfg.Cleanup.PercentageThreshold = percentageThreshold
	cfg.Cleanup.WaitPeriod = waitPeriod
	cfg.Cleanup.GarbageCollection = &cleanupEnabled

	settings := cfg.Settings(nil)
	if !cfg.HasSources() {
		fmt.Printf("WARNING: %s has no clusters, apps or pinned images, so images in use are not protected. "+
			"Only the %d newest tags of each repository are kept.\n", path, count)
		settings.AllowWithoutSources = true
	}
	if _, err := RunCleanup(ctx, cfg, apiToken, settings, os.Stdout); err != nil {
		log.Fatal(err)
	}
}
