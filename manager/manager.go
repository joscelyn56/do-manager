package manager

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/digitalocean/godo"
)

// newGodoClient builds the API client; tests point it at a fake API.
var newGodoClient = godo.NewFromToken

func Initialize(digitalOceanToken string, registry string, deleteCount int, waitPeriod time.Duration) RegistryManager {
	registryManager := RegistryManager{
		client:      newGodoClient(digitalOceanToken),
		registry:    registry,
		deleteCount: deleteCount,
		waitPeriod:  waitPeriod,
	}

	return registryManager
}

// DeleteTag deletes one tag. The manifest stays until garbage collection runs,
// and only goes then if no other tag points at it.
func (registryManager RegistryManager) DeleteTag(ctx context.Context, repository string, tagName string) error {
	resp, err := registryManager.client.Registry.DeleteTag(ctx, registryManager.registry, repository, tagName)
	if err != nil {
		return err
	}
	if resp != nil && resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusOK {
		return fmt.Errorf("unexpected response %s", resp.Status)
	}
	return nil
}

// GetActiveGarbageCollection reports "Active", "Inactive" (the API answered 404) or
// "Unknown" (any other error). Only "Inactive" makes it safe to start one. It can't
// see DigitalOcean's automatic garbage collection, which the API doesn't report.
func (registryManager RegistryManager) GetActiveGarbageCollection(ctx context.Context) string {
	_, _, err := registryManager.client.Registry.GetGarbageCollection(ctx, registryManager.registry)

	if err == nil {
		return "Active"
	}
	var apiErr *godo.ErrorResponse
	if errors.As(err, &apiErr) && apiErr.Response != nil && apiErr.Response.StatusCode == http.StatusNotFound {
		return "Inactive"
	}
	return "Unknown"
}

// GetAllocatedSubscriptionMemory returns the storage included in the registry subscription, in bytes.
func (registryManager RegistryManager) GetAllocatedSubscriptionMemory(ctx context.Context) (float64, error) {
	subscription, _, err := registryManager.client.Registry.GetSubscription(ctx)
	if err != nil {
		return 0, err
	}
	if subscription == nil || subscription.Tier == nil {
		return 0, nil
	}
	return float64(subscription.Tier.IncludedStorageBytes), nil
}

// ListRepositories lists every repository in the registry.
func (registryManager RegistryManager) ListRepositories(ctx context.Context) ([]Repository, error) {
	options := &godo.TokenListOptions{PerPage: 100}
	var list []Repository

	for {
		repositories, resp, err := registryManager.client.Registry.ListRepositoriesV2(ctx, registryManager.registry, options)
		if err != nil {
			return nil, fmt.Errorf("listing repositories: %w", err)
		}
		for _, r := range repositories {
			list = append(list, Repository{RegistryName: r.RegistryName, Name: r.Name, TagCount: r.TagCount})
		}
		if resp == nil || resp.Links == nil || resp.Links.IsLastPage() {
			return list, nil
		}
		if token, err := resp.Links.NextPageToken(); err == nil && token != "" {
			options.Token = token
			continue
		}
		page, err := resp.Links.CurrentPage()
		if err != nil {
			return nil, fmt.Errorf("listing repositories: %w", err)
		}
		options.Page = page + 1
	}
}

// ListTags lists every tag of a repository.
func (registryManager RegistryManager) ListTags(ctx context.Context, repository string) ([]RepositoryTag, error) {
	options := &godo.ListOptions{Page: 1, PerPage: 100}
	var list []RepositoryTag

	for {
		tags, resp, err := registryManager.client.Registry.ListRepositoryTags(ctx, registryManager.registry, repository, options)
		if err != nil {
			return nil, fmt.Errorf("listing tags of %s: %w", repository, err)
		}
		for _, t := range tags {
			list = append(list, RepositoryTag{
				RegistryName:        t.RegistryName,
				Repository:          t.Repository,
				Tag:                 t.Tag,
				ManifestDigest:      t.ManifestDigest,
				CompressedSizeBytes: t.CompressedSizeBytes,
				SizeBytes:           t.SizeBytes,
				UpdatedAt:           t.UpdatedAt,
			})
		}
		if resp == nil || resp.Links == nil || resp.Links.IsLastPage() {
			return list, nil
		}
		page, err := resp.Links.CurrentPage()
		if err != nil {
			return nil, fmt.Errorf("listing tags of %s: %w", repository, err)
		}
		options.Page = page + 1
	}
}

// latestPush returns when the newest image in the registry was pushed, by the registry's clock.
func (registryManager RegistryManager) latestPush(ctx context.Context) (time.Time, error) {
	options := &godo.TokenListOptions{PerPage: 100}
	var latest time.Time

	for {
		repositories, resp, err := registryManager.client.Registry.ListRepositoriesV2(ctx, registryManager.registry, options)
		if err != nil {
			return time.Time{}, err
		}
		for _, repo := range repositories {
			if repo.LatestManifest != nil && repo.LatestManifest.UpdatedAt.After(latest) {
				latest = repo.LatestManifest.UpdatedAt
			}
		}
		if resp == nil || resp.Links == nil || resp.Links.IsLastPage() {
			return latest, nil
		}
		token, err := resp.Links.NextPageToken()
		if err != nil || token == "" {
			return latest, nil
		}
		options.Token = token
	}
}

// maxPushPoll is the longest time between checks for a push during the quiet period.
const maxPushPoll = 30 * time.Second

// WaitForQuietPeriod waits for the configured wait period and returns true when it's
// safe to start GC. It returns false as soon as it sees an image pushed since the wait
// began, because the run that push leads to will start GC instead, or when the context
// is cancelled. Pushes are compared with the newest one at the start of the wait, not
// with the local clock, so a push that led to this run doesn't count as new and clock
// differences don't matter.
//
// Progress goes to out — the run's writer — so the daemon's logger and tests see it
// like the rest of the run's output instead of it leaking to the process's stdout.
// A nil out falls back to stdout, the behaviour before the writer was passed in.
func (registryManager RegistryManager) WaitForQuietPeriod(ctx context.Context, out io.Writer) bool {
	if registryManager.waitPeriod == 0 {
		return true
	}
	if out == nil {
		out = os.Stdout
	}

	poll := registryManager.waitPeriod / 2
	if poll > maxPushPoll {
		poll = maxPushPoll
	}

	fmt.Fprintf(out, "Waiting for quiet period (%s with no new pushes) before starting garbage collection...\n", registryManager.waitPeriod)

	var baseline, deadline time.Time
	for first := true; ; {
		if ctx.Err() != nil {
			return false
		}
		latest, err := registryManager.latestPush(ctx)
		switch {
		case err != nil:
			// Never start on an unanswered check: the wait goes on until one succeeds.
			fmt.Fprintf(out, "Error checking push activity: %v, retrying...\n", err)
		case first:
			first = false
			baseline, deadline = latest, time.Now().Add(registryManager.waitPeriod)
		case latest.After(baseline):
			fmt.Fprintln(out, "A new image was pushed, so garbage collection is left to the next run. This run is complete.")
			return false
		case !time.Now().Before(deadline):
			fmt.Fprintln(out, "No new pushes. Safe to start garbage collection.")
			return true
		}

		sleep := poll
		if left := time.Until(deadline); !first && left > 0 && left < sleep {
			sleep = left
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(sleep):
		}
	}
}

// leftoverGCInterval is how recently garbage collection may have run for untagged
// manifests not to be worth another. Below a day, so a nightly schedule isn't skipped.
const leftoverGCInterval = 20 * time.Hour

// needsLeftoverGC reports whether the registry holds untagged manifests and hasn't had
// a garbage collection lately. The time limit matters because multi-platform images
// always show untagged manifests, which garbage collection rightly keeps.
func (registryManager RegistryManager) needsLeftoverGC(ctx context.Context) (bool, error) {
	collections, _, err := registryManager.client.Registry.ListGarbageCollections(ctx, registryManager.registry, &godo.ListOptions{PerPage: 100})
	if err != nil {
		return false, err
	}
	for _, gc := range collections {
		if time.Since(gc.CreatedAt) < leftoverGCInterval {
			return false, nil
		}
	}
	repositories, err := registryManager.ListRepositories(ctx)
	if err != nil {
		return false, err
	}
	for _, r := range repositories {
		options := &godo.ListOptions{Page: 1, PerPage: 100}
		for {
			manifests, resp, err := registryManager.client.Registry.ListRepositoryManifests(ctx, registryManager.registry, r.Name, options)
			if err != nil {
				return false, err
			}
			for _, m := range manifests {
				if len(m.Tags) == 0 {
					return true, nil
				}
			}
			if resp == nil || resp.Links == nil || resp.Links.IsLastPage() {
				break
			}
			options.Page++
		}
	}
	return false, nil
}

func (registryManager RegistryManager) StartGarbageCollection(ctx context.Context) (string, error) {
	request := &godo.StartGarbageCollectionRequest{
		Type: "untagged manifests and unreferenced blobs",
	}
	gc, _, err := registryManager.client.Registry.StartGarbageCollection(ctx, registryManager.registry, request)
	if err != nil {
		return "", err
	}

	return gc.Status, nil
}
