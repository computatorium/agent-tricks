package ratings

import (
	"encoding/json"
	"fmt"
	"math"
)

// TextRates uses USD per million tokens, including for feeds that quote each
// token. A nil rate is distinct from an explicitly free token category.
type TextRates struct {
	Input  *float64 `json:"input"`
	Output *float64 `json:"output"`
	Read   *float64 `json:"cache_read"`
	Write  *float64 `json:"cache_write"`
	Hour   *float64 `json:"-"`
}

// RateChange applies from MinPrompt tokens, optionally during a UTC interval
// in HHMM format. A missing field inherits the model's base rate.
type RateChange struct {
	MinPrompt  int64
	Start, End *int
	Rates      TextRates
}

type Schedule struct {
	Base    TextRates
	Changes []RateChange
}

type priceTerms struct {
	Overrides []routeOverride `json:"overrides"`
	Over      *TextRates      `json:"context_over_200k"`
	Tiers     []struct {
		TextRates
		Tier struct {
			Type string `json:"type"`
			Size int64  `json:"size"`
		} `json:"tier"`
	} `json:"tiers"`
	ByTTL *struct {
		Short *float64 `json:"5_minutes"`
		Hour  *float64 `json:"1_hour"`
	} `json:"cache_write_usd_per_million_by_ttl"`
	Hour json.Number `json:"input_cache_write_1h"`
}

type routeOverride struct {
	MinPrompt  int64       `json:"min_prompt_tokens"`
	Prompt     json.Number `json:"prompt"`
	Completion json.Number `json:"completion"`
	Read       json.Number `json:"input_cache_read"`
	Write      json.Number `json:"input_cache_write"`
	Hour       json.Number `json:"input_cache_write_1h"`
	Start      *int        `json:"utc_start"`
	End        *int        `json:"utc_end"`
}

// Schedule validates all rates used by ax before accepting a snapshot.
// Additional provider terms stay in Price.Terms for display and export.
func (p Price) Schedule() (Schedule, error) {
	s := Schedule{Base: TextRates{Input: p.Input, Output: p.Output, Read: p.CacheRead, Write: p.CacheWrite}}
	var t priceTerms
	if len(p.Terms) > 0 {
		if err := json.Unmarshal(p.Terms, &t); err != nil {
			return Schedule{}, fmt.Errorf("decode rate terms: %w", err)
		}
	}
	if ttl := t.ByTTL; ttl != nil {
		if ttl.Short != nil && *ttl.Short < 0 {
			return Schedule{}, fmt.Errorf("invalid short cache rate")
		}
		if s.Base.Write == nil {
			s.Base.Write = ttl.Short
		}
		s.Base.Hour = ttl.Hour
	}
	if t.Hour != "" {
		s.Base.Hour = millionRate(t.Hour)
	}
	if !s.Base.valid() {
		return Schedule{}, fmt.Errorf("invalid base rate")
	}
	for _, r := range t.Tiers {
		if r.Tier.Type != "context" {
			continue
		}
		if r.Tier.Size <= 0 || r.Tier.Size == math.MaxInt64 || !r.TextRates.valid() {
			return Schedule{}, fmt.Errorf("invalid context tier at %d tokens", r.Tier.Size)
		}
		s.Changes = append(s.Changes, RateChange{MinPrompt: r.Tier.Size + 1, Rates: r.TextRates})
	}
	if t.Over != nil {
		if !t.Over.valid() {
			return Schedule{}, fmt.Errorf("invalid long-context rate")
		}
		// The legacy context_over_200k field predates explicit tier sizes.
		if len(s.Changes) == 0 {
			s.Changes = append(s.Changes, RateChange{MinPrompt: 200_001, Rates: *t.Over})
		}
	}
	for _, r := range t.Overrides {
		rates := TextRates{millionRate(r.Prompt), millionRate(r.Completion), millionRate(r.Read), millionRate(r.Write), millionRate(r.Hour)}
		if !rates.valid() || r.MinPrompt < 0 || !validWindow(r.Start, r.End) {
			return Schedule{}, fmt.Errorf("invalid route override")
		}
		s.Changes = append(s.Changes, RateChange{MinPrompt: r.MinPrompt, Start: r.Start, End: r.End, Rates: rates})
	}
	return s, nil
}

func validWindow(start, end *int) bool {
	valid := func(n int) bool { return n >= 0 && n < 2400 && n%100 < 60 }
	if start == nil || end == nil {
		return start == end
	}
	return valid(*start) && (valid(*end) || *end == 2400) && *start != *end
}

func (r TextRates) valid() bool {
	// Cost multiplies a rate per token by an int64 request count.
	const maxRate = math.MaxFloat64 / math.MaxInt64 * 1_000_000
	for _, v := range []*float64{r.Input, r.Output, r.Read, r.Write, r.Hour} {
		if v != nil && (*v < 0 || *v > maxRate || math.IsNaN(*v)) {
			return false
		}
	}
	return true
}

func millionRate(value json.Number) *float64 {
	if value == "" {
		return nil
	}
	n, err := value.Float64()
	if err != nil {
		n = math.NaN()
	}
	n *= 1_000_000
	return &n
}
