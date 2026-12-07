package account

import (
	"encoding/json"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"agenttricks/internal/usage"
)

// ClaudeTier maps the oauthAccount entry of .claude.json to the catalog key
// and the name to show; key is "" when the tier is not in the catalog.
func ClaudeTier(account map[string]any) (key, name string) {
	if account == nil {
		return "", ""
	}
	kind := strings.ToLower(text(account["organizationType"]))
	limit := strings.ToLower(text(account["organizationRateLimitTier"]))
	both := kind + " " + limit
	switch {
	case strings.Contains(both, "ultra") || strings.Contains(both, "20x"):
		key = "ultra"
	case strings.Contains(both, "max"):
		key = "max"
	case strings.Contains(both, "claude_pro") || kind == "pro":
		key = "pro"
	}
	return key, strings.ReplaceAll(strings.TrimPrefix(kind, "claude_"), "_", " ")
}

// claudeWindows reads the usage document of Claude's account endpoint, which
// Claude Code also caches in .claude.json. Two shapes exist: a list of
// limits, and an older one entry per limit.
func claudeWindows(doc map[string]any) []usage.Window {
	var out []usage.Window
	if limits, _ := doc["limits"].([]any); len(limits) > 0 {
		for _, entry := range limits {
			if window, ok := claudeLimit(object(entry)); ok {
				out = append(out, window)
			}
		}
	} else {
		out = olderClaudeWindows(doc)
	}
	// Promotional allowances come and go under names that cannot be known in advance.
	for _, key := range slices.Sorted(maps.Keys(doc)) {
		entry := object(doc[key])
		used, ok := number(entry["utilization"])
		if strings.Contains(key, "promo") && ok && entry["resets_at"] != nil && entry["resets_at"] != "" {
			out = append(out, usage.Window{Label: "promo", Used: used / 100, Resets: timestamp(entry["resets_at"])})
		}
	}
	return out
}

func claudeLimit(limit map[string]any) (usage.Window, bool) {
	percent, ok := number(limit["percent"])
	if !ok {
		return usage.Window{}, false
	}
	kind := text(limit["kind"])
	label := strings.ReplaceAll(kind, "_", " ")
	if kind == "" {
		label = "limit"
	}
	if name := text(object(object(limit["scope"])["model"])["display_name"]); name != "" {
		label = name
	}
	minutes := usage.WeekMinutes
	switch kind {
	case "session":
		label, minutes = usage.LabelFiveHour, usage.SessionMinutes
	case "weekly_all":
		label = usage.LabelWeekly
	}
	return usage.Window{Label: label, Minutes: minutes, Used: percent / 100, Resets: timestamp(limit["resets_at"])}, true
}

func olderClaudeWindows(doc map[string]any) []usage.Window {
	shapes := []struct {
		key, label string
		minutes    int
	}{
		{"five_hour", usage.LabelFiveHour, usage.SessionMinutes},
		{"seven_day", usage.LabelWeekly, usage.WeekMinutes},
		{"seven_day_opus", "Opus", usage.WeekMinutes},
		{"seven_day_sonnet", "Sonnet", usage.WeekMinutes},
	}
	var out []usage.Window
	for _, shape := range shapes {
		entry := object(doc[shape.key])
		if used, ok := number(entry["utilization"]); ok {
			out = append(out, usage.Window{Label: shape.label, Minutes: shape.minutes, Used: used / 100, Resets: timestamp(entry["resets_at"])})
		}
	}
	return out
}

// money reads dollars from {"amount_minor": 2000, "exponent": 2} or from a
// bare count of minor units with the given decimal places.
func money(v any, places float64) (float64, bool) {
	if object(v) != nil {
		if exponent, ok := number(object(v)["exponent"]); ok {
			places = exponent
		}
		v = object(v)["amount_minor"]
	}
	n, ok := number(v)
	if !ok || places < 0 || places > 6 {
		return 0, false
	}
	scale := 1.0
	for range int(places) {
		scale *= 10
	}
	return n / scale, true
}

func firstNumber(values ...func() (float64, bool)) (float64, bool) {
	for _, value := range values {
		if n, ok := value(); ok {
			return n, true
		}
	}
	return 0, false
}

func spaced(v any) string { return strings.ReplaceAll(text(v), "_", " ") }

// claudeCredits reads the pay-as-you-go spend and promotional credit.
func claudeCredits(doc map[string]any) []usage.Credit {
	var out []usage.Credit
	if spend := object(doc["spend"]); spend != nil {
		credit := usage.Credit{Kind: usage.CreditUsage, Unit: "USD", Enabled: spend["enabled"] == true, HasEnabled: true, Note: spaced(spend["disabled_reason"])}
		credit.Used, credit.HasUsed = money(spend["used"], 2)
		credit.Limit, credit.HasLimit = money(spend["limit"], 2)
		credit.Balance, credit.HasBalance = money(spend["balance"], 2)
		out = append(out, credit)
	} else if extra := object(doc["extra_usage"]); extra != nil {
		places, ok := number(extra["decimal_places"])
		if !ok {
			places = 2
		}
		credit := usage.Credit{Kind: usage.CreditUsage, Unit: "USD", Enabled: extra["is_enabled"] == true, HasEnabled: true, Note: spaced(extra["disabled_reason"])}
		credit.Used, credit.HasUsed = money(extra["used_credits"], places)
		credit.Limit, credit.HasLimit = money(extra["monthly_limit"], places)
		out = append(out, credit)
	}
	return append(out, claudePromo(doc))
}

// claudePromo reads the promotional credit. The entry has only been seen
// empty, so its fields are a guess from its neighbours'.
func claudePromo(doc map[string]any) usage.Credit {
	credit := usage.Credit{Kind: usage.CreditPromo, Unit: "USD"}
	promo := object(doc["promo_credits"])
	if promo == nil {
		_, present := doc["promo_credits"]
		if present {
			credit.Balance, credit.HasBalance, credit.Note = 0, true, "none"
		} else {
			credit.Note = "not reported"
		}
		return credit
	}
	bare := func(key string) func() (float64, bool) { return func() (float64, bool) { return number(promo[key]) } }
	minor := func(key string) func() (float64, bool) { return func() (float64, bool) { return money(promo[key], 2) } }
	credit.Balance, credit.HasBalance = firstNumber(bare("remaining_dollars"), minor("balance"), minor("remaining"))
	credit.Limit, credit.HasLimit = firstNumber(bare("limit_dollars"), minor("limit"))
	credit.Used, credit.HasUsed = firstNumber(bare("used_dollars"), minor("used"))
	if !credit.HasBalance && credit.HasLimit && credit.HasUsed {
		credit.Balance, credit.HasBalance = max(credit.Limit-credit.Used, 0), true
	}
	if !credit.HasBalance {
		credit.Note = "amount not readable"
	}
	return credit
}

// cachedClaude is what Claude Code cached about the account's plan and limits.
type cachedClaude struct {
	Seen    time.Time
	Key     string // catalog key; "" when unknown
	Tier    string
	Windows []usage.Window
	Credits []usage.Credit
}

// parseClaudeConfig reads cachedUsageUtilization and oauthAccount from the
// decoded .claude.json; ok is false when no usage was cached.
func parseClaudeConfig(doc map[string]any) (cachedClaude, bool) {
	cached := object(doc["cachedUsageUtilization"])
	utilization := object(cached["utilization"])
	fetched, ok := number(cached["fetchedAtMs"])
	if utilization == nil || !ok || fetched <= 0 {
		return cachedClaude{}, false
	}
	key, tier := ClaudeTier(object(doc["oauthAccount"]))
	return cachedClaude{
		Seen: time.UnixMilli(int64(fetched)), Key: key, Tier: tier,
		Windows: claudeWindows(utilization), Credits: claudeCredits(utilization),
	}, true
}

func (c cachedClaude) planName() string {
	if c.Key != "" {
		return c.Key
	}
	return c.Tier
}

func (c cachedClaude) reading() usage.Reading {
	return usage.Reading{State: usage.ReadingLocal, Seen: c.Seen, Windows: c.Windows, Credits: c.Credits,
		Notes: []string{"Read from Claude Code's cached usage; not a live account query."}}
}

// readClaudeConfig decodes only the two entries of Claude Code's config that
// ax needs, the account entry and the cached usage; everything else in the
// file, which may hold a key, is skipped without being kept.
func readClaudeConfig(path string) map[string]any {
	data, err := os.ReadFile(path)
	if err != nil {
		return map[string]any{}
	}
	var raw struct {
		Account json.RawMessage `json:"oauthAccount"`
		Cached  json.RawMessage `json:"cachedUsageUtilization"`
	}
	if json.Unmarshal(data, &raw) != nil {
		return map[string]any{}
	}
	doc := map[string]any{}
	for name, entry := range map[string]json.RawMessage{"oauthAccount": raw.Account, "cachedUsageUtilization": raw.Cached} {
		var value any
		if len(entry) > 0 && json.Unmarshal(entry, &value) == nil && value != nil {
			doc[name] = value
		}
	}
	return doc
}
