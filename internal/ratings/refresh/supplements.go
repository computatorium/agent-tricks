package refresh

import (
	_ "embed"
	"fmt"
	"strings"

	"agenttricks/internal/bundle"
	"agenttricks/internal/provider"
)

//go:embed supplements.json
var additions []byte

// Supplements fill gaps in public feeds. A new feed rate, including zero,
// always wins. A fallback keeps the date of its source across later refreshes.
type supplement struct {
	Provider string `json:"provider"`
	ID       string `json:"id"`
	AsOf     string `json:"as_of"`
	Through  string `json:"through"`
	Source   string `json:"source"`
	Fallback *struct {
		Name   string   `json:"name"`
		Input  *float64 `json:"input_usd_per_million"`
		Output *float64 `json:"output_usd_per_million"`
		Read   *float64 `json:"cache_read_usd_per_million"`
	} `json:"fallback"`
	Terms map[string]map[string]any `json:"terms"`
}

func addPriceSupplements(rows map[priceKey]priceRow, date string) error {
	var items []supplement
	if err := bundle.Decode("supplements.json", additions, &items); err != nil {
		return err
	}
	seen := map[priceKey]bool{}
	for _, s := range items {
		key := priceKey{s.Provider, s.ID}
		p, ok := provider.Lookup(s.Provider)
		if !ok || p.ModelsDev == "" || s.ID == "" || seen[key] || !s.valid() {
			return fmt.Errorf("invalid or duplicate price supplement for %s/%s", s.Provider, s.ID)
		}
		seen[key] = true
		if date < s.AsOf || s.Through != "" && date > s.Through {
			continue
		}
		row := rows[key]
		if row == nil {
			f := s.Fallback
			if f == nil {
				continue
			}
			row = priceRow{
				"provider": s.Provider, "id": s.ID, "name": f.Name, "source": s.Source, "official": s.Source,
				"as_of": s.AsOf, "input_usd_per_million": *f.Input, "output_usd_per_million": *f.Output,
			}
			if f.Read != nil {
				row["cache_read_usd_per_million"] = *f.Read
			}
			rows[key] = row
		}
		s.fill(row)
	}
	return nil
}

func (s supplement) valid() bool {
	if validateDate(s.AsOf) != nil || !strings.HasPrefix(s.Source, "https://") ||
		s.Through != "" && (validateDate(s.Through) != nil || s.Through < s.AsOf) {
		return false
	}
	if f := s.Fallback; f != nil {
		if f.Name == "" || f.Input == nil || f.Output == nil || *f.Input < 0 || *f.Output < 0 || f.Read != nil && *f.Read < 0 {
			return false
		}
	}
	for name, term := range s.Terms {
		if name == "" || len(term) == 0 {
			return false
		}
	}
	return s.Fallback != nil || len(s.Terms) > 0
}

func (s supplement) fill(row priceRow) {
	for name, term := range s.Terms {
		terms := priceTerms(row)
		if hasRate(terms[name]) {
			continue
		}
		if name == "cache_write_usd_per_million_by_ttl" {
			if rate, ok := term["5_minutes"]; ok && !hasRate(row["cache_write_usd_per_million"]) {
				row["cache_write_usd_per_million"] = rate
			}
			if hasRate(terms["input_cache_write_1h"]) {
				continue
			}
		}
		term["as_of"], term["source"] = s.AsOf, s.Source
		if s.Through != "" {
			term["through"] = s.Through
		}
		terms[name] = term
	}
}
