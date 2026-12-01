package githubclient

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"time"

	gh "github.com/google/go-github/v74/github"
)

// ErrAuthUnavailable is returned when neither GITHUB_TOKEN nor gh CLI auth is available.
var ErrAuthUnavailable = errors.New("github auth unavailable")

// ErrAuthTimedOut is returned when `gh auth token` does not finish within ghAuthTimeout.
var ErrAuthTimedOut = errors.New("github auth timed out")

// ErrRateLimited is returned by a client built with FailOnRateLimit when GitHub answers with a
// rate limit. The error also wraps errors.ErrTooManyRequests.
var ErrRateLimited = errors.New("github rate limited")

// ghAuthTimeout bounds `gh auth token`. A keychain prompt that never returns
// would otherwise hold the caller indefinitely.
var ghAuthTimeout = 15 * time.Second

// New returns a GitHub API client. An empty token sends requests without a bearer token.
// An empty baseURL uses https://api.github.com/ and https://uploads.github.com/.
// Any other absolute http or https baseURL keeps uploads on that same host, under /api/uploads/.
// Each attempt waits DefaultTimeout. A 429 or 5xx is retried up to MaxRetries times, as is a
// primary or secondary rate limit. Retry-After is the wait when GitHub sends a positive
// number of seconds. A primary limit waits until X-RateLimit-Reset, a Unix timestamp.
// Either of those waits is capped at one hour. While a request waits out a Retry-After, every
// other request through the client waits with it. Otherwise a spent primary limit, marked by
// X-RateLimit-Remaining 0, or a 5xx holds only its own request, and a secondary rate limit or a
// 429 holds every request. FailOnRateLimit replaces the rate limit waits with an error.
// A client timeout returns an error that wraps errors.ErrTimeout and does not include the request URL.
func New(token string, baseURL string, opts ...Option) (*gh.Client, error) {
	return newClient(token, baseURL, collect(opts).transport())
}

// Option configures a client from New, NewApp, or NewInstallation.
type Option func(*options)

type options struct {
	failOnRateLimit bool
}

func (o options) transport() *retryTransport {
	return &retryTransport{failFast: o.failOnRateLimit}
}

func collect(opts []Option) options {
	var settings options
	for _, opt := range opts {
		opt(&settings)
	}
	return settings
}

// FailOnRateLimit makes a rate limit return an error wrapping ErrRateLimited at once, instead of
// waiting it out and retrying. A rate limit is a primary or secondary limit, a 429, or a 403 or
// 5xx that carries a Retry-After. Other requests through the client are not held. A 5xx
// without a Retry-After is still retried with the backoff New describes. Use it where a later run
// can pick the work up, such as a cron job.
func FailOnRateLimit() Option {
	return func(o *options) { o.failOnRateLimit = true }
}

func newClient(token, baseURL string, transport *retryTransport) (*gh.Client, error) {
	if transport == nil {
		transport = &retryTransport{}
	}
	if transport.base == nil {
		transport.base = http.DefaultTransport
	}
	if transport.sleep == nil {
		transport.sleep = sleepCtx
	}
	if token != "" {
		transport.token = func(context.Context) (string, error) { return token, nil }
	}

	client := gh.NewClient(&http.Client{Transport: transport})
	// go-github would otherwise remember a spent primary limit and refuse later requests itself,
	// without the transport's wait or ErrRateLimited.
	client.DisableRateLimitCheck = true
	if err := applyBaseURL(client, baseURL); err != nil {
		return nil, err
	}
	return client, nil
}

func applyBaseURL(client *gh.Client, baseURL string) error {
	if baseURL == "" {
		return nil
	}
	parsed, err := url.Parse(strings.TrimSuffix(baseURL, "/") + "/")
	if err != nil {
		return fmt.Errorf("parse github base url: %w", err)
	}
	if parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return fmt.Errorf("github base url must be an absolute http or https url")
	}
	client.BaseURL = parsed

	upload := *parsed
	upload.RawQuery = ""
	upload.Fragment = ""
	upload.RawPath = ""
	if parsed.Hostname() == "api.github.com" {
		upload.Host = "uploads.github.com"
		upload.Path = "/"
	} else {
		upload.Path = "/api/uploads/"
	}
	client.UploadURL = &upload
	return nil
}

func ResolveToken() (string, error) {
	if token := strings.TrimSpace(os.Getenv("GITHUB_TOKEN")); token != "" {
		return token, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), ghAuthTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, "gh", "auth", "token").Output()
	if err != nil {
		if ctx.Err() != nil {
			return "", fmt.Errorf("gh auth token did not finish within %s: %w", ghAuthTimeout, ErrAuthTimedOut)
		}
		return "", ErrAuthUnavailable
	}
	if token := strings.TrimSpace(string(out)); token != "" {
		return token, nil
	}
	return "", ErrAuthUnavailable
}
