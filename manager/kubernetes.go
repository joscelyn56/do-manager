package manager

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/digitalocean/godo"
)

// kubeResource is a workload kind that can reference images.
type kubeResource struct {
	apiPrefix string
	plural    string
	kind      string
}

var kubeResources = []kubeResource{
	{"/api/v1", "pods", "Pod"},
	{"/apis/apps/v1", "deployments", "Deployment"},
	{"/apis/apps/v1", "statefulsets", "StatefulSet"},
	{"/apis/apps/v1", "daemonsets", "DaemonSet"},
	{"/apis/apps/v1", "replicasets", "ReplicaSet"},
	{"/apis/batch/v1", "jobs", "Job"},
	{"/apis/batch/v1", "cronjobs", "CronJob"},
}

type kubeContainer struct {
	Image string `json:"image"`
}

type kubePodSpec struct {
	Containers          []kubeContainer `json:"containers"`
	InitContainers      []kubeContainer `json:"initContainers"`
	EphemeralContainers []kubeContainer `json:"ephemeralContainers"`
}

type kubeContainerStatus struct {
	Image   string `json:"image"`
	ImageID string `json:"imageID"`
}

type kubeCondition struct {
	Type   string `json:"type"`
	Status string `json:"status"`
}

// kubeObject holds the fields of any workload kind that matter here.
type kubeObject struct {
	Metadata struct {
		Name      string `json:"name"`
		Namespace string `json:"namespace"`
	} `json:"metadata"`
	Spec struct {
		kubePodSpec
		Replicas *int32 `json:"replicas"`
		Template *struct {
			Spec kubePodSpec `json:"spec"`
		} `json:"template"`
		JobTemplate *struct {
			Spec struct {
				Template struct {
					Spec kubePodSpec `json:"spec"`
				} `json:"template"`
			} `json:"spec"`
		} `json:"jobTemplate"`
	} `json:"spec"`
	Status struct {
		Phase                      string                `json:"phase"`
		CompletionTime             *string               `json:"completionTime"`
		Conditions                 []kubeCondition       `json:"conditions"`
		ContainerStatuses          []kubeContainerStatus `json:"containerStatuses"`
		InitContainerStatuses      []kubeContainerStatus `json:"initContainerStatuses"`
		EphemeralContainerStatuses []kubeContainerStatus `json:"ephemeralContainerStatuses"`
	} `json:"status"`
}

type kubeList struct {
	Metadata struct {
		Continue string `json:"continue"`
	} `json:"metadata"`
	Items []kubeObject `json:"items"`
}

func addPodSpec(set *InUseSet, spec kubePodSpec, where string) {
	for _, group := range [][]kubeContainer{spec.Containers, spec.InitContainers, spec.EphemeralContainers} {
		for _, c := range group {
			set.AddImage(c.Image, "", where)
		}
	}
}

// collectKubeObject records the images one workload object uses.
// Finished pods and jobs are skipped: whatever owns them is checked on its own.
// Scaled-down ReplicaSets (old rollout revisions) count only with keepRollback.
func collectKubeObject(set *InUseSet, kind string, obj kubeObject, cluster string, keepRollback bool) {
	where := fmt.Sprintf("cluster %s: %s/%s/%s", cluster, obj.Metadata.Namespace, kind, obj.Metadata.Name)
	switch kind {
	case "Pod":
		if obj.Status.Phase == "Succeeded" || obj.Status.Phase == "Failed" {
			return
		}
		addPodSpec(set, obj.Spec.kubePodSpec, where)
		for _, group := range [][]kubeContainerStatus{obj.Status.ContainerStatuses, obj.Status.InitContainerStatuses, obj.Status.EphemeralContainerStatuses} {
			for _, st := range group {
				set.AddImage(st.Image, st.ImageID, where)
			}
		}
		return
	case "ReplicaSet":
		if !keepRollback && obj.Spec.Replicas != nil && *obj.Spec.Replicas == 0 {
			return
		}
	case "Job":
		if obj.Status.CompletionTime != nil {
			return
		}
		for _, c := range obj.Status.Conditions {
			if (c.Type == "Complete" || c.Type == "Failed") && c.Status == "True" {
				return
			}
		}
	case "CronJob":
		if obj.Spec.JobTemplate != nil {
			addPodSpec(set, obj.Spec.JobTemplate.Spec.Template.Spec, where)
		}
		return
	}
	if obj.Spec.Template != nil {
		addPodSpec(set, obj.Spec.Template.Spec, where)
	}
}

// kubeClient is a minimal read-only Kubernetes API client.
type kubeClient struct {
	server string
	token  string
	http   *http.Client
}

func newKubeClient(creds *godo.KubernetesClusterCredentials) (*kubeClient, error) {
	tlsConfig := &tls.Config{MinVersion: tls.VersionTLS12}
	if len(creds.CertificateAuthorityData) > 0 {
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(creds.CertificateAuthorityData) {
			return nil, errors.New("cluster CA certificate could not be read")
		}
		tlsConfig.RootCAs = pool
	}
	if len(creds.ClientCertificateData) > 0 && len(creds.ClientKeyData) > 0 {
		cert, err := tls.X509KeyPair(creds.ClientCertificateData, creds.ClientKeyData)
		if err != nil {
			return nil, fmt.Errorf("cluster client certificate: %w", err)
		}
		tlsConfig.Certificates = []tls.Certificate{cert}
	}
	return &kubeClient{
		server: strings.TrimRight(creds.Server, "/"),
		token:  creds.Token,
		http: &http.Client{
			Timeout:   60 * time.Second,
			Transport: &http.Transport{TLSClientConfig: tlsConfig, Proxy: http.ProxyFromEnvironment},
		},
	}, nil
}

// list returns every object of resource in namespace ("" for all namespaces), following pagination.
func (k *kubeClient) list(ctx context.Context, res kubeResource, namespace string) ([]kubeObject, error) {
	path := res.apiPrefix + "/" + res.plural
	if namespace != "" {
		path = res.apiPrefix + "/namespaces/" + url.PathEscape(namespace) + "/" + res.plural
	}
	var all []kubeObject
	cont := ""
	for {
		q := url.Values{"limit": {"500"}}
		if cont != "" {
			q.Set("continue", cont)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, k.server+path+"?"+q.Encode(), nil)
		if err != nil {
			return nil, err
		}
		if k.token != "" {
			req.Header.Set("Authorization", "Bearer "+k.token)
		}
		req.Header.Set("Accept", "application/json")
		resp, err := k.http.Do(req)
		if err != nil {
			return nil, err
		}
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			return nil, err
		}
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("listing %s: %s: %s", res.plural, resp.Status, strings.TrimSpace(string(body)))
		}
		var page kubeList
		if err := json.Unmarshal(body, &page); err != nil {
			return nil, fmt.Errorf("listing %s: %w", res.plural, err)
		}
		all = append(all, page.Items...)
		if page.Metadata.Continue == "" {
			return all, nil
		}
		cont = page.Metadata.Continue
	}
}

// collectCluster records every image the workloads of a cluster use.
func collectCluster(ctx context.Context, k *kubeClient, set *InUseSet, src ClusterSource, keepRollback bool) error {
	namespaces := src.Namespaces
	if len(namespaces) == 0 {
		namespaces = []string{""}
	}
	for _, ns := range namespaces {
		for _, res := range kubeResources {
			items, err := k.list(ctx, res, ns)
			if err != nil {
				return err
			}
			for _, obj := range items {
				collectKubeObject(set, res.kind, obj, src.Name, keepRollback)
			}
		}
	}
	return nil
}

// resolveClusterID finds a DOKS cluster by ID or name.
func (registryManager RegistryManager) resolveClusterID(ctx context.Context, nameOrID string) (string, error) {
	opts := &godo.ListOptions{Page: 1, PerPage: 200}
	for {
		clusters, resp, err := registryManager.client.Kubernetes.List(ctx, opts)
		if err != nil {
			return "", err
		}
		for _, c := range clusters {
			if c.ID == nameOrID || c.Name == nameOrID {
				return c.ID, nil
			}
		}
		if resp == nil || resp.Links == nil || resp.Links.IsLastPage() {
			return "", fmt.Errorf("no Kubernetes cluster named %q in this DigitalOcean account", nameOrID)
		}
		opts.Page++
	}
}

// CollectClusterImages records the images used by a DigitalOcean Kubernetes cluster.
func (registryManager RegistryManager) CollectClusterImages(ctx context.Context, set *InUseSet, src ClusterSource, keepRollback bool) error {
	id, err := registryManager.resolveClusterID(ctx, src.Name)
	if err != nil {
		return err
	}
	expiry := 600
	creds, _, err := registryManager.client.Kubernetes.GetCredentials(ctx, id, &godo.KubernetesClusterCredentialsGetRequest{ExpirySeconds: &expiry})
	if err != nil {
		return fmt.Errorf("getting credentials: %w", err)
	}
	k, err := newKubeClient(creds)
	if err != nil {
		return err
	}
	return collectCluster(ctx, k, set, src, keepRollback)
}
