package manager

import (
	"encoding/json"
	"testing"

	"github.com/digitalocean/godo"
)

const kubeFixture = `{"items":[
 {"metadata":{"name":"api-7d9","namespace":"prod"},
  "spec":{"containers":[{"image":"registry.digitalocean.com/reg/api:v7"}],
          "initContainers":[{"image":"registry.digitalocean.com/reg/migrate:v7"}]},
  "status":{"phase":"Running","containerStatuses":[
     {"image":"registry.digitalocean.com/reg/api:v7","imageID":"registry.digitalocean.com/reg/api@sha256:running"}]}},
 {"metadata":{"name":"done","namespace":"prod"},
  "spec":{"containers":[{"image":"registry.digitalocean.com/reg/finished:v1"}]},
  "status":{"phase":"Succeeded"}}
]}`

func decodeItems(t *testing.T, s string) []kubeObject {
	t.Helper()
	var l kubeList
	if err := json.Unmarshal([]byte(s), &l); err != nil {
		t.Fatal(err)
	}
	return l.Items
}

func used(s *InUseSet, repo, tagName, digest string) bool {
	u, _ := s.Lookup(RepositoryTag{Repository: repo, Tag: tagName, ManifestDigest: digest})
	return u
}

func TestCollectKubePods(t *testing.T) {
	s := NewInUseSet("reg")
	for _, o := range decodeItems(t, kubeFixture) {
		collectKubeObject(s, "Pod", o, "prod", false)
	}
	if !used(s, "api", "v7", "") || !used(s, "migrate", "v7", "") {
		t.Error("running pod images not recorded")
	}
	if !used(s, "api", "older-tag", "sha256:running") {
		t.Error("running digest not recorded")
	}
	if used(s, "finished", "v1", "") {
		t.Error("finished pod should not protect its image")
	}
}

func TestCollectKubeWorkloads(t *testing.T) {
	objs := map[string]string{
		"Deployment": `{"metadata":{"name":"api","namespace":"prod"},"spec":{"replicas":0,"template":{"spec":{"containers":[{"image":"registry.digitalocean.com/reg/api:scaled-to-zero"}]}}}}`,
		"CronJob":    `{"metadata":{"name":"nightly","namespace":"prod"},"spec":{"jobTemplate":{"spec":{"template":{"spec":{"containers":[{"image":"registry.digitalocean.com/reg/report:v2"}]}}}}}}`,
		"ReplicaSet": `{"metadata":{"name":"api-old","namespace":"prod"},"spec":{"replicas":0,"template":{"spec":{"containers":[{"image":"registry.digitalocean.com/reg/api:v6"}]}}}}`,
		"Job":        `{"metadata":{"name":"once","namespace":"prod"},"spec":{"template":{"spec":{"containers":[{"image":"registry.digitalocean.com/reg/once:v1"}]}}},"status":{"completionTime":"2026-01-01T00:00:00Z"}}`,
	}
	collect := func(keepRollback bool) *InUseSet {
		s := NewInUseSet("reg")
		for kind, raw := range objs {
			var o kubeObject
			if err := json.Unmarshal([]byte(raw), &o); err != nil {
				t.Fatal(err)
			}
			collectKubeObject(s, kind, o, "prod", keepRollback)
		}
		return s
	}
	s := collect(false)
	if !used(s, "api", "scaled-to-zero", "") {
		t.Error("a deployment scaled to zero still needs its image")
	}
	if !used(s, "report", "v2", "") {
		t.Error("cronjob image not recorded")
	}
	if used(s, "api", "v6", "") {
		t.Error("old replicaset protected without keep_rollback_history")
	}
	if used(s, "once", "v1", "") {
		t.Error("completed job protected")
	}
	if !used(collect(true), "api", "v6", "") {
		t.Error("old replicaset not protected with keep_rollback_history")
	}
}

func TestCollectApp(t *testing.T) {
	docr := func(repo, tag string) *godo.ImageSourceSpec {
		return &godo.ImageSourceSpec{RegistryType: godo.ImageSourceSpecRegistryType_DOCR, Repository: repo, Tag: tag}
	}
	app := &godo.App{
		ID: "a1",
		Spec: &godo.AppSpec{
			Name:     "web",
			Services: []*godo.AppServiceSpec{{Name: "api", Image: docr("api", "latest")}},
			Workers:  []*godo.AppWorkerSpec{{Name: "q", Image: docr("worker", "v3")}},
			Jobs: []*godo.AppJobSpec{{Name: "hub", Image: &godo.ImageSourceSpec{
				RegistryType: godo.ImageSourceSpecRegistryType_DockerHub, Registry: "library", Repository: "api", Tag: "dockerhub"}}},
		},
		ActiveDeployment: &godo.Deployment{CauseDetails: &godo.DeploymentCauseDetails{
			DOCRPush: &godo.DeploymentCauseDetailsDOCRPush{Repository: "api", Tag: "latest", ImageDigest: "sha256:live"}}},
	}
	recent := []*godo.Deployment{
		{ID: "d3", Phase: godo.DeploymentPhase_Error, Spec: &godo.AppSpec{Services: []*godo.AppServiceSpec{{Image: docr("api", "broken")}}}},
		{ID: "d2", Phase: godo.DeploymentPhase_Superseded, Spec: &godo.AppSpec{Services: []*godo.AppServiceSpec{{Image: docr("api", "v2")}}}},
		{ID: "d1", Phase: godo.DeploymentPhase_Superseded, Spec: &godo.AppSpec{Services: []*godo.AppServiceSpec{{Image: docr("api", "v1")}}}},
	}
	s := NewInUseSet("reg")
	collectApp(s, app, recent, 1)

	if !used(s, "api", "latest", "") || !used(s, "worker", "v3", "") {
		t.Error("spec images not recorded")
	}
	if !used(s, "api", "previous-latest", "sha256:live") {
		t.Error("deployed digest not recorded")
	}
	if !used(s, "api", "v2", "") {
		t.Error("last good deployment not protected")
	}
	if used(s, "api", "v1", "") || used(s, "api", "broken", "") {
		t.Error("deployment history beyond the limit, or a failed deployment, was protected")
	}
	if used(s, "api", "dockerhub", "") {
		t.Error("an image from another registry was recorded")
	}
}
