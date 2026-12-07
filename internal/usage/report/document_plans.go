package report

import (
	"math"
	"time"

	"agenttricks/internal/usage"
	"agenttricks/internal/usage/provider"
)

type windowObject struct {
	Label           string                    `json:"label"`
	Minutes         int                       `json:"minutes"`
	Used            float64                   `json:"used"`
	ResetsAt        *time.Time                `json:"resets_at"`
	Pace            *float64                  `json:"pace"`
	RunsOut         *time.Time                `json:"runs_out_at"`
	Forecast        *float64                  `json:"forecast"`
	Exhaustion      *usage.ExhaustionForecast `json:"exhaustion,omitempty"`
	ObservedAt      *time.Time                `json:"observed_at,omitempty"`
	GiftedReset     *time.Time                `json:"gifted_reset_at,omitempty"`
	LastGiftedReset *time.Time                `json:"last_gifted_reset_at,omitempty"`
}

type creditObject struct {
	Kind    string     `json:"kind"`
	Unit    string     `json:"unit"`
	Enabled *bool      `json:"enabled"`
	Used    *float64   `json:"used"`
	Limit   *float64   `json:"limit"`
	Balance *float64   `json:"balance"`
	Expires *time.Time `json:"expires"`
	Note    string     `json:"note"`
}

type optionObject struct {
	Plan        string   `json:"plan"`
	Price       float64  `json:"price"`
	Current     bool     `json:"current"`
	Allowance   *float64 `json:"allowance_multiple"`
	Basis       *string  `json:"basis"`
	WeeklyValue *float64 `json:"weekly_value"`
	PeakWeek    *float64 `json:"peak_week"`
	FiveHour    bool     `json:"five_hour_limit"`
	APICredit   float64  `json:"api_credit_per_month"`
	Verdict     *string  `json:"verdict"`
	Recommended *bool    `json:"recommended"`
}

type planObject struct {
	Provider      string         `json:"provider"`
	Account       string         `json:"account"`
	Name          string         `json:"name"`
	Plan          string         `json:"plan"`
	Price         *float64       `json:"price"`
	State         string         `json:"state"`
	Seen          *time.Time     `json:"seen"`
	Windows       []windowObject `json:"windows"`
	Credits       []creditObject `json:"credits"`
	APICredit     float64        `json:"api_credit_per_month"`
	Weeks         []*float64     `json:"weeks"`
	WeeksEst      bool           `json:"weeks_estimated"`
	PeakWeek      *float64       `json:"peak_week"`
	LimitHits     map[string]int `json:"limit_hits"`
	Spend         float64        `json:"spend"`
	WeeklyValue   *float64       `json:"weekly_value"`
	WeeksMeasured int            `json:"weeks_measured"`
	Options       []optionObject `json:"options"`
	Problem       string         `json:"problem"`
	Notes         []string       `json:"notes"`
}

type planData struct {
	AsOf    string              `json:"as_of"`
	Stale   bool                `json:"stale"`
	Sources map[string][]string `json:"sources"`
}

type reportedCost struct {
	Start    time.Time `json:"start"`
	End      time.Time `json:"end"`
	Amount   float64   `json:"amount"`
	Currency string    `json:"currency"`
	Label    string    `json:"label"`
}

type accountObject struct {
	Key      string         `json:"key"`
	Provider string         `json:"provider"`
	Kind     string         `json:"kind"`
	Label    string         `json:"label"`
	Nickname string         `json:"nickname"`
	Source   string         `json:"source"`
	Harness  string         `json:"harness"`
	Plan     string         `json:"plan"`
	State    string         `json:"state"`
	Seen     *time.Time     `json:"seen"`
	Error    string         `json:"error"`
	Windows  []windowObject `json:"windows"`
	Credits  []creditObject `json:"credits"`
	Costs    []reportedCost `json:"costs"`
	Notes    []string       `json:"notes"`
	Usage    *usageObject   `json:"usage"`
}

// known is the pointer to v, or nil when it is not known.
func known(v float64, ok bool) *float64 {
	if !ok || math.IsNaN(v) {
		return nil
	}
	return &v
}

func nonZero(v float64) *float64 { return known(v, v != 0) }

func textOrNil(text string) *string {
	if text == "" {
		return nil
	}
	return &text
}

func windowsOf(windows []usage.Window) []windowObject {
	out := make([]windowObject, len(windows))
	for i, w := range windows {
		out[i] = windowObject{Label: w.Label, Minutes: w.Minutes, Used: w.Used, ResetsAt: stamp(w.Resets),
			Pace: known(w.Pace, w.HasPace), RunsOut: stamp(w.RunsOut), Forecast: known(w.Forecast, w.HasForecast),
			Exhaustion: w.Exhaustion, ObservedAt: stamp(w.ObservedAt), GiftedReset: w.GiftedReset, LastGiftedReset: w.LastGiftedReset}
	}
	return out
}

func creditsOf(credits []usage.Credit) []creditObject {
	out := make([]creditObject, len(credits))
	for i, c := range credits {
		out[i] = creditObject{Kind: string(c.Kind), Unit: c.Unit, Used: known(c.Used, c.HasUsed), Limit: known(c.Limit, c.HasLimit),
			Balance: known(c.Balance, c.HasBalance), Expires: stamp(c.Expires), Note: c.Note}
		if c.HasEnabled {
			enabled := c.Enabled
			out[i].Enabled = &enabled
		}
	}
	return out
}

func optionsOf(options []usage.TierOption) []optionObject {
	out := make([]optionObject, len(options))
	for i, o := range options {
		out[i] = optionObject{Plan: o.Name, Price: o.Price, Current: o.Current, Allowance: nonZero(o.Multiple),
			Basis: textOrNil(o.Basis), WeeklyValue: nonZero(o.WeeklyValue), PeakWeek: known(o.Need, o.HasNeed),
			FiveHour: o.FiveHour, APICredit: o.APICredit, Verdict: textOrNil(o.Verdict)}
		if o.HasGood {
			good := o.Good
			out[i].Recommended = &good
		}
	}
	return out
}

func plansOf(plans []usage.Plan) []planObject {
	out := make([]planObject, len(plans))
	for i, p := range plans {
		weeks := make([]*float64, len(p.Weeks))
		for j, w := range p.Weeks {
			weeks[j] = known(w.Used, w.Known)
		}
		hits := map[string]int{}
		for label, n := range p.Hits {
			hits[label] = n
		}
		out[i] = planObject{
			Provider: p.Provider, Account: p.Account, Name: p.Name, Plan: p.Tier, Price: known(p.Price, p.HasPrice),
			State: string(p.State), Seen: stamp(p.Seen), Windows: windowsOf(p.Windows), Credits: creditsOf(p.Credits),
			APICredit: p.APICredit, Weeks: weeks, WeeksEst: p.Estimated, PeakWeek: known(p.Peak, p.HasPeak),
			LimitHits: hits, Spend: p.Spend, WeeklyValue: nonZero(p.WeeklyValue), WeeksMeasured: p.MeasuredWeeks,
			Options: optionsOf(p.Options), Problem: p.Problem, Notes: nonNil(p.Notes),
		}
	}
	return out
}

// planDataOf says where the tier catalog comes from and how old it is.
func planDataOf(stale bool) planData {
	data := planData{AsOf: provider.AsOf, Stale: stale, Sources: map[string][]string{}}
	for _, catalog := range provider.Catalogs() {
		urls := []string{}
		for _, source := range catalog.Sources {
			urls = append(urls, source.URL)
		}
		data.Sources[catalog.Provider] = urls
	}
	return data
}

func accountsOf(s usage.Snapshot) []accountObject {
	out := make([]accountObject, len(s.Accounts))
	for i, a := range s.Accounts {
		out[i] = accountObject{
			Key: a.Key, Provider: a.Provider, Kind: string(a.Kind), Label: a.Label, Nickname: a.Nickname, Source: a.Source, Harness: a.Harness,
			Plan: a.Plan, State: string(a.Reading.State), Seen: stamp(a.Reading.Seen), Error: a.Reading.Error,
			Windows: windowsOf(a.Reading.Windows), Credits: creditsOf(a.Reading.Credits), Costs: []reportedCost{},
			Notes: nonNil(a.Reading.Notes),
		}
		for _, c := range a.Reading.Costs {
			out[i].Costs = append(out[i].Costs, reportedCost{c.Start, c.End, c.Amount, c.Currency, c.Label})
		}
		if row, ok := s.Stats.Accounts[a.Key]; ok {
			object := usageOf(row)
			out[i].Usage = &object
		}
	}
	return out
}
