package catalog

import (
	"time"
)

type provider struct {
	id, name, docs string
	defaults       [len(roles)]string
}

var roles = [...]string{"orchestrator", "coordinator", "builder", "reviewer", "fixer", "integrator", "researcher"}

func Roles() [len(roles)]string { return roles }

var roleEffort = [...]Effort{EffortHigh, EffortMedium, EffortMedium, EffortHigh, EffortMedium, EffortHigh, EffortMedium}

var providers = [...]provider{
	{"cursor", "Cursor", "https://cursor.com/docs/cli/reference/models", [len(roles)]string{"auto", "auto", "auto", "auto", "auto", "auto", "auto"}},
	{"openai", "OpenAI", "https://developers.openai.com/api/docs/models", [len(roles)]string{"astra", "sol", "sol", "sol", "luna", "astra", "sol"}},
	{"anthropic", "Anthropic", "https://platform.claude.com/docs/en/models/overview", [len(roles)]string{"fable", "sonnet", "sonnet", "opus", "sonnet", "fable", "sonnet"}},
	{"google", "Google", "https://aistudio.google.com/docs/models", [len(roles)]string{"carbon", "argon", "argon", "argon", "hydrogen", "carbon", "argon"}},
	{"alibaba", "Alibaba Cloud", "https://www.alibabacloud.com/help/en/model-studio/models", [len(roles)]string{"max", "plus", "plus", "max", "flash", "max", "plus"}},
	{"deepseek", "DeepSeek", "https://api-docs.deepseek.com/quick_start/pricing", [len(roles)]string{"pro", "flash", "pro", "pro", "flash", "pro", "pro"}},
	{"mistral", "Mistral", "https://docs.mistral.ai/models", [len(roles)]string{"large", "small", "small", "large", "small", "large", "small"}},
	{"xai", "xAI", "https://docs.x.ai/developers/models/grok-4.7", [len(roles)]string{"grok", "grok", "grok", "grok", "grok", "grok", "grok"}},
	{"zai", "Z.ai", "https://zcode.z.ai/en/docs/configuration", [len(roles)]string{"glm", "glm-flash", "glm", "glm", "glm-flash", "glm", "glm"}},
	{"moonshot", "Moonshot", "https://platform.kimi.ai/docs/models", [len(roles)]string{"k3", "k2.6", "k3", "k3", "k2.6", "k3", "k3"}},
}

var (
	standardEfforts = map[string]string{"low": "low", "medium": "medium", "high": "high", "xhigh": "xhigh"}
	threeEfforts    = map[string]string{"low": "low", "medium": "medium", "high": "high"}
	maxEfforts      = map[string]string{"low": "low", "medium": "high", "high": "high", "xhigh": "max"}
)

var seed = [...]Model{
	{Provider: "cursor", Family: "auto", Name: "Auto", ID: "auto"},
	{Provider: "openai", Family: "astra", Name: "Astra 6.2", ID: "gpt-6.2-astra", Released: day(2026, 11, 17), OpenRouterID: "openai/gpt-6.2-astra", EffortParameter: "reasoning.effort", Efforts: standardEfforts},
	{Provider: "openai", Family: "sol", Name: "Sol 6.2", ID: "gpt-6.2-sol", Released: day(2026, 11, 17), OpenRouterID: "openai/gpt-6.2-sol", EffortParameter: "reasoning.effort", Efforts: standardEfforts},
	{Provider: "openai", Family: "terra", Name: "Terra 6.1", ID: "gpt-6.1-terra", Released: day(2026, 10, 26), EffortParameter: "reasoning.effort", Efforts: standardEfforts},
	{Provider: "openai", Family: "luna", Name: "Luna 6", ID: "gpt-6-luna", Released: day(2026, 9, 22), OpenRouterID: "openai/gpt-6-luna", EffortParameter: "reasoning.effort", Efforts: standardEfforts},
	{Provider: "anthropic", Family: "fable", Name: "Fable 5.2", ID: "claude-fable-5-2", Released: day(2026, 11, 9), OpenRouterID: "anthropic/claude-fable-5.2", Immutable: true, EffortParameter: "output_config.effort", Efforts: standardEfforts},
	{Provider: "anthropic", Family: "sonnet", Name: "Sonnet 5.5", ID: "claude-sonnet-5-5", Released: day(2026, 9, 28), OpenRouterID: "anthropic/claude-sonnet-5.5", Immutable: true, EffortParameter: "output_config.effort", Efforts: standardEfforts, exactAliases: []string{"sonnet"}},
	{Provider: "anthropic", Family: "opus", Name: "Opus 5.5", ID: "claude-opus-5-5", Released: day(2026, 9, 22), OpenRouterID: "anthropic/claude-opus-5.5", Immutable: true, EffortParameter: "output_config.effort", Efforts: standardEfforts, exactAliases: []string{"opus"}},
	{Provider: "anthropic", Family: "haiku", Name: "Haiku 5.5", ID: "claude-haiku-5-5", Released: day(2026, 10, 7), Immutable: true, EffortParameter: "output_config.effort", Efforts: standardEfforts, exactAliases: []string{"haiku"}},
	{Provider: "anthropic", Family: "mythos", Name: "Mythos 5.2", ID: "claude-mythos-5-2", Released: day(2026, 11, 9), Immutable: true, Restricted: true, EffortParameter: "output_config.effort", Efforts: standardEfforts},
	{Provider: "google", Family: "carbon", Name: "Gemini 4 Carbon", ID: "gemini-4-carbon", OpenRouterID: "google/gemini-4-carbon", EffortParameter: "thinking_level", Efforts: threeEfforts},
	{Provider: "google", Family: "argon", Name: "Gemini 4 Argon", ID: "gemini-4-argon", OpenRouterID: "google/gemini-4-argon", EffortParameter: "thinking_level", Efforts: threeEfforts},
	{Provider: "google", Family: "hydrogen", Name: "Gemini 4 Hydrogen", ID: "gemini-4-hydrogen", OpenRouterID: "google/gemini-4-hydrogen", EffortParameter: "thinking_level", Efforts: standardEfforts},
	{Provider: "google", Family: "gemini-flash", Name: "Gemini 3.8 Flash", ID: "gemini-3.8-flash", OpenRouterID: "google/gemini-3.8-flash", EffortParameter: "thinking_level", Efforts: threeEfforts},
	{Provider: "google", Family: "gemini-flash-lite", Name: "Gemini 3.5 Flash Lite", ID: "gemini-3.5-flash-lite", Released: day(2026, 7, 21), EffortParameter: "thinking_level", Efforts: threeEfforts},
	{Provider: "google", ID: "gemini-3.8-flash-low", EffortParameter: "model", Efforts: map[string]string{"low": "low"}},
	{Provider: "google", ID: "gemini-3.8-flash-medium", EffortParameter: "model", Efforts: map[string]string{"medium": "medium"}},
	{Provider: "google", ID: "gemini-3.8-flash-high", EffortParameter: "model", Efforts: map[string]string{"high": "high"}},
	{Provider: "alibaba", Family: "max", Name: "Qwen4 Max", ID: "qwen4-max", OpenRouterID: "qwen/qwen4-max", EffortParameter: "reasoning.effort", Efforts: map[string]string{"low": "low", "medium": "high", "high": "high", "xhigh": "xhigh"}},
	{Provider: "alibaba", Family: "plus", Name: "Qwen3.7 Plus", ID: "qwen3.7-plus", OpenRouterID: "qwen/qwen3.7-plus", EffortParameter: "enable_thinking", Efforts: map[string]string{"low": "false", "medium": "true", "high": "true"}},
	{Provider: "alibaba", Family: "flash", Name: "Qwen3.8 Flash", ID: "qwen3.8-flash", OpenRouterID: "qwen/qwen3.8-flash", EffortParameter: "reasoning.effort", Efforts: map[string]string{"low": "low", "medium": "medium", "high": "xhigh", "xhigh": "xhigh"}},
	{Provider: "deepseek", Family: "pro", Name: "DeepSeek V4 Pro", ID: "deepseek-v4-pro", Snapshot: "DeepSeek-V4-Pro-0813", OpenRouterID: "deepseek/deepseek-v4-pro", EffortParameter: paramReasoningEffort, Efforts: maxEfforts},
	{Provider: "deepseek", Family: "flash", Name: "DeepSeek Flash", ID: "deepseek-flash", Snapshot: "DeepSeek-V4.1-Flash-1017", OpenRouterID: "deepseek/deepseek-v4.1-flash", EffortParameter: paramReasoningEffort, Efforts: maxEfforts},
	{Provider: "mistral", Family: "large", Name: "Mistral Large 4", ID: "mistral-large-4-0", OpenRouterID: "mistralai/mistral-large-4-0", Preview: true, EffortParameter: paramReasoningEffort, Efforts: threeEfforts, exactAliases: []string{"mistral-large-4"}},
	{Provider: "mistral", Family: "small", Name: "Mistral Small 4", ID: "mistral-small-2603", OpenRouterID: "mistralai/mistral-small-2603", Immutable: true, EffortParameter: paramReasoningEffort, Efforts: map[string]string{"low": "none", "medium": "high", "high": "high"}},
	{Provider: "xai", Family: "grok", Name: "Grok 4.7", ID: "grok-4.7", OpenRouterID: "x-ai/grok-4.7", EffortParameter: paramReasoningEffort, Efforts: standardEfforts},
	{Provider: "zai", Family: "glm", Name: "GLM-5.3", ID: "glm-5.3", OpenRouterID: "z-ai/glm-5.3", EffortParameter: paramReasoningEffort, Efforts: maxEfforts},
	{Provider: "zai", Family: "glm-flash", Name: "GLM-5.3-Flash", ID: "glm-5.3-flash", OpenRouterID: "z-ai/glm-5.3-flash", EffortParameter: paramReasoningEffort, Efforts: maxEfforts},
	{Provider: "moonshot", Family: "k3", Name: "Kimi K3", ID: "kimi-k3", OpenRouterID: "moonshotai/kimi-k3", EffortParameter: paramReasoningEffort, Efforts: maxEfforts},
	{Provider: "moonshot", Family: "k3", Name: "Kimi K3.1 Pro", ID: "kimi-k3.1-pro", Released: day(2026, 10, 23), EffortParameter: paramReasoningEffort, Efforts: maxEfforts},
	{Provider: "moonshot", Family: "k2.6", Name: "Kimi K2.6", ID: "kimi-k2.6", OpenRouterID: "moonshotai/kimi-k2.6", EffortParameter: "thinking.type", Efforts: map[string]string{"low": "disabled", "medium": "enabled", "high": "enabled"}},
}

func day(year int, month time.Month, day int) time.Time {
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
}
