package ratings

import (
	"cmp"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"agenttricks/internal/catalog"
	"agenttricks/internal/failure"
)

// ladderSorts are the orders `ax models ladder --sort` takes.
var ladderSorts = []string{"latest", "generation", "input", "output", "speed"}

type ladderEntry struct {
	Price
	Publisher        string            `json:"publisher,omitempty"`
	CatalogFamily    string            `json:"catalog_family,omitempty"`
	Inventory        string            `json:"inventory"`
	GenerationSource string            `json:"generation_source,omitempty"`
	EffortParameter  string            `json:"effort_parameter,omitempty"`
	Efforts          map[string]string `json:"efforts,omitempty"`
	Benchmarks       []Score           `json:"benchmarks,omitempty"`
	Missing          []string          `json:"missing_fields"`
}

func ladderCommand(args []string, out io.Writer) error {
	fs := newFlagSet("ladder")
	provider := fs.String("provider", "", "published provider")
	route := fs.String("route", "", "billing route")
	family := fs.String("family", "", "catalog or published family")
	model := fs.String("model", "", "exact model ID or published name")
	generation := fs.String("generation", "", "model generation")
	order := fs.String("sort", "latest", strings.Join(ladderSorts, ", "))
	source := fs.String("source", "", "local replacement price dataset")
	jsonOutput := fs.Bool("json", false, "write JSON")
	if err := parseFlags(fs, "ladder", args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			newPrinter(out).Line("%s", "ax models ladder [--provider NAME] [--route NAME] [--family FAMILY] [--model ID] [--generation VERSION] [--sort "+strings.Join(ladderSorts, "|")+"] [--source FILE] [--json]")
			return nil
		}
		return err
	}
	if fs.NArg() > 0 {
		return failure.New("unexpected ladder argument "+strconv.Quote(fs.Arg(0)), "ladder takes options only").Misuse().WithHint("--model ID")
	}
	if !slices.Contains(ladderSorts, *order) {
		return failure.UnknownValue("ladder sort", *order, ladderSorts)
	}
	prices, err := ReadPrices(*source)
	if err != nil {
		return err
	}
	scores, err := Read("")
	if err != nil {
		return err
	}
	rows := buildLadder(prices, catalog.Models(), scores, *source == "")
	rows = slices.DeleteFunc(rows, func(row ladderEntry) bool {
		return *provider != "" && !strings.EqualFold(*provider, row.Provider) ||
			*route != "" && !strings.EqualFold(*route, row.Route) ||
			*family != "" && !row.hasFamily(*family) ||
			*generation != "" && !strings.EqualFold(*generation, row.Generation) ||
			*model != "" && *model != row.ID && *model != row.Route+"/"+row.ID && *model != row.CanonicalModelID && !strings.EqualFold(*model, row.Name)
	})
	if len(rows) == 0 {
		return failure.New("no published model matches", "the ladder filters select none").WithHint("ax models ladder lists every published model")
	}
	sortLadder(rows, *order)
	if *jsonOutput {
		return json.NewEncoder(out).Encode(rows)
	}
	return writeLadder(out, rows, *order)
}

func compatibleReleaseDates(a, b string) bool {
	return a == "" || b == "" || strings.HasPrefix(a, b) || strings.HasPrefix(b, a)
}

func epochConfiguration(score Score) (model, effort string) {
	if score.Source != "https://epoch.ai/benchmarks/use-this-data" {
		return "", ""
	}
	base, suffix, found := strings.Cut(score.ModelVersion, "_")
	if !found {
		return "", ""
	}
	switch suffix {
	case "none", "minimal", "low", "medium", "high", "xhigh", "max", "promax":
		return base, suffix
	}
	if budget, ok := strings.CutSuffix(suffix, "K"); ok {
		if _, err := strconv.ParseUint(budget, 10, 64); err == nil {
			return base, suffix
		}
	}
	return "", ""
}

// versionedModelLabel reads the version out of a model's published name. The
// bare family names ("Sonnet 5.5", "Luna 6") come from the catalog, the one
// list of families; the product names before a version are brands.
var versionedModelLabel = sync.OnceValue(func() *regexp.Regexp {
	var words []string
	for _, family := range catalog.Families() {
		if !strings.ContainsAny(family, "-.0123456789") {
			words = append(words, regexp.QuoteMeta(family))
		}
	}
	family := strings.Join(words, "|")
	return regexp.MustCompile(`(?i)^(?:(?:gpt|gemini|grok|glm|qwen|(?:mistral|claude) [a-z]+|` + family + `)[ -]?|kimi k|deepseek v)([0-9]{1,2}(?:\.[0-9]{1,3})*)(?:[a-z -]|$)`)
})

func modelGeneration(row ladderEntry) (string, string) {
	if row.Generation != "" {
		return row.Generation, "published metadata"
	}
	for _, score := range row.Benchmarks {
		if score.Generation != "" && score.Generation != "unreported" {
			return score.Generation, "benchmark model metadata"
		}
	}
	name := row.Name
	if row.Route == "openrouter" {
		if _, label, found := strings.Cut(name, ": "); found {
			name = label
		}
	}
	if matches := versionedModelLabel().FindStringSubmatch(name); len(matches) > 0 {
		return matches[1], row.Inventory + " model label"
	}
	return "", ""
}

func (row ladderEntry) primaryFamily() string {
	if row.CatalogFamily != "" {
		return row.CatalogFamily
	}
	return row.Family
}

func (row ladderEntry) hasFamily(family string) bool {
	return strings.EqualFold(row.CatalogFamily, family) || strings.EqualFold(row.Family, family) ||
		strings.HasSuffix(strings.ToLower(row.Family), "-"+strings.ToLower(family))
}

func missingLadderFields(row ladderEntry) []string {
	missing := make([]string, 0)
	for _, value := range []struct {
		key     string
		present bool
	}{
		{"family", row.primaryFamily() != ""}, {"generation", row.Generation != ""},
		{"tier", row.Tier != ""}, {"release_date", row.ReleaseDate != ""},
		{"input_usd_per_million", row.Input != nil}, {"output_usd_per_million", row.Output != nil},
		{"cache_read_usd_per_million", row.CacheRead != nil}, {"cache_write_usd_per_million", row.CacheWrite != nil},
		{"context_window", row.ContextWindow > 0}, {"max_output_tokens", row.MaxOutputTokens > 0},
		{"input_modalities", len(row.InputModalities) > 0}, {"output_modalities", len(row.OutputModalities) > 0},
		{"tool_call", row.ToolCall != nil}, {"structured_output", row.StructuredOutput != nil},
		{"reasoning", row.Reasoning != nil}, {"open_weights", row.OpenWeights != nil},
		{"output_tokens_per_second", row.OutputTokensPerSecond != nil},
		{"time_to_first_token_seconds", row.TimeToFirstTokenSeconds != nil},
		{"benchmarks", len(row.Benchmarks) > 0},
	} {
		if !value.present {
			missing = append(missing, value.key)
		}
	}
	return missing
}

func sortLadder(rows []ladderEntry, order string) {
	slices.SortStableFunc(rows, func(a, b ladderEntry) int {
		var priority int
		switch order {
		case "generation":
			priority = cmp.Or(cmp.Compare(a.Publisher, b.Publisher), cmp.Compare(a.primaryFamily(), b.primaryFamily()),
				compareGeneration(b.Generation, a.Generation))
		case "input":
			priority = compareOptionalNumber(a.Input, b.Input, false)
		case "output":
			priority = compareOptionalNumber(a.Output, b.Output, false)
		case "speed":
			priority = compareOptionalNumber(ladderSortSpeed(a), ladderSortSpeed(b), true)
		}
		return cmp.Or(priority, cmp.Compare(b.ReleaseDate, a.ReleaseDate), cmp.Compare(b.ListedDate, a.ListedDate),
			cmp.Compare(a.Route, b.Route), cmp.Compare(a.ID, b.ID), cmp.Compare(a.Provider, b.Provider))
	})
}

func ladderSortSpeed(row ladderEntry) *float64 {
	if row.OutputTokensPerSecond != nil {
		return row.OutputTokensPerSecond
	}
	var fastest *float64
	for _, score := range row.Benchmarks {
		if score.Speed != nil && (fastest == nil || *score.Speed > *fastest) {
			fastest = score.Speed
		}
	}
	return fastest
}

func compareGeneration(a, b string) int {
	if a == "" || b == "" {
		return cmp.Compare(a, b)
	}
	aParts, bParts := strings.Split(a, "."), strings.Split(b, ".")
	for i := range max(len(aParts), len(bParts)) {
		var av, bv uint64
		var aErr, bErr error
		if i < len(aParts) {
			av, aErr = strconv.ParseUint(aParts[i], 10, 64)
		}
		if i < len(bParts) {
			bv, bErr = strconv.ParseUint(bParts[i], 10, 64)
		}
		if aErr != nil || bErr != nil {
			switch {
			case aErr == nil:
				return 1
			case bErr == nil:
				return -1
			default:
				return 0
			}
		}
		if n := cmp.Compare(av, bv); n != 0 {
			return n
		}
	}
	return 0
}

func compareOptionalNumber(a, b *float64, descending bool) int {
	switch {
	case a == nil && b == nil:
		return 0
	case a == nil:
		return 1
	case b == nil:
		return -1
	case descending:
		return cmp.Compare(*b, *a)
	default:
		return cmp.Compare(*a, *b)
	}
}
