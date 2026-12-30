package refresh

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestEpochKeepsNewestRunForEachExactVersion(t *testing.T) {
	archive := scoreFixtureArchive(t, `alpha,OpenAI,0.43,,2026-11-11T23:00:00Z,previous
alpha,"OpenAI, Another organization",0.56,,2026-11-12T00:00:00Z,a
alpha,OpenAI,0.70345678,0.00123456,2026-11-12T00:00:00Z,z
beta,OpenAI,0.8,,2026-11-13T00:00:00Z,distinct-version
alpha,Google DeepMind,0.5,0.014,,distinct-provider
ignored,Unsupported,99,,,ignored
unscored,Anthropic,,,,unscored
`)
	known := map[string]modelSeries{"GPT-6.2 Astra": {Family: "curated-family", Generation: "custom-generation"}}
	rows, err := epochMeasurements(archive, known, "2026-11-17")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 || rows[0].RunID != "distinct-provider" || rows[1].RunID != "z" || rows[2].RunID != "distinct-version" {
		t.Fatalf("unexpected runs: %+v", rows)
	}
	if rows[0].RunDate != "" || rows[2].StdErrPoints != "" || rows[1].Model != rows[2].Model || rows[1].ModelVersion == rows[2].ModelVersion {
		t.Fatalf("unexpected optional data or model identity: %+v", rows)
	}
	row := rows[1]
	if row.Score != json.Number("70.34568") || row.StdErrPoints != json.Number("0.12346") || row.RunDate != "2026-11-12" ||
		row.Metric != "Epoch GPQA Diamond" || row.Discipline != "science" || row.AsOf != "2026-11-17" || row.modelSeries != known[row.ModelGroup] {
		t.Fatalf("incorrect score or provenance: %+v", row)
	}
}

func TestEpochModelFamiliesAndGenerations(t *testing.T) {
	for _, test := range []struct{ group, family, generation string }{
		{"GPT-4o", "gpt", "4o"},
		{"GPT-6.2 Sol", "sol", "6.2"},
		{"o3-pro", "o", "3"},
		{"Claude 3.7 Sonnet", "sonnet", "3.7"},
		{"Gemini 2.5 Flash-Lite", "gemini-flash-lite", "2.5"},
		{"gemini 2.5 flash-lite", "gemini-flash-lite", "2.5"},
		{"Gemma 3 27B", "gemma", "3"},
		{"Qwen3.5-4B", "qwen", "3.5"},
		{"DeepSeek-V4.1 Flash", "deepseek-flash", "4.1"},
		{"DEEPSEEK-V4.1 FLASH", "deepseek-flash", "4.1"},
		{"DeepSeek-R1", "deepseek-r", "1"},
		{"GLM-5.3", "glm", "5.3"},
		{"Grok 4.7", "grok", "4.7"},
		{"Kimi K3.1 Pro", "kimi", "3.1"},
		{"Mistral Small 4", "small", "4"},
		{"Magistral Small 1.2", "magistral-small", "1.2"},
		{"QWQ-Plus 32B", "QWQ-Plus 32B", "unreported"},
	} {
		if got := epochSeries(test.group, nil); got.Family != test.family || got.Generation != test.generation {
			t.Errorf("epochSeries(%q) = %+v, want %s/%s", test.group, got, test.family, test.generation)
		}
	}
}

func TestScoresPreserveCuratedFieldsAndValidateBeforeReplacing(t *testing.T) {
	dir := t.TempDir()
	dataset := filepath.Join(dir, "custom scores.json")
	archive := filepath.Join(dir, "saved benchmark archive.zip")
	const curated = `{"custom":["unchanged",{"z":1,"a":2}],"model":"Observed","family":"example","generation":"4","provider":"lab","metric":"Hand-checked","discipline":"coding","score":0,"source":"https://example.com","as_of":"2026-11-17","speed_source":"https://example.com/speed"}`
	const stale = `{"source":"https://epoch.ai/benchmarks/use-this-data","custom":"superseded"}`
	original := []byte("[\n  " + curated + ",\n  " + stale + "\n]\n")
	if err := os.WriteFile(dataset, original, 0600); err != nil {
		t.Fatal(err)
	}
	args := []string{"--archive", archive, "--as-of", "2026-11-17", "--scores", dataset}
	if err := os.WriteFile(archive, scoreFixtureArchive(t, "alpha,OpenAI,1.01,,,bad-scale\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := scores(args); err == nil {
		t.Fatal("refresh accepted an invalid score scale")
	}
	if result, err := os.ReadFile(dataset); err != nil || !bytes.Equal(result, original) {
		t.Fatalf("invalid refresh changed the score file: %s, %v", result, err)
	}
	if err := os.WriteFile(archive, scoreFixtureArchive(t, "alpha,OpenAI,0.71,,,good\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := scores(args); err != nil {
		t.Fatal(err)
	}
	result, err := os.ReadFile(dataset)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(result, []byte(curated)) || bytes.Contains(result, []byte(stale)) || !bytes.Contains(result, []byte(`"run_id":"good"`)) {
		t.Fatalf("unexpected refreshed dataset: %s", result)
	}
}

func scoreFixtureArchive(t *testing.T, runs string) []byte {
	t.Helper()
	var buffer bytes.Buffer
	archive := zip.NewWriter(&buffer)
	write := func(name, data string) {
		t.Helper()
		entry, err := archive.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(entry, data); err != nil {
			t.Fatal(err)
		}
	}
	write("model_metadata.csv", "\ufeffmodel_version,display_name,model_group\nalpha,Edition,GPT-6.2 Astra\nbeta,Edition,GPT-6.2 Astra\n")
	const benchmarkHeader = "Model version,Organization,mean_score,stderr,Started at,id\n"
	list, err := epochBenchmarks()
	if err != nil {
		t.Fatal(err)
	}
	for _, benchmark := range list {
		data := benchmarkHeader
		if benchmark.File == "gpqa_diamond" {
			data += runs
		}
		write(benchmark.File+".csv", data)
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func TestEpochPrefersLaterFractionalSecondsInEitherOrder(t *testing.T) {
	earlier := "alpha,OpenAI,0.53,,2026-11-12T00:00:00Z,z-integer\n"
	later := "alpha,OpenAI,0.71,,2026-11-12T00:00:00.500Z,a-fraction\n"
	for _, runs := range []string{earlier + later, later + earlier} {
		rows, err := epochMeasurements(scoreFixtureArchive(t, runs), nil, "2026-11-17")
		if err != nil || len(rows) != 1 || rows[0].RunID != "a-fraction" {
			t.Fatalf("got %v, %v", rows, err)
		}
	}
}

func TestRefreshRetainsCuratedEditMadeDuringArchiveLoad(t *testing.T) {
	path := filepath.Join(t.TempDir(), "scores.json")
	if err := os.WriteFile(path, []byte("[]\n"), 0600); err != nil {
		t.Fatal(err)
	}
	const manualEdit = `{"model":"Observed","family":"example","generation":"4","provider":"lab","metric":"Hand-checked","discipline":"coding","score":76,"source":"https://example.com","as_of":"2026-11-17"}`
	err := refreshScores(path, "2026-11-17", func() ([]byte, error) {
		if err := os.WriteFile(path, []byte("["+manualEdit+"]\n"), 0600); err != nil {
			return nil, err
		}
		return scoreFixtureArchive(t, "alpha,OpenAI,0.71,,,new-run\n"), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	result, err := os.ReadFile(path)
	if err != nil || !bytes.Contains(result, []byte(manualEdit)) || !bytes.Contains(result, []byte(`"run_id":"new-run"`)) {
		t.Fatalf("refresh lost concurrent edit or observations: %s, %v", result, err)
	}
}
