package provider

import "agenttricks/internal/usage"

// A zero Weekly means the provider publishes no figure.

var claudeCatalog = usage.PlanCatalog{
	Provider: "anthropic", Name: "Claude", Harness: "claude",
	Tiers: []usage.Tier{
		{Key: "pro", Name: "Pro", Price: 20, Weekly: 1, FiveHour: true},
		{Key: "max", Name: "Max", Price: 100, Weekly: 5, FiveHour: true, APICredit: 100},
		{Key: "ultra", Name: "Ultra", Price: 200, Weekly: 10, FiveHour: false, APICredit: 200},
	},
	Notes: []string{
		"Max has five times the usage of Pro every five hours and every week; Ultra has ten times Pro's weekly usage.",
		"Ultra has no five-hour limit only once Anthropic has verified the account.",
		"The monthly API credit does not carry over and does not cover interactive Claude Code.",
	},
	Sources: []usage.Citation{
		cite("https://support.claude.com/en/articles/8325606-what-is-the-pro-plan"),
		cite("https://support.claude.com/en/articles/11049741-what-is-the-max-plan"),
		cite("https://support.claude.com/en/articles/17728952-what-is-the-ultra-plan"),
		cite("https://support.claude.com/en/articles/17154008-monthly-api-credits-for-max-ultra-and-team-plans"),
	},
}

var chatgptCatalog = usage.PlanCatalog{
	Provider: "openai", Name: "ChatGPT", Harness: "codex",
	// The disk keys prolite and pro are inferred from logs of accounts that
	// held those tiers; the key of the 500 dollar tier is unknown.
	Tiers: []usage.Tier{
		{Key: "plus", Name: "Plus", Price: 20, FiveHour: true},
		{Key: "prolite", Name: "Pro 100", Price: 100},
		{Key: "pro", Name: "Pro 200", Price: 200},
		{Name: "Pro 500", Price: 500},
	},
	Notes: []string{
		"OpenAI publishes no allowance figures for Pro and says Pro has no five-hour limit.",
		"The pricing page lists the three Pro tiers at 100, 200 and 500 dollars without naming them; the names are ours.",
		"Included API credit for Pro was not verified and is not counted.",
	},
	Sources: []usage.Citation{cite("https://learn.chatgpt.com/docs/pricing")},
}

var googleCatalog = usage.PlanCatalog{
	Provider: "google", Name: "Google AI", Harness: "gemini",
	Tiers: []usage.Tier{
		{Name: "Google AI Pro", Price: 19.99},
		{Name: "Google AI Ultra", Price: 99.99},
	},
	Notes: []string{
		"Google lists Ultra as starting at 99.99 dollars and also lists a 199.99 dollar tier; only the starting price is used.",
		"Gemini CLI limits requests per day: 1,500 with Google AI Pro, 2,000 with Google AI Ultra, 1,000 with Code Assist (Individual); no weekly or five-hour window is published.",
		"The subscriptions page does not mention Gemini CLI allowances; the limits come from Gemini CLI's own quota page.",
	},
	Sources: []usage.Citation{
		cite("https://gemini.google/subscriptions/"),
		cite("https://github.com/google-gemini/gemini-cli/blob/main/docs/resources/quota-and-pricing.md"),
		cite("https://geminicli.com/plans/"),
	},
}

var cursorCatalog = usage.PlanCatalog{
	Provider: "cursor", Name: "Cursor", Harness: "cursor",
	Tiers: []usage.Tier{
		{Name: "Plus", Price: 8, Weekly: 1},
		{Name: "Premium", Price: 30, Weekly: 4},
		{Name: "Super", Price: 100, Weekly: 15},
		{Name: "Ultra", Price: 200, Weekly: 50},
	},
	Notes: []string{
		"Allowances are stated relative to Plus and refresh weekly; prices exclude taxes.",
		"The page describes Plus as a shared usage pool covering Grok models only.",
	},
	Sources: []usage.Citation{cite("https://cursor.com/pricing")},
}

var copilotCatalog = usage.PlanCatalog{
	Provider: "copilot", Name: "GitHub Copilot", Harness: "copilot",
	Tiers: []usage.Tier{
		{Name: "Pro", Price: 10},
		{Name: "Pro+", Price: 39},
	},
	Notes: []string{
		"Allowances are monthly GitHub AI Credits, not weekly: Pro includes 1,500 (1,000 base and 500 flex) and Pro+ 7,000 (3,900 base and 3,100 flex).",
		"The page states no price for extra credits.",
	},
	Sources: []usage.Citation{cite("https://docs.github.com/en/copilot/get-started/plans")},
}

var alibabaCatalog = usage.PlanCatalog{
	Provider: "alibaba", Name: "Alibaba Coding Plan",
	Tiers: []usage.Tier{{Name: "Pro", Price: 50, FiveHour: true}},
	Notes: []string{
		"Only Pro is offered; Lite no longer takes new subscriptions. Pro allows 6,000 requests per five hours, 45,000 per week and 90,000 per month, and the first limit reached pauses calls.",
		"The page shows 50 with a dollar sign and no currency code.",
	},
	Sources: []usage.Citation{cite("https://www.alibabacloud.com/help/en/model-studio/coding-plan")},
}
