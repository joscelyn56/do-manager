package manager

import (
	"fmt"
	"sort"
	"strings"
)

// DOCRHost is the host of the DigitalOcean Container Registry.
const DOCRHost = "registry.digitalocean.com"

// ImageRef is a parsed image reference such as
// registry.digitalocean.com/my-registry/api:v1.2@sha256:abc.
type ImageRef struct {
	Host   string
	Path   string
	Tag    string
	Digest string
}

// ParseImageRef parses an image reference as it appears in a pod spec or in a
// container status imageID. A bare digest ("sha256:...") gives a ref with only Digest set.
func ParseImageRef(s string) ImageRef {
	s = strings.TrimSpace(s)
	for _, prefix := range []string{"docker-pullable://", "docker://", "containerd://"} {
		s = strings.TrimPrefix(s, prefix)
	}
	var ref ImageRef
	if i := strings.Index(s, "@"); i >= 0 {
		ref.Digest = s[i+1:]
		s = s[:i]
	} else if strings.HasPrefix(s, "sha256:") {
		ref.Digest = s
		return ref
	}
	if s == "" {
		return ref
	}
	// A tag is a colon after the last slash; a colon before it is a host port.
	if i := strings.LastIndex(s, ":"); i > strings.LastIndex(s, "/") {
		ref.Tag = s[i+1:]
		s = s[:i]
	}
	first, rest, found := strings.Cut(s, "/")
	if found && (strings.ContainsAny(first, ".:") || first == "localhost") {
		ref.Host, ref.Path = first, rest
	} else {
		ref.Host, ref.Path = "docker.io", s
	}
	return ref
}

// DOCRRepository returns the repository name inside registry when the ref
// points at that DigitalOcean registry.
func (r ImageRef) DOCRRepository(registry string) (string, bool) {
	if r.Host != DOCRHost {
		return "", false
	}
	repo, ok := strings.CutPrefix(r.Path, registry+"/")
	if !ok || repo == "" {
		return "", false
	}
	return repo, true
}

// InUseSet records which tags and manifest digests of one registry are in use, and where.
type InUseSet struct {
	registry string
	repos    map[string]*repoUsage
}

type repoUsage struct {
	all     map[string]bool
	tags    map[string]map[string]bool
	digests map[string]map[string]bool
}

func NewInUseSet(registry string) *InUseSet {
	return &InUseSet{registry: registry, repos: map[string]*repoUsage{}}
}

func (s *InUseSet) repo(name string) *repoUsage {
	u, ok := s.repos[name]
	if !ok {
		u = &repoUsage{all: map[string]bool{}, tags: map[string]map[string]bool{}, digests: map[string]map[string]bool{}}
		s.repos[name] = u
	}
	return u
}

func addWhere(m map[string]map[string]bool, key, where string) {
	if m[key] == nil {
		m[key] = map[string]bool{}
	}
	m[key][where] = true
}

// AddRepository marks every tag of repository as in use by where.
func (s *InUseSet) AddRepository(repository, where string) {
	if repository == "" {
		return
	}
	s.repo(repository).all[where] = true
}

// AddTag marks repository:tag as in use by where.
func (s *InUseSet) AddTag(repository, tag, where string) {
	if repository == "" || tag == "" {
		return
	}
	addWhere(s.repo(repository).tags, tag, where)
}

// AddDigest marks repository@digest as in use by where.
func (s *InUseSet) AddDigest(repository, digest, where string) {
	if repository == "" || digest == "" {
		return
	}
	addWhere(s.repo(repository).digests, digest, where)
}

// AddImage records an image reference from a workload. imageID is the resolved
// reference a container runtime reports (it may be empty); it pins the exact
// manifest even when the tag has since moved to a newer image.
// Images from other registries are ignored.
func (s *InUseSet) AddImage(image, imageID, where string) {
	ref := ParseImageRef(image)
	repo, isOurs := ref.DOCRRepository(s.registry)
	if isOurs {
		switch {
		case ref.Tag != "":
			s.AddTag(repo, ref.Tag, where)
		case ref.Digest == "":
			s.AddTag(repo, "latest", where)
		}
		s.AddDigest(repo, ref.Digest, where)
	}
	if imageID == "" {
		return
	}
	id := ParseImageRef(imageID)
	if id.Digest == "" {
		return
	}
	if idRepo, ok := id.DOCRRepository(s.registry); ok {
		s.AddDigest(idRepo, id.Digest, where)
	} else if id.Path == "" && isOurs {
		s.AddDigest(repo, id.Digest, where)
	}
}

// Lookup reports whether a tag is in use, by its name or by its manifest digest,
// and lists where.
func (s *InUseSet) Lookup(t RepositoryTag) (bool, []string) {
	u, ok := s.repos[t.Repository]
	if !ok {
		return false, nil
	}
	where := map[string]bool{}
	for w := range u.all {
		where[w] = true
	}
	for w := range u.tags[t.Tag] {
		where[w] = true
	}
	if t.ManifestDigest != "" {
		for w := range u.digests[t.ManifestDigest] {
			where[w] = true
		}
	}
	if len(where) == 0 {
		return false, nil
	}
	list := make([]string, 0, len(where))
	for w := range where {
		list = append(list, w)
	}
	sort.Strings(list)
	return true, list
}

// InUseEntry is one in-use reference, for listing.
type InUseEntry struct {
	Reference string
	Where     []string
}

// Entries lists every recorded reference, sorted.
func (s *InUseSet) Entries() []InUseEntry {
	var out []InUseEntry
	for repo, u := range s.repos {
		if len(u.all) > 0 {
			out = append(out, InUseEntry{repo + " (every tag)", sortedKeys(u.all)})
		}
		for tag, w := range u.tags {
			out = append(out, InUseEntry{fmt.Sprintf("%s:%s", repo, tag), sortedKeys(w)})
		}
		for digest, w := range u.digests {
			out = append(out, InUseEntry{fmt.Sprintf("%s@%s", repo, digest), sortedKeys(w)})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Reference < out[j].Reference })
	return out
}

// Len is the number of recorded references.
func (s *InUseSet) Len() int {
	n := 0
	for _, u := range s.repos {
		n += len(u.tags) + len(u.digests)
		if len(u.all) > 0 {
			n++
		}
	}
	return n
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
