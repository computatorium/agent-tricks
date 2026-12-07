package usage

import (
	"encoding/json"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"agenttricks/internal/ratings"
)

const (
	perMillion = 1_000_000.0
	// defaultLongThreshold is where the price table's context_over_200k terms
	// begin to apply when the row names no size of its own.
	defaultLongThreshold = 200_000
	oneHourWriteFactor   = 2.0 // Anthropic's 1-hour cache write costs twice the input price
	priceSource          = "ax model prices"
)

var tierFactors atomic.Pointer[func(provider, tier string) (float64, bool)]

// SetTierFactors installs the function that says how a service tier changes
// the standard price of a provider's tokens; ok is false for a tier that is
// not priced. The provider registry installs it, because this package cannot
// import the registry.
func SetTierFactors(f func(provider, tier string) (float64, bool)) { tierFactors.Store(&f) }

func tierFactor(provider, tier string) (float64, bool) {
	if f := tierFactors.Load(); f != nil {
		return (*f)(strings.ToLower(provider), strings.ToLower(tier))
	}
	return 0, false
}

// tableRows reads the embedded price table once and shares it.
var tableRows = sync.OnceValues(func() ([]ratings.Price, error) { return ratings.ReadPrices("") })

// entry is one usable row of the price table, reduced to rates per token.
type entry struct {
	overrides []contextPrice
	rates     Rates
	over      *Rates // rates once the prompt exceeds overAt tokens
	overAt    int64  // the row's own context tier size, else defaultLongThreshold
	batch     *entry // rates of the batch route, where the table lists one
	provider  string
	direct    bool // the name carries no "vendor/" prefix, so it is the vendor's own listing
	date      string
	id        string // lower case, as listed
}

type memoKey struct{ provider, model string }

type memoValue struct {
	entry  *entry
	priced Priced
}

// tablePricer implements Pricer over ratings rows.
type tablePricer struct {
	byName map[string][]*entry
	status PriceStatus

	mu   sync.RWMutex
	memo map[memoKey]memoValue
}

// NewPricer builds a Pricer from price rows. staleAfter is how old the newest
// row may be before Status reports the table stale.
func NewPricer(rows []ratings.Price, now time.Time, staleAfter time.Duration) Pricer {
	p := &tablePricer{byName: make(map[string][]*entry), memo: make(map[memoKey]memoValue)}
	batches := make(map[string]*entry)
	var direct []*entry
	newest := ""
	for _, row := range rows {
		if row.Date > newest {
			newest = row.Date
		}
		e, ok := newEntry(row)
		if !ok {
			continue
		}
		full := strings.ToLower(row.ID)
		if base, isBatch := strings.CutSuffix(full, ":batch"); isBatch {
			batches[dashed(base)] = e
		}
		if e.direct {
			direct = append(direct, e)
		}
		p.byName[full] = append(p.byName[full], e)
		if bare := full[strings.LastIndex(full, "/")+1:]; bare != full && !strings.Contains(bare, ":") {
			p.byName[bare] = append(p.byName[bare], e)
		}
	}
	for _, e := range direct {
		e.batch = batches[e.provider+"/"+dashed(e.id)]
	}
	p.status = PriceStatus{Rows: len(rows), AsOf: newest, Source: priceSource}
	if when, err := time.Parse(time.DateOnly, newest); err != nil || now.Sub(when) > staleAfter {
		p.status.Stale = true
	}
	return p
}

// DefaultPricer prices from the embedded (or refreshed) table in internal/ratings.
func DefaultPricer(now time.Time, staleAfter time.Duration) (Pricer, error) {
	rows, err := tableRows()
	if err != nil {
		return nil, err
	}
	return NewPricer(rows, now, staleAfter), nil
}

type contextPrice struct {
	minPrompt int64
	rates     Rates
}

type routeOverride struct {
	MinPrompt  int64       `json:"min_prompt_tokens"`
	Prompt     json.Number `json:"prompt"`
	Completion json.Number `json:"completion"`
	Read       json.Number `json:"input_cache_read"`
	Write      json.Number `json:"input_cache_write"`
	WriteHour  json.Number `json:"input_cache_write_1h"`
	Start      string      `json:"utc_start"`
	End        string      `json:"utc_end"`
}

func (o routeOverride) rates(base Rates) Rates {
	for _, field := range []struct {
		value json.Number
		rate  *float64
	}{
		{o.Prompt, &base.Input}, {o.Completion, &base.Output}, {o.Read, &base.CacheRead}, {o.Write, &base.CacheWrite}, {o.WriteHour, &base.CacheWrite1h},
	} {
		if n, err := field.value.Float64(); err == nil && n >= 0 {
			*field.rate = n
		}
	}
	return base
}

// priceTerms is the part of a row's raw terms that changes what a request costs.
type priceTerms struct {
	Overrides []routeOverride `json:"overrides"`
	Over      *struct {
		Input      *float64 `json:"input"`
		Output     *float64 `json:"output"`
		CacheRead  *float64 `json:"cache_read"`
		CacheWrite *float64 `json:"cache_write"`
	} `json:"context_over_200k"`
	ByTTL *struct {
		OneHour *float64 `json:"1_hour"`
	} `json:"cache_write_usd_per_million_by_ttl"`
	OneHourPerToken json.Number `json:"input_cache_write_1h"`
	Tiers           []struct {
		Input *float64 `json:"input"`
		Tier  struct {
			Type string `json:"type"`
			Size int64  `json:"size"`
		} `json:"tier"`
	} `json:"tiers"`
}

// overSize is the prompt size from which the row's long-context rates apply:
// the size of the context tier that carries those rates.
func (t priceTerms) overSize() int64 {
	for _, tier := range t.Tiers {
		if tier.Tier.Type == "context" && tier.Tier.Size > 0 && tier.Input != nil && t.Over != nil && t.Over.Input != nil && *tier.Input == *t.Over.Input {
			return tier.Tier.Size
		}
	}
	return defaultLongThreshold
}

func newEntry(row ratings.Price) (*entry, bool) {
	// Rows without both prices, or free of charge, say nothing about cost.
	if row.Input == nil || row.Output == nil || *row.Input == 0 && *row.Output == 0 {
		return nil, false
	}
	var terms priceTerms
	if len(row.Terms) > 0 {
		// A row whose terms do not decode keeps its base rates.
		_ = json.Unmarshal(row.Terms, &terms)
	}
	input := *row.Input
	read, write := valueOr(row.CacheRead, input), valueOr(row.CacheWrite, input)
	oneHour := input
	if row.CacheWrite != nil {
		oneHour = input * oneHourWriteFactor
	}
	explicit := false
	if terms.ByTTL != nil && terms.ByTTL.OneHour != nil {
		oneHour, explicit = *terms.ByTTL.OneHour, true
	} else if perToken, err := terms.OneHourPerToken.Float64(); err == nil && perToken > 0 {
		oneHour, explicit = perToken*perMillion, true
	}
	e := &entry{
		rates:    perToken(input, *row.Output, read, write, oneHour),
		provider: strings.ToLower(row.Provider),
		direct:   !strings.Contains(row.ID, "/"),
		date:     row.Date,
		id:       strings.ToLower(row.ID),
	}
	if o := terms.Over; o != nil && o.Input != nil && o.Output != nil {
		overWrite := valueOr(o.CacheWrite, write)
		overOneHour := oneHour
		if !explicit {
			overOneHour = *o.Input
			if row.CacheWrite != nil {
				overOneHour *= oneHourWriteFactor
			}
		}
		rates := perToken(*o.Input, *o.Output, valueOr(o.CacheRead, read), overWrite, overOneHour)
		e.over, e.overAt = &rates, terms.overSize()
	}
	for _, o := range terms.Overrides {
		if o.MinPrompt > 0 && o.Start == "" && o.End == "" {
			e.overrides = append(e.overrides, contextPrice{o.MinPrompt, o.rates(e.rates)})
		}
	}
	return e, true
}

// dashed lets a reseller's "claude-opus-4.8" meet the vendor's "claude-opus-4-8".
func dashed(name string) string { return strings.ReplaceAll(name, ".", "-") }

func valueOr(value *float64, fallback float64) float64 {
	if value == nil {
		return fallback
	}
	return *value
}

func perToken(input, output, read, write, oneHour float64) Rates {
	return Rates{
		Input: input / perMillion, Output: output / perMillion, CacheRead: read / perMillion,
		CacheWrite: write / perMillion, CacheWrite1h: oneHour / perMillion,
	}
}

// stripVariant removes a suffix that names a version of a model: a date, -latest, or @ and anything after it.
func stripVariant(name string) string {
	for _, cut := range []func(string) (string, bool){cutDate, cutLatest, cutAt} {
		if base, ok := cut(name); ok {
			return base
		}
	}
	return name
}

func cutLatest(name string) (string, bool) { return strings.CutSuffix(name, "-latest") }

func cutAt(name string) (string, bool) {
	before, _, found := strings.Cut(name, "@")
	return before, found
}

// cutDate removes -YYYYMMDD or -YYYY-MM-DD.
func cutDate(name string) (string, bool) {
	if len(name) > 9 && isDigits(name[len(name)-8:]) && name[len(name)-9] == '-' {
		return name[:len(name)-9], true
	}
	if len(name) > 11 {
		tail := name[len(name)-11:]
		if tail[0] == '-' && isDigits(tail[1:5]) && tail[5] == '-' && isDigits(tail[6:8]) && tail[8] == '-' && isDigits(tail[9:]) {
			return name[:len(name)-11], true
		}
	}
	return name, false
}

func isDigits(text string) bool {
	_, err := strconv.ParseUint(text, 10, 64)
	return err == nil
}

// pick chooses among rows that list the same name: the requested provider's
// own listing, then a vendor listing over a reseller's, then the newest.
func pick(list []*entry, provider string) *entry {
	var best *entry
	rank := func(e *entry) int {
		score := 0
		if provider != "" && e.provider == provider {
			score += 2
		}
		if e.direct {
			score++
		}
		return score
	}
	for _, e := range list {
		if best == nil || rank(e) > rank(best) || rank(e) == rank(best) && e.date > best.date {
			best = e
		}
	}
	return best
}

func (p *tablePricer) lookup(provider, model string) memoValue {
	full := strings.ToLower(model)
	bare := full[strings.LastIndex(full, "/")+1:]
	plain := stripVariant(bare)
	for _, name := range []string{full, bare, plain} {
		if e := pick(p.byName[name], provider); e != nil {
			return memoValue{e, PricedExact}
		}
	}
	// A base model's price stands in for a variant, such as foo-codex-spark
	// for foo-codex; at least two name parts stay.
	parts := strings.Split(plain, "-")
	for len(parts) > 2 {
		parts = parts[:len(parts)-1]
		if e := pick(p.byName[strings.Join(parts, "-")], provider); e != nil {
			return memoValue{e, PricedApprox}
		}
	}
	return memoValue{nil, PricedNone}
}

func (p *tablePricer) find(provider, model string) memoValue {
	key := memoKey{provider, model} // as written: a hit costs no allocation
	p.mu.RLock()
	value, ok := p.memo[key]
	p.mu.RUnlock()
	if ok {
		return value
	}
	value = p.lookup(strings.ToLower(provider), model)
	p.mu.Lock()
	p.memo[key] = value
	p.mu.Unlock()
	return value
}

// Resolve implements Pricer.
func (p *tablePricer) Resolve(provider, model string) (Rates, Priced) {
	found := p.find(provider, model)
	if found.entry == nil {
		return Rates{}, PricedNone
	}
	return found.entry.rates, found.priced
}

// Cost implements Pricer. Long-context rates apply to the whole request once
// the prompt passes the row's threshold, as the providers bill it; the batch
// route's rates apply when the table lists them; any other service tier is
// priced by the factor the provider registry gives it.
func (p *tablePricer) Cost(e Event) (float64, Priced) {
	found := p.find(e.Provider, e.Model)
	if found.entry == nil {
		if e.HasCost {
			return e.Cost, PricedRecorded
		}
		return 0, PricedNone
	}
	selected := found.entry
	factor := 1.0
	switch {
	case e.ServiceTier == "":
	case e.ServiceTier == "batch" && found.entry.batch != nil:
		selected = found.entry.batch
	default:
		if f, ok := tierFactor(e.Provider, e.ServiceTier); ok {
			factor = f
		}
	}
	rates := selected.rates
	if selected.over != nil && e.Context() > selected.overAt {
		rates = *selected.over
	}
	var threshold int64
	for _, override := range selected.overrides {
		if override.minPrompt <= e.Context() && override.minPrompt > threshold {
			rates, threshold = override.rates, override.minPrompt
		}
	}
	cost := factor * (float64(e.Input)*rates.Input + float64(e.Output)*rates.Output + float64(e.CacheRead)*rates.CacheRead +
		float64(e.CacheWrite)*rates.CacheWrite + float64(e.CacheWrite1h)*rates.CacheWrite1h)
	return cost, found.priced
}

// Status implements Pricer.
func (p *tablePricer) Status() PriceStatus { return p.status }
