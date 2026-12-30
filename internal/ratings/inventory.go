package ratings

import (
	"slices"
	"strings"

	"agenttricks/internal/catalog"
)

// mergeRefreshedPrices keeps the last embedded price for IDs that disappear
// upstream so that explicit estimates and past usage can still price them.
func mergeRefreshedPrices(current, builtIn []Price) ([]Price, string) {
	type route struct{ provider, name string }
	type identity struct {
		route
		id string
	}
	routes := make(map[route]bool)
	priced := make(map[route]bool)
	listed := make(map[identity]bool, len(current))
	for _, p := range current {
		key := route{strings.ToLower(p.Provider), strings.ToLower(p.Route)}
		if !p.Archived {
			routes[key] = true
			if p.Input != nil && p.Output != nil {
				priced[key] = true
			}
		}
		listed[identity{key, p.ID}] = true
	}
	for _, p := range builtIn {
		key := route{strings.ToLower(p.Provider), strings.ToLower(p.Route)}
		if !p.Archived && !routes[key] {
			return nil, "does not cover built-in route " + p.Route + " for " + p.Provider
		}
		if !p.Archived && p.Input != nil && p.Output != nil && !priced[key] {
			return nil, "has no usable rates on " + p.Route + " for " + p.Provider
		}
		if !listed[identity{key, p.ID}] {
			p.Archived = true
			current = append(current, p)
		}
	}
	return current, ""
}

// PublishedModels combines the public text-model snapshot for a route with
// the harness selections in the registry. Account inventories are separate.
func PublishedModels(route string) ([]catalog.Model, error) {
	published, err := ResolutionModels(route)
	if err != nil {
		return nil, err
	}
	models := catalog.ModelsWith(published)
	models = slices.DeleteFunc(models, func(m catalog.Model) bool {
		return !strings.EqualFold(m.Route, route) || m.Unavailable
	})
	slices.SortFunc(models, func(a, b catalog.Model) int { return strings.Compare(a.ID, b.ID) })
	return models, nil
}

// ResolutionModels supplies public selections and route removals from the
// cache or embedded snapshot. An empty route includes every route.
func ResolutionModels(route string) ([]catalog.Model, error) {
	prices, err := ReadPrices("")
	if err != nil {
		return nil, err
	}
	return modelsFromPrices(prices, route), nil
}

func modelsFromPrices(prices []Price, route string) []catalog.Model {
	var models []catalog.Model
	for _, p := range prices {
		if route != "" && !strings.EqualFold(route, p.Route) {
			continue
		}
		models = append(models, modelFromPrice(p))
	}
	return models
}

func modelFromPrice(p Price) catalog.Model {
	provider := p.Provider
	if strings.EqualFold(p.Route, "openrouter") {
		provider, _, _ = strings.Cut(p.ID, "/")
	}
	family := catalog.InventoryFamily(provider, p.ID, p.Family)
	status := strings.ToLower(p.Status)
	model := catalog.Model{
		ID: p.ID, Name: p.Name, Provider: provider, Route: p.Route, Family: family, ReleaseDate: p.ReleaseDate,
		Status: p.Status, Source: p.Source,
		Preview:     status == "alpha" || status == "beta" || status == "preview",
		Unavailable: p.Archived || status == "retired" || status == "unavailable" || status == "shutdown",
	}
	model.ApplyPublishedEfforts(p.ReasoningEfforts)
	return model
}
