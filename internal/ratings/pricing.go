package ratings

import (
	_ "embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"math/big"
	"slices"
	"strconv"
	"strings"
	"time"

	"agenttricks/internal/failure"
)

//go:embed prices.json
var publishedPrices []byte

//go:embed models-dev-license.txt
var modelsDevLicense string

// DataLicense is the notice for the models.dev catalog data that prices.json
// is built from. ax help licenses prints it.
func DataLicense() string { return modelsDevLicense }

const priceUnit = "per million tokens"

type Price struct {
	Provider                string          `json:"provider"`
	Route                   string          `json:"route"`
	ID                      string          `json:"id"`
	Name                    string          `json:"name,omitempty"`
	Family                  string          `json:"family,omitempty"`
	Status                  string          `json:"status,omitempty"`
	Archived                bool            `json:"archived,omitempty"`
	ReleaseDate             string          `json:"release_date,omitempty"`
	ListedDate              string          `json:"listed_date,omitempty"`
	ContextWindow           int64           `json:"context_window,omitempty"`
	CanonicalModelID        string          `json:"canonical_model_id,omitempty"`
	Generation              string          `json:"generation,omitempty"`
	Tier                    string          `json:"tier,omitempty"`
	InputModalities         []string        `json:"input_modalities,omitempty"`
	OutputModalities        []string        `json:"output_modalities,omitempty"`
	MaxOutputTokens         int64           `json:"max_output_tokens,omitempty"`
	ToolCall                *bool           `json:"tool_call,omitempty"`
	StructuredOutput        *bool           `json:"structured_output,omitempty"`
	Reasoning               *bool           `json:"reasoning,omitempty"`
	OpenWeights             *bool           `json:"open_weights,omitempty"`
	MetadataSource          string          `json:"metadata_source,omitempty"`
	OutputTokensPerSecond   *float64        `json:"output_tokens_per_second,omitempty"`
	TimeToFirstTokenSeconds *float64        `json:"time_to_first_token_seconds,omitempty"`
	Input                   *float64        `json:"input_usd_per_million"`
	CacheRead               *float64        `json:"cache_read_usd_per_million"`
	CacheWrite              *float64        `json:"cache_write_usd_per_million"`
	Output                  *float64        `json:"output_usd_per_million"`
	Currency                string          `json:"currency"`
	Unit                    string          `json:"unit"`
	Source                  string          `json:"source"`
	Official                string          `json:"official,omitempty"`
	Date                    string          `json:"as_of"`
	Terms                   json.RawMessage `json:"terms,omitempty"`
}

// ReadPrices loads the price inventory from path. An empty path means the
// refreshed copy in the cache directory when valid, else the built-in snapshot.
func ReadPrices(path string) ([]Price, error) {
	if path == "" {
		if rows, ok := refreshedPrices(); ok {
			return rows, nil
		}
		return parsePrices(publishedPrices)
	}
	data, err := readLimited(path)
	if err != nil {
		return nil, failure.File("read prices", path, err).WithHint("--source FILE names a JSON file of prices")
	}
	return parsePrices(data)
}

func refreshedPrices() ([]Price, bool) {
	return readRefreshed("prices.json", parsePrices, publishedPrices, func(p Price) string { return p.Date }, mergeRefreshedPrices)
}

func parsePrices(data []byte) ([]Price, error) {
	var rows []Price
	if err := json.Unmarshal(data, &rows); err != nil {
		return nil, fmt.Errorf("decode model prices: %w", err)
	}
	if rows == nil {
		return nil, fmt.Errorf("model prices must be an array")
	}
	seen := make(map[[3]string]bool)
	for i := range rows {
		p := &rows[i]
		if p.Route == "" {
			p.Route = p.Provider
		}
		if p.Currency == "" {
			p.Currency = "USD"
		}
		if p.Unit == "" {
			p.Unit = priceUnit
		}
		_, dateErr := time.Parse(time.DateOnly, p.Date)
		if p.Provider == "" || p.Route == "" || p.ID == "" || p.Currency != "USD" || p.Unit != priceUnit ||
			!strings.HasPrefix(p.Source, "https://") || (p.Official != "" && !strings.HasPrefix(p.Official, "https://")) ||
			dateErr != nil {
			return nil, fmt.Errorf("invalid price record %d for %q", i+1, p.ID)
		}
		for _, rate := range []*float64{p.Input, p.CacheRead, p.CacheWrite, p.Output} {
			if rate != nil && (*rate < 0 || math.IsInf(*rate, 0) || math.IsNaN(*rate)) {
				return nil, fmt.Errorf("invalid rate in record %d for %q", i+1, p.ID)
			}
		}
		key := [3]string{strings.ToLower(p.Provider), strings.ToLower(p.Route), p.ID}
		if seen[key] {
			return nil, fmt.Errorf("duplicate price for %s on %s", p.ID, p.Route)
		}
		seen[key] = true
	}
	return rows, nil
}

type TokenUsage struct {
	Input      int64 `json:"input_tokens_per_request"`
	CacheRead  int64 `json:"cached_input_tokens_per_request"`
	CacheWrite int64 `json:"cache_write_tokens_per_request"`
	Output     int64 `json:"output_tokens_per_request"`
	Requests   int64 `json:"requests"`
}

type CostComponent struct {
	Name             string   `json:"name"`
	TokensPerRequest int64    `json:"tokens_per_request"`
	USD              *float64 `json:"estimated_usd"`
}

type CostEstimate struct {
	Price       Price           `json:"price"`
	Usage       TokenUsage      `json:"usage"`
	Components  []CostComponent `json:"components"`
	KnownUSD    float64         `json:"known_subtotal_usd"`
	TotalUSD    *float64        `json:"estimated_total_usd"`
	Unavailable []string        `json:"unavailable_rates,omitempty"`
	Assumptions []string        `json:"assumptions"`

	amount *big.Rat
}

func EstimateCost(p Price, usage TokenUsage) (CostEstimate, error) {
	if err := validateTokenUsage(usage); err != nil {
		return CostEstimate{}, err
	}
	estimate := CostEstimate{
		Price: p, Usage: usage,
		Assumptions: []string{"Uses base text-token rates and identical token counts per request."},
		amount:      new(big.Rat),
	}
	if len(p.Terms) != 0 && string(p.Terms) != "null" {
		estimate.Assumptions = append(estimate.Assumptions, "The source lists additional terms. Check context tiers, modes, and fees for the actual request.")
	}
	if strings.EqualFold(p.Provider, "deepseek") && strings.EqualFold(p.Route, "deepseek") {
		estimate.Assumptions = append(estimate.Assumptions, "DeepSeek base rates are off-peak. Check the provider's on-peak schedule.")
	}
	for _, component := range []struct {
		name   string
		tokens int64
		rate   *float64
	}{
		{"uncached input", usage.Input - usage.CacheRead - usage.CacheWrite, p.Input},
		{"cached input", usage.CacheRead, p.CacheRead},
		{"cache write", usage.CacheWrite, p.CacheWrite},
		{"output", usage.Output, p.Output},
	} {
		result := CostComponent{Name: component.name, TokensPerRequest: component.tokens}
		if component.tokens > 0 && component.rate == nil {
			estimate.Unavailable = append(estimate.Unavailable, component.name)
		} else {
			cost := 0.0
			if component.tokens != 0 {
				amount, ok := new(big.Rat).SetString(strconv.FormatFloat(*component.rate, 'g', -1, 64))
				if !ok || amount.Sign() < 0 {
					return CostEstimate{}, fmt.Errorf("invalid %s rate", component.name)
				}
				count := new(big.Rat).SetFrac64(component.tokens, 1_000_000)
				count.Mul(count, new(big.Rat).SetInt64(usage.Requests))
				amount.Mul(amount, count)
				estimate.amount.Add(estimate.amount, amount)
				cost, _ = amount.Float64()
			}
			result.USD = &cost
		}
		estimate.Components = append(estimate.Components, result)
	}
	estimate.KnownUSD, _ = estimate.amount.Float64()
	if math.IsInf(estimate.KnownUSD, 0) {
		return CostEstimate{}, fmt.Errorf("estimate exceeds the supported numeric range")
	}
	if len(estimate.Unavailable) == 0 {
		total := estimate.KnownUSD
		estimate.TotalUSD = &total
	}
	return estimate, nil
}

func validateTokenUsage(usage TokenUsage) error {
	if usage.Input < 0 || usage.CacheRead < 0 || usage.CacheWrite < 0 || usage.Output < 0 || usage.Requests < 1 {
		return failure.New("invalid token counts", "counts must be nonnegative and requests must be positive").Misuse().WithHint("--input N --output N --requests 1")
	}
	if usage.CacheRead > usage.Input || usage.CacheWrite > usage.Input-usage.CacheRead {
		return failure.New("invalid token counts", "cached input and cache writes must fit within total input tokens").Misuse().WithHint("--input must be at least --cached plus --cache-write")
	}
	return nil
}

// priceOptions are the settings of `ax models prices` and `cost`.
type priceOptions struct {
	source, provider, route, model string
	asJSON                         bool
	usage                          TokenUsage
}

func priceUsageText(cmd string) string {
	if cmd == "cost" {
		return "ax models cost --model ID [--input N] [--cached N] [--cache-write N] [--output N] [--requests N] [--provider NAME] [--route NAME] [--source FILE] [--json]\nInput is the total per request, including cache reads and writes."
	}
	return "ax models prices [--provider NAME] [--route NAME] [--model ID] [--source FILE] [--json]"
}

func parsePriceOptions(cmd string, args []string) (priceOptions, error) {
	var o priceOptions
	fs := newFlagSet(cmd)
	fs.StringVar(&o.source, "source", "", "local replacement price dataset")
	fs.StringVar(&o.provider, "provider", "", "catalog provider")
	fs.StringVar(&o.route, "route", "", "billing route")
	fs.StringVar(&o.model, "model", "", "exact model ID")
	fs.BoolVar(&o.asJSON, "json", false, "write JSON")
	if cmd == "cost" {
		fs.Int64Var(&o.usage.Input, "input", 0, "total input tokens per request, including cached tokens")
		fs.Int64Var(&o.usage.CacheRead, "cached", 0, "cache-read tokens per request")
		fs.Int64Var(&o.usage.CacheWrite, "cache-write", 0, "cache-write tokens per request")
		fs.Int64Var(&o.usage.Output, "output", 0, "output tokens per request")
		fs.Int64Var(&o.usage.Requests, "requests", 1, "number of identical requests")
	}
	if err := parseFlags(fs, cmd, args); err != nil {
		return o, err
	}
	if fs.NArg() != 0 {
		return o, failure.New(fmt.Sprintf("unexpected %s argument %q", cmd, fs.Arg(0)), "it takes options only").Misuse().WithHint("--model ID")
	}
	if cmd != "cost" {
		return o, nil
	}
	if o.model == "" {
		return o, failure.New("cannot estimate a cost", "no model is named").Misuse().WithHint("ax models cost --model ID --input N --output N")
	}
	hasCounts := false
	fs.Visit(func(f *flag.Flag) {
		hasCounts = hasCounts || f.Name == "input" || f.Name == "output" || f.Name == "cached" || f.Name == "cache-write"
	})
	if !hasCounts {
		return o, failure.New("cannot estimate a cost", "no token counts are given").Misuse().WithHint("--input N --output N")
	}
	return o, nil
}

func priceCommand(cmd string, args []string, out io.Writer) error {
	opts, err := parsePriceOptions(cmd, args)
	if errors.Is(err, flag.ErrHelp) {
		p := newPrinter(out)
		p.Text(priceUsageText(cmd) + "\n")
		return p.Err()
	}
	if err != nil {
		return err
	}
	rows, err := ReadPrices(opts.source)
	if err != nil {
		return err
	}
	rows = slices.DeleteFunc(rows, func(p Price) bool {
		return opts.provider != "" && !strings.EqualFold(opts.provider, p.Provider) ||
			opts.route != "" && !strings.EqualFold(opts.route, p.Route) ||
			opts.model != "" && opts.model != p.ID && opts.model != p.Route+"/"+p.ID
	})
	if len(rows) == 0 {
		return failure.New("no published price matches", "the selected model, provider and route have none").WithHint("ax models prices lists the published prices")
	}
	if cmd == "prices" {
		if opts.asJSON {
			return json.NewEncoder(out).Encode(rows)
		}
		return writePrices(out, rows)
	}
	return writeCost(out, rows, opts)
}

func writeCost(out io.Writer, rows []Price, opts priceOptions) error {
	if len(rows) > 1 {
		var choices []string
		for _, p := range rows {
			choices = append(choices, p.Route+"/"+p.ID)
		}
		return failure.New(fmt.Sprintf("more than one rate matches %q", opts.model), "the candidates are "+strings.Join(choices, ", ")).Misuse().WithHint("--route NAME or --provider NAME")
	}
	estimate, err := EstimateCost(rows[0], opts.usage)
	if err != nil {
		return err
	}
	if opts.asJSON {
		return json.NewEncoder(out).Encode(estimate)
	}
	return writeEstimate(out, estimate)
}

func writePrices(out io.Writer, prices []Price) error {
	p := newPrinter(out)
	p.Line("Published base rates in USD per million text tokens")
	rows := make([][]string, 0, len(prices))
	for _, price := range prices {
		terms := ""
		if len(price.Terms) > 0 && string(price.Terms) != "null" {
			terms = "additional"
		}
		if price.Status != "" {
			if terms != "" {
				terms += ", "
			}
			terms += price.Status
		}
		if price.Archived {
			if terms != "" {
				terms += ", "
			}
			terms += "archived"
		}
		rows = append(rows, []string{price.Route, price.ID, rateText(price.Input), rateText(price.CacheRead), rateText(price.CacheWrite), rateText(price.Output), price.Date, terms, price.Source})
	}
	p.Table([]string{"ROUTE", "MODEL ID", "INPUT", "CACHE READ", "CACHE WRITE", "OUTPUT", "AS OF", "TERMS", "SOURCE"}, rows)
	return p.Err()
}

func writeEstimate(out io.Writer, estimate CostEstimate) error {
	printer := newPrinter(out)
	p := estimate.Price
	printer.Line("%s via %s, published %s", p.ID, p.Route, p.Date)
	if estimate.TotalUSD == nil {
		printer.Line("Known subtotal (partial estimate)  USD %.9g", estimate.KnownUSD)
		printer.Line("Missing rates  %s", strings.Join(estimate.Unavailable, ", "))
	} else {
		printer.Line("Estimated total  USD %.9g", *estimate.TotalUSD)
	}
	printer.Line("%d requests, %d input tokens and %d output tokens per request", estimate.Usage.Requests, estimate.Usage.Input, estimate.Usage.Output)
	for _, entry := range estimate.Components {
		printer.Line("  %s (%d tokens per request)  %s", entry.Name, entry.TokensPerRequest, usdText(entry.USD))
	}
	for _, note := range estimate.Assumptions {
		printer.Line("%s", note)
	}
	if p.Status != "" {
		printer.Line("Model status  %s", p.Status)
	}
	if p.Archived {
		printer.Line("Archived rate from the built-in snapshot")
	}
	printer.Line("Source  %s", p.Source)
	if p.Official != "" && p.Official != p.Source {
		printer.Line("Provider pricing  %s", p.Official)
	}
	return printer.Err()
}

func rateText(value *float64) string {
	if value == nil {
		return "unknown"
	}
	return strconv.FormatFloat(*value, 'f', -1, 64)
}

func usdText(value *float64) string {
	if value == nil {
		return "unknown"
	}
	return fmt.Sprintf("USD %.9g", *value)
}
