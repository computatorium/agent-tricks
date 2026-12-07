package provider

import "agenttricks/internal/usage"

var anthropic = Info{
	ID: "anthropic", Name: "Anthropic", Color: "#D97757", Logo: "anthropic",
	Families: []Family{{MatchContains, "claude"}},
	Funding:  []Funding{FundingSubscription, FundingPrepaid},
	Currency: "USD",
	Windows: []WindowRule{
		{usage.LabelFiveHour, usage.SessionMinutes, "all Claude and Claude Code use on Pro and Max; Ultra has none once Anthropic has verified the account"},
		{usage.LabelWeekly, usage.WeekMinutes, "all models, plus a separate weekly limit for some models"},
	},
	Grants: []GrantRule{{"monthly API credit of Max and Ultra", "unused credit expires at the end of each billing cycle"}},
	Cache:  CacheReadAndWrite, LongContext: LongContextFlat,
	Tiers: []TierRule{
		{"batch", TierDiscount, "50 percent off input and output tokens", 0.5},
		{"fast", TierPremium, "premium prices for faster output; not available with batch", 0},
		{"us", TierPremium, "1.1x on every token category for US-only inference (inference_geo), Claude 4.6 and later", 1.1},
	},
	Host: "api.anthropic.com", LoginHost: "api.anthropic.com",
	KeyEnv: []string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN"},
	Endpoints: []Endpoint{{
		Kind: EndpointCost, Method: "GET", Path: "/v1/organizations/cost_report", Key: KeyAdmin,
		Env: []string{"ANTHROPIC_ADMIN_KEY"}, Prefix: "sk-ant-admin",
		// Sent as x-api-key with anthropic-version 2026-10-21, exactly as the page's example shows.
		Source: cite("https://platform.claude.com/docs/en/api/beta/organization/cost_report/retrieve"),
	}},
	Catalog: &claudeCatalog,
	Notes: []string{
		"Costs come from the legacy cost report, which needs an organization admin key; an ordinary API key cannot read billing.",
		"Plan limits come from the Claude Code login's own usage endpoint, which is not a public API and may change.",
		"The monthly API credit of Max and Ultra does not cover interactive Claude Code.",
		"Priority Tier costs are not in the cost report; the usage report carries them.",
		"The cost report is the legacy Usage and Cost API; a newer Usage and Cost Analytics API exists and is not used.",
	},
	Unverified: []string{
		"the anthropic-version header 2026-10-21 comes from the example on the cost report page and was not confirmed as the current version (as of 2026-11-19); if wrong, every cost query is refused with HTTP 400",
		"the cited cost report page lives under /api/beta/ while the notes call the report the legacy Usage and Cost API; which one the endpoint belongs to was not confirmed (as of 2026-11-19)",
		"model-name family (the name contains claude) is inferred from model names",
		"the Claude login's usage endpoint (api.anthropic.com/api/oauth/usage) has no public documentation or open source",
	},
	Sources: []usage.Citation{
		cite("https://platform.claude.com/docs/en/manage-claude/usage-cost-api"),
		cite("https://platform.claude.com/docs/en/manage-claude/admin-api"),
		cite("https://platform.claude.com/docs/en/about-claude/pricing"),
		cite("https://support.claude.com/en/articles/17154008-monthly-api-credits-for-max-ultra-and-team-plans"),
	},
}

var openai = Info{
	ID: "openai", Name: "OpenAI", Color: "#10A37F", Logo: "openai",
	Families: []Family{{MatchPrefix, "gpt"}, {MatchPrefix, "o1"}, {MatchPrefix, "o3"}, {MatchPrefix, "o4"},
		{MatchPrefix, "codex"}, {MatchPrefix, "chatgpt"}},
	Funding:  []Funding{FundingSubscription, FundingPrepaid},
	Currency: "USD",
	Windows: []WindowRule{
		{usage.LabelFiveHour, usage.SessionMinutes, "Codex use on Plus; Pro plans have no five-hour limit"},
		{usage.LabelWeekly, usage.WeekMinutes, "weekly limits may also apply"},
	},
	Cache: CacheReadDiscount, LongContext: LongContextTiered, LongThreshold: 272_000,
	Tiers: []TierRule{
		{"batch", TierDiscount, "lower rates than standard; the discount varies by model and completion window", 0},
		{"flex", TierDiscount, "roughly half of standard rates", 0.5},
		{"priority", TierPremium, "called Fast mode since 2026-07-30; roughly double standard rates", 2},
	},
	Host: "api.openai.com", LoginHost: "chatgpt.com",
	KeyEnv: []string{"OPENAI_API_KEY"},
	Endpoints: []Endpoint{{
		Kind: EndpointCost, Method: "GET", Path: "/v1/organization/costs", Key: KeyAdmin,
		Env:    []string{"OPENAI_ADMIN_KEY"},
		Source: cite("https://developers.openai.com/api/reference/resources/admin/subresources/organization/subresources/usage/methods/costs"),
	}},
	Catalog: &chatgptCatalog,
	Notes: []string{
		"Costs need an organization admin key; an ordinary API key cannot read them.",
		"Codex limits come from the ChatGPT login's own usage endpoint, which is not a public API and may change.",
	},
	Unverified: []string{
		"the factors for the flex and priority tiers (0.5 and 2) are the pricing page's approximate wording, not checked figures per model (as of 2026-11-19)",
		"the prefix of admin keys is not documented, so keys are sent to the cost endpoint only when they come from OPENAI_ADMIN_KEY or a variable listed in usage.keys",
		"the path chatgpt.com/backend-api/wham/usage was not found in the openai/codex source; its response fields were, and third-party tools use the same path",
		"model-name families (gpt, o1, o3, o4, codex, chatgpt prefixes) are inferred from model names",
		"included API credit of Pro tiers: not stated on the pricing page",
	},
	Sources: []usage.Citation{
		cite("https://developers.openai.com/api/docs/pricing"),
		cite("https://github.com/openai/codex/blob/main/codex-rs/backend-client/src/client.rs"),
	},
}

var google = Info{
	ID: "google", Name: "Google", Color: "#4285F4", Logo: "google",
	Families: []Family{{MatchContains, "gemini"}, {MatchPrefix, "gemma"}},
	Funding:  []Funding{FundingSubscription, FundingPostpaid},
	Currency: "USD",
	Cache:    CacheReadAndStored, LongContext: LongContextTiered, LongThreshold: 200_000,
	Tiers: []TierRule{
		{"batch", TierDiscount, "50 percent cost reduction", 0.5},
		{"flex", TierDiscount, "priced like batch for the models checked", 0.5},
		{"priority", TierPremium, "about 1.8x standard for the models checked", 1.8},
	},
	Host: "generativelanguage.googleapis.com", LoginHost: "cloudcode-pa.googleapis.com",
	KeyEnv:  []string{"GEMINI_API_KEY", "GOOGLE_API_KEY"},
	Catalog: &googleCatalog,
	Unverified: []string{
		"the factor for the priority tier (1.8) is approximate and was not checked per model (as of 2026-11-19)",
		"the Gemini API host and the variables GEMINI_API_KEY and GOOGLE_API_KEY were not read from documentation",
		"model-name families (gemini, gemma) are inferred from model names",
	},
	Notes: []string{
		"Gemini API keys have no verified billing endpoint; Google bills through Cloud Billing.",
		"The quota bucket fields (modelId, tokenType, remainingFraction, remainingAmount, resetTime) are the ones in gemini-cli's types.ts.",
		"Gemini CLI was replaced by Antigravity CLI on 2026-06-18 for unpaid-tier and Google One users, per Gemini CLI's plans page.",
		"Model quotas of a Gemini CLI login come from Code Assist's own endpoints, which are not a public API and may change.",
		"Some newer models support implicit caching only.",
	},
	Sources: []usage.Citation{
		cite("https://aistudio.google.com/docs/pricing"),
		cite("https://github.com/google-gemini/gemini-cli/blob/main/packages/core/src/code_assist/server.ts"),
		cite("https://github.com/google-gemini/gemini-cli/blob/main/packages/core/src/code_assist/types.ts"),
	},
}
