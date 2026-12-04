package manager

import (
	"reflect"
	"testing"
	"time"
)

func TestParseImageRef(t *testing.T) {
	tests := []struct {
		in   string
		want ImageRef
	}{
		{"registry.digitalocean.com/reg/api:v1", ImageRef{Host: DOCRHost, Path: "reg/api", Tag: "v1"}},
		{"registry.digitalocean.com/reg/team/api:v1", ImageRef{Host: DOCRHost, Path: "reg/team/api", Tag: "v1"}},
		{"registry.digitalocean.com/reg/api", ImageRef{Host: DOCRHost, Path: "reg/api"}},
		{"registry.digitalocean.com/reg/api:v1@sha256:abc", ImageRef{Host: DOCRHost, Path: "reg/api", Tag: "v1", Digest: "sha256:abc"}},
		{"docker-pullable://registry.digitalocean.com/reg/api@sha256:abc", ImageRef{Host: DOCRHost, Path: "reg/api", Digest: "sha256:abc"}},
		{"sha256:abc", ImageRef{Digest: "sha256:abc"}},
		{"nginx:1.27", ImageRef{Host: "docker.io", Path: "nginx", Tag: "1.27"}},
		{"localhost:5000/api:v2", ImageRef{Host: "localhost:5000", Path: "api", Tag: "v2"}},
		{"library/nginx", ImageRef{Host: "docker.io", Path: "library/nginx"}},
	}
	for _, tt := range tests {
		if got := ParseImageRef(tt.in); got != tt.want {
			t.Errorf("ParseImageRef(%q) = %+v, want %+v", tt.in, got, tt.want)
		}
	}
}

func TestDOCRRepository(t *testing.T) {
	if repo, ok := ParseImageRef("registry.digitalocean.com/reg/team/api:v1").DOCRRepository("reg"); !ok || repo != "team/api" {
		t.Errorf("got %q %v", repo, ok)
	}
	if _, ok := ParseImageRef("registry.digitalocean.com/other/api:v1").DOCRRepository("reg"); ok {
		t.Error("another registry matched")
	}
	if _, ok := ParseImageRef("registry.digitalocean.com/regx/api:v1").DOCRRepository("reg"); ok {
		t.Error("registry name prefix matched")
	}
	if _, ok := ParseImageRef("ghcr.io/reg/api:v1").DOCRRepository("reg"); ok {
		t.Error("another host matched")
	}
}

func tag(repo, name, digest string, age time.Duration) RepositoryTag {
	return RepositoryTag{Repository: repo, Tag: name, ManifestDigest: digest, UpdatedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).Add(-age)}
}

func TestInUseSetAddImage(t *testing.T) {
	s := NewInUseSet("reg")
	s.AddImage("registry.digitalocean.com/reg/api:v1", "", "a")
	s.AddImage("registry.digitalocean.com/reg/web", "", "b") // implicit latest
	s.AddImage("registry.digitalocean.com/reg/worker:moving", "registry.digitalocean.com/reg/worker@sha256:old", "c")
	s.AddImage("registry.digitalocean.com/reg/job:x", "sha256:bare", "d") // bare digest from the runtime
	s.AddImage("nginx:latest", "docker.io/library/nginx@sha256:zzz", "e") // not ours

	cases := []struct {
		t    RepositoryTag
		used bool
	}{
		{tag("api", "v1", "sha256:1", 0), true},
		{tag("api", "v2", "sha256:2", 0), false},
		{tag("web", "latest", "sha256:3", 0), true},
		// The tag moved, but the pod still runs the old manifest under another tag.
		{tag("worker", "build-41", "sha256:old", 0), true},
		{tag("job", "y", "sha256:bare", 0), true},
		{tag("nginx", "latest", "sha256:zzz", 0), false},
	}
	for _, c := range cases {
		if used, _ := s.Lookup(c.t); used != c.used {
			t.Errorf("%s:%s used = %v, want %v", c.t.Repository, c.t.Tag, used, c.used)
		}
	}
}

func TestInUseSetRepositoryPin(t *testing.T) {
	s := NewInUseSet("reg")
	s.AddRepository("legacy", "pinned")
	used, where := s.Lookup(tag("legacy", "anything", "sha256:x", 0))
	if !used || !reflect.DeepEqual(where, []string{"pinned"}) {
		t.Errorf("got %v %v", used, where)
	}
	if e := s.Entries(); len(e) != 1 || e[0].Reference != "legacy (every tag)" {
		t.Errorf("entries = %+v", e)
	}
}

func TestPlanCleanup(t *testing.T) {
	inUse := NewInUseSet("reg")
	inUse.AddTag("api", "v1", "cluster prod")      // old but deployed
	inUse.AddDigest("api", "sha256:d3", "app web") // in use by digest
	tags := []RepositoryTag{
		// given out of order: the plan must sort by push time itself
		tag("api", "v1", "sha256:d1", 10*time.Hour),
		tag("api", "v5", "sha256:d5", 1*time.Hour),
		tag("api", "v3", "sha256:d3", 5*time.Hour),
		tag("api", "v4", "sha256:d4", 2*time.Hour),
		tag("api", "v2", "sha256:d2", 8*time.Hour),
		tag("web", "a", "sha256:w1", 1*time.Hour),
		tag("web", "b", "sha256:w2", 2*time.Hour),
	}
	plan := PlanCleanup(tags, inUse, 2)
	got := map[string]bool{}
	for _, d := range plan {
		got[d.Tag.Repository+":"+d.Tag.Tag] = d.Delete
	}
	want := map[string]bool{
		"api:v5": false, // newest
		"api:v4": false, // second newest
		"api:v3": false, // in use by digest
		"api:v2": true,
		"api:v1": false, // in use by tag
		"web:a":  false,
		"web:b":  false,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("plan = %v, want %v", got, want)
	}
	if plan[0].Tag.Tag != "v5" {
		t.Errorf("plan not sorted newest first: %s", plan[0].Tag.Tag)
	}
}

func TestPlanCleanupKeepZeroStillProtectsInUse(t *testing.T) {
	inUse := NewInUseSet("reg")
	inUse.AddTag("api", "v1", "x")
	plan := PlanCleanup([]RepositoryTag{tag("api", "v1", "d1", 0), tag("api", "v2", "d2", time.Hour)}, inUse, 0)
	if plan[0].Delete || !plan[1].Delete {
		t.Errorf("plan = %+v", plan)
	}
}
