package ratings

import (
	"cmp"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"math"
	"os"
	"slices"
	"sort"
	"strings"
	"time"

	"agenttricks/internal/failure"
)

//go:embed scores.json
var builtins []byte

type Score struct {
	FirstAnswerSeconds *float64 `json:"first_answer_seconds,omitempty"`
	SpeedSource        string   `json:"speed_source,omitempty"`

	ModelGroup   string   `json:"model_group,omitempty"`
	ModelVersion string   `json:"model_version,omitempty"`
	RunID        string   `json:"run_id,omitempty"`
	RunDate      string   `json:"run_date,omitempty"`
	StdError     *float64 `json:"stderr_points,omitempty"`

	Model      string   `json:"model"`
	Provider   string   `json:"provider"`
	Family     string   `json:"family"`
	Generation string   `json:"generation"`
	Metric     string   `json:"metric"`
	Discipline string   `json:"discipline"`
	Score      float64  `json:"score"`
	Source     string   `json:"source"`
	Date       string   `json:"as_of"`
	Effort     string   `json:"effort,omitempty"`
	Harness    string   `json:"harness,omitempty"`
	CostUSD    *float64 `json:"cost_usd_per_task,omitempty"`
	Minutes    *float64 `json:"minutes_per_task,omitempty"`
	Speed      *float64 `json:"output_tokens_per_second,omitempty"`
}
type Binding struct {
	Selector string `json:"selector"`
	Status   string `json:"published_status,omitempty"`
	Source   string `json:"source,omitempty"`
}

type Rank struct {
	Efforts      []string  `json:"tested_efforts"`
	Bindings     []Binding `json:"published_routes,omitempty"`
	Model        string    `json:"model"`
	ModelVersion string    `json:"model_version,omitempty"`
	Provider     string    `json:"provider"`
	Harness      string    `json:"harness,omitempty"`
	Score        float64   `json:"score"`
	Measures     int       `json:"measures"`

	configuration modelConfiguration
	metrics       map[string]bool
}

type modelConfiguration struct {
	provider, version, label, effort, harness string
}

func (r Score) configuration() modelConfiguration {
	key := modelConfiguration{provider: strings.ToLower(r.Provider), version: r.ModelVersion, effort: r.Effort, harness: r.Harness}
	if key.version == "" {
		key.label = r.Model
	}
	if key.effort == "" {
		_, key.effort = epochConfiguration(r)
	}
	return key
}

func (r Score) configurationLabel() string {
	label := r.Provider + "/" + r.Model
	key := r.configuration()
	if key.version != "" {
		label += " [" + key.version + "]"
	}
	if r.Effort != "" {
		label += " (" + r.Effort + ")"
	}
	if key.harness != "" {
		label += " via " + key.harness
	}
	return label
}

// Read loads quality measurements from path. An empty path means the evidence
// ax currently trusts: a refreshed copy in the cache directory when it is valid,
// else the snapshot built into the binary.
func Read(path string) ([]Score, error) {
	if path == "" {
		if rows, ok := readRefreshed("scores.json", parseScores, builtins, func(s Score) string { return s.Date }, acceptScores); ok {
			return rows, nil
		}
		return parseScores(builtins)
	}
	data, err := readLimited(path)
	if err != nil {
		return nil, failure.File("read scores", path, err).WithHint("--source FILE names a JSON file of scores")
	}
	return parseScores(data)
}

func acceptScores(current, builtIn []Score) ([]Score, string) {
	type identity struct{ provider, model string }
	covered := make(map[identity]bool, len(current))
	for _, row := range current {
		covered[identity{row.Provider, row.Model}] = true
	}
	for _, row := range builtIn {
		if !covered[identity{row.Provider, row.Model}] {
			return nil, "does not cover built-in model " + row.Provider + "/" + row.Model
		}
	}
	return current, ""
}

// EmbeddedScores returns the score snapshot built into the binary, for seeding
// a refresh cache without a source checkout.
func EmbeddedScores() []byte { return slices.Clone(builtins) }

func readLimited(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	const maxDataset = 8 << 20
	data, err := io.ReadAll(io.LimitReader(f, maxDataset+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxDataset {
		return nil, failure.New("cannot read the dataset", "it exceeds 8 MiB").Misuse().WithHint("--source FILE names a smaller file")
	}
	return data, nil
}

func parseScores(data []byte) ([]Score, error) {
	var rows []Score
	if err := json.Unmarshal(data, &rows); err != nil {
		return nil, fmt.Errorf("decode scores: %w", err)
	}
	seen := map[struct {
		modelConfiguration
		metric string
	}]bool{}
	for _, r := range rows {
		_, dateErr := time.Parse(time.DateOnly, r.Date)
		if r.Model == "" || r.Provider == "" || r.Family == "" || r.Metric == "" || r.Discipline == "" || !strings.HasPrefix(r.Source, "https://") || dateErr != nil || r.Score < 0 || r.Score > 100 || negative(r.CostUSD) || negative(r.Minutes) || negative(r.Speed) || negative(r.StdError) || negative(r.FirstAnswerSeconds) {
			return nil, fmt.Errorf("invalid score for %q on %q", r.Model, r.Metric)
		}
		k := struct {
			modelConfiguration
			metric string
		}{r.configuration(), r.Metric}
		if seen[k] {
			return nil, fmt.Errorf("duplicate measurement for %s on %s", r.Model, r.Metric)
		}
		seen[k] = true
	}
	return rows, nil
}

func (r *Score) UnmarshalJSON(data []byte) error {
	type fields Score
	var row struct {
		fields
		Value *float64 `json:"score"`
	}
	if err := json.Unmarshal(data, &row); err != nil {
		return err
	}
	if row.Value == nil {
		return fmt.Errorf("missing score for %q on %q", row.Model, row.Metric)
	}
	*r = Score(row.fields)
	r.Score = *row.Value
	return nil
}

func negative(v *float64) bool { return v != nil && *v < 0 }

// metascoreModes are the ways RankModels combines scores into one; the first
// is the default.
var metascoreModes = []string{"balanced", "floor", "mean"}

func RankModels(rows []Score, metrics []string, discipline, provider, family, generation, mode string) ([]Rank, error) {
	if !slices.Contains(metascoreModes, mode) {
		return nil, failure.UnknownValue("metascore mode", mode, metascoreModes)
	}
	required := map[string]bool{}
	for _, m := range metrics {
		required[m] = true
	}
	byModel := map[modelConfiguration][]Score{}
	for _, r := range rows {
		if discipline != "" && r.Discipline != discipline || provider != "" && !strings.EqualFold(r.Provider, provider) || family != "" && !strings.EqualFold(r.Family, family) || generation != "" && r.Generation != generation {
			continue
		}
		if len(metrics) != 0 && !required[r.Metric] {
			continue
		}
		if len(metrics) == 0 {
			required[r.Metric] = true
		}
		key := r.configuration()
		byModel[key] = append(byModel[key], r)
	}
	var result []Rank
	for key, set := range byModel {
		if rank, ok := rankConfiguration(key, set, len(required), mode); ok {
			result = append(result, rank)
		}
	}
	sortRanks(result)
	return result, nil
}

// rankConfiguration scores one model configuration, or reports false when it
// lacks one of the required tests.
func rankConfiguration(key modelConfiguration, set []Score, required int, mode string) (Rank, bool) {
	if len(set) != required {
		return Rank{}, false
	}
	measured := make(map[string]bool, len(set))
	for _, r := range set {
		measured[r.Metric] = true
	}
	if len(measured) != required {
		return Rank{}, false
	}
	effort := key.effort
	if effort == "" {
		effort = "unknown"
	}
	return Rank{
		Efforts: []string{effort}, Model: set[0].Model, Provider: set[0].Provider,
		ModelVersion: key.version, Harness: key.harness, Score: metascore(set, mode), Measures: len(set), configuration: key, metrics: measured,
	}, true
}

func metascore(set []Score, mode string) float64 {
	sums := map[string]float64{}
	counts := map[string]int{}
	var total float64
	for _, r := range set {
		sums[r.Discipline] += r.Score
		counts[r.Discipline]++
		total += r.Score
	}
	if mode == "mean" {
		return total / float64(len(set))
	}
	low := math.Inf(1)
	var value float64
	keys := slices.Sorted(maps.Keys(sums))
	for _, k := range keys {
		avg := sums[k] / float64(counts[k])
		low = min(low, avg)
		value += avg
	}
	if mode == "floor" {
		return low
	}
	return value / float64(len(keys))
}

func sortRanks(result []Rank) {
	sort.Slice(result, func(i, j int) bool {
		a, b := result[i], result[j]
		return cmp.Or(cmp.Compare(b.Score, a.Score), cmp.Compare(a.Model, b.Model),
			cmp.Compare(a.Provider, b.Provider), cmp.Compare(a.ModelVersion, b.ModelVersion),
			cmp.Compare(a.configuration.effort, b.configuration.effort), cmp.Compare(a.Harness, b.Harness)) < 0
	})
}
