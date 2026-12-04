package manager

import (
	"bytes"
	"context"
	"log"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func TestDaemonRunsSchedules(t *testing.T) {
	f := newFake(t)
	t.Setenv("DIGITALOCEAN_TOKEN", "tok")
	path := filepath.Join(t.TempDir(), "c.yaml")
	cfg := e2eConfig()
	cfg.Schedules = []Schedule{{Name: "fast", Cron: "@every 1s"}}
	if err := cfg.Save(path); err != nil {
		t.Fatal(err)
	}

	logs := &syncBuffer{}
	d := &Daemon{ConfigPath: path, Logger: log.New(logs, "", 0)}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- d.Run(ctx) }()

	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(logs.String(), "[fast] finished") {
		if time.Now().After(deadline) {
			t.Fatalf("schedule did not run:\n%s", logs.String())
		}
		time.Sleep(50 * time.Millisecond)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.deleted) < 2 {
		t.Errorf("scheduled run deleted %v", f.deleted)
	}
}

func TestDaemonNeedsSchedules(t *testing.T) {
	t.Setenv("DIGITALOCEAN_TOKEN", "tok")
	path := filepath.Join(t.TempDir(), "c.yaml")
	if err := e2eConfig().Save(path); err != nil {
		t.Fatal(err)
	}
	d := &Daemon{ConfigPath: path, Logger: log.New(&bytes.Buffer{}, "", 0)}
	if err := d.Run(context.Background()); err == nil || !strings.Contains(err.Error(), "no schedules") {
		t.Errorf("err = %v", err)
	}
}
