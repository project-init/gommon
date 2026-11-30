package jiraclient

import (
	"context"
	"errors"
	"net/http"
	"testing"

	gerror "github.com/project-init/gommon/pkg/errors"
)

type failingTransport struct{ t *testing.T }

func (f failingTransport) RoundTrip(*http.Request) (*http.Response, error) {
	f.t.Errorf("an api.atlassian.com/ex/jira base URL must not send a request")
	return nil, errors.New("unexpected request")
}

func TestCloudIDFromGatewayBaseURLMakesNoRequest(t *testing.T) {
	for _, baseURL := range []string{
		"https://api.atlassian.com/ex/jira/cloud-123",
		"https://api.atlassian.com/ex/jira/cloud-123/",
	} {
		client := NewClient(&http.Client{Transport: failingTransport{t}}, baseURL, "user@example.com", "token")

		cloudID, err := client.CloudID(context.Background())
		if err != nil || cloudID != "cloud-123" {
			t.Fatalf("%s: cloudID = %q, err = %v; want cloud-123", baseURL, cloudID, err)
		}
	}
}

func TestCloudIDFromSiteReadsTenantInfo(t *testing.T) {
	client, requests := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"cloudId":"cloud-456"}`))
	})

	cloudID, err := client.CloudID(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if cloudID != "cloud-456" {
		t.Fatalf("cloudID = %q, want cloud-456", cloudID)
	}
	if got := (*requests)[0]; got.method != http.MethodGet || got.path != "/_edge/tenant_info" {
		t.Fatalf("request = %+v", got)
	}
}

func TestCloudIDWithoutAnIDIsAnError(t *testing.T) {
	client, _ := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{}`))
	})

	if _, err := client.CloudID(context.Background()); err == nil {
		t.Fatal("want an error for tenant info without a cloudId")
	}
}

func TestProjectIDReturnsTheNumericID(t *testing.T) {
	client, requests := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"id":"10042","key":"INIT"}`))
	})

	id, err := client.ProjectID(context.Background(), "INIT")
	if err != nil {
		t.Fatal(err)
	}
	if id != "10042" {
		t.Fatalf("id = %q, want 10042", id)
	}
	if got := (*requests)[0]; got.method != http.MethodGet || got.path != "/rest/api/3/project/INIT" {
		t.Fatalf("request = %+v", got)
	}
}

func TestProjectIDForAnUnknownKeyUnwrapsToErrNotFound(t *testing.T) {
	client, _ := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	})

	_, err := client.ProjectID(context.Background(), "NOPE")
	if !errors.Is(err, gerror.ErrNotFound) {
		t.Fatalf("err = %v, want not found", err)
	}
}

func TestProjectIDRejectsAnEmptyKeyWithoutARequest(t *testing.T) {
	client, requests := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"id":"1"}`))
	})

	if _, err := client.ProjectID(context.Background(), ""); err == nil {
		t.Fatal("want an error for an empty key")
	}
	if len(*requests) != 0 {
		t.Fatalf("requests = %+v, want none", *requests)
	}
}
