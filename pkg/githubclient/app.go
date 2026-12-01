package githubclient

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/bradleyfalzon/ghinstallation/v2"
	gh "github.com/google/go-github/v74/github"
)

// tokenRenewal is how long before its expiry an installation token is replaced.
const tokenRenewal = time.Minute

// NewApp returns a client that authenticates as the GitHub App itself, with a JWT signed by
// privateKey, a PEM-encoded RSA key. Use it for App endpoints, such as GET /app and
// GET /repos/{owner}/{repo}/installation. Each attempt signs a new JWT. baseURL and opts work as
// they do for New.
func NewApp(appID int64, privateKey []byte, baseURL string, opts ...Option) (*gh.Client, error) {
	return newApp(appID, privateKey, baseURL, collect(opts).transport())
}

func newApp(appID int64, privateKey []byte, baseURL string, transport *retryTransport) (*gh.Client, error) {
	app, err := ghinstallation.NewAppsTransport(http.DefaultTransport, appID, privateKey)
	if err != nil {
		return nil, fmt.Errorf("githubclient: github app: %w", err)
	}
	transport.base = app
	return newClient("", baseURL, transport)
}

// Installation authenticates as one installation of a GitHub App. Its REST client and Token share
// one installation access token.
type Installation struct {
	// Client calls the REST API with the installation's token. It retries as New describes, and
	// each attempt sends the token Token returns at that moment.
	Client *gh.Client

	app     *gh.Client
	id      int64
	options *gh.InstallationTokenOptions

	// gate holds one slot, taken while a caller reads or mints the token. Unlike a mutex, a caller
	// waiting for it can give up when its context ends, while another caller's mint waits out a
	// rate limit.
	gate      chan struct{}
	token     string
	expiresAt time.Time
}

// NewInstallation returns an Installation for installationID of the App appID. It mints tokens
// through a NewApp client, with a JWT signed by privateKey, a PEM-encoded RSA key. permissions
// limits what each token may do; nil asks for every permission the installation has. baseURL and
// opts work as they do for New, for both the REST client and minting, so a GitHub Enterprise
// Server baseURL serves both.
func NewInstallation(appID, installationID int64, privateKey []byte, baseURL string, permissions *gh.InstallationPermissions, opts ...Option) (*Installation, error) {
	return newInstallation(appID, installationID, privateKey, baseURL, permissions, collect(opts).transport)
}

// newInstallation builds the App client and the REST client on separate transports from
// transport, so each keeps its own rate-limit hold.
func newInstallation(appID, installationID int64, privateKey []byte, baseURL string, permissions *gh.InstallationPermissions, transport func() *retryTransport) (*Installation, error) {
	app, err := newApp(appID, privateKey, baseURL, transport())
	if err != nil {
		return nil, err
	}
	installation := &Installation{
		app:     app,
		id:      installationID,
		options: &gh.InstallationTokenOptions{Permissions: permissions},
		gate:    make(chan struct{}, 1),
	}
	api := transport()
	api.token = installation.Token
	if installation.Client, err = newClient("", baseURL, api); err != nil {
		return nil, err
	}
	return installation, nil
}

// Token returns the installation access token that Client sends, for git over HTTPS with the user
// x-access-token. It mints a token on first use and again when the cached one has a minute or
// less left, and otherwise returns the cached one. Minting retries, waits, and fails as New
// describes. A call that waits for another call's mint returns ctx.Err() if ctx ends first.
func (i *Installation) Token(ctx context.Context) (string, error) {
	select {
	case i.gate <- struct{}{}:
	case <-ctx.Done():
		return "", ctx.Err()
	}
	defer func() { <-i.gate }()
	if time.Until(i.expiresAt) > tokenRenewal { // a zero expiresAt, before the first mint, is long past
		return i.token, nil
	}
	minted, _, err := i.app.Apps.CreateInstallationToken(ctx, i.id, i.options)
	if err != nil {
		return "", fmt.Errorf("githubclient: mint installation token: %w", err)
	}
	i.token, i.expiresAt = minted.GetToken(), minted.GetExpiresAt().Time
	return i.token, nil
}
