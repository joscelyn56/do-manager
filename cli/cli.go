// Package cli implements the do-manager command line.
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"do-manager/manager"

	"github.com/robfig/cron/v3"
)

const usage = `Usage: clean_registry <command> [flags]

Set up:
  init --registry NAME [--repo REPO]...
                                   create the config file; --repo limits cleanups to
                                   that repository (cleanup.repositories)
  cluster add NAME [--namespace NS]...
                                   check a DigitalOcean Kubernetes cluster for images in use
  cluster remove NAME | cluster list
  app add NAME                     check an App Platform app for images in use
  app remove NAME | app list
  pin add REPO[:TAG|@DIGEST] [--note TEXT]
                                   keep an image used somewhere that can't be checked;
                                   a bare REPO keeps every tag of it
  pin remove REF | pin list

Schedule:
  schedule add NAME --cron EXPR [--repo REPO]... [--keep N] [--threshold P] [--gc=false] [--dry-run]
                                   EXPR is 5-field cron ("0 3 * * *"), @daily, @every 6h,
                                   optionally prefixed with CRON_TZ=Europe/London
  schedule remove NAME | schedule list
  daemon                           run the schedules until stopped

Clean:
  run [--repo REPO]... [--dry-run] [--schedule NAME] [--keep N] [--threshold P] [--gc=false]
                                   clean once now; --repo cleans only that repository
                                   (repeatable; default: cleanup.repositories, else all)
  in-use                           list the images in use and where

Every command takes --config PATH (default: $DO_MANAGER_CONFIG, else do-manager.yaml).
The API token is read from $DIGITALOCEAN_TOKEN, or the variable named by token_env.

The original flags (-token -registry -count -percentage -wait -cleanup) still work,
and also take -repo.
`

// Main runs the command line and returns the process exit code.
func Main(args []string) int {
	if err := run(args, os.Stdout); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		fmt.Fprintln(os.Stderr, "Error:", err)
		return 1
	}
	return 0
}

func run(args []string, out io.Writer) error {
	if len(args) == 0 {
		fmt.Fprint(out, usage)
		return nil
	}
	if strings.HasPrefix(args[0], "-") && args[0] != "-h" && args[0] != "--help" && args[0] != "-help" {
		return legacy(args)
	}
	cmd, rest := args[0], args[1:]
	switch cmd {
	case "help", "-h", "--help", "-help":
		fmt.Fprint(out, usage)
		return nil
	case "init":
		return cmdInit(rest, out)
	case "run":
		return cmdRun(rest, out)
	case "in-use":
		return cmdInUse(rest, out)
	case "daemon":
		return cmdDaemon(rest)
	case "cluster", "clusters":
		return cmdCluster(rest, out)
	case "app", "apps":
		return cmdApp(rest, out)
	case "pin", "pins":
		return cmdPin(rest, out)
	case "schedule", "schedules":
		return cmdSchedule(rest, out)
	}
	return fmt.Errorf("unknown command %q\n\n%s", cmd, usage)
}

// newFlags makes a flag set with the shared --config flag.
func newFlags(name string) (*flag.FlagSet, *string) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	config := fs.String("config", "", "config file path")
	return fs, config
}

// parse parses flags that may come before or after positional arguments.
func parse(fs *flag.FlagSet, args []string) ([]string, error) {
	var positional []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		args = fs.Args()
		if len(args) == 0 {
			return positional, nil
		}
		positional = append(positional, args[0])
		args = args[1:]
	}
}

func wantArgs(positional []string, n int, what string) error {
	if len(positional) != n {
		return fmt.Errorf("expected %s", what)
	}
	return nil
}

type stringList []string

func (s *stringList) String() string     { return strings.Join(*s, ",") }
func (s *stringList) Set(v string) error { *s = append(*s, v); return nil }

func load(configFlag string) (*manager.Config, string, error) {
	path := manager.ResolveConfigPath(configFlag)
	cfg, err := manager.LoadConfig(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, path, fmt.Errorf("%s not found: create it with `init --registry NAME`", path)
	}
	return cfg, path, err
}

func cmdInit(args []string, out io.Writer) error {
	fs, config := newFlags("init")
	registry := fs.String("registry", "", "DigitalOcean container registry name")
	keep := fs.Int("keep", 3, "newest tags to keep in every repository")
	threshold := fs.Int("threshold", 0, "percent of included storage used before tags are deleted (0: always)")
	force := fs.Bool("force", false, "overwrite an existing config file")
	var repoFlags stringList
	fs.Var(&repoFlags, "repo", "only ever clean this repository (repeatable; default: all)")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) > 0 || *registry == "" {
		return errors.New("usage: init --registry NAME")
	}
	path := manager.ResolveConfigPath(*config)
	if _, err := os.Stat(path); err == nil && !*force {
		return fmt.Errorf("%s already exists (use --force to overwrite)", path)
	}
	repos, err := ParseRepos(*registry, repoFlags)
	if err != nil {
		return err
	}
	cfg := manager.NewConfig(*registry)
	cfg.Cleanup.Repositories = repos
	cfg.Cleanup.KeepLatest = *keep
	cfg.Cleanup.PercentageThreshold = *threshold
	cfg.Cleanup.WaitPeriod = 10 * time.Minute
	if err := cfg.Save(path); err != nil {
		return err
	}
	fmt.Fprintf(out, "Created %s for registry %s.\nNext: add the clusters and apps that pull from it, with `cluster add` and `app add`.\n", path, *registry)
	return nil
}

// ParseRepos reads --repo values: repository names or full registry.digitalocean.com
// references, optionally several in one value separated by commas. Blank values are refused, so that --repo "$UNSET" can't clean every repository.
func ParseRepos(registry string, values []string) ([]string, error) {
	if len(values) == 0 {
		return nil, nil
	}
	var repos []string
	for _, v := range strings.Split(strings.Join(values, ","), ",") {
		p, err := parsePin(registry, strings.TrimSpace(v))
		if err != nil {
			return nil, err
		}
		if p.Repository == "" {
			return nil, errors.New("a repository name is empty")
		}
		if p.Tag != "" || p.Digest != "" {
			return nil, fmt.Errorf("give a repository without a tag or digest: use %q instead of %q", p.Repository, v)
		}
		if !slices.Contains(repos, p.Repository) {
			repos = append(repos, p.Repository)
		}
	}
	return repos, nil
}

// repoScope describes which repositories a run cleans.
func repoScope(repos []string) string {
	if len(repos) == 0 {
		return "all repositories"
	}
	return "only " + strings.Join(repos, ", ")
}

func cmdRun(args []string, out io.Writer) error {
	fs, config := newFlags("run")
	var repoFlags stringList
	fs.Var(&repoFlags, "repo", "only clean this repository (repeatable; default: cleanup.repositories, else all)")
	dryRun := fs.Bool("dry-run", false, "show what would be deleted without deleting")
	schedule := fs.String("schedule", "", "use the settings of this schedule")
	keep := fs.Int("keep", 0, "newest tags to keep in every repository")
	threshold := fs.Int("threshold", 0, "percent of included storage used before tags are deleted")
	gc := fs.Bool("gc", true, "start garbage collection after deleting (default: cleanup.garbage_collection, or left to a schedule if there is one; --gc starts it regardless)")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	// `run api` must not be read as "clean everything".
	if len(pos) > 0 {
		return fmt.Errorf("unexpected argument %q: to clean only one repository, use --repo %s", pos[0], pos[0])
	}
	cfg, _, err := load(*config)
	if err != nil {
		return err
	}
	repos, err := ParseRepos(cfg.Registry, repoFlags)
	if err != nil {
		return err
	}
	var sched *manager.Schedule
	if *schedule != "" {
		s, ok := cfg.FindSchedule(*schedule)
		if !ok {
			return fmt.Errorf("no schedule named %q", *schedule)
		}
		sched = s
	}
	settings := cfg.Settings(sched)
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "keep":
			settings.KeepLatest = *keep
		case "threshold":
			settings.PercentageThreshold = *threshold
		case "gc":
			settings.GarbageCollection = *gc
			// Asked for by name, so don't leave it to a schedule.
			if *gc {
				settings.DeferGarbageCollection = false
			}
		case "dry-run":
			settings.DryRun = *dryRun
		case "repo":
			settings.Repositories = repos
		}
	})
	token, err := cfg.Token()
	if err != nil {
		return err
	}
	_, err = manager.RunCleanup(context.Background(), cfg, token, settings, out)
	return err
}

func cmdInUse(args []string, out io.Writer) error {
	fs, config := newFlags("in-use")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	cfg, _, err := load(*config)
	if err != nil {
		return err
	}
	token, err := cfg.Token()
	if err != nil {
		return err
	}
	rm := manager.Initialize(token, cfg.Registry, cfg.Cleanup.KeepLatest, 0)
	set, err := rm.CollectInUse(context.Background(), cfg, cfg.Settings(nil), out)
	if err != nil {
		return err
	}
	entries := set.Entries()
	if len(entries) == 0 {
		fmt.Fprintf(out, "No images from registry %s are in use by the configured sources.\n", cfg.Registry)
		return nil
	}
	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "IMAGE\tUSED BY")
	for _, e := range entries {
		fmt.Fprintf(w, "%s\t%s\n", e.Reference, strings.Join(e.Where, "; "))
	}
	return w.Flush()
}

func cmdDaemon(args []string) error {
	fs, config := newFlags("daemon")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	d := &manager.Daemon{ConfigPath: manager.ResolveConfigPath(*config)}
	return d.Run(context.Background())
}

// verifier checks that a cluster or app exists before it is saved.
func verifier(cfg *manager.Config, noVerify bool, out io.Writer) (manager.RegistryManager, bool) {
	if noVerify {
		return manager.RegistryManager{}, false
	}
	token, err := cfg.Token()
	if err != nil {
		fmt.Fprintf(out, "Not checking that it exists (%v).\n", err)
		return manager.RegistryManager{}, false
	}
	return manager.Initialize(token, cfg.Registry, 0, 0), true
}

func cmdCluster(args []string, out io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: cluster add|remove|list")
	}
	fs, config := newFlags("cluster " + args[0])
	var namespaces stringList
	fs.Var(&namespaces, "namespace", "only check this namespace (repeatable)")
	noVerify := fs.Bool("no-verify", false, "don't check that the cluster exists")
	pos, err := parse(fs, args[1:])
	if err != nil {
		return err
	}
	cfg, path, err := load(*config)
	if err != nil {
		return err
	}
	switch args[0] {
	case "list":
		if len(cfg.Sources.Clusters) == 0 {
			fmt.Fprintln(out, "No clusters configured.")
			return nil
		}
		for _, c := range cfg.Sources.Clusters {
			ns := "all namespaces"
			if len(c.Namespaces) > 0 {
				ns = "namespaces " + strings.Join(c.Namespaces, ", ")
			}
			fmt.Fprintf(out, "%s (%s)\n", c.Name, ns)
		}
		return nil
	case "add":
		if err := wantArgs(pos, 1, "cluster add NAME"); err != nil {
			return err
		}
		name := pos[0]
		if rm, ok := verifier(cfg, *noVerify, out); ok {
			set := manager.NewInUseSet(cfg.Registry)
			src := manager.ClusterSource{Name: name, Namespaces: namespaces}
			if err := rm.CollectClusterImages(context.Background(), set, src, cfg.Cleanup.KeepRollbackHistory); err != nil {
				return fmt.Errorf("cluster %s could not be checked, so it was not added: %w", name, err)
			}
			fmt.Fprintf(out, "Cluster %s is reachable: %d image references from %s.\n", name, set.Len(), cfg.Registry)
		}
		src := manager.ClusterSource{Name: name, Namespaces: namespaces}
		i := slices.IndexFunc(cfg.Sources.Clusters, func(c manager.ClusterSource) bool { return c.Name == name })
		if i >= 0 {
			cfg.Sources.Clusters[i] = src
		} else {
			cfg.Sources.Clusters = append(cfg.Sources.Clusters, src)
		}
		if err := cfg.Save(path); err != nil {
			return err
		}
		fmt.Fprintf(out, "Cluster %s saved to %s.\n", name, path)
		return nil
	case "remove":
		if err := wantArgs(pos, 1, "cluster remove NAME"); err != nil {
			return err
		}
		before := len(cfg.Sources.Clusters)
		cfg.Sources.Clusters = slices.DeleteFunc(cfg.Sources.Clusters, func(c manager.ClusterSource) bool { return c.Name == pos[0] })
		if len(cfg.Sources.Clusters) == before {
			return fmt.Errorf("no cluster named %q", pos[0])
		}
		if err := cfg.Save(path); err != nil {
			return err
		}
		fmt.Fprintf(out, "Cluster %s removed. Its images are no longer protected.\n", pos[0])
		return nil
	}
	return fmt.Errorf("unknown cluster command %q", args[0])
}

func cmdApp(args []string, out io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: app add|remove|list")
	}
	fs, config := newFlags("app " + args[0])
	noVerify := fs.Bool("no-verify", false, "don't check that the app exists")
	pos, err := parse(fs, args[1:])
	if err != nil {
		return err
	}
	cfg, path, err := load(*config)
	if err != nil {
		return err
	}
	switch args[0] {
	case "list":
		if len(cfg.Sources.Apps) == 0 {
			fmt.Fprintln(out, "No apps configured.")
		}
		for _, a := range cfg.Sources.Apps {
			fmt.Fprintln(out, a.Name)
		}
		return nil
	case "add":
		if err := wantArgs(pos, 1, "app add NAME"); err != nil {
			return err
		}
		name := pos[0]
		if rm, ok := verifier(cfg, *noVerify, out); ok {
			set := manager.NewInUseSet(cfg.Registry)
			if err := rm.CollectAppImages(context.Background(), set, manager.AppSource{Name: name}, cfg.Cleanup.AppDeploymentHistory); err != nil {
				return fmt.Errorf("app %s could not be checked, so it was not added: %w", name, err)
			}
			fmt.Fprintf(out, "App %s found: %d image references from %s.\n", name, set.Len(), cfg.Registry)
		}
		if !slices.ContainsFunc(cfg.Sources.Apps, func(a manager.AppSource) bool { return a.Name == name }) {
			cfg.Sources.Apps = append(cfg.Sources.Apps, manager.AppSource{Name: name})
		}
		if err := cfg.Save(path); err != nil {
			return err
		}
		fmt.Fprintf(out, "App %s saved to %s.\n", name, path)
		return nil
	case "remove":
		if err := wantArgs(pos, 1, "app remove NAME"); err != nil {
			return err
		}
		before := len(cfg.Sources.Apps)
		cfg.Sources.Apps = slices.DeleteFunc(cfg.Sources.Apps, func(a manager.AppSource) bool { return a.Name == pos[0] })
		if len(cfg.Sources.Apps) == before {
			return fmt.Errorf("no app named %q", pos[0])
		}
		if err := cfg.Save(path); err != nil {
			return err
		}
		fmt.Fprintf(out, "App %s removed. Its images are no longer protected.\n", pos[0])
		return nil
	}
	return fmt.Errorf("unknown app command %q", args[0])
}

// parsePin reads REPO, REPO:TAG, REPO@DIGEST or a full registry.digitalocean.com reference.
func parsePin(registry, s string) (manager.PinnedImage, error) {
	if strings.HasPrefix(s, manager.DOCRHost+"/") {
		ref := manager.ParseImageRef(s)
		repo, ok := ref.DOCRRepository(registry)
		if !ok {
			return manager.PinnedImage{}, fmt.Errorf("%s is not in registry %s", s, registry)
		}
		return manager.PinnedImage{Repository: repo, Tag: ref.Tag, Digest: ref.Digest}, nil
	}
	if repo, digest, ok := strings.Cut(s, "@"); ok {
		return manager.PinnedImage{Repository: repo, Digest: digest}, nil
	}
	if i := strings.LastIndex(s, ":"); i > strings.LastIndex(s, "/") {
		return manager.PinnedImage{Repository: s[:i], Tag: s[i+1:]}, nil
	}
	return manager.PinnedImage{Repository: s}, nil
}

func cmdPin(args []string, out io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: pin add|remove|list")
	}
	fs, config := newFlags("pin " + args[0])
	note := fs.String("note", "", "where the image is used")
	pos, err := parse(fs, args[1:])
	if err != nil {
		return err
	}
	cfg, path, err := load(*config)
	if err != nil {
		return err
	}
	switch args[0] {
	case "list":
		if len(cfg.Sources.Pinned) == 0 {
			fmt.Fprintln(out, "No pinned images.")
		}
		for _, p := range cfg.Sources.Pinned {
			line := p.String()
			if p.Tag == "" && p.Digest == "" {
				line += " (every tag)"
			}
			if p.Note != "" {
				line += "  # " + p.Note
			}
			fmt.Fprintln(out, line)
		}
		return nil
	case "add", "remove":
		if err := wantArgs(pos, 1, "pin "+args[0]+" REPO[:TAG|@DIGEST]"); err != nil {
			return err
		}
		p, err := parsePin(cfg.Registry, pos[0])
		if err != nil {
			return err
		}
		same := func(q manager.PinnedImage) bool { return q.String() == p.String() }
		if args[0] == "remove" {
			before := len(cfg.Sources.Pinned)
			cfg.Sources.Pinned = slices.DeleteFunc(cfg.Sources.Pinned, same)
			if len(cfg.Sources.Pinned) == before {
				return fmt.Errorf("%s is not pinned", p)
			}
		} else {
			p.Note = *note
			if i := slices.IndexFunc(cfg.Sources.Pinned, same); i >= 0 {
				cfg.Sources.Pinned[i] = p
			} else {
				cfg.Sources.Pinned = append(cfg.Sources.Pinned, p)
			}
		}
		if err := cfg.Save(path); err != nil {
			return err
		}
		fmt.Fprintf(out, "%s %s.\n", p, map[string]string{"add": "pinned", "remove": "unpinned"}[args[0]])
		return nil
	}
	return fmt.Errorf("unknown pin command %q", args[0])
}

func cmdSchedule(args []string, out io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: schedule add|remove|list")
	}
	fs, config := newFlags("schedule " + args[0])
	expr := fs.String("cron", "", `cron expression, e.g. "0 3 * * *" or @daily`)
	keep := fs.Int("keep", 0, "newest tags to keep (default: cleanup.keep_latest)")
	threshold := fs.Int("threshold", 0, "percent of included storage used before tags are deleted (default: cleanup.percentage_threshold)")
	gc := fs.Bool("gc", true, "start garbage collection after deleting (default: cleanup.garbage_collection)")
	dryRun := fs.Bool("dry-run", false, "only report what would be deleted")
	var repoFlags stringList
	fs.Var(&repoFlags, "repo", "only clean this repository (repeatable; default: cleanup.repositories, else all)")
	pos, err := parse(fs, args[1:])
	if err != nil {
		return err
	}
	cfg, path, err := load(*config)
	if err != nil {
		return err
	}
	switch args[0] {
	case "list":
		if len(cfg.Schedules) == 0 {
			fmt.Fprintln(out, "No schedules. Add one with `schedule add NAME --cron EXPR`.")
			return nil
		}
		w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
		fmt.Fprintln(w, "NAME\tCRON\tNEXT RUN\tSETTINGS")
		for i := range cfg.Schedules {
			s := &cfg.Schedules[i]
			next := "-"
			if sched, err := cron.ParseStandard(s.Cron); err == nil {
				next = sched.Next(time.Now()).Format("2006-01-02 15:04 MST")
			}
			st := cfg.Settings(s)
			fmt.Fprintf(w, "%s\t%s\t%s\t%s, keep %d, threshold %d%%, gc %t, dry-run %t\n",
				s.Name, s.Cron, next, repoScope(st.Repositories), st.KeepLatest, st.PercentageThreshold, st.GarbageCollection, st.DryRun)
		}
		return w.Flush()
	case "add":
		if err := wantArgs(pos, 1, "schedule add NAME --cron EXPR"); err != nil {
			return err
		}
		if err := manager.ValidateCron(*expr); err != nil {
			return err
		}
		repos, err := ParseRepos(cfg.Registry, repoFlags)
		if err != nil {
			return err
		}
		s := manager.Schedule{Name: pos[0], Cron: *expr, Repositories: repos}
		fs.Visit(func(f *flag.Flag) {
			switch f.Name {
			case "keep":
				v := *keep
				s.KeepLatest = &v
			case "threshold":
				v := *threshold
				s.PercentageThreshold = &v
			case "gc":
				v := *gc
				s.GarbageCollection = &v
			case "dry-run":
				s.DryRun = *dryRun
			}
		})
		if i := slices.IndexFunc(cfg.Schedules, func(q manager.Schedule) bool { return q.Name == s.Name }); i >= 0 {
			cfg.Schedules[i] = s
		} else {
			cfg.Schedules = append(cfg.Schedules, s)
		}
		if err := cfg.Save(path); err != nil {
			return err
		}
		fmt.Fprintf(out, "Schedule %s saved (%s), cleaning %s. It runs while `daemon` is running; restart it or send it SIGHUP to pick this up.\n", s.Name, s.Cron, repoScope(cfg.Settings(&s).Repositories))
		if !cfg.HasSources() && !cfg.Cleanup.AllowWithoutSources {
			fmt.Fprintln(out, "Note: no clusters, apps or pinned images are configured yet, so runs will refuse to delete anything.")
		}
		return nil
	case "remove":
		if err := wantArgs(pos, 1, "schedule remove NAME"); err != nil {
			return err
		}
		before := len(cfg.Schedules)
		cfg.Schedules = slices.DeleteFunc(cfg.Schedules, func(q manager.Schedule) bool { return q.Name == pos[0] })
		if len(cfg.Schedules) == before {
			return fmt.Errorf("no schedule named %q", pos[0])
		}
		if err := cfg.Save(path); err != nil {
			return err
		}
		fmt.Fprintf(out, "Schedule %s removed.\n", pos[0])
		return nil
	}
	return fmt.Errorf("unknown schedule command %q", args[0])
}

// legacy runs the original flag interface: -token -registry -count -percentage -wait -cleanup -repo.
func legacy(args []string) error {
	fs := flag.NewFlagSet("clean_registry", flag.ContinueOnError)
	apiToken := fs.String("token", "", "Digitalocean API token")
	registryName := fs.String("registry", "", "Digitalocean container registry name")
	count := fs.Int("count", 3, "Minimum number of tags allowed in the repository")
	percentageThreshold := fs.Int("percentage", 50, "Maximum percentage threshold allowed before cleaning can occur")
	waitPeriod := fs.Int("wait", 10, "Minutes to wait for push activity to settle before triggering garbage collection (0 to disable)")
	cleanupEnabled := fs.Bool("cleanup", true, "Enable garbage collection step after tag deletion (set to false for high-deployment-rate teams)")
	var repoFlags stringList
	fs.Var(&repoFlags, "repo", "Only clean this repository (repeatable or comma-separated; default: cleanup.repositories in the config file, else all)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	// Flag parsing stops at the first bare word (`-cleanup false -repo api`), which
	// would drop a later -repo and clean every repository.
	if slices.ContainsFunc(fs.Args(), func(a string) bool { return strings.HasPrefix(strings.TrimLeft(a, "-"), "repo") }) {
		return fmt.Errorf("-repo was given after %q, where it is ignored; put it first (and write -cleanup=false with an =)", fs.Arg(0))
	}
	if *apiToken == "" || *registryName == "" {
		fs.PrintDefaults()
		return errors.New("-token and -registry are required")
	}
	repos, err := ParseRepos(*registryName, repoFlags)
	if err != nil {
		return err
	}
	manager.RunContainerManager(context.Background(), *apiToken, *registryName, *count, *percentageThreshold,
		time.Duration(*waitPeriod)*time.Minute, *cleanupEnabled, repos)
	return nil
}
