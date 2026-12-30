package refresh

import (
	"archive/zip"
	"bufio"
	"bytes"
	"cmp"
	_ "embed"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"agenttricks/internal/bundle"
	"agenttricks/internal/catalog"
	"agenttricks/internal/provider"
)

const epochVersion = `(\d+(?:\.\d+)*o?)`

type epochSeriesPattern struct {
	version   *regexp.Regexp
	family    string
	qualifier *regexp.Regexp
}

// untrackedVariants are product tiers evidence names that the catalog does not
// track as families; the catalog supplies every other variant name.
var untrackedVariants = map[string][]string{"google": {"pro"}, "mistral": {"medium"}}

// variantPattern matches any variant of a provider's families as a whole word.
func variantPattern(provider string) *regexp.Regexp {
	names := append(catalog.Variants(provider), untrackedVariants[provider]...)
	slices.SortStableFunc(names, func(a, b string) int { return len(b) - len(a) })
	for i, name := range names {
		names[i] = regexp.QuoteMeta(name)
	}
	return regexp.MustCompile(`(?i)\b(` + strings.Join(names, "|") + `)\b`)
}

// epochSeriesPatterns reads a published model name as a series. The variant
// names come from the catalog's family list; it compiles on first use.
var epochSeriesPatterns = sync.OnceValue(func() []epochSeriesPattern {
	return []epochSeriesPattern{
		{regexp.MustCompile(`(?i)^GPT-` + epochVersion), "gpt", variantPattern("openai")},
		{regexp.MustCompile(`(?i)^o` + epochVersion + `(?:$|-)`), "o", nil},
		{regexp.MustCompile(`(?i)^Claude (?:[a-z]+ )?` + epochVersion), "claude", variantPattern("anthropic")},
		{regexp.MustCompile(`(?i)^Gemini ` + epochVersion), "gemini", variantPattern("google")},
		{regexp.MustCompile(`(?i)^Gemma ` + epochVersion), "gemma", nil},
		{regexp.MustCompile(`(?i)^Qwen\s*` + epochVersion), "qwen", nil},
		{regexp.MustCompile(`(?i)^DeepSeek[- ]V` + epochVersion), "deepseek", variantPattern("deepseek")},
		{regexp.MustCompile(`(?i)^DeepSeek-R` + epochVersion), "deepseek-r", nil},
		{regexp.MustCompile(`(?i)^GLM-` + epochVersion), "glm", nil},
		{regexp.MustCompile(`(?i)^Grok[ -]` + epochVersion), "grok", nil},
		{regexp.MustCompile(`(?i)^Kimi K` + epochVersion), "kimi", nil},
		{regexp.MustCompile(`(?i)^Mistral (?:Small|Medium|Large) ` + epochVersion), "mistral", variantPattern("mistral")},
		{regexp.MustCompile(`(?i)^Magistral Small ` + epochVersion), "magistral-small", nil},
	}
})

func epochSeries(group string, known map[string]modelSeries) modelSeries {
	if series, ok := known[group]; ok {
		return series
	}
	for _, pattern := range epochSeriesPatterns() {
		version := pattern.version.FindStringSubmatch(group)
		if version == nil {
			continue
		}
		family := pattern.family
		if pattern.qualifier != nil {
			if tag := pattern.qualifier.FindStringSubmatch(group); tag != nil {
				family = strings.ToLower(tag[1])
				if (pattern.family == "gemini" || pattern.family == "deepseek") &&
					(family == "flash" || family == "flash-lite" || family == "pro") {
					family = pattern.family + "-" + family
				}
			}
		}
		return modelSeries{Family: family, Generation: version[1]}
	}
	return modelSeries{Family: group, Generation: "unreported"}
}

type (
	epochBenchmark struct {
		File       string `json:"file"`
		Metric     string `json:"metric"`
		Discipline string `json:"discipline"`
	}
	epochModel    struct{ group, name string }
	epochIdentity struct{ provider, version, metric string }
	epochNewest   struct {
		when time.Time
		row  epochScore
	}
)

//go:embed benchmarks.json
var benchmarks []byte

func epochBenchmarks() ([]epochBenchmark, error) {
	var list []epochBenchmark
	if err := bundle.Decode("benchmarks.json", benchmarks, &list); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, b := range list {
		if b.File == "" || strings.Contains(b.File, "/") || b.Metric == "" || b.Discipline == "" || seen[b.File] {
			return nil, fmt.Errorf("invalid or duplicate benchmark %q", b.File)
		}
		seen[b.File] = true
	}
	if len(list) == 0 {
		return nil, fmt.Errorf("no benchmarks configured")
	}
	return list, nil
}

func epochMeasurements(data []byte, known map[string]modelSeries, date string) ([]epochScore, error) {
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("open Epoch archive: %w", err)
	}
	metadata, err := epochCSV(archive, "model_metadata.csv", "model_version", "model_group", "display_name")
	if err != nil {
		return nil, err
	}
	byVersion := make(map[string]epochModel, len(metadata))
	for _, row := range metadata {
		byVersion[row[0]] = epochModel{group: row[1], name: row[2]}
	}
	newest := make(map[epochIdentity]epochNewest)
	list, err := epochBenchmarks()
	if err != nil {
		return nil, err
	}
	if err := provider.Check(); err != nil {
		return nil, err
	}
	for _, benchmark := range list {
		metric := "Epoch " + benchmark.Metric
		records, err := epochCSV(archive, benchmark.File+".csv", "Model version", "Organization", "mean_score", "stderr", "Started at", "id")
		if err != nil {
			return nil, err
		}
		for _, record := range records {
			row, started, ok, err := epochRow(record, benchmark, metric, byVersion, known, date)
			if err != nil {
				return nil, err
			}
			if !ok {
				continue
			}
			key := epochIdentity{row.Provider, row.ModelVersion, metric}
			previous, exists := newest[key]
			if !exists || started.After(previous.when) || started.Equal(previous.when) && row.RunID > previous.row.RunID {
				newest[key] = epochNewest{when: started, row: row}
			}
		}
	}
	if len(newest) == 0 {
		return nil, fmt.Errorf("no eligible measurements")
	}
	rows := make([]epochScore, 0, len(newest))
	for _, observation := range newest {
		rows = append(rows, observation.row)
	}
	slices.SortFunc(rows, func(a, b epochScore) int {
		return cmp.Or(cmp.Compare(a.Provider, b.Provider), cmp.Compare(a.ModelVersion, b.ModelVersion), cmp.Compare(a.Metric, b.Metric))
	})
	return rows, nil
}

// epochRow reads one record of an Epoch benchmark file. ok is false for a
// row of an organization ax does not track or without a score.
func epochRow(record []string, benchmark epochBenchmark, metric string, byVersion map[string]epochModel, known map[string]modelSeries, date string) (row epochScore, started time.Time, ok bool, err error) {
	version, organization, rawScore, rawStdErr, when, run := record[0], record[1], record[2], record[3], record[4], record[5]
	org, _, _ := strings.Cut(organization, ",")
	provider := provider.EpochProvider(org)
	if provider == "" || rawScore == "" {
		return row, started, false, nil
	}
	if version == "" || run == "" {
		return row, started, false, fmt.Errorf("%s has an eligible row with no model version or run ID", metric)
	}
	score, err := strconv.ParseFloat(strings.TrimSpace(rawScore), 64)
	score *= 100
	if err != nil || !(0 <= score && score <= 100) {
		return row, started, false, fmt.Errorf("unexpected %s scale at %s (%q)", metric, run, rawScore)
	}
	metadata := byVersion[version]
	group, model := metadata.group, metadata.name
	if group == "" {
		group = version
	}
	if model == "" {
		model = version
	}
	row = epochScore{Model: model, ModelGroup: group, ModelVersion: version, Provider: provider,
		modelSeries: epochSeries(group, known), Metric: metric, Discipline: benchmark.Discipline,
		Score: epochPoints(score), Source: epochSource, AsOf: date, RunID: run}
	if when != "" {
		if started, err = epochRunTime(when); err != nil {
			return row, started, false, fmt.Errorf("%s run %s: %w", metric, run, err)
		}
		row.RunDate = started.Format(time.DateOnly)
	}
	if rawStdErr != "" {
		stderr, err := strconv.ParseFloat(strings.TrimSpace(rawStdErr), 64)
		stderr *= 100
		if err != nil || stderr < 0 || math.IsNaN(stderr) || math.IsInf(stderr, 0) {
			return row, started, false, fmt.Errorf("unexpected %s standard error at %s (%q)", metric, run, rawStdErr)
		}
		row.StdErrPoints = epochPoints(stderr)
	}
	return row, started, true, nil
}

func epochRunTime(value string) (time.Time, error) {
	normalized := strings.Replace(strings.TrimSpace(value), " ", "T", 1)
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05", time.DateOnly} {
		if parsed, err := time.Parse(layout, normalized); err == nil {
			return parsed, nil
		}
	}
	return time.Time{}, fmt.Errorf("invalid start time %q", value)
}

func epochCSV(archive *zip.Reader, name string, columns ...string) ([][]string, error) {
	f, err := archive.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	limited := &io.LimitedReader{R: f, N: maxSourceBytes + 1}
	buffer := bufio.NewReader(limited)
	if bom, _ := buffer.Peek(3); bytes.Equal(bom, []byte{0xef, 0xbb, 0xbf}) {
		buffer.Discard(3)
	}
	reader := csv.NewReader(buffer)
	header, err := reader.Read()
	if err == io.EOF {
		return nil, fmt.Errorf("%s has no header", name)
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", name, err)
	}
	indices := make([]int, len(columns))
	for i, column := range columns {
		indices[i] = slices.Index(header, column)
		if indices[i] < 0 {
			return nil, fmt.Errorf("%s has no %q column", name, column)
		}
	}
	reader.ReuseRecord = true
	var rows [][]string
	for {
		record, err := reader.Read()
		if limited.N == 0 {
			return nil, fmt.Errorf("%s exceeds %d bytes", name, maxSourceBytes)
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", name, err)
		}
		row := make([]string, len(indices))
		for i, index := range indices {
			row[i] = record[index]
		}
		rows = append(rows, row)
	}
	return rows, nil
}

func epochPoints(value float64) json.Number {
	text := strings.TrimRight(strconv.FormatFloat(value, 'f', 5, 64), "0")
	if strings.HasSuffix(text, ".") {
		return json.Number(text + "0")
	}
	rounded, _ := strconv.ParseFloat(text, 64)
	if magnitude := math.Abs(rounded); magnitude > 0 && magnitude < 0.0001 {
		return json.Number(strconv.FormatFloat(rounded, 'e', -1, 64))
	}
	return json.Number(text)
}
