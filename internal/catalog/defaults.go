package catalog

// RoleDefault is the model family and reasoning effort a provider's role uses
// when nothing is configured, and where each choice came from.
type RoleDefault struct {
	Family      string
	FamilyBasis string // "curated" or "from evidence: METRIC"
	Effort      Effort // empty: the curated role effort applies
	EffortBasis string
}

// BasisCurated labels a choice that comes from the hand-written table.
const BasisCurated = "curated"

// DefaultSource derives a role default from evidence for a provider. families
// are the provider's selectable families. It reports false when the evidence
// cannot decide, and the curated table answers.
type DefaultSource func(provider, role string, families []string) (RoleDefault, bool)

var defaultSource DefaultSource

// SetDefaultSource installs the evidence-backed source. Evidence lives in a
// package that imports this one, so it registers itself; nothing is loaded
// until a default is actually asked for.
func SetDefaultSource(source DefaultSource) { defaultSource = source }

// DefaultFor is the default for a provider and role: derived from evidence
// when a source is installed and has enough of it, else the curated entry.
// It returns false for an unknown provider or role.
func DefaultFor(provider, role string) (RoleDefault, bool) {
	p := getProvider(provider)
	i := roleIndex(role)
	if p == nil || i < 0 {
		return RoleDefault{}, false
	}
	curated := RoleDefault{Family: p.Defaults[roles[i]], FamilyBasis: BasisCurated, EffortBasis: BasisCurated}
	if defaultSource == nil {
		return curated, true
	}
	derived, ok := defaultSource(provider, role, Selectable(provider))
	if !ok || derived.Family == "" {
		return curated, true
	}
	if derived.FamilyBasis == "" {
		derived.FamilyBasis = BasisCurated
	}
	if derived.Effort == "" {
		derived.EffortBasis = BasisCurated
	}
	return derived, true
}

// CuratedFamily is the hand-written default family, the fallback when a
// provider has no usable evidence.
func CuratedFamily(provider, role string) string {
	p := getProvider(provider)
	if i := roleIndex(role); p != nil && i >= 0 {
		return p.Defaults[roles[i]]
	}
	return ""
}

// DefaultFamily is the family a provider's role defaults to, or "" when the
// provider or role is unknown.
func DefaultFamily(provider, role string) string {
	d, _ := DefaultFor(provider, role)
	return d.Family
}
