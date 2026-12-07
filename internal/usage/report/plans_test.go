package report

import (
	"strings"
	"testing"

	"agenttricks/internal/testenv"
	"agenttricks/internal/ui"
	"agenttricks/internal/usage"
)

func TestPlansReport(t *testing.T) {
	s := richSnapshot()
	s.Stats.Harnesses[usage.HarnessKey{Harness: "claude", Surface: usage.SurfaceCLI}] = usage.Row{Cost: 5}
	s.Stats.Harnesses[usage.HarnessKey{Harness: "codex", Surface: usage.SurfaceCLI}] = usage.Row{Cost: 2}
	s.Harnesses = append(s.Harnesses, usage.HarnessStatus{ID: "codex", Name: "Codex"})
	out := output(t, richCaps, func(p *ui.Printer) { Plans(p, s) })
	mustContain(t, out,
		"Max · $100/mo · current", "usage credits on",
		"share of the weekly limit used, last 3 weeks, this week last",
		"limits hit", "5-hour ×2", "in the last 30 days",
		"value", "$300.00", "3.0× the plan's price",
		"a full week of the allowance ≈ $150.00 at API prices, measured over 3 weeks of your usage",
		"API credit", "$100/month included",
		"tier", "per month", "allowance", "▸ Max", "would help: 2 limit hits in 30d",
		"no plan seen", "Codex $2.00", "at API prices in the last 7 days",
	)
	mustNotContain(t, out, "Claude Code $5", "\x1b[", "note:", "published on", "refreshed every")
}

func TestPlansReportWithoutPlans(t *testing.T) {
	out := output(t, plainCaps, func(p *ui.Printer) { Plans(p, piSnapshot()) })
	mustContain(t, out, "No subscription limits found.", "no plan seen", "pi $0.750")
}

func TestPlansReportHitsAreOrdered(t *testing.T) {
	plan := usage.Plan{Hits: map[string]int{"limit": 1, usage.LabelWeekly: 2, usage.LabelFiveHour: 3}}
	if got := hitText(plan, true); got != "5-hour ×3 · weekly ×2 · limit ×1" {
		t.Errorf("hits = %q", got)
	}
	if got := hitText(usage.Plan{Hits: map[string]int{"weekly": 0}}, true); got != "" {
		t.Errorf("zero hits = %q", got)
	}
}

func TestPlansReportFlagsAnOldCatalog(t *testing.T) {
	s := richSnapshot()
	s.FactsStale = true
	out := output(t, plainCaps, func(p *ui.Printer) { Plans(p, s) })
	if strings.Count(out, "are old") != 1 || !strings.Contains(out, "see ax help usage") {
		t.Errorf("stale facts not flagged once:\n%s", out)
	}
	s.FactsStale = false
	if out := output(t, plainCaps, func(p *ui.Printer) { Plans(p, s) }); strings.Contains(out, "are old") {
		t.Errorf("fresh facts flagged:\n%s", out)
	}
}

func TestPlanProblemIsOneWarnRowAndKeptInJSON(t *testing.T) {
	s := richSnapshot()
	s.Plans[0].Problem = "limits unavailable: http 429"
	s.FactsStale = true
	rows := PlanRows(s.Plans[0], PlanOptions{Now: testNow, BarWidth: 10, Unicode: true})
	if len(rows) < 2 || rows[1].Value.Plain() != "limits unavailable: http 429" || rows[1].Value[0].Tone != ToneWarn {
		t.Errorf("rows = %+v", rows)
	}
	doc := decode(t, s)
	plan := doc["plans"].([]any)[0].(map[string]any)
	if plan["problem"] != "limits unavailable: http 429" || doc["facts_stale"] != true || len(plan["notes"].([]any)) == 0 {
		t.Errorf("problem %v facts_stale %v notes %v", plan["problem"], doc["facts_stale"], plan["notes"])
	}
}

// A caption continues its figure with one space or a dot, never two spaces,
// which read as a typo in prose.
func TestPlanAndHeadlineTextHasNoDoubleSpaces(t *testing.T) {
	s := richSnapshot()
	for _, unicode := range []bool{true, false} {
		entries := HeroRows(s, unicode)
		for _, plan := range s.Plans {
			entries = append(entries, planReportRows(plan, s, 100, unicode)...)
			entries = append(entries, PlanRows(plan, PlanOptions{Now: testNow, BarWidth: 10, Detail: DetailFull, Unicode: unicode})...)
			entries = append(entries, Entry{Value: Advice(plan, unicode)})
		}
		for _, entry := range entries {
			testenv.CheckProse(t, "plans", entry.Value.Plain())
		}
	}
}
