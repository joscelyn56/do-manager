package manager

import (
	"context"
	"fmt"

	"github.com/digitalocean/godo"
)

func addImageSpec(set *InUseSet, img *godo.ImageSourceSpec, where string) {
	if img == nil || img.RegistryType != godo.ImageSourceSpecRegistryType_DOCR || img.Repository == "" {
		return
	}
	switch {
	case img.Digest != "":
		set.AddDigest(img.Repository, img.Digest, where)
	case img.Tag != "":
		set.AddTag(img.Repository, img.Tag, where)
	default:
		set.AddTag(img.Repository, "latest", where)
	}
}

func addAppSpec(set *InUseSet, spec *godo.AppSpec, where string) {
	if spec == nil {
		return
	}
	for _, s := range spec.Services {
		addImageSpec(set, s.Image, fmt.Sprintf("%s service %s", where, s.Name))
	}
	for _, w := range spec.Workers {
		addImageSpec(set, w.Image, fmt.Sprintf("%s worker %s", where, w.Name))
	}
	for _, j := range spec.Jobs {
		addImageSpec(set, j.Image, fmt.Sprintf("%s job %s", where, j.Name))
	}
}

// addAppDeployment records the images of one deployment, including the exact
// digest App Platform pulled when the deployment came from a registry push.
func addAppDeployment(set *InUseSet, d *godo.Deployment, where string) {
	if d == nil {
		return
	}
	addAppSpec(set, d.Spec, where)
	if d.CauseDetails != nil && d.CauseDetails.DOCRPush != nil {
		push := d.CauseDetails.DOCRPush
		set.AddTag(push.Repository, push.Tag, where)
		set.AddDigest(push.Repository, push.ImageDigest, where)
	}
}

// collectApp records the images an app uses: its current spec, its active,
// pending and in-progress deployments, and its last `history` deployments.
func collectApp(set *InUseSet, app *godo.App, recent []*godo.Deployment, history int) {
	name := app.ID
	if app.Spec != nil && app.Spec.Name != "" {
		name = app.Spec.Name
	}
	where := "app " + name
	addAppSpec(set, app.Spec, where)
	addAppDeployment(set, app.ActiveDeployment, where+" (active)")
	addAppDeployment(set, app.InProgressDeployment, where+" (deploying)")
	addAppDeployment(set, app.PendingDeployment, where+" (pending)")
	kept := 0
	for _, d := range recent {
		if kept >= history {
			break
		}
		if d.Phase == godo.DeploymentPhase_Error || d.Phase == godo.DeploymentPhase_Canceled {
			continue
		}
		addAppDeployment(set, d, fmt.Sprintf("%s (deployment %s)", where, d.ID))
		kept++
	}
}

func (registryManager RegistryManager) resolveApp(ctx context.Context, nameOrID string) (*godo.App, error) {
	opts := &godo.ListOptions{Page: 1, PerPage: 100}
	for {
		apps, resp, err := registryManager.client.Apps.List(ctx, opts)
		if err != nil {
			return nil, err
		}
		for _, a := range apps {
			if a.ID == nameOrID || (a.Spec != nil && a.Spec.Name == nameOrID) {
				return a, nil
			}
		}
		if resp == nil || resp.Links == nil || resp.Links.IsLastPage() {
			return nil, fmt.Errorf("no App Platform app named %q in this DigitalOcean account", nameOrID)
		}
		opts.Page++
	}
}

// CollectAppImages records the images used by a DigitalOcean App Platform app.
func (registryManager RegistryManager) CollectAppImages(ctx context.Context, set *InUseSet, src AppSource, history int) error {
	app, err := registryManager.resolveApp(ctx, src.Name)
	if err != nil {
		return err
	}
	// The list endpoint can leave fields out; fetch the full app.
	full, _, err := registryManager.client.Apps.Get(ctx, app.ID)
	if err != nil {
		return err
	}
	var recent []*godo.Deployment
	if history > 0 {
		// Ask for extra deployments because failed and cancelled ones are skipped.
		recent, _, err = registryManager.client.Apps.ListDeployments(ctx, app.ID, &godo.ListOptions{Page: 1, PerPage: history * 3})
		if err != nil {
			return fmt.Errorf("listing deployments: %w", err)
		}
	}
	collectApp(set, full, recent, history)
	return nil
}
