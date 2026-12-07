package report

import (
	"encoding/json"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"

	"agenttricks/internal/ui"
	"agenttricks/internal/usage"
)

// decode renders the document through the printer, as the command does.
func decode(t *testing.T, s usage.Snapshot) map[string]any {
	t.Helper()
	out := output(t, ui.Caps{JSON: true, Width: 80}, func(p *ui.Printer) { p.JSON(Document(s)) })
	var doc map[string]any
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out)
	}
	return doc
}

func TestDocumentReportsTotalsModelsAndTools(t *testing.T) {
	doc := decode(t, piSnapshot())
	total := doc["total"].(map[string]any)
	models := doc["models"].(map[string]any)
	tools := doc["tools"].(map[string]any)
	toolNames := make([]string, 0, len(tools))
	for name := range tools {
		toolNames = append(toolNames, name)
	}
	if doc["range"] != "7d" || total["input"] != 1000.0 || total["tokens"] != 1500.0 {
		t.Errorf("range %v input %v tokens %v", doc["range"], total["input"], total["tokens"])
	}
	if models["claude-x"].(map[string]any)["priced"] != "recorded" || models["claude-x"].(map[string]any)["provider"] != "anthropic" {
		t.Errorf("model = %v", models["claude-x"])
	}
	if !reflect.DeepEqual(toolNames, []string{"pi/cli"}) {
		t.Errorf("tools = %v", toolNames)
	}
	if _, has := total["priced"]; has {
		t.Error("total has no priced key")
	}
	if doc["top_provider"] != "anthropic" || doc["sessions"] != 1.0 {
		t.Errorf("top provider %v sessions %v", doc["top_provider"], doc["sessions"])
	}
}

func TestDocumentKeepsEveryReferenceKeyAndAddsTheNewOnes(t *testing.T) {
	doc := decode(t, richSnapshot())
	keys := make([]string, 0, len(doc))
	for key := range doc {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	want := []string{"accounts", "active_sessions", "budgets", "burn_per_hour", "change", "facts_stale", "filter", "forecast", "harnesses", "models",
		"plan_data", "plans", "previous_cost", "prices", "projects", "providers", "range", "session_list", "sessions", "spend",
		"tokens_per_minute", "tools", "top_provider", "total", "unpriced_tokens"}
	if !slices.Equal(keys, want) {
		t.Errorf("keys = %v\nwant   %v", keys, want)
	}
	usageKeys := []string{"cache_read", "cache_write", "cost", "input", "last", "output", "requests", "tokens"}
	row := doc["providers"].(map[string]any)["anthropic"].(map[string]any)
	for _, key := range usageKeys {
		if _, ok := row[key]; !ok {
			t.Errorf("usage object lacks %q", key)
		}
	}
	if doc["change"] != 1.0 || doc["previous_cost"] != 0.5 {
		t.Errorf("change %v previous %v", doc["change"], doc["previous_cost"])
	}
}

func TestDocumentPlansCarryTheReferenceKeys(t *testing.T) {
	doc := decode(t, richSnapshot())
	plan := doc["plans"].([]any)[0].(map[string]any)
	for _, key := range []string{"windows", "credits", "api_credit_per_month", "weeks", "weeks_estimated", "peak_week", "limit_hits",
		"spend", "weekly_value", "weeks_measured", "options", "problem", "notes", "provider", "name", "plan", "price", "seen"} {
		if _, ok := plan[key]; !ok {
			t.Errorf("plan lacks %q", key)
		}
	}
	window := plan["windows"].([]any)[1].(map[string]any)
	for _, key := range []string{"label", "minutes", "used", "resets_at", "pace", "runs_out_at"} {
		if _, ok := window[key]; !ok {
			t.Errorf("window lacks %q", key)
		}
	}
	if window["pace"] != nil || window["runs_out_at"] == nil {
		t.Errorf("an unknown pace is null and a known run-out is set: %v", window)
	}
	weeks := plan["weeks"].([]any)
	if weeks[1] != nil || weeks[0] != 0.3 {
		t.Errorf("unknown weeks are null: %v", weeks)
	}
	ultra := plan["options"].([]any)[2].(map[string]any)
	if ultra["allowance_multiple"] != 2.0 || ultra["basis"] != "measured" || ultra["recommended"] != true || ultra["peak_week"] != 1.2 {
		t.Errorf("option = %v", ultra)
	}
	pro := plan["options"].([]any)[0].(map[string]any)
	if pro["weekly_value"] != nil || pro["peak_week"] != nil || pro["verdict"] != nil || pro["recommended"] != nil {
		t.Errorf("unknown option fields are null: %v", pro)
	}
	if data := doc["plan_data"].(map[string]any); data["as_of"] == "" || data["sources"] == nil {
		t.Errorf("plan data = %v", data)
	}
}

func TestDocumentUnknownNumbersAreNullNotZero(t *testing.T) {
	s := usage.Snapshot{Now: testNow, Stats: usage.Stats{Range: usage.RangeAll}, Plans: []usage.Plan{{Provider: "x", Tier: "t"}}}
	doc := decode(t, s)
	plan := doc["plans"].([]any)[0].(map[string]any)
	if doc["previous_cost"] != nil || doc["change"] != nil || doc["top_provider"] != nil {
		t.Errorf("previous %v change %v top %v", doc["previous_cost"], doc["change"], doc["top_provider"])
	}
	for _, key := range []string{"price", "seen", "peak_week", "weekly_value"} {
		if plan[key] != nil {
			t.Errorf("plan %s = %v, want null", key, plan[key])
		}
	}
	if doc["spend"].(map[string]any)["reported"] != nil || doc["prices"].(map[string]any)["as_of"] != nil {
		t.Error("unreported spend and an unknown price date are null")
	}
	if doc["total"].(map[string]any)["last"] != nil {
		t.Error("no request yet means no last time")
	}
	for _, key := range []string{"models", "providers", "tools", "projects"} {
		if _, ok := doc[key].(map[string]any); !ok {
			t.Errorf("%s must be an object, not null", key)
		}
	}
	for _, key := range []string{"session_list", "accounts", "budgets", "harnesses", "plans"} {
		if _, ok := doc[key].([]any); !ok {
			t.Errorf("%s must be an array, not null", key)
		}
	}
}

func TestDocumentNewSections(t *testing.T) {
	s := richSnapshot()
	s.Filter = usage.Filter{Range: usage.Range30d, Models: []string{"claude*"}, MinCost: 0.5, HasSubagent: true}
	s.Accounts[0].Reading = usage.Reading{State: usage.ReadingLive, Seen: testNow, Costs: []usage.CostReport{{Amount: 3, Currency: "USD"}}}
	s.Stats.Accounts = map[string]usage.Row{"anthropic/max": s.Stats.Providers["anthropic"]}
	s.Stats.Sessions = []usage.SessionRow{{ID: "s1", Harness: "pi", Surface: usage.SurfaceCLI, Row: usage.Row{Cost: 1}}}
	doc := decode(t, s)
	filter := doc["filter"].(map[string]any)
	if filter["range"] != "30d" || filter["min_cost"] != 0.5 || filter["subagent"] != false || filter["max_cost"] != nil ||
		!strings.Contains(filter["text"].(string), "claude") {
		t.Errorf("filter = %v", filter)
	}
	account := doc["accounts"].([]any)[0].(map[string]any)
	if account["key"] != "anthropic/max" || account["state"] != "live" || account["usage"] == nil || len(account["costs"].([]any)) != 1 {
		t.Errorf("account = %v", account)
	}
	if doc["spend"].(map[string]any)["paid"] != 4.75 || doc["spend"].(map[string]any)["subscription_value"] != 0.75 {
		t.Errorf("spend = %v", doc["spend"])
	}
	budget := doc["budgets"].([]any)[0].(map[string]any)
	if budget["period"] != "monthly" || budget["level"] != "warn" || doc["forecast"].(map[string]any)["month_end"] != 12.0 {
		t.Errorf("budget %v forecast %v", budget, doc["forecast"])
	}
	if sessions := doc["session_list"].([]any); len(sessions) != 1 || sessions[0].(map[string]any)["id"] != "s1" || sessions[0].(map[string]any)["cost"] != 1.0 {
		t.Errorf("sessions = %v", sessions)
	}
	if harness := doc["harnesses"].([]any)[1].(map[string]any); harness["opaque"] != true {
		t.Errorf("harness = %v", harness)
	}
}

func TestDocumentNeverCarriesCredentials(t *testing.T) {
	s := richSnapshot()
	s.Accounts[0].Source = "env OPENAI_ADMIN_KEY"
	out := output(t, ui.Caps{JSON: true}, func(p *ui.Printer) { p.JSON(Document(s)) })
	if !strings.Contains(out, "env OPENAI_ADMIN_KEY") || strings.Contains(out, "sk-") {
		t.Error("the document names where a credential lives and never its value")
	}
}
