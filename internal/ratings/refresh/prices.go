package refresh

import (
	"cmp"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"agenttricks/internal/ratings"
)

const modelsPriceURL = "https://models.dev/api.json"
const routerPriceURL = "https://openrouter.ai/api/v1/models"
const supplementDate = "2026-11-17"

var directPrices = [...]struct{ sourceID, official string }{
	{"openai", "https://developers.openai.com/api/docs/pricing"},
	{"anthropic", claudePriceURL},
	{"google", "https://aistudio.google.com/docs/pricing"},
	{"alibaba", alibabaPriceURL},
	{"deepseek", "https://api-docs.deepseek.com/quick_start/pricing/"},
	{"mistral", "https://docs.mistral.ai/models"},
	{"xai", "https://docs.x.ai/developers/models"},
	{"zai", "https://docs.z.ai/guides/overview/pricing"},
	{"moonshotai", "https://platform.kimi.ai/docs/pricing/chat"},
}

const claudePriceURL = "https://platform.claude.com/docs/en/about-claude/pricing"
const alibabaPriceURL = "https://www.alibabacloud.com/help/en/model-studio/model-pricing"
const routerOfficialPriceURL = "https://openrouter.ai/models"

type priceKey struct{ provider, id string }
type priceRow map[string]any

type priceMetadata struct {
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
	if err := writeRows(*output, rows, ratings.ReadPrices, nil); err != nil {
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
	for _, source := range directPrices {
		entries := models[source.sourceID].Models
		if len(entries) == 0 {
			return nil, fmt.Errorf("empty upstream provider: %s", source.sourceID)
		}
		provider := source.sourceID
		if provider == "moonshotai" {
			provider = "moonshot"
		}
		before := len(rows)
		for id, raw := range entries {
			row, err := directPrice(provider, id, source.official, date, raw)
			if err != nil {
				return nil, fmt.Errorf("model %s/%s: %w", provider, id, err)
			}
			if row != nil {
				rows[priceKey{provider, id}] = row
			}
		}
		if len(rows) == before {
			return nil, fmt.Errorf("no text models in upstream provider: %s", source.sourceID)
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
	for _, model := range router.Data {
		row, err := routerPrice(model, models["openrouter"].Models[model.ID], date)
		if err != nil {
			return nil, fmt.Errorf("OpenRouter model %q: %w", model.ID, err)
		}
		if row != nil {
			rows[priceKey{"openrouter", model.ID}] = row
		}
	}
	if len(rows) == before {
		return nil, fmt.Errorf("no text models in upstream OpenRouter catalog")
	}
	addPriceSupplements(rows, date)
	keys := make([]priceKey, 0, len(rows))
	for key := range rows {
		keys = append(keys, key)
	}
	slices.SortFunc(keys, func(a, b priceKey) int {
		return cmp.Or(strings.Compare(a.provider, b.provider), strings.Compare(a.id, b.id))
	})
	result := make([]priceRow, 0, len(keys))
	for _, key := range keys {
		result = append(result, rows[key])
	}
	return result, nil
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

func addPriceSupplements(rows map[priceKey]priceRow, date string) {
	if date < supplementDate {
		return
	}
	supplements := [...]struct {
		key                priceKey
		name, source       string
		input, output, hit float64
	}{
		{priceKey{"anthropic", "claude-mythos-5-2"}, "Claude Mythos 5.2", claudePriceURL, 8, 40, .20},
		{priceKey{"alibaba", "qwen4-max"}, "Qwen4 Max", alibabaPriceURL, 1.413, 4.24, .071},
		{priceKey{"mistral", "mistral-large-4-0"}, "Mistral Large 4", "https://docs.mistral.ai/models/mistral-large-4", .7, 2.1, .07},
	}
	for _, item := range supplements {
		if _, ok := rows[item.key]; !ok {
			rows[item.key] = priceRow{
				"provider": item.key.provider, "id": item.key.id, "name": item.name, "source": item.source, "official": item.source,
				"as_of": supplementDate, "input_usd_per_million": item.input, "output_usd_per_million": item.output,
				"cache_read_usd_per_million": item.hit,
			}
		}
	}
	for _, item := range [...]struct {
		id          string
		short, long float64
	}{
		{"claude-fable-5-2", 10, 16},
		{"claude-mythos-5-2", 10, 16},
		{"claude-opus-5-5", 5, 8},
		{"claude-sonnet-5-5", 2.5, 4},
	} {
		if row := rows[priceKey{"anthropic", item.id}]; row != nil {
			if !hasRate(row["cache_write_usd_per_million"]) {
				row["cache_write_usd_per_million"] = item.short // only where upstream gives no rate
			}
			priceTerms(row)["cache_write_usd_per_million_by_ttl"] = map[string]any{
				"5_minutes": item.short, "1_hour": item.long, "source": claudePriceURL, "as_of": supplementDate,
			}
		}
	}
	if date > "2026-11-30" {
		return
	}
	for _, id := range []string{"gemini-4-carbon", "gemini-4-argon"} {
		if row := rows[priceKey{"google", id}]; row != nil {
			priceTerms(row)["google_cloud_global"] = map[string]any{
				"through": "2026-11-30", "input_usd_per_million": 2, "output_usd_per_million": 10,
				"from_2026_12_01": map[string]any{"input_usd_per_million": 4, "output_usd_per_million": 20},
				"source":          "https://cloud.google.com/model-garden/pricing",
			}
		}
	}
}
