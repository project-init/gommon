package configs

// Agents Struct meant to hold the model provider credentials an AI agent runner accepts, one field per credential,
// each read from its own environment variable, named as the provider itself names it. It lists the providers we
// support: to support another, add its fields here, so every consumer and every deployment names it the same way. A
// consumer maps the fields that are set onto whatever its agent runner expects, such as Pi's auth.json, so the names
// stay stable when the runner changes.
//
// The keys are secret, so a deployment injects them from a secret store, as an ECS task definition's secrets do, and
// they are left unsafe so MapAndRedact redacts them. Mark the field holding Agents safe:"true" so the region still
// shows. Usage would look similar to
//
//	type Config struct {
//		// Agents
//		Agents configs.Agents `yaml:"agents" safe:"true"`
//	}
//
//	var (
//		configuration *Config = &Config{}
//		once          sync.Once
//	)
//
//	func GetConfig() *Config {
//		once.Do(func() {
//			opts := []cfg.Option{}
//
//			if configFiles, ok := os.LookupEnv(EnvVarConfigFiles); ok && len(configFiles) > 0 {
//				opts = append(opts, cfg.NewFileOption(configFiles))
//			}
//
//			opts = append(opts, cfg.NewEnvOption())
//
//			if err := cfg.LoadConfigs(configuration, opts...); err != nil {
//				sre.LogFatal(err)
//			}
//		})
//
//		return configuration
//	}
type Agents struct {
	// AnthropicAPIKey is an Anthropic API key.
	AnthropicAPIKey string `env:"ANTHROPIC_API_KEY" yaml:"anthropicApiKey" safe:"false"`
	// OpenAIAPIKey is an OpenAI API key.
	OpenAIAPIKey string `env:"OPENAI_API_KEY" yaml:"openaiApiKey" safe:"false"`
	// GeminiAPIKey is a Google Gemini API key, from Google AI Studio.
	GeminiAPIKey string `env:"GEMINI_API_KEY" yaml:"geminiApiKey" safe:"false"`
	// XAIAPIKey is an xAI API key, for Grok models.
	XAIAPIKey string `env:"XAI_API_KEY" yaml:"xaiApiKey" safe:"false"`
	// DeepSeekAPIKey is a DeepSeek API key.
	DeepSeekAPIKey string `env:"DEEPSEEK_API_KEY" yaml:"deepseekApiKey" safe:"false"`
	// OpenRouterAPIKey is an OpenRouter API key, which reaches many vendors' models through one account.
	OpenRouterAPIKey string `env:"OPENROUTER_API_KEY" yaml:"openrouterApiKey" safe:"false"`
	// BedrockAPIKey is an Amazon Bedrock API key, under AWS's own name for it, and BedrockRegion the region it calls,
	// such as us-east-1. The region has its own name because AWS_REGION is the process's own region.
	BedrockAPIKey string `env:"AWS_BEARER_TOKEN_BEDROCK" yaml:"bedrockApiKey" safe:"false"`
	BedrockRegion string `env:"BEDROCK_REGION" yaml:"bedrockRegion" safe:"true"`
}
