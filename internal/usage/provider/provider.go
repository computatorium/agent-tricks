// Package provider is the one registry of what each model provider's rules
// are: how it is billed, which of its endpoints report usage, cost, credit or
// balance, what kind of key they need, and which subscription plans it sells.
// It holds static data only and performs no I/O. Every fact carries the
// official page it was checked against and the date.
package provider

import (
	"strings"
	"time"

	"agenttricks/internal/usage"
)

// AsOf is when the registry was last checked against its sources.
const AsOf = "2026-11-18"

// Family identifies a provider by the model names it uses.
type Family struct {
	Match MatchKind
	Text  string // lower case
}

// WindowRule is one limit window of a provider's subscription.
type WindowRule struct {
	Label   string // usage.LabelFiveHour, usage.LabelWeekly or the scope it covers
	Minutes int
	Covers  string // what counts against the window
}

// GrantRule is credit a provider hands out with a plan or a promotion.
type GrantRule struct {
	Name    string
	Expires string // when it lapses, in words
}

// TierRule is a service tier's price relative to standard.
type TierRule struct {
	Tier   string // as logged: priority, flex or batch
	Effect TierEffect
	Note   string
	// Factor multiplies the standard price of every token category; 0 when the
	// provider states no figure, in which case the tier is priced as standard.
	Factor float64
}

func init() {
	usage.SetTierFactors(func(providerID, tier string) (float64, bool) {
		info, ok := Lookup(providerID)
		if !ok {
			return 0, false
		}
		for _, rule := range info.Tiers {
			if rule.Tier == tier && rule.Factor > 0 {
				return rule.Factor, true
			}
		}
		return 0, false
	})
}

// Endpoint is one documented endpoint that reports on an account.
type Endpoint struct {
	Kind   EndpointKind
	Method string
	Path   string   // beginning with /, relative to Info.Host
	Key    KeyKind  // the key the endpoint needs
	Env    []string // variables that supply that key
	Prefix string   // every key of this kind starts with it; "" when the provider documents none
	Source usage.Citation
}

// Info describes one provider.
type Info struct {
	ID       string
	Name     string
	Color    string // brand colour, #rrggbb
	Logo     string // name of an available logo; "" when there is none
	Families []Family

	Funding     []Funding // empty when not verified
	Currency    string
	Windows     []WindowRule
	Grants      []GrantRule
	Cache       CacheRule
	LongContext LongContext
	// LongThreshold is the prompt size in tokens above which LongContextTiered
	// prices apply; 0 otherwise.
	LongThreshold int
	Tiers         []TierRule

	Host      string // the one host requests with this provider's API keys may go to
	LoginHost string // the one host requests with the tokens of the provider's own CLI login may go to; "" when there is no such query
	KeyEnv    []string
	Endpoints []Endpoint
	Catalog   *usage.PlanCatalog

	Notes   []string
	Sources []usage.Citation // pricing and billing pages the rules above were read from
	// Unverified lists facts above that no official page confirmed, in words
	// the docs page prints so they never look checked.
	Unverified []string
}

// LogsOnly is true when the provider has no verified endpoint.
func (i Info) LogsOnly() bool { return len(i.Endpoints) == 0 }

// All returns every provider in display order.
func All() []Info { return append([]Info(nil), registry...) }

// Lookup returns the provider with the given ID.
func Lookup(id string) (Info, bool) {
	id = strings.ToLower(strings.TrimSpace(id))
	for _, info := range registry {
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
	for _, info := range registry {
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
	checked, err := time.Parse(time.DateOnly, AsOf)
	if err != nil {
		return true // an unreadable date cannot vouch for the data
	}
	return today.Sub(checked) > after
}

// Catalogs returns the subscription catalog of every provider that has one.
func Catalogs() []usage.PlanCatalog {
	var out []usage.PlanCatalog
	for _, info := range registry {
		if info.Catalog != nil {
			out = append(out, *info.Catalog)
		}
	}
	return out
}

func cite(url string) usage.Citation { return usage.Citation{URL: url, Checked: AsOf} }
