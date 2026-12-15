package api

import (
	"fmt"
	"net/url"
	"time"
)

type AppService struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Type      string `json:"type"`
	Slug      string `json:"slug"`
	CreatedAt string `json:"createdAt,omitempty"`
	UpdatedAt string `json:"updatedAt,omitempty"`
}

type CreateServiceRequest struct {
	Name string `json:"name"`
	Type string `json:"type"`
	// WorkloadKind: "" (web, default) | "worker". Ortogonal ao Type (source).
	WorkloadKind  string               `json:"workloadKind,omitempty"`
	EnvironmentID string               `json:"environmentId"`
	Source        *ServiceSourceConfig `json:"source,omitempty"`
}

type ServiceSourceConfig struct {
	Repo          string `json:"repo,omitempty"`
	Branch        string `json:"branch,omitempty"`
	Image         string `json:"image,omitempty"`
	RootDirectory string `json:"rootDirectory,omitempty"`
}

func (c *Client) ListServices(projectID string) ([]AppService, error) {
	var services []AppService
	err := c.Get(fmt.Sprintf("/projects/%s/services", projectID), &services)
	if err != nil {
		return nil, err
	}
	return services, nil
}

func (c *Client) CreateService(projectID string, req *CreateServiceRequest) (*AppService, error) {
	var service AppService
	err := c.Post(fmt.Sprintf("/projects/%s/services", projectID), req, &service)
	if err != nil {
		return nil, err
	}
	return &service, nil
}

// DeleteService permanently removes a single service (and its instances,
// deployments, volumes, bucket attachments, K8s resources and domains) without
// touching the rest of the project. The API cancels active deployments and tears
// down cluster resources per environment; if any environment's cleanup fails it
// returns 409 and does NOT delete the service (no drift). Backed by
// DELETE /projects/:projectId/services/:serviceId.
func (c *Client) DeleteService(projectID, serviceID string) error {
	return c.Delete(fmt.Sprintf("/projects/%s/services/%s", projectID, serviceID))
}

// RemoveFromEnvironmentResponse is the body of
// DELETE /projects/:projectId/services/:serviceId/environments/:environmentId.
type RemoveFromEnvironmentResponse struct {
	ServiceID        string `json:"serviceId"`
	EnvironmentID    string `json:"environmentId"`
	RemovedInstances int    `json:"removedInstances"`
}

// removeFromEnvironmentTimeout: a remoção é síncrona no servidor (teardown do
// workload no cluster antes de apagar as linhas) e passa dos 30s padrão quando
// o pod demora a encerrar.
const removeFromEnvironmentTimeout = 5 * time.Minute

// RemoveServiceFromEnvironment removes a service from ONE environment: the API
// tears down its workload, domains, variables, deployments and volumes in that
// environment, then deletes the instance rows. The service and its instances in
// the other environments are kept. Refused (409) when it is the service's last
// environment — that is 'service delete'. force=true skips the managed-database
// consumer check, like the service delete.
func (c *Client) RemoveServiceFromEnvironment(projectID, serviceID, environmentID string, force bool) (*RemoveFromEnvironmentResponse, error) {
	path := fmt.Sprintf("/projects/%s/services/%s/environments/%s",
		url.PathEscape(projectID), url.PathEscape(serviceID), url.PathEscape(environmentID))
	if force {
		path += "?force=true"
	}
	var resp RemoveFromEnvironmentResponse
	if err := c.withTimeout(removeFromEnvironmentTimeout).DeleteJSON(path, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

// CreateBucketAsServiceRequest matches POST /projects/:projectId/buckets/service.
// Buckets live on a different schema than apps/databases: they need a region
// (S3-compatible MinIO is a single region today, but the API requires it),
// and the bucket itself is provisioned in the orchestrator with credentials.
type CreateBucketAsServiceRequest struct {
	Name          string `json:"name"`
	Region        string `json:"region"`
	EnvironmentID string `json:"environmentId"`
}

type CreateBucketAsServiceResponse struct {
	ServiceID string `json:"serviceId"`
	BucketID  string `json:"bucketId"`
	Name      string `json:"name"`
	Region    string `json:"region"`
}

func (c *Client) CreateBucketAsService(projectID string, req *CreateBucketAsServiceRequest) (*CreateBucketAsServiceResponse, error) {
	var resp CreateBucketAsServiceResponse
	err := c.Post(fmt.Sprintf("/projects/%s/buckets/service", projectID), req, &resp)
	if err != nil {
		return nil, err
	}
	return &resp, nil
}
