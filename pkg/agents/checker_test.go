package agents

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	goodKey       = "sk-good-key"
	goodAccessKey = "AKIAGOOD"
)

// fakeProviders answers each provider's calls as the provider documents them: the good key is accepted, the model
// "known" exists, and a refused key gets the provider's own refusal, quoting the key as some providers do.
func fakeProviders(t *testing.T) *Checker {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		provider, path, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
		path = "/" + path
		key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		// A signed Bedrock call is good when it is signed with the good access key for Bedrock in us-east-1.
		if strings.HasPrefix(key, "AWS4-HMAC-SHA256 ") {
			if strings.Contains(key, "Credential="+goodAccessKey+"/") && strings.Contains(key, "/us-east-1/bedrock/aws4_request") {
				key = goodKey
			}
		}
		switch provider {
		case Anthropic:
			key = r.Header.Get("x-api-key")
		case Google:
			key = r.Header.Get("x-goog-api-key")
		}

		if key != goodKey && (provider != OpenRouter || path != "/api/v1/models") {
			if provider == Google {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error": {"status": "INVALID_ARGUMENT", "details": [{"reason": "API_KEY_INVALID"}]}}`))
				return
			}
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error": "Incorrect API key provided: ` + key + `"}`))
			return
		}
		switch path {
		case "/v1/models/known", "/v1beta/models/known", "/api/v1/key", "/foundation-models/known":
			_, _ = w.Write([]byte(`{}`))
		case "/models", "/api/v1/models":
			_, _ = w.Write([]byte(`{"data": [{"id": "other"}, {"id": "known"}]}`))
		case "/inference-profiles/known":
			w.WriteHeader(http.StatusBadRequest) // Bedrock: not a profile, so the foundation model is read
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)

	checker := NewChecker(0)
	checker.base = func(provider, _ string) string { return server.URL + "/" + provider }
	return checker
}

func TestCheckModelOnEveryProvider(t *testing.T) {
	t.Parallel()
	checker := fakeProviders(t)
	ctx := context.Background()
	for _, provider := range Providers {
		good := Credential{Key: goodKey, Region: "us-east-1"}
		assert.NoError(t, checker.CheckModel(ctx, provider, good, "known"), provider)

		err := checker.CheckModel(ctx, provider, good, "missing")
		assert.ErrorIs(t, err, ErrModelNotFound, provider)

		err = checker.CheckModel(ctx, provider, Credential{Key: "sk-bad-key", Region: "us-east-1"}, "known")
		require.ErrorIs(t, err, ErrKeyRefused, provider)
		assert.NotContains(t, err.Error(), "sk-bad-key", "%s: an error never quotes the key", provider)
	}
}

// TestCheckModelSignsBedrockWithAWSCredentials checks that Bedrock with no key is checked with AWS credentials, signed
// for Bedrock in the credential's region, and that a refused signature is a refused key.
func TestCheckModelSignsBedrockWithAWSCredentials(t *testing.T) {
	t.Parallel()
	checker := fakeProviders(t)
	ctx := context.Background()
	signedAs := func(accessKey string) Credential {
		return Credential{Region: "us-east-1", AWS: credentials.NewStaticCredentialsProvider(accessKey, "secret", "token")}
	}

	assert.NoError(t, checker.CheckModel(ctx, AmazonBedrock, signedAs(goodAccessKey), "known"))
	assert.ErrorIs(t, checker.CheckModel(ctx, AmazonBedrock, signedAs(goodAccessKey), "missing"), ErrModelNotFound)
	assert.ErrorIs(t, checker.CheckModel(ctx, AmazonBedrock, signedAs("AKIABAD"), "known"), ErrKeyRefused)
	assert.Error(t, checker.CheckModel(ctx, OpenAI, signedAs(goodAccessKey), "known"), "only Bedrock is signed")
}

func TestCheckModelRefusesWhatItCannotCheck(t *testing.T) {
	t.Parallel()
	checker := fakeProviders(t)
	ctx := context.Background()
	assert.ErrorIs(t, checker.CheckModel(ctx, "mistral", Credential{Key: goodKey}, "known"), ErrUnknownProvider)
	assert.Error(t, checker.CheckModel(ctx, AmazonBedrock, Credential{Key: goodKey}, "known"), "Bedrock needs a region")
	assert.Error(t, checker.CheckModel(ctx, OpenAI, Credential{}, "known"))
}
