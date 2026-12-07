package refresh

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"agenttricks/internal/ratings"
)

const (
	epochArchive = "https://epoch.ai/data/benchmark_data.zip"
	epochSource  = "https://epoch.ai/benchmarks/use-this-data"
)

var epochBenchmarks = []epochBenchmark{
	{"gpqa_diamond", "GPQA Diamond", "science"},
	{"math_level_5", "MATH Level 5", "math"},
	{"otis_mock_aime_2024_2025", "OTIS Mock AIME 2024–2025", "math"},
	{"frontiermath_tiers_1_3_v2", "FrontierMath Tiers 1–3 v2", "math"},
	{"frontiermath_tier_4_v2", "FrontierMath Tier 4 v2", "math"},
	{"simpleqa_verified", "SimpleQA Verified", "knowledge"},
	{"swe_bench_verified", "SWE-bench Verified", "coding"},
	{"mirrorcode", "MirrorCode", "coding"},
	{"mystery_game_puzzles", "Mystery Game Puzzles", "reasoning"},
	{"chess_puzzles", "Chess Puzzles", "reasoning"},
	{"furniture_assembly", "Furniture Assembly", "spatial"},
}

var epochProviders = map[string]string{
	"Alibaba": "alibaba", "Anthropic": "anthropic", "DeepSeek": "deepseek",
	"Google": "google", "Google DeepMind": "google", "Mistral AI": "mistral",
	"Moonshot": "moonshot", "OpenAI": "openai", "xAI": "xai", "Z.ai (Zhipu AI)": "zai",
}

type modelSeries struct {
	Family     string `json:"family"`
	Generation string `json:"generation"`
}

type epochScore struct {
	Model        string `json:"model"`
	ModelGroup   string `json:"model_group"`
	ModelVersion string `json:"model_version"`
	Provider     string `json:"provider"`
	modelSeries
	Metric       string      `json:"metric"`
	Discipline   string      `json:"discipline"`
	Score        json.Number `json:"score"`
	Source       string      `json:"source"`
	AsOf         string      `json:"as_of"`
	RunID        string      `json:"run_id"`
	RunDate      string      `json:"run_date,omitempty"`
	StdErrPoints json.Number `json:"stderr_points,omitempty"`
}

func scores(args []string) error {
	flags := flag.NewFlagSet("scores", flag.ContinueOnError)
	archive := flags.String("archive", "", "saved Epoch benchmark_data.zip")
	date := flags.String("as-of", today(), "snapshot date (YYYY-MM-DD)")
	path := flags.String("scores", "internal/ratings/scores.json", "score dataset to update")
	cache := flags.Bool("cache", false, "write to the ax cache directory, which ax prefers over its built-in data, instead of --scores")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("unexpected scores argument %q", flags.Arg(0))
	}
	if err := validateDate(*date); err != nil {
		return err
	}
	if *cache {
		var err error
		if *path, err = seedCacheFile("scores.json", ratings.EmbeddedScores()); err != nil {
			return err
		}
	}
	return refreshScores(*path, *date, func() ([]byte, error) {
		return load(*archive, epochArchive)
	})
}

func refreshScores(path, date string, loadArchive func() ([]byte, error)) error {
	archive, err := loadArchive()
	if err != nil {
		return err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	curated, known, err := curatedScores(data)
	if err != nil {
		return fmt.Errorf("read %s: %w", path, err)
	}
	observations, err := epochMeasurements(archive, known, date)
	if err != nil {
		return err
	}
	rows := make([]any, 0, len(curated)+len(observations))
	for _, row := range curated {
		rows = append(rows, row)
	}
	for _, row := range observations {
		rows = append(rows, row)
	}
	if err := writeRows(path, rows, ratings.Read, func() error {
		current, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if !bytes.Equal(data, current) {
			return fmt.Errorf("%s changed during refresh; retry with the current score dataset", path)
		}
		return nil
	}); err != nil {
		return err
	}
	fmt.Printf("%d score rows (%d Epoch AI measurements)\n", len(rows), len(observations))
	return nil
}

func curatedScores(data []byte) ([]json.RawMessage, map[string]modelSeries, error) {
	var rows []json.RawMessage
	if err := json.Unmarshal(data, &rows); err != nil {
		return nil, nil, err
	}
	if rows == nil {
		return nil, nil, fmt.Errorf("score dataset must be an array")
	}
	curated := make([]json.RawMessage, 0, len(rows))
	known := make(map[string]modelSeries)
	for i, row := range rows {
		var fields struct {
			Model  string `json:"model"`
			Source string `json:"source"`
			modelSeries
		}
		if err := json.Unmarshal(row, &fields); err != nil {
			return nil, nil, fmt.Errorf("score row %d: %w", i+1, err)
		}
		if fields.Source == epochSource {
			continue
		}
		if fields.Source == "" || fields.Model == "" || fields.Family == "" || fields.Generation == "" {
			return nil, nil, fmt.Errorf("curated score row %d requires model, source, family and generation", i+1)
		}
		curated = append(curated, row)
		known[fields.Model] = fields.modelSeries
	}
	return curated, known, nil
}
