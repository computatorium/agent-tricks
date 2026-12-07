package catalog

import (
	"fmt"
	"maps"
	"strings"
	"time"

	"agenttricks/internal/failure"
)

func Models() []Model {
	return ModelsWith(nil)
}

// ModelsWith lists registered models enriched with discovered models.
func ModelsWith(discovered []Model) []Model {
	models := inventoryModels(discovered)
	for i := range models {
		models[i].Efforts = maps.Clone(models[i].Efforts)
	}
	return models
}

type Model struct {
	ID              string            `json:"id"`
	Provider        string            `json:"provider"`
	Route           string            `json:"route,omitempty"`
	Family          string            `json:"family,omitempty"`
	FamilyAlias     string            `json:"family_alias,omitempty"`
	Name            string            `json:"name,omitempty"`
	Status          string            `json:"status,omitempty"`
	Source          string            `json:"source,omitempty"`
	Released        time.Time         `json:"released,omitzero"`
	ReleaseDate     string            `json:"release_date,omitempty"`
	Snapshot        string            `json:"snapshot,omitempty"`
	Digest          string            `json:"digest,omitempty"`
	Immutable       bool              `json:"immutable,omitempty"`
	Preview         bool              `json:"preview,omitempty"`
	Restricted      bool              `json:"restricted,omitempty"`
	Unavailable     bool              `json:"unavailable,omitempty"`
	OpenRouterID    string            `json:"openrouter_id,omitempty"`
	EffortParameter string            `json:"effort_parameter,omitempty"`
	Efforts         map[string]string `json:"efforts,omitempty"`
	exactAliases    []string
	bareAliases     []string
}

type Options struct {
	Provider string
	Model    string
	Effort   string
	Aliases  map[string]string
	Routes   map[string]string
	Preview  bool
	Models   []Model
}

type Selection struct {
	Requested       string `json:"requested"`
	ID              string `json:"id"`
	Provider        string `json:"provider"`
	Route           string `json:"route"`
	Effort          string `json:"effort,omitempty"`
	NativeEffort    string `json:"native_effort,omitempty"`
	EffortParameter string `json:"effort_parameter,omitempty"`
	Moving          bool   `json:"moving"`
	Snapshot        string `json:"snapshot,omitempty"`
	Digest          string `json:"digest,omitempty"`
	Alternative     string `json:"alternative,omitempty"`
	Notice          string `json:"notice,omitempty"`
	// DefaultBasis says where a defaulted model or effort came from: "curated"
	// or "from evidence: METRIC". Empty when the caller chose it.
	DefaultBasis string `json:"default_basis,omitempty"`
	EffortBasis  string `json:"effort_basis,omitempty"`
}

func Resolve(role string, o Options) (Selection, error) {
	index := roleIndex(role)
	if index < 0 {
		return Selection{}, failure.UnknownValue("role", role, roles[:])
	}
	primary := providerID(o.Provider)
	if primary == "" {
		primary = "openai"
	}
	if getProvider(primary) == nil && !configured(o.Routes, primary) {
		return Selection{}, failure.New(fmt.Sprintf("cannot select %q as the provider", primary), fmt.Sprintf("route %q is not configured", primary)).Misuse().WithHint(configureRouteHint, primary)
	}
	requested, roleDefault, err := requestedModel(role, primary, o)
	if err != nil {
		return Selection{}, err
	}
	selector, err := followAliases(requested, o.Aliases)
	if err != nil {
		return Selection{}, err
	}
	m, err := selectModel(primary, selector, o)
	if err != nil {
		return Selection{}, err
	}
	if m.Unavailable {
		return Selection{}, failure.New(fmt.Sprintf("cannot use model %q", m.ID), fmt.Sprintf("it is unavailable on route %q", m.Route)).WithHint("ax models matrix --ids lists the models")
	}
	if m.Preview && !o.Preview {
		return Selection{}, failure.New(fmt.Sprintf("cannot use model %q", m.ID), "the catalog treats it as a preview").WithHint("ax config set preview true, or select a different model")
	}
	selection := newSelection(requested, m)
	defaultEffort := roleEffort[index]
	if roleDefault.Effort != "" {
		defaultEffort = roleDefault.Effort
	}
	if err := selectEffort(&selection, m, defaultEffort, o.Effort); err != nil {
		return Selection{}, err
	}
	if o.Model == "" {
		selection.DefaultBasis = roleDefault.FamilyBasis
		if o.Effort == "" {
			selection.EffortBasis = roleDefault.EffortBasis
		}
	}
	return selection, nil
}

// requestedModel is the model the caller named, or the role's default family
// on the primary route.
func requestedModel(role, primary string, o Options) (string, RoleDefault, error) {
	if o.Model != "" {
		return o.Model, RoleDefault{}, nil
	}
	defaultProvider := primary
	if primary == "openrouter" {
		defaultProvider = "openai"
	}
	roleDefault, known := DefaultFor(defaultProvider, role)
	if !known {
		return "", roleDefault, failure.New(fmt.Sprintf("cannot choose a model for %s on route %q", role, primary), "the role has no model binding there").WithHint("--model ID, or ax config set to bind one")
	}
	return roleDefault.Family + "@latest", roleDefault, nil
}

func newSelection(requested string, m Model) Selection {
	if m.Provider == "" {
		m.Provider = m.Route
	}
	selection := Selection{
		Requested: requested, ID: m.ID, Provider: m.Provider, Route: m.Route,
		Snapshot: m.Snapshot, Digest: m.Digest, Moving: !m.Immutable && m.Digest == "",
		EffortParameter: m.EffortParameter,
	}
	if m.Immutable && selection.Snapshot == "" {
		selection.Snapshot = m.ID
	}
	if m.Restricted {
		selection.Notice = m.Name + " requires account access"
		if m.Name == "" {
			selection.Notice = m.ID + " requires account access"
		}
	}
	return selection
}

func inventoryModels(extra []Model) []Model {
	models := make([]Model, 0, 2*len(seed)+len(extra))
	for _, original := range seed {
		m := original
		m.Route = m.Provider
		models = append(models, m)
		if m.OpenRouterID != "" {
			m.Route, m.ID = "openrouter", m.OpenRouterID
			m.exactAliases = nil
			m.bareAliases = []string{original.ID}
			m.Immutable, m.Snapshot, m.Digest = false, "", ""
			switch m.EffortParameter {
			case "enable_thinking", "thinking.type":
				m.Efforts, m.EffortParameter = nil, ""
			case "":
			default:
				m.EffortParameter = "reasoning.effort"
			}
			models = append(models, m)
		}
	}
	if len(extra) == 0 {
		return models
	}
	type identity struct{ route, id string }
	indices := make(map[identity]int, len(models)+len(extra))
	for i, m := range models {
		indices[identity{m.Route, m.ID}] = i
	}
	for _, metadata := range extra {
		if metadata.ID == "" {
			continue
		}
		metadata.Route = providerID(metadata.Route)
		metadata.Provider = providerID(metadata.Provider)
		if metadata.Route == "" {
			metadata.Route = metadata.Provider
		}
		metadata.normalizeFamily()
		metadata.Preview = metadata.Preview || previewID(metadata.ID)
		key := identity{metadata.Route, metadata.ID}
		if i, ok := indices[key]; ok {
			models[i] = mergeMetadata(models[i], metadata)
			continue
		}
		indices[key] = len(models)
		models = append(models, metadata)
	}
	return models
}

func mergeMetadata(base, found Model) Model {
	if found.Name != "" {
		base.Name = found.Name
	}
	if found.Family != "" {
		base.Family = found.Family
		base.FamilyAlias = found.FamilyAlias
	}
	if found.Status != "" {
		base.Status = found.Status
	}
	if found.Source != "" {
		base.Source = found.Source
	}
	if !found.Released.IsZero() {
		base.Released = found.Released
	}
	if found.ReleaseDate != "" {
		base.ReleaseDate = found.ReleaseDate
	}
	if found.Snapshot != "" {
		base.Snapshot = found.Snapshot
	}
	if found.Digest != "" {
		base.Digest = found.Digest
	}
	if found.Efforts != nil {
		base.Efforts = found.Efforts
		if base.EffortParameter == "" || found.EffortParameter != paramReasoningEffort {
			base.EffortParameter = found.EffortParameter
		}
	}
	base.Immutable = base.Immutable || found.Immutable
	base.Preview = base.Preview || found.Preview
	base.Unavailable = found.Unavailable
	base.Restricted = base.Restricted || found.Restricted
	return base
}

func roleIndex(role string) int {
	if role == "root" {
		return 0
	}
	for i, name := range roles {
		if role == name {
			return i
		}
	}
	return -1
}

func providerID(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	switch name {
	case "alibaba cloud", "alibaba-cloud", "qwen":
		return "alibaba"
	case "x.ai", "x-ai":
		return "xai"
	case "z.ai", "z-ai":
		return "zai"
	case "moonshotai", "kimi":
		return "moonshot"
	case "mistralai":
		return "mistral"
	}
	return name
}

func getProvider(id string) *provider {
	for i := range providers {
		if providers[i].id == id {
			return &providers[i]
		}
	}
	return nil
}

func configured(routes map[string]string, route string) bool {
	for key, binding := range routes {
		if providerID(key) == route && strings.TrimSpace(binding) != "" {
			return true
		}
	}
	return false
}

func previewID(id string) bool {
	return strings.Contains(strings.ToLower(id), "-preview")
}
