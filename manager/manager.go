package manager

import (
	"context"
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

func (registryManager RegistryManager) GetActiveGarbageCollection(ctx context.Context) string {
	_, _, err := registryManager.client.Registry.GetGarbageCollection(ctx, registryManager.registry)

	if err != nil {
		return "Inactive"
	}

	return "Active"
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

// HasRecentPushActivity checks if any image was pushed within the given duration.
func (registryManager RegistryManager) HasRecentPushActivity(ctx context.Context, since time.Duration) (bool, error) {
	options := &godo.TokenListOptions{PerPage: 100}
	cutoff := time.Now().Add(-since)

	for {
		repositories, resp, err := registryManager.client.Registry.ListRepositoriesV2(ctx, registryManager.registry, options)
		if err != nil {
			return false, err
		}
		for _, repo := range repositories {
			if repo.LatestManifest != nil && repo.LatestManifest.UpdatedAt.After(cutoff) {
				return true, nil
			}
		}
		if resp == nil || resp.Links == nil || resp.Links.IsLastPage() {
			return false, nil
		}
		token, err := resp.Links.NextPageToken()
		if err != nil || token == "" {
			return false, nil
		}
		options.Token = token
	}
}

// WaitForQuietPeriod waits until no new images have been pushed for the configured
// wait period. It polls at half the wait period interval. Returns true if it's safe
// to start GC, false if the context was cancelled.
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

	pollInterval := registryManager.waitPeriod / 2
	if pollInterval < 30*time.Second {
		pollInterval = 30 * time.Second
	}

	fmt.Fprintf(out, "Waiting for quiet period (%s with no new pushes) before starting garbage collection...\n", registryManager.waitPeriod)

	for {
		select {
		case <-ctx.Done():
			return false
		case <-time.After(pollInterval):
			active, err := registryManager.HasRecentPushActivity(ctx, registryManager.waitPeriod)
			if err != nil {
				fmt.Fprintf(out, "Error checking push activity: %v, retrying...\n", err)
				continue
			}
			if !active {
				fmt.Fprintln(out, "No recent push activity detected. Safe to start garbage collection.")
				return true
			}
			fmt.Fprintln(out, "Recent push activity detected, waiting...")
		}
	}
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
