package provider

// registry is static data; All and Lookup hand out copies.
var registry = []Info{
	anthropic, openai, google, openrouter, xai, mistral, deepseek, groq,
	together, fireworks, moonshot, zai, alibaba, copilot, cursor,
}

const (
	notVerified = "Looked for a documented usage, cost or balance endpoint and found none, so only local logs are read."

	familyUnverified = "model-name families come from naming conventions, not from documentation"
)
