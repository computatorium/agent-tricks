package settings

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"

	"agenttricks/internal/catalog"
)

// The registry (Specs) alone says what a setting is called, what it accepts and
// what its default is. The tables here only say where a setting that has its
// own Config field or side effect lands. A setting with no row is stored in
// Config.Options and read back from there, so adding one needs a registry row
// and nothing else.

// binding connects one registered setting to its Config field.
type binding struct {
	// normalize puts the value in the form Check and storage expect, after the
	// kind's own Normalize.
	normalize func(value string) (string, error)
	// required rejects an empty value.
	required bool
	// set applies a checked value.
	set func(c *Config, value, source string) error
	// get reads the effective value back; nil reads the stored option.
	get func(c Config, models []catalog.Model) (any, error)
}

func atoi(value string) int {
	n, _ := strconv.Atoi(value) // Check already proved the value parses
	return n
}

var (
	bindingsOnce  sync.Once
	bindingsTable map[string]binding
)

// bindingFor is built on first use; the table refers back to methods that read
// it, so it cannot be a package-level initializer.
func bindingFor(name string) binding {
	bindingsOnce.Do(func() { bindingsTable = buildBindings() })
	return bindingsTable[name]
}

func buildBindings() map[string]binding {
	return map[string]binding{
		"harness": {
			normalize: func(value string) (string, error) {
				name := strings.ToLower(value)
				if !settingName(name) {
					return "", fmt.Errorf("invalid harness name %q", value)
				}
				return name, nil
			},
			set: func(c *Config, value, source string) error { c.setHarness(value, source); return nil },
			get: func(c Config, _ []catalog.Model) (any, error) { return c.Harness, nil },
		},
		"provider": {
			required: true,
			set: func(c *Config, value, _ string) error {
				c.Provider = strings.ToLower(value)
				c.refreshRoles()
				return nil
			},
			get: func(c Config, _ []catalog.Model) (any, error) { return c.Provider, nil },
		},
		"role.ROLE.model": {required: true},
		"model":           {required: true, set: setEveryRole("model"), get: roleValues("model")},
		"effort":          {set: setEveryRole("effort"), get: roleValues("effort")},
		"output.plan": {
			set: func(c *Config, value, _ string) error { c.PlanFormat = value; return nil },
			get: func(c Config, _ []catalog.Model) (any, error) { return c.PlanFormat, nil },
		},
		"output.expand": {
			set: func(c *Config, value, _ string) error { c.ExpandFormat = value; return nil },
			get: func(c Config, _ []catalog.Model) (any, error) { return c.ExpandFormat, nil },
		},
		"inventory.endpoint": {
			set: func(c *Config, value, _ string) error { c.Inventory.Endpoint = value; return nil },
			get: func(c Config, _ []catalog.Model) (any, error) { return c.Inventory.Endpoint, nil },
		},
		"inventory.account": {
			set: func(c *Config, value, _ string) error { c.Inventory.Account = value; return nil },
			get: func(c Config, _ []catalog.Model) (any, error) { return c.Inventory.Account, nil },
		},
		"inventory.route": {
			set: func(c *Config, value, _ string) error { c.Inventory.Route = value; return nil },
			get: func(c Config, _ []catalog.Model) (any, error) { return c.Inventory.Route, nil },
		},
		"inventory.api": {
			set: func(c *Config, value, _ string) error { c.Inventory.Format = value; return nil },
			get: func(c Config, _ []catalog.Model) (any, error) { return c.Inventory.Format, nil },
		},
		"on_model_change.history": {
			set: func(c *Config, value, _ string) error { c.OnModelChange = value; return nil },
			get: func(c Config, _ []catalog.Model) (any, error) { return c.OnModelChange, nil },
		},
		"counts": {
			set: func(c *Config, value, _ string) error { c.CountMode = value; return nil },
			get: func(c Config, _ []catalog.Model) (any, error) { return c.CountMode, nil },
		},
		"max_parallel": {
			set: func(c *Config, value, _ string) error { c.MaxParallel = atoi(value); return nil },
			get: func(c Config, _ []catalog.Model) (any, error) { return c.MaxParallel, nil },
		},
		"repairs": {
			set: func(c *Config, value, _ string) error { c.Repairs = atoi(value); return nil },
			get: func(c Config, _ []catalog.Model) (any, error) { return c.Repairs, nil },
		},
		"agents": {
			set: func(c *Config, value, _ string) error { n := atoi(value); c.Headcount = &n; return nil },
			get: func(c Config, _ []catalog.Model) (any, error) {
				if c.Headcount == nil {
					return "from the shape", nil
				}
				return *c.Headcount, nil
			},
		},
		"preview": {
			set: func(c *Config, value, _ string) error { c.Preview = value == "true"; return nil },
			get: func(c Config, _ []catalog.Model) (any, error) { return c.Preview, nil },
		},
		"phases": {
			normalize: normalizePhases,
			set: func(c *Config, value, _ string) error {
				c.Phases = splitList(value)
				return nil
			},
			get: func(c Config, _ []catalog.Model) (any, error) { return c.Phases, nil },
		},
	}
}

func setEveryRole(field string) func(*Config, string, string) error {
	return func(c *Config, value, source string) error {
		for _, role := range roleNames {
			if err := c.setRole(role, field, value, source); err != nil {
				return err
			}
		}
		return nil
	}
}

func roleValues(field string) func(Config, []catalog.Model) (any, error) {
	return func(c Config, models []catalog.Model) (any, error) {
		roles := RoleValues{}
		for _, role := range catalog.Roles() {
			v, err := c.Inspect("role."+role+"."+field, models)
			if err != nil {
				return nil, err
			}
			roles[role] = v.Value
		}
		return roles, nil
	}
}

// normalizePhases accepts a JSON array or words separated by commas or spaces,
// with repair and integration as aliases, and returns the canonical list.
func normalizePhases(value string) (string, error) {
	var fields []string
	if strings.HasPrefix(value, "[") {
		if err := json.Unmarshal([]byte(value), &fields); err != nil {
			return "", fmt.Errorf("invalid phases list: %w", err)
		}
	} else {
		fields = strings.Fields(strings.ReplaceAll(value, ",", " "))
	}
	var phases []string
	for _, field := range fields {
		phase := strings.ToLower(strings.TrimSpace(field))
		switch phase {
		case "repair":
			phase = "fix"
		case "integration":
			phase = "integrate"
		}
		if !slices.Contains(phases, phase) {
			phases = append(phases, phase)
		}
	}
	return strings.Join(phases, ","), nil
}

// family is a group of settings that share one registered pattern, such as
// feature.NAME. Its rows are created by the user, so the table says where each
// group's values are kept.
type family struct {
	set func(c *Config, name, value, source string) error
	// get reads one named value.
	get func(c Config, name string, models []catalog.Model) (value any, source, native string, err error)
}

var families = map[string]family{
	"role": {
		set: func(c *Config, name, value, source string) error {
			role, field, ok := strings.Cut(name, ".")
			if !ok || !slices.Contains(roleNames[:], role) {
				return fmt.Errorf("unknown role setting %q (use role.<name>.model or role.<name>.effort)", "role."+name)
			}
			return c.setRole(role, field, value, source)
		},
		get: func(c Config, name string, models []catalog.Model) (any, string, string, error) {
			role, field, _ := strings.Cut(name, ".")
			if _, ok := c.Roles[role]; !ok || field != "effort" && field != "model" {
				return nil, "", "", fmt.Errorf("use role.ROLE.model or role.ROLE.effort")
			}
			m, err := catalog.Resolve(role, c.RoleOptions(role, models))
			if err != nil {
				return nil, "", "", err
			}
			if field == "model" {
				return m.ID, "", m.Route, nil
			}
			native := m.NativeEffort
			if native == "" {
				native = "endpoint default"
			}
			return m.Effort, "", native, nil
		},
	},
	"feature": {
		set: func(c *Config, name, value, _ string) error { c.Features[name] = value == "true"; return nil },
		get: func(c Config, name string, _ []catalog.Model) (any, string, string, error) {
			source := ""
			for parent := name; parent != ""; {
				if v, ok := c.Features[parent]; ok && !v {
					source = c.Sources["feature."+parent]
					break
				}
				i := strings.LastIndexByte(parent, '.')
				if i < 0 {
					break
				}
				parent = parent[:i]
			}
			return c.Enabled(name), source, "", nil
		},
	},
	"alias":        textFamily("alias", func(c *Config) map[string]string { return c.Aliases }),
	"route":        textFamily("route", func(c *Config) map[string]string { return c.Routes }),
	"abbreviation": textFamily("abbreviation", func(c *Config) map[string]string { return c.Abbreviations }),
}

// textFamily keeps non-empty text values in one of the Config maps.
func textFamily(group string, store func(*Config) map[string]string) family {
	return family{
		set: func(c *Config, name, value, _ string) error {
			if value == "" {
				return fmt.Errorf("%s.%s cannot be empty", group, name)
			}
			store(c)[name] = value
			return nil
		},
		get: func(c Config, name string, _ []catalog.Model) (any, string, string, error) {
			v, ok := store(&c)[name]
			if !ok {
				return nil, "", "", fmt.Errorf("%s.%s has no binding", group, name)
			}
			return v, "", "", nil
		},
	}
}

// familyOf splits a key into its family and the member name when the key
// belongs to one.
func familyOf(key string) (family, string, bool) {
	group, name, ok := strings.Cut(key, ".")
	if !ok {
		return family{}, "", false
	}
	f, ok := families[group]
	return f, name, ok
}

func namedFamily(key string) (string, bool) {
	group, _, _ := strings.Cut(key, ".")
	_, ok := families[group]
	return group, ok
}
