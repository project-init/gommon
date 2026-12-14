package configs

import (
	"testing"

	"github.com/project-init/gommon/pkg/cfg"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type testAgentsConfig struct {
	Agents Agents `yaml:"agents" safe:"true"`
}

// Deployments set these variable names, so a renamed tag silently drops a credential, and a key marked safe would
// reach the logs.
func TestAgentsLoadsFromEnvAndRedactsKeys(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "anthropic-key")
	t.Setenv("OPENAI_API_KEY", "openai-key")
	t.Setenv("GEMINI_API_KEY", "gemini-key")
	t.Setenv("XAI_API_KEY", "xai-key")
	t.Setenv("DEEPSEEK_API_KEY", "deepseek-key")
	t.Setenv("OPENROUTER_API_KEY", "openrouter-key")
	t.Setenv("AWS_BEARER_TOKEN_BEDROCK", "bedrock-key")
	t.Setenv("BEDROCK_REGION", "us-east-1")

	c := testAgentsConfig{}
	require.NoError(t, cfg.LoadConfigs(&c, cfg.NewEnvOption()))

	assert.Equal(t, Agents{
		AnthropicAPIKey:  "anthropic-key",
		OpenAIAPIKey:     "openai-key",
		GeminiAPIKey:     "gemini-key",
		XAIAPIKey:        "xai-key",
		DeepSeekAPIKey:   "deepseek-key",
		OpenRouterAPIKey: "openrouter-key",
		BedrockAPIKey:    "bedrock-key",
		BedrockRegion:    "us-east-1",
	}, c.Agents)

	assert.Equal(t, map[string]any{
		"anthropicApiKey":  "redacted",
		"openaiApiKey":     "redacted",
		"geminiApiKey":     "redacted",
		"xaiApiKey":        "redacted",
		"deepseekApiKey":   "redacted",
		"openrouterApiKey": "redacted",
		"bedrockApiKey":    "redacted",
		"bedrockRegion":    "us-east-1",
	}, cfg.MapAndRedact(c)["agents"])
}
