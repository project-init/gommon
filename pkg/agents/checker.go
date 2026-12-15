// Package agents checks model provider credentials, the ones configs.Agents holds, against the providers' own APIs.
// A check reads a model's details or lists models, which proves a key works without spending tokens.
//
// Providers go by the names models.dev and the Pi coding agent give them, which is also what a model reference names
// before its slash, as in anthropic/claude-sonnet-4-5. To support another provider, add its fields to configs.Agents
// and its check here.
package agents

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	gerror "github.com/project-init/gommon/pkg/errors"
)

// The providers a Checker checks, by name.
const (
	Anthropic     = "anthropic"
	OpenAI        = "openai"
	Google        = "google"
	XAI           = "xai"
	DeepSeek      = "deepseek"
	OpenRouter    = "openrouter"
	AmazonBedrock = "amazon-bedrock"
)

// Providers are the providers a Checker checks, in the order configs.Agents lists their fields.
var Providers = []string{Anthropic, OpenAI, Google, XAI, DeepSeek, OpenRouter, AmazonBedrock}

var (
	// ErrKeyRefused is the provider refusing the key: it is wrong, revoked, or lacks access. It wraps
	// errors.ErrPermissionDenied.
	ErrKeyRefused = fmt.Errorf("the provider refused the key: %w", gerror.ErrPermissionDenied)
	// ErrModelNotFound is a model the key cannot use, because the provider has no such model or does not offer it to
	// the key's account. It wraps errors.ErrNotFound.
	ErrModelNotFound = fmt.Errorf("the provider has no such model for this key: %w", gerror.ErrNotFound)
	// ErrUnknownProvider is a provider the Checker does not check.
	ErrUnknownProvider = errors.New("unknown model provider")
)

const defaultTimeout = 15 * time.Second

// Credential is what a provider needs to be called: its key and, for Amazon Bedrock alone, the region the key calls.
type Credential struct {
	Key    string
	Region string
}

// Checker checks provider keys and models. Build one with NewChecker and reuse it.
type Checker struct {
	client *http.Client
	// base returns the base URL of a provider's API. Tests point it at a local server.
	base func(provider, region string) string
}

// NewChecker builds a Checker whose calls each wait at most timeout, or 15 seconds when timeout is zero.
func NewChecker(timeout time.Duration) *Checker {
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	return &Checker{client: &http.Client{Timeout: timeout}, base: providerBase}
}

func providerBase(provider, region string) string {
	switch provider {
	case Anthropic:
		return "https://api.anthropic.com"
	case OpenAI:
		return "https://api.openai.com"
	case Google:
		return "https://generativelanguage.googleapis.com"
	case XAI:
		return "https://api.x.ai"
	case DeepSeek:
		return "https://api.deepseek.com"
	case OpenRouter:
		return "https://openrouter.ai"
	case AmazonBedrock:
		return "https://bedrock." + region + ".amazonaws.com"
	}
	return ""
}

// CheckModel checks that the provider accepts credential and offers model to it. model is the provider's own ID for
// it, the part of a model reference after the provider's name, such as claude-sonnet-4-5 or, on OpenRouter,
// anthropic/claude-sonnet-4.5. It fails with an error wrapping ErrKeyRefused when the provider refuses the key, and
// ErrModelNotFound when the key cannot use the model. No error holds the key or a provider's response, which can quote
// it.
func (c *Checker) CheckModel(ctx context.Context, provider string, credential Credential, model string) error {
	if !slices.Contains(Providers, provider) {
		return fmt.Errorf("%w %q", ErrUnknownProvider, provider)
	}
	if credential.Key == "" {
		return fmt.Errorf("%s: no key", provider)
	}
	if model == "" {
		return fmt.Errorf("%s: no model", provider)
	}
	if provider == AmazonBedrock && credential.Region == "" {
		return fmt.Errorf("%s: no region", provider)
	}

	base := c.base(provider, credential.Region)
	key := credential.Key
	var err error
	switch provider {
	case Anthropic:
		err = c.get(ctx, base+"/v1/models/"+url.PathEscape(model), nil, func(h http.Header) {
			h.Set("x-api-key", key)
			h.Set("anthropic-version", "2023-06-01")
		})
	case OpenAI, XAI:
		err = c.get(ctx, base+"/v1/models/"+url.PathEscape(model), nil, bearer(key))
	case Google:
		err = c.get(ctx, base+"/v1beta/models/"+url.PathEscape(strings.TrimPrefix(model, "models/")), nil,
			func(h http.Header) { h.Set("x-goog-api-key", key) })
	case DeepSeek:
		// DeepSeek has no call that reads one model, so the key lists them all.
		err = c.listed(ctx, base+"/models", bearer(key), model)
	case OpenRouter:
		// OpenRouter lists models to anyone, so the key is checked on its own first.
		if err = c.get(ctx, base+"/api/v1/key", nil, bearer(key)); err == nil {
			err = c.listed(ctx, base+"/api/v1/models", nil, model)
		}
	case AmazonBedrock:
		// A Bedrock model reference is an inference profile, such as us.anthropic.claude-sonnet-4-5-..., or a
		// foundation model.
		err = c.get(ctx, base+"/inference-profiles/"+url.PathEscape(model), nil, bearer(key))
		if errors.Is(err, ErrModelNotFound) {
			err = c.get(ctx, base+"/foundation-models/"+url.PathEscape(model), nil, bearer(key))
		}
	}
	if err != nil {
		return fmt.Errorf("%s model %s: %w", provider, model, err)
	}
	return nil
}

func bearer(key string) func(http.Header) {
	return func(h http.Header) { h.Set("Authorization", "Bearer "+key) }
}

// get calls endpoint and decodes a successful response into target, unless target is nil. A 401 or 403 is
// ErrKeyRefused; a 404, or a 400 that is not about the key, is ErrModelNotFound, since providers answer an unknown model
// ID either way.
func (c *Checker) get(ctx context.Context, endpoint string, target any, auth func(http.Header)) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	request.Header.Set("Accept", "application/json")
	if auth != nil {
		auth(request.Header)
	}
	response, err := c.client.Do(request)
	if err != nil {
		// The URL holds no key, so the transport's error is safe to return.
		return err
	}
	defer func() { _ = response.Body.Close() }()

	switch status := response.StatusCode; {
	case status >= 200 && status < 300:
		if target == nil {
			return nil
		}
		if err := json.NewDecoder(response.Body).Decode(target); err != nil {
			return fmt.Errorf("decoding the response: %w", err)
		}
		return nil
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return ErrKeyRefused
	case status == http.StatusBadRequest:
		// Google answers a bad key with a 400 naming API_KEY_INVALID, and xAI a 400 about the key; read only far
		// enough to tell, and return none of it.
		body, _ := io.ReadAll(io.LimitReader(response.Body, 8*1024))
		if lower := strings.ToLower(string(body)); strings.Contains(lower, "api_key_invalid") ||
			strings.Contains(lower, "api key") {
			return ErrKeyRefused
		}
		return ErrModelNotFound
	case status == http.StatusNotFound:
		return ErrModelNotFound
	default:
		return fmt.Errorf("the provider answered HTTP %d", status)
	}
}

// listed lists models at endpoint and checks that model is among them.
func (c *Checker) listed(ctx context.Context, endpoint string, auth func(http.Header), model string) error {
	var list struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := c.get(ctx, endpoint, &list, auth); err != nil {
		return err
	}
	for _, listed := range list.Data {
		if listed.ID == model {
			return nil
		}
	}
	return ErrModelNotFound
}
