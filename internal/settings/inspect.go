package settings

import (
	"fmt"
	"strings"

	"agenttricks/internal/catalog"
)

// Key is the flat listing row older callers print.
//
// Deprecated: use Groups, which carries the category and default.
type Key struct {
	Name    string `json:"name"`
	Values  string `json:"values"`
	Meaning string `json:"meaning"`
}

// RoleValues is a per-role value of the model or effort setting. It prints as
// "role=value, ..." (or one value when every role agrees) and encodes as a JSON
// object.
type RoleValues map[string]any

func (r RoleValues) String() string {
	var parts []string
	same := true
	var first any
	for _, role := range catalog.Roles() {
		v, ok := r[role]
		if !ok {
			continue
		}
		if len(parts) == 0 {
			first = v
		} else if v != first {
			same = false
		}
		parts = append(parts, fmt.Sprintf("%s=%v", role, v))
	}
	if same && len(parts) > 0 {
		return fmt.Sprint(first)
	}
	return strings.Join(parts, ", ")
}

type Setting struct {
	Key    string `json:"key"`
	Value  any    `json:"value"`
	Source string `json:"source"`
	Values string `json:"accepted_values"`
	Native string `json:"native,omitempty"`
}

func UsesModels(key string) bool {
	key = canonicalSetting(key)
	return key == "model" || key == "effort" || strings.HasPrefix(key, "role.")
}

func (c Config) RoleOptions(role string, models []catalog.Model) catalog.Options {
	r := c.Roles[role]
	return catalog.Options{Provider: c.Provider, Model: r.Model, Effort: r.Effort, Aliases: c.Aliases, Routes: c.Routes, Preview: c.Preview, Models: models}
}

// Inspect reads one setting's effective value, where it came from and the
// values it accepts.
func (c Config) Inspect(key string, models []catalog.Model) (Setting, error) {
	key = canonicalSetting(key)
	s := Setting{Key: key, Source: c.Sources[key]}
	if s.Source == "" {
		s.Source = builtInSource
	}
	spec, registered := Lookup(key)
	if !registered {
		return s, unknownSetting(key)
	}
	var err error
	if f, name, ok := familyOf(key); ok {
		var source string
		s.Value, source, s.Native, err = f.get(c, name, models)
		if source != "" {
			s.Source = source
		}
	} else {
		s.Value, err = c.value(spec, models)
	}
	if err != nil {
		return s, err
	}
	s.Values = spec.Accepts()
	return s, nil
}

// value reads a plain setting: through its binding when it has a Config field,
// otherwise from the stored option, typed by the setting's kind.
func (c Config) value(spec Spec, models []catalog.Model) (any, error) {
	if get := bindingFor(spec.Name).get; get != nil {
		return get(c, models)
	}
	text := c.Option(spec.Name)
	switch spec.Kind {
	case KindInt:
		return atoi(text), nil
	case KindBool:
		return text == "true", nil
	case KindList:
		return splitList(text), nil
	}
	return text, nil
}

// Entry is one registered setting with its effective value, for listings.
type Entry struct {
	Spec
	Value  string `json:"value"`
	Source string `json:"source"`
}

// Entries lists every registered setting that is not a named family, with its
// effective value and where the value came from. `ax config show` prints these.
func (c Config) Entries() []Entry {
	var entries []Entry
	for _, spec := range Specs() {
		if _, named := namedFamily(spec.Name); named {
			continue
		}
		value, source := c.Option(spec.Name), c.Sources[spec.Name]
		if _, set := c.Options[spec.Name]; !set {
			value = c.legacyValue(spec.Name, value)
		}
		if source == "" {
			source = builtInSource
		}
		entries = append(entries, Entry{spec, value, source})
	}
	return entries
}

// legacyValue reads the settings that have their own Config fields.
func (c Config) legacyValue(name, fallback string) string {
	setting, err := c.Inspect(name, nil)
	if err != nil {
		return fallback
	}
	switch v := setting.Value.(type) {
	case []string:
		return strings.Join(v, ",")
	case nil:
		return fallback
	}
	return fmt.Sprint(setting.Value)
}
