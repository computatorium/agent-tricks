package catalog

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"agenttricks/internal/failure"
)

const configureRouteHint = "ax config set route.%s enabled"

func selectModel(primary, selector string, o Options) (Model, error) {
	candidateSet := inventoryModels(o.Models)
	if prefix, id, qualified := strings.Cut(selector, "/"); qualified {
		return selectQualified(primary, selector, prefix, id, o, candidateSet)
	}
	candidates, blockedFamily, latest := nameCandidates(selector, o, candidateSet)
	preferred := onRoute(candidates, primary)
	if len(preferred) == 0 && !latest && (primary == "cursor" || getProvider(primary) == nil && primary != "openrouter") {
		return Model{ID: selector, Provider: primary, Route: primary}, nil
	}
	if len(candidates) == 0 {
		if blockedFamily {
			name, _ := strings.CutSuffix(strings.ToLower(selector), "@latest")
			return Model{}, failure.New(fmt.Sprintf("cannot select family %q", name), "every release is unavailable, deprecated, restricted or requires preview access").WithHint("ax models list lists model IDs; ax config set preview true allows previews")
		}
		return Model{}, unknownModel(selector, candidateSet)
	}
	if len(preferred) > 0 {
		candidates = preferred
	} else {
		candidates = preferConfigured(candidates, o)
	}
	first := candidates[0]
	for _, m := range candidates[1:] {
		if m.Provider != first.Provider || m.Route != first.Route {
			return Model{}, failure.New(fmt.Sprintf("ambiguous model %q", selector), "it matches more than one route").Misuse().WithHint("use one of %s", qualifiedIDs(candidates))
		}
	}
	if first.Route != primary && !configured(o.Routes, first.Route) {
		return Model{}, routeNotConfigured(first.Route, selector, primary)
	}
	for _, m := range candidates {
		if m.ID == selector {
			return m, nil
		}
	}
	return latestRelease(candidates, o.Preview), nil
}

func routeNotConfigured(route, model, primary string) *failure.Error {
	return failure.New(fmt.Sprintf("cannot use model %q", model), fmt.Sprintf("route %q is not configured, and the profile provider is %q", route, primary)).Misuse().WithHint(configureRouteHint, route)
}

func selectQualified(primary, selector, prefix, id string, o Options, candidateSet []Model) (Model, error) {
	route := providerID(prefix)
	if route == "" || id == "" {
		return Model{}, failure.New(fmt.Sprintf("invalid model %q", selector), "a qualified model needs a route and an exact ID").Misuse().WithHint("route/exact-id")
	}
	if route != primary && !configured(o.Routes, route) {
		return Model{}, routeNotConfigured(route, id, primary)
	}
	for _, m := range candidateSet {
		if m.Route == route && (m.ID == id || slices.Contains(m.exactAliases, id)) {
			if m.ID != id {
				m.Immutable = false
			}
			m.ID = id
			return m, nil
		}
	}
	m := Model{ID: id, Route: route}
	if route != "openrouter" {
		m.Provider = route
	}
	return m, nil
}

// nameCandidates are the models a bare name or family names, and whether a
// matching family was held back as unavailable, restricted or preview.
func nameCandidates(selector string, o Options, candidateSet []Model) (candidates []Model, blockedFamily, latest bool) {
	name, latest := strings.CutSuffix(strings.ToLower(selector), "@latest")
	for _, m := range candidateSet {
		exact := m.ID == selector || strings.EqualFold(m.Name, selector) || m.Route == "openrouter" && slices.Contains(m.bareAliases, selector)
		if exact {
			candidates = append(candidates, m)
			continue
		}
		if m.Family == name || m.FamilyAlias != "" && m.FamilyAlias == name {
			if m.Unavailable || strings.EqualFold(m.Status, "deprecated") || m.Restricted && name != "mythos" || m.Preview && !o.Preview {
				blockedFamily = true
				continue
			}
			candidates = append(candidates, m)
		}
	}
	return candidates, blockedFamily, latest
}

func onRoute(candidates []Model, route string) []Model {
	var found []Model
	for _, m := range candidates {
		if m.Route == route {
			found = append(found, m)
		}
	}
	return found
}

// preferConfigured narrows candidates from other routes to the configured
// ones, else to the direct (non-router) ones.
func preferConfigured(candidates []Model, o Options) []Model {
	var configuredCandidates, directCandidates []Model
	for _, m := range candidates {
		if configured(o.Routes, m.Route) {
			configuredCandidates = append(configuredCandidates, m)
		}
		if m.Route != "openrouter" {
			directCandidates = append(directCandidates, m)
		}
	}
	if len(configuredCandidates) > 0 {
		return configuredCandidates
	}
	if len(directCandidates) > 0 {
		return directCandidates
	}
	return candidates
}

func latestRelease(candidates []Model, preview bool) Model {
	best := candidates[0]
	var newestDatedVersion, newestUndatedVersion Model
	hasUnversionedDate := false
	for _, m := range candidates {
		if newer(m, best, preview) {
			best = m
		}
		released := releaseOrder(m)
		if m.Provider != "openai" || !gptRegexp().MatchString(m.ID) {
			hasUnversionedDate = hasUnversionedDate || !released.IsZero()
			continue
		}
		version := &newestDatedVersion
		if released.IsZero() {
			version = &newestUndatedVersion
		}
		comparison := compareGPTVersion(m.ID, version.ID)
		if version.ID == "" || comparison > 0 || comparison == 0 && newer(m, *version, preview) {
			*version = m
		}
	}
	if newestUndatedVersion.ID != "" && !hasUnversionedDate &&
		(newestDatedVersion.ID == "" || compareGPTVersion(newestUndatedVersion.ID, newestDatedVersion.ID) > 0) {
		return newestUndatedVersion
	}
	return best
}

func newer(m, current Model, preview bool) bool {
	released, currentReleased := releaseOrder(m), releaseOrder(current)
	if !released.Equal(currentReleased) {
		return released.After(currentReleased)
	}
	if m.Unavailable != current.Unavailable {
		return !m.Unavailable
	}
	if m.Preview != current.Preview && !preview {
		return !m.Preview
	}
	if m.Immutable != current.Immutable {
		return m.Immutable
	}
	return m.ID > current.ID
}

// A partial date orders by its earliest possible release. JSON keeps the
// original precision and never presents the ordering date as a release day.
func releaseOrder(m Model) time.Time {
	if m.ReleaseDate == "" || !m.Released.IsZero() && strings.HasPrefix(m.Released.Format(time.DateOnly), m.ReleaseDate) {
		return m.Released
	}
	for _, layout := range []string{time.DateOnly, "2006-01", "2006"} {
		if date, err := time.Parse(layout, m.ReleaseDate); err == nil {
			return date
		}
	}
	return m.Released
}

func selectEffort(s *Selection, m Model, defaultEffort Effort, explicit string) error {
	// Ties between two supported efforts resolve upward: more effort is the safer miss.
	parsed := defaultEffort
	if strings.TrimSpace(explicit) != "" {
		var err error
		if parsed, err = ParseEffort(explicit); err != nil {
			return err
		}
	}
	intent := string(parsed)
	level := parsed.Rank()
	s.Effort, s.NativeEffort = intent, m.Efforts[intent]
	if s.NativeEffort != "" {
		return nil
	}
	var supported []string
	nearest, distance := "", len(efforts)
	for i, effort := range efforts {
		candidate := string(effort)
		if m.Efforts[candidate] == "" {
			continue
		}
		supported = append(supported, candidate)
		delta := max(i-level, level-i)
		if delta <= distance {
			nearest, distance = candidate, delta
		}
	}
	if explicit != "" {
		if len(supported) == 0 {
			return failure.New(fmt.Sprintf("cannot set effort %q on model %q", explicit, m.ID), "the model has no known portable effort settings").Misuse().WithHint("omit the effort to use the endpoint default")
		}
		return failure.New(fmt.Sprintf("cannot set effort %q on model %q", explicit, m.ID), "the model supports only "+strings.Join(supported, ", ")).Misuse().WithHint("--effort %s", nearest)
	}
	if nearest == "" {
		s.Effort, s.NativeEffort = "", ""
		s.Alternative = "using endpoint default; no documented mapping for " + intent
		return nil
	}
	s.Effort, s.NativeEffort = nearest, m.Efforts[nearest]
	s.Alternative = "default " + intent + " unavailable; using " + nearest
	return nil
}

func followAliases(selector string, aliases map[string]string) (string, error) {
	seen := make(map[string]bool)
	for !strings.Contains(selector, "/") {
		name := strings.ToLower(selector)
		target, ok := aliases[name]
		if !ok {
			break
		}
		if seen[name] {
			return "", failure.New(fmt.Sprintf("cannot follow the model alias %q", name), "it forms a cycle").Misuse().WithHint("ax config show lists the aliases as alias.NAME")
		}
		seen[name] = true
		selector = target
	}
	if selector == "" {
		return "", failure.New("cannot select a model", "the selector is empty").Misuse().WithHint("an alias, family@latest or route/exact-id")
	}
	return selector, nil
}

func qualifiedIDs(models []Model) string {
	set := make(map[string]bool)
	for _, m := range models {
		set[m.Route+"/"+m.ID] = true
	}
	var ids []string
	for id := range set {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return strings.Join(ids, ", ")
}

func unknownModel(selector string, models []Model) error {
	query, _ := strings.CutSuffix(strings.ToLower(selector), "@latest")
	var names []string
	for _, m := range models {
		if m.Route != "openrouter" {
			names = append(names, m.Family, strings.ToLower(m.ID))
		}
	}
	e := failure.New(fmt.Sprintf("unknown model %q", selector), "no model has that name or family").Misuse()
	near := failure.Nearest(query, names)
	if near == "" {
		return e.WithHint("ax models matrix --ids lists the models")
	}
	var closest []Model
	for _, m := range models {
		if m.Route != "openrouter" && (m.Family == near || strings.ToLower(m.ID) == near) {
			closest = append(closest, m)
		}
	}
	if len(closest) > 4 {
		closest = closest[:4]
	}
	e.Why = "the nearest models are " + qualifiedIDs(closest)
	return e.WithHint("ax models matrix --ids lists them all")
}
