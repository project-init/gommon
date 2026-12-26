// Package agents checks model provider credentials, the ones configs.Agents holds, against the providers' own APIs.
// A check reads a model's details or lists models, which proves a key works without spending tokens. Amazon Bedrock may
// instead be checked with AWS credentials, signed as the AWS SDK signs them, for a deployment that calls it as a role.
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

	"github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"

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
	// AWS, for Amazon Bedrock alone, signs the calls with AWS credentials in place of Key, as a role or a person calls
	// Bedrock without a Bedrock API key. It is used only when Key is empty, and it needs Region too.
	AWS aws.CredentialsProvider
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
// it. Amazon Bedrock is checked with credential.AWS when it has no key: then ErrKeyRefused is AWS refusing those
// credentials, or their identity lacking bedrock:GetInferenceProfile or bedrock:GetFoundationModel on the model.
func (c *Checker) CheckModel(ctx context.Context, provider string, credential Credential, model string) error {
	if !slices.Contains(Providers, provider) {
		return fmt.Errorf("%w %q", ErrUnknownProvider, provider)
	}
	signed := provider == AmazonBedrock && credential.Key == "" && credential.AWS != nil
	if credential.Key == "" && !signed {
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
		err = c.get(ctx, base+"/v1/models/"+url.PathEscape(model), nil, headers(map[string]string{
			"x-api-key":         key,
			"anthropic-version": "2023-06-01",
		}))
	case OpenAI, XAI:
		err = c.get(ctx, base+"/v1/models/"+url.PathEscape(model), nil, bearer(key))
	case Google:
		err = c.get(ctx, base+"/v1beta/models/"+url.PathEscape(strings.TrimPrefix(model, "models/")), nil,
			headers(map[string]string{"x-goog-api-key": key}))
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
		auth := bearer(key)
		if signed {
			auth = signV4(credential.AWS, credential.Region)
		}
		err = c.get(ctx, base+"/inference-profiles/"+url.PathEscape(model), nil, auth)
		if errors.Is(err, ErrModelNotFound) {
			err = c.get(ctx, base+"/foundation-models/"+url.PathEscape(model), nil, auth)
		}
	}
	if err != nil {
		return fmt.Errorf("%s model %s: %w", provider, model, err)
	}
	return nil
}

// authorize prepares a request to a provider with its credentials.
type authorize func(*http.Request) error

// headers authorizes a request by setting each of its headers.
func headers(set map[string]string) authorize {
	return func(request *http.Request) error {
		for name, value := range set {
			request.Header.Set(name, value)
		}
		return nil
	}
}

func bearer(key string) authorize {
	return headers(map[string]string{"Authorization": "Bearer " + key})
}

// emptyPayloadHash is the SHA-256 of an empty body, which every check's GET sends.
const emptyPayloadHash = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"

// signV4 authorizes a request to Amazon Bedrock's API in region by signing it with credentials, as the AWS SDK does.
func signV4(credentials aws.CredentialsProvider, region string) authorize {
	signer := v4.NewSigner()
	return func(request *http.Request) error {
		retrieved, err := credentials.Retrieve(request.Context())
		if err != nil {
			return fmt.Errorf("reading AWS credentials: %w", err)
		}
		return signer.SignHTTP(request.Context(), retrieved, request, emptyPayloadHash, "bedrock", region, time.Now())
	}
}

// get calls endpoint and decodes a successful response into target, unless target is nil. A 401 or 403 is
// ErrKeyRefused; a 404, or a 400 that is not about the key, is ErrModelNotFound, since providers answer an unknown model
// ID either way.
func (c *Checker) get(ctx context.Context, endpoint string, target any, auth authorize) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	request.Header.Set("Accept", "application/json")
	if auth != nil {
		if err := auth(request); err != nil {
			return err
		}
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
func (c *Checker) listed(ctx context.Context, endpoint string, auth authorize, model string) error {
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
