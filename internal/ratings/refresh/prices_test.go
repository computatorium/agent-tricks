package refresh

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const priceTextFixture = `{"name":"Example","family":"test","limit":{"context":1200,"output":100},"modalities":{"input":["text"],"output":["text"]},"tool_call":false,"cost":{"input":0,"output":2,"cache_read":null,"cache_write":0.03,"extra":{"tier":"standard"}}}`
const priceImageFixture = `{"name":"Image","modalities":{"output":["image"]},"cost":{"input":"not a text rate"}}`
const priceRouterFixture = `{"data":[{"id":"test/My.Name:v2","name":"Routed","created":1760000000,"context_length":1600,"top_provider":{"max_completion_tokens":100},"architecture":{"input_modalities":["text"],"output_modalities":["text"]},"supported_parameters":["tools","reasoning"],"pricing":{"prompt":"0.00000003125","completion":"0","input_cache_read":"-1","image":"0.2"}},{"id":"test/image","name":"Image","architecture":{"output_modalities":["image"]}}]}`

func priceModelsFixture(t *testing.T, additions map[string]map[string]json.RawMessage) []byte {
	t.Helper()
	models := make(map[string]map[string]map[string]json.RawMessage)
	for _, source := range directPrices {
		models[source.sourceID] = map[string]map[string]json.RawMessage{"models": {
			"text": json.RawMessage(priceTextFixture), "image": json.RawMessage(priceImageFixture),
		}}
	}
	for route, extra := range additions {
		if models[route] == nil {
			models[route] = map[string]map[string]json.RawMessage{"models": {}}
		}
		for id, data := range extra {
			models[route]["models"][id] = data
		}
	}
	data, err := json.Marshal(models)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestCollectPricesPreservesSourcesAndTextRates(t *testing.T) {
	models := priceModelsFixture(t, map[string]map[string]json.RawMessage{
		"alibaba":    {"qwen4-max": json.RawMessage(priceTextFixture)},
		"google":     {"gemini-4-carbon": json.RawMessage(priceTextFixture)},
		"openrouter": {"test/My.Name:v2": json.RawMessage(`{"family":"example","release_date":"2026-11-02","canonical_model_id":"Example/v2","open_weights":false}`)},
	})
	got, err := collectPrices(models, []byte(priceRouterFixture), supplementDate)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 14 {
		t.Fatalf("catalog has %d records", len(got))
	}
	found := make(map[priceKey]priceRow)
	for i, row := range got {
		key := priceKey{row["provider"].(string), row["id"].(string)}
		if i > 0 {
			previous := got[i-1]
			before := previous["provider"].(string) + ":" + previous["id"].(string)
			if before >= key.provider+":"+key.id {
				t.Fatalf("rows %d and %d are out of order", i-1, i)
			}
		}
		found[key] = row
	}
	direct := found[priceKey{"moonshot", "text"}]
	if string(direct["input_usd_per_million"].(json.RawMessage)) != "0" ||
		direct["cache_read_usd_per_million"] != nil || string(direct["tool_call"].(json.RawMessage)) != "false" ||
		direct["terms"].(map[string]any)["extra"] == nil {
		t.Fatalf("direct record = %+v", direct)
	}
	routed := found[priceKey{"openrouter", "test/My.Name:v2"}]
	if routed["input_usd_per_million"] != .03125 || routed["output_usd_per_million"] != 0.0 ||
		routed["cache_read_usd_per_million"] != nil || routed["metadata_source"] != modelsPriceURL ||
		routed["release_date"] != "2026-11-02" || routed["listed_date"] != "2025-10-09" ||
		routed["structured_output"] != false || routed["tool_call"] != true ||
		string(routed["open_weights"].(json.RawMessage)) != "false" {
		t.Fatalf("routed record = %+v", routed)
	}
	if found[priceKey{"alibaba", "qwen4-max"}]["source"] != modelsPriceURL ||
		found[priceKey{"anthropic", "claude-mythos-5-2"}]["cache_write_usd_per_million"] != 10.0 ||
		found[priceKey{"google", "gemini-4-carbon"}]["terms"].(map[string]any)["google_cloud_global"] == nil {
		t.Fatalf("supplement override policy wasn't preserved: %+v", found)
	}
}

func TestDatedPriceSupplementsRemainInForceAfterRefresh(t *testing.T) {
	models := priceModelsFixture(t, map[string]map[string]json.RawMessage{
		"google": {"gemini-4-carbon": json.RawMessage(priceTextFixture)},
	})
	rows, err := collectPrices(models, []byte(priceRouterFixture), "2026-11-18")
	if err != nil {
		t.Fatal(err)
	}
	var cachedRate, promotion bool
	for _, row := range rows {
		switch row["id"] {
		case "claude-mythos-5-2":
			cachedRate = row["cache_write_usd_per_million"] == 10.0 && row["as_of"] == supplementDate
		case "gemini-4-carbon":
			promotion = row["terms"].(map[string]any)["google_cloud_global"] != nil
		}
	}
	if !cachedRate || !promotion {
		t.Fatalf("cache-write fallback %v, active promotion %v", cachedRate, promotion)
	}
}

func TestPriceRefreshRejectsInvalidInputBeforeReplacement(t *testing.T) {
	dir := t.TempDir()
	models, router, output := filepath.Join(dir, "models.json"), filepath.Join(dir, "router.json"), filepath.Join(dir, "prices.json")
	for path, data := range map[string][]byte{
		models: priceModelsFixture(t, nil),
		router: []byte(strings.Replace(priceRouterFixture, `"0.00000003125"`, `"-2"`, 1)),
		output: []byte("previous snapshot"),
	} {
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	err := prices([]string{"--models-file", models, "--router-file", router, "--output", output, "--as-of", supplementDate})
	if err == nil || !strings.Contains(err.Error(), "invalid prompt rate") {
		t.Fatalf("refresh error = %v", err)
	}
	data, err := os.ReadFile(output)
	if err != nil || string(data) != "previous snapshot" {
		t.Fatalf("previous snapshot = %q, %v", data, err)
	}
}

func TestPriceRefreshKeepsSnapshotWhenProviderLosesTextModels(t *testing.T) {
	dir := t.TempDir()
	models, router, output := filepath.Join(dir, "models.json"), filepath.Join(dir, "router.json"), filepath.Join(dir, "prices.json")
	if err := os.WriteFile(router, []byte(priceRouterFixture), 0600); err != nil {
		t.Fatal(err)
	}
	args := []string{"--models-file", models, "--router-file", router, "--output", output, "--as-of", supplementDate}
	if err := os.WriteFile(models, priceModelsFixture(t, nil), 0600); err != nil {
		t.Fatal(err)
	}
	if err := prices(args); err != nil {
		t.Fatal(err)
	}
	previous, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	partial := priceModelsFixture(t, map[string]map[string]json.RawMessage{
		"openai": {"text": json.RawMessage(priceImageFixture)},
	})
	if err := os.WriteFile(models, partial, 0600); err != nil {
		t.Fatal(err)
	}
	if err := prices(args); err == nil || !strings.Contains(err.Error(), "no text models in upstream provider: openai") {
		t.Fatalf("refresh error = %v", err)
	}
	if after, err := os.ReadFile(output); err != nil || string(after) != string(previous) {
		t.Fatalf("incomplete snapshot replaced the previous one: %v", err)
	}
}

// The Anthropic cache-write rates fill a gap: they apply on any refresh date
// when upstream has none, and never replace a rate upstream does publish.
func TestCacheWriteRatesFillGapsOnlyOnAnyDate(t *testing.T) {
	noRate := strings.Replace(priceTextFixture, `"cache_write":0.03`, `"cache_write":null`, 1)
	models := priceModelsFixture(t, map[string]map[string]json.RawMessage{
		"anthropic": {"claude-opus-5-5": json.RawMessage(noRate), "claude-sonnet-5-5": json.RawMessage(priceTextFixture)},
	})
	for _, date := range []string{"2026-11-18", "2027-03-02"} {
		rows, err := collectPrices(models, []byte(priceRouterFixture), date)
		if err != nil {
			t.Fatal(err)
		}
		rates := map[any]any{}
		for _, row := range rows {
			if row["provider"] == "anthropic" {
				rates[row["id"]] = row["cache_write_usd_per_million"]
			}
		}
		if rates["claude-opus-5-5"] != 5.0 {
			t.Errorf("%s: opus cache-write rate = %v, want the supplement 5", date, rates["claude-opus-5-5"])
		}
		if raw, ok := rates["claude-sonnet-5-5"].(json.RawMessage); !ok || string(raw) != "0.03" {
			t.Errorf("%s: sonnet cache-write rate = %v, want upstream 0.03", date, rates["claude-sonnet-5-5"])
		}
	}
}
