package catalog

import (
	_ "embed"
	"fmt"
	"strings"
	"sync"
	"time"

	"agenttricks/internal/bundle"
	"agenttricks/internal/provider"
)

var roles = [...]string{"orchestrator", "coordinator", "builder", "reviewer", "fixer", "integrator"}

func Roles() [len(roles)]string { return roles }

//go:embed models.json
var modelDefinitions []byte

type catalogFile struct {
	RoleEfforts map[string]Effort        `json:"role_efforts"`
	Profiles    map[string]effortProfile `json:"profiles"`
	Providers   []providerSpec           `json:"providers"`

	byID   map[string]*providerSpec
	models []Model
	rules  []familyRule
	err    error
}

type effortProfile struct {
	Parameter string            `json:"parameter"`
	Efforts   map[string]string `json:"efforts"`
}

type providerSpec struct {
	ID        string            `json:"id"`
	Name      string            `json:"name"`
	Docs      string            `json:"docs"`
	Defaults  map[string]string `json:"defaults"`
	Placement tierSpec          `json:"placement"`
	Rules     []familyRule      `json:"rules"`
	Models    []modelSpec       `json:"models"`
}

type modelSpec struct {
	Model
	Aliases []string `json:"aliases"`
	Profile string   `json:"profile"`
}

var catalogData = sync.OnceValue(func() *catalogFile {
	var data catalogFile
	if err := bundle.Decode("models.json", modelDefinitions, &data); err != nil {
		return &catalogFile{err: err}
	}
	if err := data.index(); err != nil {
		return &catalogFile{err: fmt.Errorf("invalid model catalog: %w", err)}
	}
	return &data
})

func (c *catalogFile) index() error {
	if err := provider.Check(); err != nil {
		return err
	}
	if len(c.Providers) == 0 || len(c.RoleEfforts) != len(roles) {
		return fmt.Errorf("missing providers or role efforts")
	}
	for _, role := range roles {
		if c.RoleEfforts[role].Rank() < 0 {
			return fmt.Errorf("invalid effort for %s", role)
		}
	}
	c.byID = make(map[string]*providerSpec)
	for i := range c.Providers {
		p := &c.Providers[i]
		info, ok := provider.Lookup(p.ID)
		if !ok || info.ID != p.ID || c.byID[p.ID] != nil || !strings.HasPrefix(p.Docs, "https://") {
			return fmt.Errorf("unknown, duplicate or undocumented provider %q", p.ID)
		}
		if p.Name == "" {
			p.Name = info.Name
		}
		if err := c.addProvider(p); err != nil {
			return fmt.Errorf("%s: %w", p.ID, err)
		}
		c.byID[p.ID] = p
	}
	return nil
}

func (c *catalogFile) addProvider(p *providerSpec) error {
	ids, families := map[string]bool{}, map[string]bool{}
	for _, s := range p.Models {
		if s.ID == "" || ids[s.ID] {
			return fmt.Errorf("missing or duplicate model %q", s.ID)
		}
		m, err := s.resolve(p.ID, c.Profiles)
		if err != nil {
			return fmt.Errorf("%s: %w", s.ID, err)
		}
		ids[m.ID] = true
		if m.Family != "" {
			families[m.Family] = true
		}
		c.models = append(c.models, m)
	}
	if len(p.Defaults) != len(roles) {
		return fmt.Errorf("expected a default for each role")
	}
	for _, role := range roles {
		if !families[p.Defaults[role]] {
			return fmt.Errorf("unknown default family %q for %s", p.Defaults[role], role)
		}
	}
	for _, r := range p.Rules {
		if r.Prefix == "" || !families[r.Family] {
			return fmt.Errorf("invalid family rule for %q", r.Family)
		}
		r.provider = p.ID
		c.rules = append(c.rules, r)
	}
	for _, names := range [][]string{p.Placement.Small, p.Placement.Top, {p.Placement.Stronger, p.Placement.Lighter}} {
		for _, family := range names {
			if family != "" && !families[family] {
				return fmt.Errorf("unknown placement family %q", family)
			}
		}
	}
	return nil
}

func (s modelSpec) resolve(provider string, profiles map[string]effortProfile) (Model, error) {
	m := s.Model
	m.Provider, m.exactAliases = provider, s.Aliases
	if m.ReleaseDate != "" {
		date, err := time.Parse(time.DateOnly, m.ReleaseDate)
		if err != nil {
			return Model{}, fmt.Errorf("invalid release date: %w", err)
		}
		m.Released, m.ReleaseDate = date, ""
	}
	if s.Profile != "" {
		profile, ok := profiles[s.Profile]
		if !ok || m.EffortParameter != "" || len(m.Efforts) > 0 {
			return Model{}, fmt.Errorf("unknown or conflicting effort profile %q", s.Profile)
		}
		m.EffortParameter, m.Efforts = profile.Parameter, profile.Efforts
	}
	if (m.EffortParameter == "") != (len(m.Efforts) == 0) {
		return Model{}, fmt.Errorf("incomplete effort mapping")
	}
	for effort, value := range m.Efforts {
		if Effort(effort).Rank() < 0 || value == "" {
			return Model{}, fmt.Errorf("invalid effort mapping %q", effort)
		}
	}
	return m, nil
}
