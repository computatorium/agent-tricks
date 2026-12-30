package refresh

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"

	"agenttricks/internal/provider"
	"agenttricks/internal/ratings"
)

const modelsPriceURL = "https://models.dev/api.json"
const routerPriceURL = "https://openrouter.ai/api/v1/models"
const routerOfficialPriceURL = "https://openrouter.ai/models"

type priceKey struct{ provider, id string }
type priceRow map[string]any

type priceMetadata struct {
	ReasoningOptions []struct {
		Type   string          `json:"type"`
		Values json.RawMessage `json:"values"`
	} `json:"reasoning_options"`
	Family           string          `json:"family"`
	ReleaseDate      string          `json:"release_date"`
	CanonicalModelID string          `json:"canonical_model_id"`
	OpenWeights      json.RawMessage `json:"open_weights"`
}

type modelPriceSource struct {
	priceMetadata
	Name       *string         `json:"name"`
	Status     string          `json:"status"`
	ToolCall   json.RawMessage `json:"tool_call"`
	Structured json.RawMessage `json:"structured_output"`
	Reasoning  json.RawMessage `json:"reasoning"`
	Cost       json.RawMessage `json:"cost"`
	Limit      struct {
		Context int64 `json:"context"`
		Output  int64 `json:"output"`
	} `json:"limit"`
	Modalities struct {
		Input  []string `json:"input"`
		Output []string `json:"output"`
	} `json:"modalities"`
}

type routerPriceSource struct {
	ID          string                     `json:"id"`
	Name        *string                    `json:"name"`
	Context     int64                      `json:"context_length"`
	Created     float64                    `json:"created"`
	Pricing     map[string]json.RawMessage `json:"pricing"`
	Supported   json.RawMessage            `json:"supported_parameters"`
	TopProvider *struct {
		MaxCompletion int64 `json:"max_completion_tokens"`
	} `json:"top_provider"`
	Architecture struct {
		Input  []string `json:"input_modalities"`
		Output []string `json:"output_modalities"`
	} `json:"architecture"`
}

func prices(args []string) error {
	fs := flag.NewFlagSet("prices", flag.ContinueOnError)
	modelsFile := fs.String("models-file", "", "saved models.dev API response")
	routerFile := fs.String("router-file", "", "saved OpenRouter API response")
	date := fs.String("as-of", today(), "snapshot date (YYYY-MM-DD)")
	output := fs.String("output", "internal/ratings/prices.json", "output snapshot path")
	cache := fs.Bool("cache", false, "write to the ax cache directory, which ax prefers over its built-in data, instead of --output")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected prices argument %q", fs.Arg(0))
	}
	if err := validateDate(*date); err != nil {
		return err
	}
	if *cache {
		dir := ratings.Dir()
		if dir == "" {
			return errors.New("no cache directory found; set AX_CACHE_DIR")
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		*output = filepath.Join(dir, "prices.json")
	}
	models, err := load(*modelsFile, modelsPriceURL)
	if err != nil {
		return err
	}
	router, err := load(*routerFile, routerPriceURL)
	if err != nil {
		return err
	}
	rows, err := collectPrices(models, router, *date)
	if err != nil {
		return err
	}
	if err := savePrices(*output, rows, *date); err != nil {
		return err
	}
	fmt.Printf("%d model prices written to %s\n", len(rows), *output)
	return nil
}

func collectPrices(modelsJSON, routerJSON []byte, date string) ([]priceRow, error) {
	type providerModels struct {
		Models map[string]json.RawMessage `json:"models"`
	}
	var models map[string]providerModels
	if err := json.Unmarshal(modelsJSON, &models); err != nil {
		return nil, fmt.Errorf("models.dev catalog: %w", err)
	}
	rows := make(map[priceKey]priceRow)
	if err := provider.Check(); err != nil {
		return nil, err
	}
	for _, source := range provider.All() {
		if source.ModelsDev != "" {
			if err := addProviderPrices(rows, source, models[source.ModelsDev].Models, date); err != nil {
				return nil, err
			}
		}
	}
	var router struct {
		Data []routerPriceSource `json:"data"`
	}
	if err := json.Unmarshal(routerJSON, &router); err != nil {
		return nil, fmt.Errorf("OpenRouter catalog: %w", err)
	}
	if len(router.Data) == 0 {
		return nil, fmt.Errorf("empty upstream OpenRouter catalog")
	}
	before := len(rows)
	priced := false
	for _, model := range router.Data {
		row, err := routerPrice(model, models["openrouter"].Models[model.ID], date)
		if err != nil {
			return nil, fmt.Errorf("OpenRouter model %q: %w", model.ID, err)
		}
		if row != nil {
			key := priceKey{"openrouter", model.ID}
			if rows[key] != nil {
				return nil, fmt.Errorf("duplicate OpenRouter model %q", model.ID)
			}
			rows[key] = row
			priced = priced || row.hasBaseRates()
		}
	}
	if len(rows) == before {
		return nil, fmt.Errorf("no text models in upstream OpenRouter catalog")
	}
	if !priced {
		return nil, fmt.Errorf("no usable upstream rates for OpenRouter")
	}
	if err := addPriceSupplements(rows, date); err != nil {
		return nil, err
	}
	result := make([]priceRow, 0, len(rows))
	for _, row := range rows {
		result = append(result, row)
	}
	sortListings(result)
	return result, nil
}

func (row priceRow) hasBaseRates() bool {
	return hasRate(row["input_usd_per_million"]) && hasRate(row["output_usd_per_million"])
}

func addProviderPrices(rows map[priceKey]priceRow, source provider.Info, entries map[string]json.RawMessage, date string) error {
	if len(entries) == 0 {
		return fmt.Errorf("empty upstream provider: %s", source.ModelsDev)
	}
	before := len(rows)
	priced := false
	for id, raw := range entries {
		row, err := directPrice(source.ID, id, source.PriceURL, date, raw)
		if err != nil {
			return fmt.Errorf("model %s/%s: %w", source.ID, id, err)
		}
		if row != nil {
			rows[priceKey{source.ID, id}] = row
			priced = priced || row.hasBaseRates()
		}
	}
	if len(rows) == before {
		return fmt.Errorf("no text models in upstream provider: %s", source.ModelsDev)
	}
	if !priced {
		return fmt.Errorf("no usable upstream rates for %s", source.ModelsDev)
	}
	return nil
}

func directPrice(provider, id, official, date string, raw json.RawMessage) (priceRow, error) {
	var model modelPriceSource
	if err := json.Unmarshal(raw, &model); err != nil {
		return nil, err
	}
	if model.Modalities.Output == nil {
		return nil, fmt.Errorf("missing output modalities")
	}
	if !slices.Contains(model.Modalities.Output, "text") {
		return nil, nil
	}
	if model.Name == nil {
		return nil, fmt.Errorf("missing name")
	}
	row := priceRow{"provider": provider, "id": id, "name": *model.Name, "source": modelsPriceURL, "official": official, "as_of": date}
	copyPriceMetadata(row, model.priceMetadata)
	setPriceText(row, "status", model.Status)
	setPriceLimits(row, model.Limit.Context, model.Limit.Output, model.Modalities.Input, model.Modalities.Output)
	for key, value := range map[string]json.RawMessage{
		"tool_call": model.ToolCall, "structured_output": model.Structured, "reasoning": model.Reasoning,
	} {
		if value != nil {
			row[key] = value
		}
	}
	if model.Cost == nil {
		return row, nil
	}
	var costs map[string]json.RawMessage
	if err := json.Unmarshal(model.Cost, &costs); err != nil || costs == nil {
		return nil, fmt.Errorf("expected a cost object")
	}
	for kind, raw := range costs {
		switch kind {
		case "input", "output", "cache_read", "cache_write":
			if string(raw) == "null" {
				continue
			}
			value, err := strconv.ParseFloat(string(raw), 64)
			if err != nil || math.IsNaN(value) || math.IsInf(value, 0) || value < 0 {
				return nil, fmt.Errorf("invalid %s rate", kind)
			}
			row[kind+"_usd_per_million"] = raw
		default:
			priceTerms(row)[kind] = raw
		}
	}
	return row, nil
}

func copyPriceMetadata(row priceRow, model priceMetadata) {
	for _, option := range model.ReasoningOptions {
		if option.Type == "effort" && len(option.Values) > 0 {
			row["reasoning_efforts"] = option.Values
			break
		}
	}
	setPriceText(row, "family", model.Family)
	setPriceText(row, "release_date", model.ReleaseDate)
	setPriceText(row, "canonical_model_id", model.CanonicalModelID)
	if model.OpenWeights != nil {
		row["open_weights"] = model.OpenWeights
	}
}

func setPriceText(row priceRow, key, value string) {
	if value != "" {
		row[key] = value
	}
}

func setPriceLimits(row priceRow, context, output int64, inputModalities, outputModalities []string) {
	if context != 0 {
		row["context_window"] = context
	}
	if output != 0 {
		row["max_output_tokens"] = output
	}
	if len(inputModalities) > 0 {
		row["input_modalities"] = inputModalities
	}
	if len(outputModalities) > 0 {
		row["output_modalities"] = outputModalities
	}
}

// hasRate reports whether an upstream rate field carries a number.
func hasRate(v any) bool {
	if raw, ok := v.(json.RawMessage); ok {
		return len(raw) > 0 && string(raw) != "null"
	}
	return v != nil
}

func priceTerms(row priceRow) map[string]any {
	terms, ok := row["terms"].(map[string]any)
	if !ok {
		terms = make(map[string]any)
		row["terms"] = terms
	}
	return terms
}
