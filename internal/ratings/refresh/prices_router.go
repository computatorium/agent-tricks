package refresh

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"slices"
	"strconv"
	"strings"
	"time"
)

func routerPrice(model routerPriceSource, metadata json.RawMessage, date string) (priceRow, error) {
	if model.Architecture.Output == nil {
		return nil, fmt.Errorf("missing output modalities")
	}
	if !slices.Contains(model.Architecture.Output, "text") {
		return nil, nil
	}
	if model.ID == "" || model.Name == nil || model.TopProvider == nil || model.Pricing == nil {
		return nil, fmt.Errorf("missing ID, name, top provider, or pricing")
	}
	row := priceRow{"provider": "openrouter", "id": model.ID, "name": *model.Name, "source": routerPriceURL, "official": routerOfficialPriceURL, "as_of": date}
	if err := addRouterMetadata(row, metadata); err != nil {
		return nil, err
	}
	setPriceLimits(row, model.Context, model.TopProvider.MaxCompletion, model.Architecture.Input, model.Architecture.Output)
	if err := addRouterCapabilities(row, model); err != nil {
		return nil, err
	}
	if err := addRouterRates(row, model.Pricing); err != nil {
		return nil, err
	}
	return row, nil
}

// addRouterMetadata copies what models.dev knows about the model, when it
// knows anything.
func addRouterMetadata(row priceRow, metadata json.RawMessage) error {
	if len(bytes.Trim(metadata, " \t\r\n{}")) == 0 || string(bytes.TrimSpace(metadata)) == "null" {
		return nil
	}
	var details priceMetadata
	if err := json.Unmarshal(metadata, &details); err != nil {
		return fmt.Errorf("models.dev metadata: %w", err)
	}
	copyPriceMetadata(row, details)
	row["metadata_source"] = modelsPriceURL
	return nil
}

// addRouterCapabilities records the supported parameters and the listing date.
func addRouterCapabilities(row priceRow, model routerPriceSource) error {
	if model.Supported != nil {
		var parameters []string
		if err := json.Unmarshal(model.Supported, &parameters); err != nil || parameters == nil {
			return fmt.Errorf("invalid supported parameters")
		}
		row["tool_call"] = slices.Contains(parameters, "tools")
		row["structured_output"] = slices.Contains(parameters, "structured_outputs")
		row["reasoning"] = slices.Contains(parameters, "reasoning")
	}
	if model.Created != 0 {
		if model.Created < -62135596800 || model.Created >= 253402300800 {
			return fmt.Errorf("invalid creation date")
		}
		seconds, fraction := math.Modf(model.Created)
		row["listed_date"] = time.Unix(int64(seconds), int64(fraction*1e9)).UTC().Format(time.DateOnly)
	}
	return nil
}

func addRouterRates(row priceRow, pricing map[string]json.RawMessage) error {
	for kind, value := range pricing {
		var dst string
		switch kind {
		case "prompt":
			dst = "input"
		case "completion":
			dst = "output"
		case "input_cache_read":
			dst = "cache_read"
		case "input_cache_write":
			dst = "cache_write"
		default:
			priceTerms(row)[kind] = value
			continue
		}
		rate, known, err := routerRate(value)
		if err != nil {
			return fmt.Errorf("invalid %s rate: %w", kind, err)
		}
		if known {
			row[dst+"_usd_per_million"] = rate
		}
	}
	return nil
}

func routerRate(raw json.RawMessage) (float64, bool, error) {
	value := string(bytes.TrimSpace(raw))
	if strings.HasPrefix(value, "\"") {
		if err := json.Unmarshal(raw, &value); err != nil {
			return 0, false, err
		}
	}
	value = strings.TrimSpace(value)
	if f, err := strconv.ParseFloat(value, 64); err != nil || math.IsInf(f, 0) || math.IsNaN(f) || strings.ContainsAny(value, "/xXpP") {
		return 0, false, fmt.Errorf("expected a finite decimal")
	}
	rate, ok := new(big.Rat).SetString(value)
	if !ok || (rate.Sign() < 0 && rate.Cmp(big.NewRat(-1, 1)) != 0) {
		return 0, false, fmt.Errorf("expected a nonnegative rate or -1")
	}
	if rate.Sign() < 0 {
		return 0, false, nil
	}
	rate.Mul(rate, big.NewRat(1_000_000, 1))
	scaled, _ := rate.Float64()
	if math.IsInf(scaled, 0) {
		return 0, false, fmt.Errorf("scaled rate overflows")
	}
	return scaled, true, nil
}
