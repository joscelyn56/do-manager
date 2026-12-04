package manager

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"sync"
	"syscall"

	"github.com/robfig/cron/v3"
)

// Daemon runs the schedules of a config file until it is stopped.
// Each run reads the config file again, so changes to sources and cleanup
// settings apply at the next run. Changes to the schedules themselves apply
// on SIGHUP or restart.
type Daemon struct {
	ConfigPath string
	Logger     *log.Logger

	mu      sync.Mutex // held while a cleanup runs: runs never overlap
	cron    *cron.Cron
	running context.Context
}

// Run starts the scheduler and blocks until ctx is done or SIGINT/SIGTERM arrives.
func (d *Daemon) Run(ctx context.Context) error {
	if d.Logger == nil {
		d.Logger = log.New(os.Stdout, "", log.LstdFlags)
	}
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	d.running = ctx

	if err := d.load(); err != nil {
		return err
	}

	hup := make(chan os.Signal, 1)
	signal.Notify(hup, syscall.SIGHUP)
	defer signal.Stop(hup)

	for {
		select {
		case <-ctx.Done():
			d.Logger.Println("Stopping: waiting for a running cleanup to finish")
			<-d.cron.Stop().Done()
			return nil
		case <-hup:
			d.Logger.Println("SIGHUP: reloading schedules")
			old := d.cron
			if err := d.load(); err != nil {
				d.Logger.Printf("Reload failed, keeping the current schedules: %v", err)
				continue
			}
			old.Stop()
		}
	}
}

func (d *Daemon) load() error {
	cfg, err := LoadConfig(d.ConfigPath)
	if err != nil {
		return err
	}
	if len(cfg.Schedules) == 0 {
		return fmt.Errorf("%s has no schedules: add one with `schedule add`", d.ConfigPath)
	}
	if _, err := cfg.Token(); err != nil {
		return err
	}
	c := cron.New(cron.WithLogger(cron.PrintfLogger(d.Logger)))
	for _, s := range cfg.Schedules {
		name := s.Name
		if _, err := c.AddFunc(s.Cron, func() { d.runSchedule(name) }); err != nil {
			return fmt.Errorf("schedule %q: %w", name, err)
		}
	}
	c.Start()
	d.cron = c
	for _, e := range c.Entries() {
		d.Logger.Printf("Next run: %s", e.Next.Format("2006-01-02 15:04:05 MST"))
	}
	d.Logger.Printf("Loaded %d schedule(s) for registry %s", len(cfg.Schedules), cfg.Registry)
	return nil
}

func (d *Daemon) runSchedule(name string) {
	if !d.mu.TryLock() {
		d.Logger.Printf("[%s] skipped: another cleanup is still running", name)
		return
	}
	defer d.mu.Unlock()

	if err := RunSchedule(d.running, d.ConfigPath, name, d.Logger.Writer()); err != nil {
		d.Logger.Printf("[%s] failed: %v", name, err)
		return
	}
	d.Logger.Printf("[%s] finished", name)
}

// RunSchedule runs the cleanup of one named schedule from the config at path.
func RunSchedule(ctx context.Context, path, name string, out io.Writer) error {
	cfg, err := LoadConfig(path)
	if err != nil {
		return err
	}
	s, ok := cfg.FindSchedule(name)
	if !ok {
		return fmt.Errorf("no schedule named %q in %s", name, path)
	}
	token, err := cfg.Token()
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "[%s] starting cleanup of %s\n", name, cfg.Registry)
	_, err = RunCleanup(ctx, cfg, token, cfg.Settings(s), out)
	if errors.Is(err, context.Canceled) {
		return errors.New("stopped before it finished")
	}
	return err
}
