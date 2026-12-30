package report

import (
	"time"

	"agenttricks/internal/usage"
)

// usageObject is the shape of every usage row in the JSON document.
type usageObject struct {
	Input             int64      `json:"input"`
	Output            int64      `json:"output"`
	CacheRead         int64      `json:"cache_read"`
	CacheWrite        int64      `json:"cache_write"`
	Tokens            int64      `json:"tokens"`
	Cost              float64    `json:"cost"`
	UnpricedRequests  int        `json:"unpriced_requests,omitempty"`
	Requests          int        `json:"requests"`
	Last              *time.Time `json:"last"`
	Reasoning         int64      `json:"reasoning"`
	MeteredCost       float64    `json:"metered_cost"`
	SubscriptionValue float64    `json:"subscription_value"`
	SubagentCost      float64    `json:"subagent_cost"`
}

// modelObject adds what only a model row knows.
type modelObject struct {
	usageObject
	Provider string `json:"provider"`
	Priced   string `json:"priced"`
}

type sessionObject struct {
	ID       string     `json:"id"`
	Harness  string     `json:"harness"`
	Surface  string     `json:"surface"`
	Account  string     `json:"account"`
	Project  string     `json:"project"`
	Model    string     `json:"model"`
	Provider string     `json:"provider"`
	First    *time.Time `json:"first"`
	usageObject
}

type filterObject struct {
	Text      string     `json:"text"`
	Range     string     `json:"range"`
	Since     *time.Time `json:"since"`
	Until     *time.Time `json:"until"`
	Any       []string   `json:"any"`
	Providers []string   `json:"providers"`
	Accounts  []string   `json:"accounts"`
	Models    []string   `json:"models"`
	Harnesses []string   `json:"harnesses"`
	Projects  []string   `json:"projects"`
	Sessions  []string   `json:"sessions"`
	Billing   []string   `json:"billing"`
	Subagent  *bool      `json:"subagent"`
	MinCost   *float64   `json:"min_cost"`
	MaxCost   *float64   `json:"max_cost"`
	MinTokens *int64     `json:"min_tokens"`
	MaxTokens *int64     `json:"max_tokens"`
}

type spendObject struct {
	MeteredUnattributed float64  `json:"metered_unattributed,omitempty"`
	Metered             float64  `json:"metered"`
	Reported            *float64 `json:"reported"`
	SubscriptionFees    float64  `json:"subscription_fees"`
	SubscriptionValue   float64  `json:"subscription_value"`
	Free                float64  `json:"free"`
	Unknown             float64  `json:"unknown"`
	Paid                float64  `json:"paid"`
}

type budgetObject struct {
	Period   string     `json:"period"`
	Limit    float64    `json:"limit"`
	Spent    float64    `json:"spent"`
	Forecast float64    `json:"forecast"`
	Ends     *time.Time `json:"ends"`
	Level    string     `json:"level"`
}

type forecastObject struct {
	MonthToDate float64    `json:"month_to_date"`
	MonthEnd    float64    `json:"month_end"`
	Month       *time.Time `json:"month"`
	DailyMean   float64    `json:"daily_mean"`
}

type harnessObject struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Installed bool   `json:"installed"`
	Files     int    `json:"files"`
	Requests  int    `json:"requests"`
	Opaque    bool   `json:"opaque"`
	Note      string `json:"note"`
}

type priceObject struct {
	Rows   int     `json:"rows"`
	AsOf   *string `json:"as_of"`
	Source string  `json:"source"`
	Stale  bool    `json:"stale"`
}

type document struct {
	Range           string                 `json:"range"`
	Total           usageObject            `json:"total"`
	Sessions        int                    `json:"sessions"`
	TopProvider     *string                `json:"top_provider"`
	UnpricedTokens  int64                  `json:"unpriced_tokens"`
	PreviousCost    *float64               `json:"previous_cost"`
	Change          *float64               `json:"change"`
	BurnPerHour     float64                `json:"burn_per_hour"`
	TokensPerMinute float64                `json:"tokens_per_minute"`
	ActiveSessions  int                    `json:"active_sessions"`
	Models          map[string]modelObject `json:"models"`
	Providers       map[string]usageObject `json:"providers"`
	Tools           map[string]usageObject `json:"tools"`
	Plans           []planObject           `json:"plans"`
	PlanData        planData               `json:"plan_data"`
	FactsStale      bool                   `json:"facts_stale"`
	Filter          filterObject           `json:"filter"`
	Spend           spendObject            `json:"spend"`
	Accounts        []accountObject        `json:"accounts"`
	Projects        map[string]usageObject `json:"projects"`
	SessionList     []sessionObject        `json:"session_list"`
	Budgets         []budgetObject         `json:"budgets"`
	Forecast        forecastObject         `json:"forecast"`
	Harnesses       []harnessObject        `json:"harnesses"`
	Prices          priceObject            `json:"prices"`
}

// Document is the JSON document for ax usage --json: every number the card
// shows and more. Numbers that are not known are null, never zero.
func Document(s usage.Snapshot) any {
	stats := s.Stats
	doc := document{
		Range:           string(stats.Range),
		Total:           usageOf(stats.Total),
		Sessions:        stats.SessionCount,
		UnpricedTokens:  stats.UnpricedTokens,
		BurnPerHour:     stats.Burn,
		TokensPerMinute: stats.Rate,
		ActiveSessions:  stats.Active,
		Models:          map[string]modelObject{},
		Providers:       map[string]usageObject{},
		Tools:           map[string]usageObject{},
		Projects:        map[string]usageObject{},
		SessionList:     []sessionObject{},
		Filter:          filterOf(s.Filter),
		Spend:           spendOf(s.Spend),
		Plans:           plansOf(s.Plans),
		PlanData:        planDataOf(s.FactsStale),
		FactsStale:      s.FactsStale,
		Accounts:        accountsOf(s),
		Budgets:         budgetsOf(s.Budgets),
		Forecast:        forecastObject{s.Forecast.MonthToDate, s.Forecast.MonthEnd, stamp(s.Forecast.Month), s.Forecast.DailyMean},
		Harnesses:       harnessesOf(s.Harnesses),
		Prices:          priceObject{Rows: s.Prices.Rows, Source: s.Prices.Source, Stale: s.Prices.Stale},
	}
	if doc.Range == "" {
		doc.Range = string(s.Filter.EffectiveRange())
	}
	if top := stats.TopProvider(); top != "" {
		doc.TopProvider = &top
	}
	if stats.Range.Days() > 0 && !stats.PreviousPartial {
		previous := stats.Previous
		doc.PreviousCost = &previous
	}
	if change, ok := stats.Change(); ok {
		doc.Change = &change
	}
	if s.Prices.AsOf != "" {
		doc.Prices.AsOf = &s.Prices.AsOf
	}
	for name, row := range stats.Models {
		doc.Models[name] = modelObject{usageObject: usageOf(row), Provider: row.Provider, Priced: string(row.Priced)}
	}
	for name, row := range stats.Providers {
		doc.Providers[name] = usageOf(row)
	}
	for key, row := range stats.Harnesses {
		doc.Tools[key.String()] = usageOf(row)
	}
	for path, row := range stats.Projects {
		doc.Projects[path] = usageOf(row)
	}
	for _, session := range stats.Sessions {
		doc.SessionList = append(doc.SessionList, sessionOf(session))
	}
	return doc
}

func stamp(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

func usageOf(r usage.Row) usageObject {
	return usageObject{
		Input: r.Input, Output: r.Output, CacheRead: r.CacheRead, CacheWrite: r.CacheWrite, Tokens: r.Tokens(),
		Cost: r.Cost, UnpricedRequests: r.UnpricedRequests, Requests: r.Requests, Last: stamp(r.Last), Reasoning: r.Reasoning,
		MeteredCost: r.Metered, SubscriptionValue: r.Subscription, SubagentCost: r.SubagentCost,
	}
}

func sessionOf(s usage.SessionRow) sessionObject {
	return sessionObject{
		ID: s.ID, Harness: s.Harness, Surface: string(s.Surface), Account: s.Account, Project: s.Project,
		Model: s.Model, Provider: s.Provider, First: stamp(s.First), usageObject: usageOf(s.Row),
	}
}

func filterOf(f usage.Filter) filterObject {
	out := filterObject{
		Text: f.String(), Range: string(f.EffectiveRange()), Since: stamp(f.Since), Until: stamp(f.Until),
		Any: nonNil(f.Any), Providers: nonNil(f.Providers), Accounts: nonNil(f.Accounts), Models: nonNil(f.Models),
		Harnesses: nonNil(f.Harnesses), Projects: nonNil(f.Projects), Sessions: nonNil(f.Sessions), Billing: []string{},
	}
	for _, b := range f.Billing {
		out.Billing = append(out.Billing, string(b))
	}
	if f.HasSubagent {
		out.Subagent = &f.Subagent
	}
	if f.MinCost != 0 {
		out.MinCost = &f.MinCost
	}
	if f.MaxCost != 0 {
		out.MaxCost = &f.MaxCost
	}
	if f.MinTokens != 0 {
		out.MinTokens = &f.MinTokens
	}
	if f.MaxTokens != 0 {
		out.MaxTokens = &f.MaxTokens
	}
	return out
}

func nonNil(list []string) []string {
	if list == nil {
		return []string{}
	}
	return list
}

func spendOf(s usage.Spend) spendObject {
	out := spendObject{Metered: s.Metered, MeteredUnattributed: s.MeteredUnattributed, SubscriptionFees: s.SubscriptionFees, SubscriptionValue: s.SubscriptionValue,
		Free: s.Free, Unknown: s.Unknown, Paid: s.Paid()}
	if s.HasReported {
		out.Reported = &s.Reported
	}
	return out
}

func budgetsOf(budgets []usage.BudgetStatus) []budgetObject {
	out := make([]budgetObject, len(budgets))
	for i, b := range budgets {
		out[i] = budgetObject{string(b.Period), b.Limit, b.Spent, b.Forecast, stamp(b.Ends), string(b.Level)}
	}
	return out
}

func harnessesOf(harnesses []usage.HarnessStatus) []harnessObject {
	out := make([]harnessObject, len(harnesses))
	for i, h := range harnesses {
		out[i] = harnessObject{h.ID, h.Name, h.Installed, h.Files, h.Requests, h.Opaque, h.Note}
	}
	return out
}
