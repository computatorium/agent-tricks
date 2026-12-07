package report

import (
	"regexp"
	"strings"
	"testing"

	"agenttricks/internal/ui"
	"agenttricks/internal/usage"
)

func TestSubDollarShares(t *testing.T) {
	stats := usage.Stats{Total: usage.Row{Cost: .25}, Models: map[string]usage.Row{"one": {Cost: .25}}}
	table := ModelsTable(stats, 4, false, false)
	if !strings.Contains(table.Rows[0][5].Plain(), "100%") {
		t.Errorf("model row: %v", table.Rows[0])
	}
	stats.Total.Cost = .5
	stats.Providers = map[string]usage.Row{"openai": {Cost: .25}, "anthropic": {Cost: .25}}
	if got := splitParts(stats, false).Plain(); strings.Count(got, "50%") != 2 {
		t.Errorf("provider split: %q", got)
	}
}

func TestColorCardAndTable(t *testing.T) {
	sgr := regexp.MustCompile("\x1b\\[[0-9;]*m")
	for _, draw := range []func(*ui.Printer){func(p *ui.Printer) { Card(p, piSnapshot(), CardOptions{}) }, func(p *ui.Printer) {
		WriteTable(p, Table{Columns: []Column{{Title: "model"}}, Rows: [][]Parts{{{{Tone: ToneStrong, Text: "user\x1b]52;test\a\nextra\tname\u2028row"}}}}})
	}} {
		caps := plainCaps
		caps.Color = true
		got := output(t, caps, draw)
		want := output(t, plainCaps, draw)
		if !sgr.MatchString(got) || sgr.ReplaceAllString(got, "") != want || strings.ContainsAny(want, "\x1b\a\t\u2028") || strings.Contains(want, "\nextra") {
			t.Errorf("styled content differs from plain output: %q", got)
		}
	}
}

func TestCardShowsTheModelAndItsRecordedCost(t *testing.T) {
	out := output(t, plainCaps, func(p *ui.Printer) { Card(p, piSnapshot(), CardOptions{}) })
	mustContain(t, out, "claude-x", "$0.750", "top provider", "Anthropic", "1 session", "prices")
	mustNotContain(t, out, "\x1b[")
}

func TestCardWithoutUsageSuggestsAWiderRange(t *testing.T) {
	snapshot := usage.Snapshot{Now: testNow, Stats: usage.Stats{Range: usage.RangeToday}}
	out := output(t, plainCaps, func(p *ui.Printer) { Card(p, snapshot, CardOptions{}) })
	mustContain(t, out, "no usage in this range", "wider range", "ax usage setup")
	mustNotContain(t, out, "press tab", "models")
}

func TestCardDrawsTheLogoOnlyWhenThereIsRoom(t *testing.T) {
	const blocks = "▘▝▖▗▌▞▛▚▐▜▙▟" // quadrants the spark and bar characters never use
	tests := []struct {
		name  string
		caps  ui.Caps
		width int
		logo  string
		want  bool
	}{
		{"wide terminal", richCaps, 0, "", true},
		{"88 columns", ui.Caps{Terminal: true, Unicode: true, Width: 88}, 0, "", true},
		{"87 columns", ui.Caps{Terminal: true, Unicode: true, Width: 87}, 0, "", false},
		{"explicit width wins", richCaps, 60, "", false},
		{"logo none", richCaps, 0, "none", false},
		{"no unicode", ui.Caps{Terminal: true, Width: 120}, 0, "", false},
		{"piped output is narrow", plainCaps, 0, "", false},
	}
	for _, test := range tests {
		out := output(t, test.caps, func(p *ui.Printer) { Card(p, piSnapshot(), CardOptions{Logo: test.logo, Width: test.width}) })
		if got := strings.ContainsAny(out, blocks); got != test.want {
			t.Errorf("%s: logo drawn = %v, want %v", test.name, got, test.want)
		}
	}
}

func TestCardLogoSitsBesideTheHeadline(t *testing.T) {
	out := output(t, richCaps, func(p *ui.Printer) { Card(p, piSnapshot(), CardOptions{Logo: "pi"}) })
	var withBoth int
	for _, line := range strings.Split(out, "\n") {
		if strings.ContainsAny(line, "▘▝▖▗▌▞▛▚▐▜▙▟") && strings.Contains(line, "spend") {
			withBoth++
		}
	}
	if withBoth == 0 {
		t.Errorf("no line has art and headline together:\n%s", out)
	}
}

func TestCardShowsPlansSpendBudgetsAndNotes(t *testing.T) {
	out := output(t, richCaps, func(p *ui.Printer) { Card(p, richSnapshot(), CardOptions{}) })
	mustContain(t, out,
		"money paid", "$4.75", "4.50 plan fees", // paid: 0.25 metered + 4.50 fees
		"value", "$0.750", "of subscription use at API prices",
		"budget", "monthly $8.00 of $10.00 (80%)", "forecast $12.00",
		"forecast", "by the end of the month",
		"Max · $100/mo · current", "5-hour", "weekly", "runs out in 40m", "usage credits on",
		"weeks", "tier", "Ultra $200/mo",
		"Antigravity", "stores no token counts on disk",
		"≈ priced as base model", "some spend is the cost the tool recorded",
	)
	mustContain(t, out, "▲ 100% vs the week before")
	mustNotContain(t, out, "+ 1 more")
}

func TestCardCutsTheModelListAfterSix(t *testing.T) {
	s := piSnapshot()
	for _, name := range []string{"m1", "m2", "m3", "m4", "m5", "m6"} {
		s.Stats.Models[name] = usage.Row{Input: 10, Cost: 0.01, Requests: 1}
	}
	out := output(t, plainCaps, func(p *ui.Printer) { Card(p, s, CardOptions{}) })
	mustContain(t, out, "claude-x", "+ 2 more")
	if strings.Contains(out, "m6") {
		t.Errorf("the sixth line sums the rest:\n%s", out)
	}
}

func TestCardInASCIIHasNoOtherCharacters(t *testing.T) {
	caps := ui.Caps{Terminal: true, Width: 120}
	for name, snapshot := range map[string]usage.Snapshot{"rich": richSnapshot(), "plain": piSnapshot()} {
		out := output(t, caps, func(p *ui.Printer) { Card(p, snapshot, CardOptions{}) })
		for _, r := range out {
			if r > 126 {
				t.Errorf("%s: non-ASCII %q in:\n%s", name, r, out)
				break
			}
		}
	}
}

func TestCardFitsTheTerminalWidth(t *testing.T) {
	caps := ui.Caps{Terminal: true, Unicode: true, Width: 70}
	out := output(t, caps, func(p *ui.Printer) { Card(p, richSnapshot(), CardOptions{}) })
	for _, line := range strings.Split(out, "\n") {
		if got := len([]rune(line)); got > 70 {
			t.Errorf("line is %d columns wide: %q", got, line)
		}
	}
}

func TestHeroRowsPaidAndValueAreSeparateFigures(t *testing.T) {
	rows := HeroRows(richSnapshot(), true)
	var paid, value string
	for _, row := range rows {
		switch row.Label.Plain() {
		case "paid":
			paid = row.Value.Plain()
		case "value":
			value = row.Value.Plain()
		}
	}
	if !strings.HasPrefix(paid, "$4.75 money paid") || !strings.HasPrefix(value, "$0.750 of subscription use") {
		t.Errorf("paid = %q, value = %q", paid, value)
	}
	s := piSnapshot()
	for _, row := range HeroRows(s, true) {
		if l := row.Label.Plain(); l == "paid" || l == "value" || l == "budget" || l == "forecast" {
			t.Errorf("row %q without data", l)
		}
	}
}

func TestSplitAndTopModel(t *testing.T) {
	s := richSnapshot()
	name, row, ok := TopModel(s.Stats)
	if !ok || name != "claude-x" || row.Cost != 0.75 {
		t.Errorf("top model = %q %v %v", name, row.Cost, ok)
	}
	var split string
	for _, e := range HeroRows(s, true) {
		if e.Label.Plain() == "split" {
			split = e.Value.Plain()
		}
	}
	if !strings.Contains(split, "Anthropic 75%") || !strings.Contains(split, "OpenAI 25%") {
		t.Errorf("split = %q", split)
	}
	if _, _, ok := TopModel(usage.Stats{}); ok {
		t.Error("no models, no top model")
	}
}

func TestFooterNotes(t *testing.T) {
	s := richSnapshot()
	s.Stats.UnpricedTokens = 2_500_000
	s.Prices = usage.PriceStatus{AsOf: "2026-01-01", Stale: true}
	var got []string
	for _, n := range FooterNotes(s, true) {
		got = append(got, n.Plain())
	}
	want := []string{"≈ priced as base model", "some spend is the cost the tool recorded", "— 2.5M tokens have no public price", "prices as of 2026-01-01 (may be out of date)"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("notes = %q", got)
	}
}

func TestBreakdownByEachDimension(t *testing.T) {
	s := richSnapshot()
	s.Stats.Accounts = map[string]usage.Row{"anthropic/max": s.Stats.Providers["anthropic"], "": s.Stats.Providers["openai"]}
	s.Stats.Projects = map[string]usage.Row{"/work/app": s.Stats.Total, "": {Cost: 0.01, Input: 1, Requests: 1}}
	s.Stats.Sessions = []usage.SessionRow{{ID: "/logs/3f2a91c0de45678.jsonl", Harness: "pi", Project: "/work/app", Row: s.Stats.Total}}
	tests := []struct {
		by    By
		wants []string
	}{
		{ByProvider, []string{"Anthropic", "OpenAI", "$0.750", "cache hit"}},
		{ByAccount, []string{"me@example.test", "unknown account"}},
		{ByModel, []string{"claude-x", "gpt-x", "≈$0.250"}},
		{ByHarness, []string{"pi/cli"}},
		{ByProject, []string{"/work/app", "(no project)"}},
		{BySession, []string{"3f2a91c0de45", "pi", "app"}},
	}
	for _, test := range tests {
		out := output(t, richCaps, func(p *ui.Printer) { Breakdown(p, s, test.by) })
		mustContain(t, out, append(test.wants, "Usage by "+string(test.by), "tokens", "per request", "subagents", "last used")...)
	}
}

func TestBreakdownAppliesThresholdsAndOrder(t *testing.T) {
	s := richSnapshot()
	s.Filter.MinCost = 0.5
	rows := BreakdownRows(s, ByModel)
	if len(rows) != 1 || rows[0].Name != "claude-x" {
		t.Errorf("rows = %+v", rows)
	}
	s.Filter.MinCost = 0
	if rows := BreakdownRows(s, ByModel); rows[0].Name != "claude-x" || rows[1].Name != "gpt-x" {
		t.Errorf("highest spend first: %+v", rows)
	}
	empty := output(t, plainCaps, func(p *ui.Printer) { Breakdown(p, usage.Snapshot{Now: testNow}, ByModel) })
	mustContain(t, empty, "no usage in this range")
	if _, err := ParseBy("planet"); err == nil || !strings.Contains(err.Error(), "provider") {
		t.Errorf("ParseBy error should list the values: %v", err)
	}
	if by, err := ParseBy(" Model "); err != nil || by != ByModel {
		t.Errorf("ParseBy = %q, %v", by, err)
	}
}
