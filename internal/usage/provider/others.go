package provider

import "agenttricks/internal/usage"

var openrouter = Info{
	ID: "openrouter", Name: "OpenRouter", Color: "#6467F2",
	Funding: []Funding{FundingPrepaid}, Currency: "USD",
	Grants: []GrantRule{{"purchased credits", "OpenRouter's terms reserve the right to expire unused credits one year after purchase"}},
	Host:   "openrouter.ai", KeyEnv: []string{"OPENROUTER_API_KEY"},
	Endpoints: []Endpoint{
		{Kind: EndpointKeyInfo, Method: "GET", Path: "/api/v1/key", Key: KeyStandard,
			Source: cite("https://openrouter.ai/docs/api/api-reference/api-keys/get-current-key")},
		{Kind: EndpointBalance, Method: "GET", Path: "/api/v1/credits", Key: KeyManage,
			Source: cite("https://openrouter.ai/docs/api/api-reference/credits/get-credits")},
	},
	Notes: []string{
		"Credits need a management key; the key's own spend and limit are readable with any key.",
		"Buying credits costs a 5.5 percent fee with a 0.80 dollar minimum (5 percent for crypto); the base currency is US dollars.",
		"Pricing rules are those of the routed model's own provider.",
	},
	Unverified: []string{"the pages read state no minimum purchase and no cache or tier rules"},
	Sources: []usage.Citation{
		cite("https://openrouter.ai/docs/api/api-reference/credits/get-credits"),
		cite("https://openrouter.ai/docs/faq"),
		cite("https://openrouter.ai/docs/quickstart"),
	},
}

var xai = Info{
	ID: "xai", Name: "xAI", Color: "#1D1D1F",
	Families: []Family{{MatchPrefix, "grok"}},
	Funding:  []Funding{FundingPrepaid, FundingPostpaid}, Currency: "USD",
	Cache: CacheReadDiscount, LongContext: LongContextTiered, LongThreshold: 200_000,
	Host: "api.x.ai", KeyEnv: []string{"XAI_API_KEY"},
	Notes: []string{
		"A management API exists (management-api.x.ai, management key, per-team prepaid balance and invoice preview with amounts in USD cents) " +
			"but it needs a team ID and a management key; it is not queried.",
		"Prompts that reach the threshold are billed at the higher rate for all tokens of the request.",
		"Not every model accepts Batch API requests; the model page says which.",
	},
	Unverified: []string{
		"response shapes of the management billing endpoints were summarised from the docs page, not tested",
		"the currency is shown as a dollar sign without a code",
		familyUnverified,
	},
	Sources: []usage.Citation{
		cite("https://docs.x.ai/developers/rest-api-reference/management/billing"),
		cite("https://docs.x.ai/docs/key-information/billing"),
		cite("https://docs.x.ai/developers/models"),
		cite("https://docs.x.ai/developers/quickstart"),
	},
}

var mistral = Info{
	ID: "mistral", Name: "Mistral", Color: "#FA520F", Logo: "mistral",
	Families: []Family{{MatchPrefix, "mistral"}, {MatchPrefix, "codestral"}, {MatchPrefix, "devstral"},
		{MatchPrefix, "ministral"}, {MatchPrefix, "magistral"}, {MatchPrefix, "pixtral"}},
	Notes: []string{notVerified},
	Unverified: []string{
		"billing model, currency, credits, cache and batch rules: the billing pages tried returned nothing and the quickstart states none",
		"the API host and the key variable name: the quickstart names neither",
		familyUnverified,
	},
	Sources: []usage.Citation{cite("https://docs.mistral.ai/getting-started/quickstart")},
}

var deepseek = Info{
	ID: "deepseek", Name: "DeepSeek", Color: "#4D6BFE",
	Families: []Family{{MatchPrefix, "deepseek"}},
	Funding:  []Funding{FundingPrepaid},
	Cache:    CacheReadDiscount,
	Grants:   []GrantRule{{"granted balance", "spent before the topped-up balance; the pages state no expiry"}},
	Host:     "api.deepseek.com", KeyEnv: []string{"DEEPSEEK_API_KEY"},
	Endpoints: []Endpoint{{
		Kind: EndpointBalance, Method: "GET", Path: "/user/balance", Key: KeyStandard,
		Source: cite("https://api-docs.deepseek.com/api/get-user-balance"),
	}},
	Notes: []string{
		"The balance is reported in CNY or USD, whichever the account holds.",
		"Input tokens have separate cache-hit and cache-miss rates, each with peak and off-peak prices.",
		"Requests carry Authorization: Bearer with the key, as the quick start's curl example shows.",
	},
	Unverified: []string{"the pricing page shows a dollar sign without a currency code", familyUnverified},
	Sources: []usage.Citation{
		cite("https://api-docs.deepseek.com/api/get-user-balance"),
		cite("https://api-docs.deepseek.com/quick_start/pricing"),
		cite("https://api-docs.deepseek.com/"),
	},
}

var groq = Info{
	ID: "groq", Name: "Groq", Color: "#F55036",
	Funding: []Funding{FundingPostpaid},
	Grants:  []GrantRule{{"promotional credits", "offered at events; the page states no expiry"}},
	KeyEnv:  []string{"GROQ_API_KEY"},
	Notes: []string{
		"Invoiced monthly in arrears, with progressive billing thresholds of 1, 10, 100, 500 and 1000 dollars for new Developer-tier users.",
		"Usage is shown only in the dashboard; " + notVerified,
	},
	Unverified: []string{
		"currency, batch discount and prompt-caching discount: the billing FAQ states none",
		"the API host: the quickstart does not state it",
	},
	Sources: []usage.Citation{
		cite("https://console.groq.com/docs/billing-faqs"),
		cite("https://console.groq.com/docs/quickstart"),
	},
}

var together = Info{
	ID: "together", Name: "Together AI", Color: "#0F6FFF",
	Funding: []Funding{FundingPrepaid},
	Grants:  []GrantRule{{"prepaid credits", "no expiry; the page says that may change with advance notice"}},
	Host:    "api.together.ai", KeyEnv: []string{"TOGETHER_API_KEY"},
	Notes: []string{
		"Fully prepaid; the first purchase is at least 15 dollars and later ones at least 5; free credits do not count toward the minimum.",
		"Balance is in the console; " + notVerified,
	},
	Unverified: []string{"currency code and batch discount: the billing page states neither"},
	Sources: []usage.Citation{
		cite("https://docs.together.ai/docs/billing"),
		cite("https://docs.together.ai/docs/quickstart"),
	},
}

var fireworks = Info{
	ID: "fireworks", Name: "Fireworks AI", Color: "#6720FF",
	Funding: []Funding{FundingPrepaid},
	Host:    "api.fireworks.ai", KeyEnv: []string{"FIREWORKS_API_KEY"},
	Notes: []string{
		"Prepaid credits for self-serve accounts; usage pauses at zero unless Auto Reload is on; contracted customers may be postpaid.",
		"A separate monthly spend limit applies and adding credits does not raise it; total spend can lag live traffic by a day or more.",
		notVerified,
	},
	Unverified: []string{"credit expiry, minimum top-up, currency, batch and cached-token discounts: the billing FAQ states none"},
	Sources: []usage.Citation{
		cite("https://docs.fireworks.ai/faq-new/billing-pricing/how-does-billing-and-credit-usage-work"),
		cite("https://docs.fireworks.ai/getting-started/quickstart"),
	},
}

var moonshot = Info{
	ID: "moonshot", Name: "Moonshot (Kimi)", Color: "#1783FF",
	Families: []Family{{MatchPrefix, "kimi"}, {MatchPrefix, "moonshot"}},
	Funding:  []Funding{FundingPrepaid}, Currency: "USD",
	Cache: CacheReadDiscount,
	Host:  "api.moonshot.ai", KeyEnv: []string{"MOONSHOT_API_KEY"},
	Endpoints: []Endpoint{{
		Kind: EndpointBalance, Method: "GET", Path: "/v1/users/me/balance", Key: KeyStandard,
		Source: cite("https://platform.kimi.ai/docs/api/balance"),
	}},
	Notes: []string{
		"Keys from platform.kimi.ai and platform.kimi.com are not interchangeable; only the .ai host is queried.",
		"Context caching is automatic for repeated prefixes; for K3 models cached input is billed at the cache-hit price with no cache-write charge.",
		"Inference is pay-as-you-go per token; Kimi membership and Kimi Code are separate products.",
	},
	Unverified: []string{
		"voucher expiry and the recharge rules are not stated",
		"Kimi membership and Kimi Code plan prices: the pages read did not list them, so no catalog is given",
		familyUnverified,
	},
	Sources: []usage.Citation{
		cite("https://platform.kimi.ai/docs/api/balance"),
		cite("https://platform.kimi.ai/docs/pricing/chat"),
		cite("https://platform.kimi.ai/docs/guide/start-using-kimi-api"),
	},
}

var zai = Info{
	ID: "zai", Name: "Z.ai", Color: "#2F6BFF",
	Families: []Family{{MatchPrefix, "glm"}},
	Currency: "USD", Cache: CacheReadDiscount,
	Host: "api.z.ai",
	Notes: []string{
		"Prices are in USD; cached input is billed below standard input and cache storage is free for a limited time.",
		"The GLM Coding Plan has Lite, Pro and Max tiers with 2,000, 12,000 and 28,000 credits per five hours and 10,000, 60,000 and 140,000 per week; only an entry price (from 18 USD) is stated, so no catalog is given.",
		notVerified,
	},
	Unverified: []string{
		"prepaid or postpaid billing and batch discount: not stated",
		"the API key variable: the quickstart passes the key directly and names none",
		"the Coding Plan endpoint host: the quickstart links to a separate guide",
		familyUnverified,
	},
	Sources: []usage.Citation{
		cite("https://docs.z.ai/guides/overview/pricing"),
		cite("https://docs.z.ai/guides/overview/quick-start"),
		cite("https://docs.z.ai/devpack/overview"),
	},
}

var alibaba = Info{
	ID: "alibaba", Name: "Alibaba Model Studio", Color: "#FF6A00",
	Families: []Family{{MatchPrefix, "qwen"}},
	Currency: "USD", Cache: CacheReadAndWrite,
	Tiers:   []TierRule{{"batch", TierDiscount, "50 percent of the real-time price for input and output tokens", 0.5}},
	Grants:  []GrantRule{{"free quota", "90 days from activation or model release, for some models in the Singapore region only"}},
	KeyEnv:  []string{"DASHSCOPE_API_KEY"},
	Catalog: &alibabaCatalog,
	Notes: []string{
		"Pay-as-you-go by default. Explicit context-cache creation is billed at 125 percent of the input price and hits at 10 percent.",
		"The international host is per workspace ({WorkspaceId}.ap-southeast-1.maas.aliyuncs.com), so no single host is registered.",
		notVerified,
	},
	Unverified: []string{"prepaid or postpaid billing: the billing page says only pay-as-you-go", familyUnverified},
	Sources: []usage.Citation{
		cite("https://www.alibabacloud.com/help/en/model-studio/billing-for-model-studio"),
		cite("https://www.alibabacloud.com/help/en/model-studio/first-api-call-to-qwen"),
	},
}

var copilot = Info{
	ID: "copilot", Name: "GitHub Copilot", Color: "#8534F3",
	Funding: []Funding{FundingSubscription}, Currency: "USD",
	Host:    "api.github.com",
	Catalog: &copilotCatalog,
	Notes: []string{
		"GitHub's Copilot metrics endpoints serve organizations and enterprises only and none applies to a personal plan, so none is queried.",
	},
	Sources: []usage.Citation{
		cite("https://docs.github.com/en/rest/copilot/copilot-usage-metrics"),
		cite("https://docs.github.com/en/copilot/get-started/plans"),
	},
}

var cursor = Info{
	ID: "cursor", Name: "Cursor", Color: "#2B2B2B",
	Funding: []Funding{FundingSubscription}, Currency: "USD",
	Host:    "api.cursor.com",
	Catalog: &cursorCatalog,
	Notes: []string{
		"Cursor's spend and usage endpoints need a team API key and report on teams, not a personal plan, so none is queried.",
	},
	Sources: []usage.Citation{
		cite("https://cursor.com/docs/account/teams/admin-api"),
		cite("https://cursor.com/pricing"),
	},
}
