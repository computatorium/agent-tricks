package settings

import "agenttricks/internal/dash/layout"

// Settings for ax usage and ax dash (CLAUDE.md R13). Lists that mirror enums in
// internal/usage and internal/tui are checked against them by tests there.
var usageKeys = []Spec{
	{"usage.range", "Usage", KindEnum, []string{"today", "7d", "30d", "all"}, "today", "Period ax usage and ax dash open on."},
	{"usage.filter", "Usage", KindText, nil, "", "Filter applied on start, such as provider:anthropic project:ax cost>1."},
	{"usage.harnesses", "Usage", KindList, []string{"claude", "codex", "pi", "opencode", "cursor", "gemini", "antigravity", "zed", "copilot", "hermes"}, "claude,codex,pi,opencode,cursor,gemini,antigravity,zed,copilot,hermes", "Which harness logs to read."},
	{"usage.dirs", "Usage", KindText, nil, "", "Extra harness data directories as harness=PATH pairs separated by commas; each is read as another account."},
	{"usage.keys", "Usage", KindText, nil, "", "Extra API-key environment variables as provider=NAME pairs separated by commas. ax keeps the names, never the keys."},
	{"usage.accounts", "Usage", KindEnum, []string{"on", "off"}, "on", "Query each account's limit, credit and billing endpoints when online."},
	{"usage.poll", "Usage", KindDuration, nil, "60s", "Shortest time between account queries."},
	{"usage.budget.daily", "Usage", KindInt, nil, "0", "Daily spend budget in dollars. 0 means none."},
	{"usage.budget.weekly", "Usage", KindInt, nil, "0", "Weekly spend budget in dollars. 0 means none."},
	{"usage.budget.monthly", "Usage", KindInt, nil, "0", "Monthly spend budget in dollars. 0 means none."},
	{"usage.budget.warn", "Usage", KindInt, nil, "80", "Notify when spend passes this percentage of a budget, and again at 100."},
	{"usage.budget.basis", "Usage", KindEnum, []string{"paid", "value"}, "paid", "What a budget counts: money paid per token, or all use at API prices."},
	{"usage.stale_after", "Usage", KindDuration, nil, "2160h", "Warn when provider rules and plan facts are older than this. 0 means never."},
	{"usage.tips.hidden", "Usage", KindList, []string{"limit-soon", "budget-pace", "session-waiting", "run-unfinished", "budget-unset", "tier-fit", "hooks-off", "harness-unread", "accounts-off", "prices-stale", "facts-stale"}, "", "Choose which tips to hide on the dashboard."},
	{"dash.screen", "Usage", KindEnum, []string{"overview", "agents", "providers", "accounts", "models", "sessions", "plans", "settings"}, "overview", "The browser opens on Agents and the terminal on Overview until you choose a screen for both."},
	{"dash.interval", "Usage", KindDuration, nil, "1s", "How often ax checks the logs. The minimum is 200ms."},
	{"dash.logo", "Usage", KindEnum, []string{"auto", "none", "moon", "anthropic", "claude", "openai", "codex", "google", "gemini", "mistral", "meta", "xai", "pi", "eye"}, "auto", "Auto follows the top provider in the terminal overview."},
	{"dash.tips", "Usage", KindInt, []string{"0", "5"}, "3", "How many tips the dashboard overview shows. 0 shows none."},
	{layout.Setting, "Usage", KindLayout, nil, "", "Dashboard widget order, size and visibility. Empty restores defaults."},
}
