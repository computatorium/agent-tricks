package catalog

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// familyRule maps a provider's model IDs to a catalog family. It is the one
// place family spelling lives; a test checks that every seed model resolves to
// its own family through it. After the prefix, an ID reads as an optional
// version, a variant name and a release tail (dates, versions, "preview",
// "latest"). A rule matches only when the variant is exactly its own, so
// "glm-5v-turbo" or "grok-build-0.1" never join the "glm" or "grok" families,
// while the next release ("gemini-5-carbon", "qwen5-max") still does.
// major, when set, pins a product line whose number is part of the name
// (kimi-k3 versus kimi-k2.6): the first token must be it or one of its minors.
type familyRule struct {
	provider string
	Prefix   string `json:"prefix"`
	Variant  string `json:"variant"`
	Major    string `json:"major"`
	Family   string `json:"family"`
}

var (
	versionToken = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`^[vk]?[0-9][0-9.]*$`) })
	releaseToken = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`^(?:[0-9]+|preview|latest)$`) })
	gptRegexp    = sync.OnceValue(func() *regexp.Regexp {
		variants := Variants("openai")
		for i, variant := range variants {
			variants[i] = regexp.QuoteMeta(variant)
		}
		return regexp.MustCompile(`^(?:openai/)?gpt-([0-9]+(?:\.[0-9]+)*)-(` + strings.Join(variants, "|") + `)(?:-preview)?(?:-[0-9]{4}-[0-9]{2}-[0-9]{2})?$`)
	})
)

// matches reports whether id (already without a route prefix) belongs to the rule.
func (r familyRule) matches(id string) bool {
	rest, ok := strings.CutPrefix(id, r.Prefix)
	if !ok {
		return false
	}
	tokens := strings.Split(strings.TrimPrefix(rest, "-"), "-")
	i := 0
	if r.Major != "" {
		first := tokens[0]
		if first != r.Major && !strings.HasPrefix(first, r.Major+".") {
			return false
		}
		i = 1
	} else {
		// The version may be glued to the prefix ("qwen4-max") or separate.
		for i < len(tokens) && versionToken().MatchString(tokens[i]) {
			i++
		}
	}
	var variant []string
	for i < len(tokens) && !versionToken().MatchString(tokens[i]) && !releaseToken().MatchString(tokens[i]) {
		variant = append(variant, tokens[i])
		i++
	}
	for ; i < len(tokens); i++ {
		if !versionToken().MatchString(tokens[i]) && !releaseToken().MatchString(tokens[i]) {
			return false
		}
	}
	return strings.Join(variant, "-") == r.Variant
}

func compareGPTVersion(a, b string) int {
	aFields, bFields := gptRegexp().FindStringSubmatch(a), gptRegexp().FindStringSubmatch(b)
	if len(aFields) == 0 || len(bFields) == 0 {
		return 0
	}
	aParts, bParts := strings.Split(aFields[1], "."), strings.Split(bFields[1], ".")
	for i := range max(len(aParts), len(bParts)) {
		var aValue, bValue int
		if i < len(aParts) {
			aValue, _ = strconv.Atoi(aParts[i])
		}
		if i < len(bParts) {
			bValue, _ = strconv.Atoi(bParts[i])
		}
		if aValue != bValue {
			return aValue - bValue
		}
	}
	return 0
}

func modelFamily(provider, id string) string {
	for _, m := range catalogData().models {
		if m.Provider == provider && (m.ID == id || m.OpenRouterID == id) {
			return m.Family
		}
	}
	_, short, qualified := strings.Cut(id, "/")
	if qualified {
		id = short
	}
	if provider == "openai" {
		fields := gptRegexp().FindStringSubmatch(id)
		if len(fields) > 0 {
			return fields[2]
		}
	}
	for _, rule := range catalogData().rules {
		if rule.provider == provider && rule.matches(id) {
			return rule.Family
		}
	}
	return ""
}

// FamilyOf names the catalog family of a provider's model ID, or "" when the
// catalog does not track it. Ratings use it so the family list lives here only.
func FamilyOf(provider, id string) string { return modelFamily(providerID(provider), id) }

// InventoryFamily uses feed labels only for families outside the catalog.
func InventoryFamily(provider, id, label string) string {
	p := providerID(provider)
	if family := modelFamily(p, id); family != "" {
		return family
	}
	label = strings.ToLower(strings.TrimSpace(label))
	if trackedFamily(p, label) {
		return ""
	}
	return label
}

func trackedFamily(provider, name string) bool {
	if name == "" {
		return false
	}
	for _, rule := range catalogData().rules {
		if rule.provider == provider && rule.Family == name {
			return true
		}
	}
	for _, model := range catalogData().models {
		if model.Provider == provider && model.Family == name {
			return true
		}
	}
	return false
}

// An inventory may publish an additional family selector such as gpt-sol.
func (m *Model) normalizeFamily() {
	label := strings.ToLower(strings.TrimSpace(m.Family))
	alias := strings.ToLower(strings.TrimSpace(m.FamilyAlias))
	if alias == "" {
		alias = label
	}
	m.Family = InventoryFamily(m.Provider, m.ID, label)
	m.FamilyAlias = ""
	if m.Family != "" && alias != m.Family && !trackedFamily(providerID(m.Provider), alias) {
		m.FamilyAlias = alias
	}
}

// Families lists the family names the catalog tracks, sorted, without
// duplicates. Evidence code derives its model-name patterns from this list, so
// a family added to the seed or the rules is known everywhere at once.
func Families() []string {
	var names []string
	for _, m := range catalogData().models {
		if m.Family != "" {
			names = append(names, m.Family)
		}
	}
	for _, r := range catalogData().rules {
		names = append(names, r.Family)
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// Variants lists the variant names a provider's families go by inside model
// names ("carbon", "flash-lite", "astra"), longest first so a pattern built
// from them prefers "flash-lite" over "flash".
func Variants(provider string) []string {
	var names []string
	for _, r := range catalogData().rules {
		if r.provider == provider && r.Variant != "" {
			names = append(names, r.Variant)
		}
	}
	for _, m := range catalogData().models {
		if m.Provider == provider && provider == "openai" && m.Family != "" {
			names = append(names, m.Family)
		}
	}
	slices.Sort(names)
	names = slices.Compact(names)
	slices.SortStableFunc(names, func(a, b string) int { return len(b) - len(a) })
	return names
}

// Selectable lists a provider's families a role default may name: tracked,
// generally available and not a preview. The order is the seed order.
func Selectable(provider string) []string {
	var names []string
	for _, m := range catalogData().models {
		if m.Provider == provider && m.Family != "" && !m.Restricted && !m.Preview && !slices.Contains(names, m.Family) {
			names = append(names, m.Family)
		}
	}
	return names
}

// FamilyOfAny names the provider and family of a model ID whichever provider
// it belongs to, or empty strings when the catalog does not track it.
func FamilyOfAny(id string) (provider, family string) {
	for _, p := range catalogData().Providers {
		if f := modelFamily(p.ID, id); f != "" {
			return p.ID, f
		}
	}
	return "", ""
}

// Tier is a family's rough size class inside its provider.
type Tier int

const (
	TierUnknown Tier = iota
	TierSmall
	TierMid
	TierTop
)

// Placement says where a model sits in its provider's line-up and which
// families to move to for more or less capability.
type Placement struct {
	Provider, Family  string
	Tier              Tier
	Stronger, Lighter string // families to suggest; empty when none applies
}

type tierSpec struct {
	Small    []string `json:"small"`
	Top      []string `json:"top"`
	Stronger string   `json:"stronger"`
	Lighter  string   `json:"lighter"`
}

// Place finds a model ID (a bare or route-qualified ID, any release date) in
// the catalog's families. It reports false for a model the catalog does not
// track, which gets no model advice.
func Place(id string) (Placement, bool) {
	provider, family := FamilyOfAny(strings.ToLower(id))
	if family == "" {
		return Placement{}, false
	}
	spec := getProvider(provider).Placement
	p := Placement{Provider: provider, Family: family, Tier: TierMid, Stronger: spec.Stronger, Lighter: spec.Lighter}
	switch {
	case slices.Contains(spec.Top, family):
		p.Tier = TierTop
	case slices.Contains(spec.Small, family):
		p.Tier = TierSmall
	}
	return p, true
}
