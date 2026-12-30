package usage

import (
	"strconv"
	"strings"
	"sync"
	"time"

	"agenttricks/internal/provider"
	"agenttricks/internal/ratings"
)

const (
	perMillion  = 1_000_000.0
	priceSource = "ax model prices"
)

// Keep incomplete listings in the index so they cannot inherit another
// provider's rate, or the price of a similarly named base model.
type entry struct {
	unpriced bool
	base     rateSet
	changes  []priceChange
	batch    *entry // rates of the batch route, where the table lists one
	provider string
	direct   bool // the name carries no "vendor/" prefix, so it is the vendor's own listing
	date     string
	id       string // lower case, as listed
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
		e := newEntry(row)
		full := strings.ToLower(row.ID)
		if base, isBatch := strings.CutSuffix(full, ":batch"); isBatch && !e.unpriced {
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
	if when, err := time.Parse(time.DateOnly, newest); err != nil || staleAfter > 0 && now.Sub(when) > staleAfter {
		p.status.Stale = true
	}
	return p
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

// Prefer the requested provider even when a reseller uses a more specific
// spelling. A different provider can only supply an estimate.
func pick(list []*entry, provider string) *entry {
	var best *entry
	for _, e := range list {
		if provider != "" && provider != e.provider {
			continue
		}
		if best == nil || e.direct && !best.direct || e.direct == best.direct && e.date > best.date {
			best = e
		}
	}
	return best
}

func (p *tablePricer) match(provider string, names []string, kind Priced) memoValue {
	for _, name := range names {
		if e := pick(p.byName[name], provider); e != nil {
			if e.unpriced {
				return memoValue{priced: PricedNone}
			}
			return memoValue{e, kind}
		}
	}
	if provider != "" {
		return p.match("", names, PricedApprox)
	}
	return memoValue{}
}

func (p *tablePricer) lookup(provider, model string) memoValue {
	full := strings.ToLower(model)
	bare := full[strings.LastIndex(full, "/")+1:]
	plain := stripVariant(bare)
	if hit := p.match(provider, []string{full, bare, plain}, PricedExact); hit.priced != "" {
		return hit
	}
	// A base model's price stands in for a variant, such as foo-codex-spark
	// for foo-codex; at least two name parts stay.
	parts := strings.Split(plain, "-")
	for len(parts) > 2 {
		parts = parts[:len(parts)-1]
		if hit := p.match(provider, []string{strings.Join(parts, "-")}, PricedApprox); hit.priced != "" {
			return hit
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
	return found.entry.base.rates, found.priced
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
	priced := found.priced
	factor := 1.0
	switch tier := strings.ToLower(strings.TrimSpace(e.ServiceTier)); tier {
	case "", "default", "auto", "standard":
	case "batch":
		if selected.batch != nil {
			selected = selected.batch
			break
		}
		fallthrough
	default:
		// Without the model's own tier quote a provider factor or
		// standard rate is only an estimate.
		priced = PricedApprox
		if p, ok := provider.Lookup(selected.provider); ok {
			for _, rule := range p.Tiers {
				if rule.Tier == tier && rule.Factor > 0 {
					factor = rule.Factor
					break
				}
			}
		}
	}
	rates, approx := selected.forEvent(e)
	if approx || priced == PricedApprox {
		if e.HasCost {
			return e.Cost, PricedRecorded
		}
		priced = PricedApprox
	}
	cost := factor * (float64(e.Input)*rates.Input + float64(e.Output)*rates.Output + float64(e.CacheRead)*rates.CacheRead +
		float64(e.CacheWrite)*rates.CacheWrite + float64(e.CacheWrite1h)*rates.CacheWrite1h)
	return cost, priced
}

// Status implements Pricer.
func (p *tablePricer) Status() PriceStatus { return p.status }
