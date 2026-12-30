package ratings

import (
	"strings"
	"time"

	"agenttricks/internal/catalog"
)

type routeID struct{ route, id string }

type scoreID struct{ provider, label string }

// ladderBuilder holds the lookups that join published prices, the catalog and
// measured scores into ladder rows.
type ladderBuilder struct {
	versions  map[scoreID][]Score
	labels    map[scoreID][]Score
	canonical map[string]Price
	ambiguous map[string]bool
}

func buildLadder(prices []Price, registry []catalog.Model, scores []Score, includeRegistry bool) []ladderEntry {
	builder := newLadderBuilder(prices, scores)
	models := make(map[routeID]catalog.Model, len(registry))
	for _, model := range registry {
		models[routeID{model.Route, model.ID}] = model
	}
	rows := make([]ladderEntry, 0, len(prices))
	for _, p := range prices {
		key := routeID{p.Route, p.ID}
		rows = append(rows, builder.row(p, models[key], "published"))
		delete(models, key)
	}
	if includeRegistry {
		for _, model := range registry {
			if _, remains := models[routeID{model.Route, model.ID}]; remains {
				unpriced := Price{Provider: model.Provider, Route: model.Route, ID: model.ID, Currency: "USD", Unit: priceUnit}
				rows = append(rows, builder.row(unpriced, model, "registry"))
			}
		}
	}
	return rows
}

func newLadderBuilder(prices []Price, scores []Score) *ladderBuilder {
	b := &ladderBuilder{
		versions:  make(map[scoreID][]Score),
		labels:    make(map[scoreID][]Score),
		canonical: make(map[string]Price),
		ambiguous: make(map[string]bool),
	}
	b.indexScores(scores)
	b.anchorAliases(prices)
	return b
}

func (b *ladderBuilder) indexScores(scores []Score) {
	for _, score := range scores {
		provider := strings.ToLower(score.Provider)
		if score.ModelVersion == "" {
			key := scoreID{provider, score.Model}
			b.labels[key] = append(b.labels[key], score)
			continue
		}
		key := scoreID{provider, score.ModelVersion}
		b.versions[key] = append(b.versions[key], score)
		if base, _ := epochConfiguration(score); base != "" {
			key := scoreID{provider, base}
			b.versions[key] = append(b.versions[key], score)
		}
	}
}

// anchorAliases ties aliases to the direct route whose own ID identifies the
// model.
func (b *ladderBuilder) anchorAliases(prices []Price) {
	for _, p := range prices {
		if p.Provider != p.Route || p.Route == "openrouter" {
			continue
		}
		id := p.CanonicalModelID
		if id == "" {
			id = p.Provider + "/" + p.ID
		}
		_, modelID, _ := strings.Cut(id, "/")
		existing, found := b.canonical[id]
		switch {
		case p.ID == modelID:
			b.canonical[id] = p
			delete(b.ambiguous, id)
		case !found:
			b.canonical[id] = p
		case existing.ID != modelID && !compatibleReleaseDates(p.ReleaseDate, existing.ReleaseDate):
			b.ambiguous[id] = true
		}
	}
}

func (b *ladderBuilder) exactScores(p Price, id string) []Score {
	provider := strings.ToLower(p.Provider)
	result := append([]Score(nil), b.versions[scoreID{provider, id}]...)
	result = append(result, b.labels[scoreID{provider, id}]...)
	if p.Name != id {
		result = append(result, b.labels[scoreID{provider, p.Name}]...)
	}
	return result
}

func (b *ladderBuilder) row(p Price, model catalog.Model, inventory string) ladderEntry {
	if len(p.ReasoningEfforts) > 0 && model.ID == "" {
		model = modelFromPrice(p)
	}
	row := ladderEntry{Price: p, CatalogFamily: model.Family, Inventory: inventory,
		EffortParameter: model.EffortParameter, Efforts: model.Efforts}
	fillCatalogDetails(&row, p, model)
	b.attachBenchmarks(&row, p, model)
	if row.CatalogFamily == "" && len(row.Benchmarks) > 0 {
		row.CatalogFamily = row.Benchmarks[0].Family
	}
	row.Generation, row.GenerationSource = modelGeneration(row)
	row.Missing = missingLadderFields(row)
	return row
}

// fillCatalogDetails completes a row from the catalog entry where the
// published price leaves a field empty.
func fillCatalogDetails(row *ladderEntry, p Price, model catalog.Model) {
	row.Publisher = p.Provider
	if model.Provider != "" {
		row.Publisher = model.Provider
	} else if p.Route == "openrouter" {
		row.Publisher, _, _ = strings.Cut(p.ID, "/")
	}
	if row.Name == "" {
		row.Name = model.Name
	}
	if row.ReleaseDate == "" && !model.Released.IsZero() {
		row.ReleaseDate = model.Released.Format(time.DateOnly)
	}
	if row.Status == "" {
		switch {
		case model.Unavailable:
			row.Status = "unavailable"
		case model.Restricted:
			row.Status = "restricted"
		case model.Preview:
			row.Status = "preview"
		}
	}
}

func (b *ladderBuilder) attachBenchmarks(row *ladderEntry, p Price, model catalog.Model) {
	origin, found := b.canonical[p.CanonicalModelID]
	if !found || b.ambiguous[p.CanonicalModelID] || !compatibleReleaseDates(row.ReleaseDate, origin.ReleaseDate) {
		row.Benchmarks = b.exactScores(row.Price, p.ID)
		return
	}
	_, modelID, _ := strings.Cut(p.CanonicalModelID, "/")
	if p.Provider == p.Route && p.Route != "openrouter" {
		row.Benchmarks = b.exactScores(row.Price, modelID)
	}
	if len(row.Benchmarks) == 0 {
		row.Benchmarks = b.exactScores(row.Price, p.ID)
	}
	originScores := b.exactScores(origin, modelID)
	if model.Provider == "" && (p.Route == "openrouter" || len(originScores) > 0) {
		row.Publisher = origin.Provider
	}
	if len(row.Benchmarks) == 0 {
		row.Benchmarks = originScores
	}
}
