package jiraclient

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

const atlassianGatewayHost = "api.atlassian.com"
const atlassianGatewayPrefix = "/ex/jira/"

// tenantInfo is the body of a site's /_edge/tenant_info endpoint.
type tenantInfo struct {
	CloudID string `json:"cloudId"`
}

// CloudID returns the Atlassian cloudId of the configured site. A base URL on the API gateway,
// https://api.atlassian.com/ex/jira/<cloudId>, carries the cloudId in its path and needs no request.
// Any other base URL, such as https://my-domain.atlassian.net, is asked for its tenant info.
func (c *Client) CloudID(ctx context.Context) (string, error) {
	if id, ok := cloudIDFromGateway(c.baseURL); ok {
		return id, nil
	}

	req, err := c.NewRequest(ctx, http.MethodGet, "/_edge/tenant_info", nil)
	if err != nil {
		return "", err
	}
	var info tenantInfo
	if err := c.Do(req, &info); err != nil {
		return "", err
	}
	if info.CloudID == "" {
		return "", errors.New("jira tenant info has no cloudId")
	}

	return info.CloudID, nil
}

// cloudIDFromGateway reads the cloudId from an api.atlassian.com/ex/jira/<cloudId> base URL.
func cloudIDFromGateway(baseURL string) (string, bool) {
	parsed, err := url.Parse(baseURL)
	if err != nil || parsed.Host != atlassianGatewayHost || !strings.HasPrefix(parsed.Path, atlassianGatewayPrefix) {
		return "", false
	}
	id, _, _ := strings.Cut(strings.TrimPrefix(parsed.Path, atlassianGatewayPrefix), "/")
	if id == "" {
		return "", false
	}

	return id, true
}

// ProjectID returns the numeric ID of the project with the given key. An unknown key returns an
// error that unwraps to ErrNotFound.
func (c *Client) ProjectID(ctx context.Context, projectKey string) (string, error) {
	key, err := pathSegment(projectKey)
	if err != nil {
		return "", err
	}
	req, err := c.NewRequest(ctx, http.MethodGet, "/rest/api/3/project/"+key, nil)
	if err != nil {
		return "", err
	}

	var project struct {
		ID string `json:"id"`
	}
	if err := c.Do(req, &project); err != nil {
		return "", err
	}
	if project.ID == "" {
		return "", fmt.Errorf("jira project %s has no id", projectKey)
	}

	return project.ID, nil
}
