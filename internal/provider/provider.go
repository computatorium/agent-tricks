// Package provider is the one registry of what each model provider's rules
// are: how it is billed, which of its endpoints report usage, cost, credit or
// balance, what kind of key they need, and which subscription plans it sells.
// It holds static data only and performs no I/O. Every fact carries the
// official page it was checked against and the date.
package provider

import (
	"strings"
	"time"
)

// Citation records where a fact was checked and when.
type Citation struct {
	URL     string `json:"url,omitempty"`     // the official page, or "local files" when the fact comes from inspecting a tool's own files
	Checked string `json:"checked,omitempty"` // YYYY-MM-DD
}

// Tier is one tier of a provider's subscription.
type Tier struct {
	Key       string  `json:"key,omitempty"`        // what the harness calls it on disk; "" when unknown
	Name      string  `json:"name,omitempty"`       // as the provider writes it
	Price     float64 `json:"price,omitempty"`      // dollars per month in the US, billed monthly
	Weekly    float64 `json:"weekly,omitempty"`     // weekly allowance as a multiple of the smallest paid tier; 0 when unpublished
	FiveHour  bool    `json:"five_hour,omitempty"`  // a five-hour limit applies as well as the weekly one
	APICredit float64 `json:"api_credit,omitempty"` // dollars of API credit included each month
}

// PlanCatalog is a provider's subscription tiers as published.
type PlanCatalog struct {
	Provider string     `json:"provider,omitempty"`
	Name     string     `json:"name,omitempty"`    // the product, such as Claude or ChatGPT
	Harness  string     `json:"harness,omitempty"` // the harness whose usage counts against it
	Tiers    []Tier     `json:"tiers,omitempty"`
	Notes    []string   `json:"notes,omitempty"`
	Sources  []Citation `json:"sources,omitempty"`
}

// Family identifies a provider by the model names it uses.
type Family struct {
	Match MatchKind `json:"match,omitempty"`
	Text  string    `json:"text,omitempty"` // lower case
}

// WindowRule is one limit window of a provider's subscription.
type WindowRule struct {
	Label   string `json:"label,omitempty"` // usage.LabelFiveHour, usage.LabelWeekly or the scope it covers
	Minutes int    `json:"minutes,omitempty"`
	Covers  string `json:"covers,omitempty"` // what counts against the window
}

// GrantRule is credit a provider hands out with a plan or a promotion.
type GrantRule struct {
	Name    string `json:"name,omitempty"`
	Expires string `json:"expires,omitempty"` // when it lapses, in words
}

// TierRule is a service tier's price relative to standard.
type TierRule struct {
	Tier   string     `json:"tier,omitempty"` // as logged: priority, flex or batch
	Effect TierEffect `json:"effect,omitempty"`
	Note   string     `json:"note,omitempty"`
	// Factor multiplies the standard price of every token category; 0 when the
	// provider states no figure, in which case the tier is priced as standard.
	Factor float64 `json:"factor,omitempty"`
}

// Endpoint is one documented endpoint that reports on an account.
type Endpoint struct {
	Kind   EndpointKind `json:"kind,omitempty"`
	Method string       `json:"method,omitempty"`
	Path   string       `json:"path,omitempty"`   // beginning with /, relative to Info.Host
	Key    KeyKind      `json:"key,omitempty"`    // the key the endpoint needs
	Env    []string     `json:"env,omitempty"`    // variables that supply that key
	Prefix string       `json:"prefix,omitempty"` // every key of this kind starts with it; "" when the provider documents none
	Source Citation     `json:"source,omitempty"`
}

// Info describes one provider.
type Info struct {
	ID                   string       `json:"id,omitempty"`
	Aliases              []string     `json:"aliases,omitempty"`
	ModelsDev            string       `json:"models_dev,omitempty"`
	PriceURL             string       `json:"price_url,omitempty"`
	EpochNames           []string     `json:"epoch_names,omitempty"`
	CacheWriteHourFactor float64      `json:"cache_write_hour_factor,omitempty"`
	Name                 string       `json:"name,omitempty"`
	Color                string       `json:"color,omitempty"` // brand colour, #rrggbb
	Logo                 string       `json:"logo,omitempty"`  // name of an available logo; "" when there is none
	Families             []Family     `json:"families,omitempty"`
	Funding              []Funding    `json:"funding,omitempty"` // empty when not verified
	Currency             string       `json:"currency,omitempty"`
	Windows              []WindowRule `json:"windows,omitempty"`
	Grants               []GrantRule  `json:"grants,omitempty"`
	Cache                CacheRule    `json:"cache,omitempty"`
	LongContext          LongContext  `json:"long_context,omitempty"`
	// LongThreshold is the prompt size in tokens above which LongContextTiered
	// prices apply; 0 otherwise.
	LongThreshold int          `json:"long_threshold,omitempty"`
	Tiers         []TierRule   `json:"tiers,omitempty"`
	Host          string       `json:"host,omitempty"`       // the one host requests with this provider's API keys may go to
	LoginHost     string       `json:"login_host,omitempty"` // the one host requests with the tokens of the provider's own CLI login may go to; "" when there is no such query
	KeyEnv        []string     `json:"key_env,omitempty"`
	Endpoints     []Endpoint   `json:"endpoints,omitempty"`
	Catalog       *PlanCatalog `json:"catalog,omitempty"`
	Notes         []string     `json:"notes,omitempty"`
	Sources       []Citation   `json:"sources,omitempty"` // pricing and billing pages the rules above were read from
	// Unverified lists facts above that no official page confirmed, in words
	// the docs page prints so they never look checked.
	Unverified []string `json:"unverified,omitempty"`
}

// LogsOnly is true when the provider has no verified endpoint.
func (i Info) LogsOnly() bool { return len(i.Endpoints) == 0 }

// All returns every provider in display order.
func All() []Info { return append([]Info(nil), registry().Providers...) }

// Lookup returns the provider with the given ID.
func Lookup(id string) (Info, bool) {
	id = strings.ToLower(strings.TrimSpace(id))
	for _, info := range registry().Providers {
		if info.ID == id {
			return info, true
		}
	}
	return Info{}, false
}

// Of names the provider of a model from its name when it belongs to a known
// family, else hint, else "other".
func Of(model, hint string) string {
	name := strings.ToLower(model)
	for _, info := range registry().Providers {
		for _, family := range info.Families {
			if family.matches(name) {
				return info.ID
			}
		}
	}
	if hint = strings.ToLower(strings.TrimSpace(hint)); hint != "" {
		return hint
	}
	return "other"
}

func (f Family) matches(name string) bool {
	if f.Match == MatchPrefix {
		return strings.HasPrefix(name, f.Text)
	}
	return strings.Contains(name, f.Text)
}

// Stale reports whether the registry is older than after on the given day;
// after is the usage.stale_after setting, and 0 or less means never stale.
func Stale(today time.Time, after time.Duration) bool {
	if after <= 0 {
		return false
	}
	checked, err := time.Parse(time.DateOnly, AsOf())
	if err != nil {
		return true // an unreadable date cannot vouch for the data
	}
	return today.Sub(checked) > after
}

// Catalogs returns the subscription catalog of every provider that has one.
func Catalogs() []PlanCatalog {
	var out []PlanCatalog
	for _, info := range registry().Providers {
		if info.Catalog != nil {
			out = append(out, *info.Catalog)
		}
	}
	return out
}
