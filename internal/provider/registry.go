package provider

import (
	_ "embed"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"agenttricks/internal/bundle"
)

// Account destinations and key names are reviewed with the binary. Downloaded
// evidence can supply rates, never a host to send a credential to.
//
//go:embed providers.json
var definitions []byte

type directory struct {
	Date      string `json:"as_of"`
	Providers []Info `json:"providers"`
	aliases   map[string]string
	epoch     map[string]string
	err       error
}

var registry = sync.OnceValue(func() directory {
	var d directory
	if err := bundle.Decode("providers.json", definitions, &d); err != nil {
		return directory{err: err}
	}
	if err := d.index(); err != nil {
		return directory{err: fmt.Errorf("invalid provider registry: %w", err)}
	}
	return d
})

// Check reports a malformed built-in registry. No partial registry is used.
func Check() error { return registry().err }

// AsOf is when the registry was last checked against its sources.
func AsOf() string { return registry().Date }

// Canonical resolves a provider alias and leaves custom routes intact.
func Canonical(id string) string {
	id = strings.ToLower(strings.TrimSpace(id))
	if key := registry().aliases[id]; key != "" {
		return key
	}
	return id
}

// EpochProvider identifies the provider credited in a benchmark result.
func EpochProvider(organization string) string { return registry().epoch[organization] }

func (d *directory) index() error {
	if _, err := time.Parse(time.DateOnly, d.Date); err != nil || len(d.Providers) == 0 {
		return fmt.Errorf("missing providers or invalid check date %q", d.Date)
	}
	d.aliases = make(map[string]string)
	d.epoch = make(map[string]string)
	feeds := make(map[string]bool)
	for i := range d.Providers {
		p := &d.Providers[i]
		if err := p.validate(d.Date); err != nil {
			return fmt.Errorf("%s: %w", p.ID, err)
		}
		for _, name := range append([]string{p.ID}, p.Aliases...) {
			if name == "" || name != strings.ToLower(strings.TrimSpace(name)) || d.aliases[name] != "" {
				return fmt.Errorf("invalid or duplicate provider name %q", name)
			}
			d.aliases[name] = p.ID
		}
		for _, name := range p.EpochNames {
			if name == "" || d.epoch[name] != "" {
				return fmt.Errorf("invalid or duplicate benchmark name %q", name)
			}
			d.epoch[name] = p.ID
		}
		if p.ModelsDev != "" {
			if feeds[p.ModelsDev] || !strings.HasPrefix(p.PriceURL, "https://") {
				return fmt.Errorf("invalid or duplicate model feed %q", p.ModelsDev)
			}
			feeds[p.ModelsDev] = true
		}
	}
	return nil
}

func (p *Info) validate(date string) error {
	if p.Name == "" || p.CacheWriteHourFactor < 0 || !citations(p.Sources, date) {
		return fmt.Errorf("invalid name, cache multiplier or sources")
	}
	for _, family := range p.Families {
		if family.Text == "" || !slices.Contains(MatchKinds(), family.Match) {
			return fmt.Errorf("invalid model name match %q", family.Text)
		}
	}
	for _, host := range []string{p.Host, p.LoginHost} {
		if strings.ContainsAny(host, "/@:#? \\") {
			return fmt.Errorf("invalid API host %q", host)
		}
	}
	for i := range p.Endpoints {
		e := &p.Endpoints[i]
		if p.Host == "" || !strings.HasPrefix(e.Path, "/") || !slices.Contains(KeyKinds(), e.Key) ||
			!slices.Contains(EndpointKinds(), e.Kind) || !e.Source.check(date) {
			return fmt.Errorf("invalid account endpoint %q", e.Path)
		}
	}
	seen := map[string]bool{}
	for _, t := range p.Tiers {
		if t.Tier == "" || seen[t.Tier] || t.Factor < 0 || !slices.Contains(TierEffects(), t.Effect) {
			return fmt.Errorf("invalid or duplicate service tier %q", t.Tier)
		}
		seen[t.Tier] = true
	}
	if c := p.Catalog; c != nil {
		c.Provider = p.ID
		if len(c.Tiers) == 0 || !citations(c.Sources, date) {
			return fmt.Errorf("missing plans or pricing sources")
		}
		keys := map[string]bool{}
		for _, t := range c.Tiers {
			if t.Name == "" || t.Price <= 0 || t.Weekly < 0 || t.APICredit < 0 || t.Key != "" && keys[t.Key] {
				return fmt.Errorf("invalid or duplicate subscription %q", t.Name)
			}
			keys[t.Key] = true
		}
	}
	return nil
}

func citations(sources []Citation, date string) bool {
	for i := range sources {
		if !sources[i].check(date) {
			return false
		}
	}
	return len(sources) > 0
}

func (c *Citation) check(date string) bool {
	if c.Checked == "" {
		c.Checked = date
	}
	_, err := time.Parse(time.DateOnly, c.Checked)
	return err == nil && strings.HasPrefix(c.URL, "https://")
}
