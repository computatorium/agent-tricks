package dash

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"agenttricks/internal/testenv"
	"agenttricks/internal/tips"
	"agenttricks/internal/tui"
	"agenttricks/internal/usage"
)

func TestAnIdleSecondDoesNotRebuildTheGrid(t *testing.T) {
	m := testModel(t, 100, 30, true)
	m.adopt(usage.Snapshot{Now: now})
	m.send(tui.Char('m'))
	m.frame()
	if m.gridBuilds != 1 {
		t.Fatalf("the first frame built %d grids, want 1", m.gridBuilds)
	}
	for second := 1; second <= 3; second++ {
		m.frameAt(now.Add(time.Duration(second) * time.Second))
	}
	if m.gridBuilds != 1 {
		t.Errorf("three idle seconds built %d grids, want 1", m.gridBuilds)
	}
	m.send(tui.Char('s'))
	m.frame()
	if m.gridBuilds != 2 {
		t.Errorf("a new sort built %d grids in all, want 2", m.gridBuilds)
	}
	m.adopt(usage.Snapshot{Now: now})
	m.frame()
	if m.gridBuilds != 3 {
		t.Errorf("a new snapshot built %d grids in all, want 3", m.gridBuilds)
	}
}

func TestDismissWritesUsageTipsHidden(t *testing.T) {
	var mu sync.Mutex
	written := map[string]string{}
	h := start(t, setup{
		write: func(_ context.Context, key, value string) error {
			mu.Lock()
			defer mu.Unlock()
			written[key] = value
			return nil
		},
		tips: func(tips.Facts, int) []tips.Tip {
			return []tips.Tip{{ID: tips.BudgetUnset, Level: tips.LevelAct, Text: "no budget is set", Do: "ax config set usage.budget.day 20"}, {ID: tips.HooksOff}}
		},
	})
	h.waitFor("claude-x")
	h.press(tui.Char('d'))
	h.waitUntil(func(string) bool {
		mu.Lock()
		defer mu.Unlock()
		return written["usage.tips.hidden"] == "budget-unset"
	}, "usage.tips.hidden written with the first tip")
	h.waitFor("saved usage.tips.hidden = budget-unset")
}

func TestPlansShowNoNotesUntilI(t *testing.T) {
	snap := usage.Snapshot{Now: now, Plans: []usage.Plan{{Provider: "anthropic", Name: "Max", Notes: []string{"limits read from the local credential file"}}}}
	m := testModel(t, 140, 50, true)
	m.adopt(snap)
	m.send(tui.Char('n'))
	plain := strings.Join(m.frame(), "\n")
	for _, provenance := range []string{"limits read from the local credential file", "source:", "unverified", "https://"} {
		if strings.Contains(plain, provenance) {
			t.Errorf("the plans screen shows %q before i:\n%s", provenance, plain)
		}
	}
	m.send(tui.Char('i'))
	shown := strings.Join(m.frame(), "\n")
	for _, want := range []string{"Sources", "limits read from the local credential file", "checked 2026"} {
		if !strings.Contains(shown, want) {
			t.Errorf("the plans screen lacks %q after i:\n%s", want, shown)
		}
	}
	m.send(tui.Char('i'))
	if strings.Contains(strings.Join(m.frame(), "\n"), "Sources") {
		t.Error("a second i hides the sources again")
	}
}

func TestOverviewAsksForTheConfiguredNumberOfTips(t *testing.T) {
	var asked []int
	m := testModel(t, 120, 40, true)
	m.o.tipsFor = func(_ tips.Facts, n int) []tips.Tip {
		asked = append(asked, n)
		return []tips.Tip{{ID: tips.HooksOff}}
	}
	m.adopt(usage.Snapshot{Now: now})
	m.frame()
	m.frameAt(now.Add(time.Second))
	if !slices.Equal(asked, []int{3}) {
		t.Errorf("tips asked for %v, want one evaluation for 3 tips", asked)
	}
	m.cfg.Options = map[string]string{"dash.tips": "0"}
	m.cfgSeq++
	m.frame()
	if len(asked) != 1 {
		t.Errorf("dash.tips=0 still evaluated tips: %v", asked)
	}
}

func TestDashChromeHasNoProseGaps(t *testing.T) {
	for _, unicode := range []bool{true, false} {
		m := testModel(t, 100, 30, unicode)
		where := "unicode"
		if !unicode {
			where = "ascii"
		}
		theme := m.o.Device.Theme()
		testenv.CheckProse(t, where+" header", m.frame()[0])
		for _, spec := range screenList() {
			testenv.CheckProse(t, where+" footer of "+string(spec.id), footerHints(spec, false, 200, unicode))
			testenv.CheckProse(t, where+" tab "+string(spec.id), spec.title, spec.question)
			for _, e := range helpEntries(spec) {
				testenv.CheckProse(t, where+" help of "+string(spec.id), e.heading, e.keys, e.text)
			}
		}
		testenv.CheckProse(t, where+" footer of the detail pane", footerHints(screenSpecOf(screenModels), true, 200, unicode))
		testenv.CheckProse(t, where+" overlay titles",
			overlayTitle(theme, "Help", "Esc closes"), overlayTitle(theme, "Filter", "Enter applies", "Esc cancels"),
			overlayTitle(theme, "Filter by…", "Enter picks", "Esc cancels"), overlayTitle(theme, "Commands", "Enter runs", "Esc closes"),
			overlayTitle(theme, "usage.poll", "Enter saves", "Esc cancels"))
		for _, item := range paletteItems() {
			testenv.CheckProse(t, where+" palette", item.title, item.hint, item.title+" · "+item.hint)
		}
		for _, section := range Reference() {
			for _, row := range section.Rows {
				testenv.CheckProse(t, where+" reference "+section.Title, row.Keys, row.Text)
			}
		}
	}
}

func TestReferenceListsEveryScreenAndBinding(t *testing.T) {
	var all []string
	for _, section := range Reference() {
		for _, row := range section.Rows {
			all = append(all, section.Title+"|"+row.Keys+"|"+row.Text)
		}
	}
	text := strings.Join(all, "\n")
	for _, spec := range screenList() {
		if want := "Screens|" + string(spec.letter) + "|" + spec.title + ": " + spec.question; !strings.Contains(text, want) {
			t.Errorf("the reference lacks the screen %q", want)
		}
	}
	for _, b := range bindings() {
		if want := b.scope.title() + "|" + b.name + "|" + b.text; !strings.Contains(text, want) {
			t.Errorf("the reference lacks the key %q", want)
		}
	}
	for _, row := range filterRows() {
		if want := "|" + row.Keys + "|" + row.Text; !strings.Contains(text, want) {
			t.Errorf("the reference lacks the filter term %q", want)
		}
	}
}

func TestPlansSeparateObservedLimitsFromTierReference(t *testing.T) {
	snap := rowsSnapshot()
	snap.FactsStale = true
	snap.Plans[0].Options = []usage.TierOption{{Name: "Alternative Tier", Price: 20}}
	snap.Plans = append(snap.Plans, usage.Plan{
		Provider: "openai", Name: "OpenAI", Tier: "Unknown tier", State: usage.ReadingOffline,
		Options: []usage.TierOption{{Name: "Unobserved tier", Price: 20}},
	})
	theme := tui.DefaultTheme()
	defaultView := strings.Join(plainOf(planLines(theme, snap, 120, false)), "\n")
	for _, want := range []string{"weekly", "80%", "me@example.com"} {
		if !strings.Contains(defaultView, want) {
			t.Errorf("plans lack %q:\n%s", want, defaultView)
		}
	}
	for _, hidden := range []string{"Alternative Tier", "Unknown tier", "Unobserved tier", "allowances are old"} {
		if strings.Contains(defaultView, hidden) {
			t.Errorf("default plans show %q:\n%s", hidden, defaultView)
		}
	}
	referenceView := strings.Join(plainOf(planLines(theme, snap, 120, true)), "\n")
	if !strings.Contains(referenceView, "Alternative Tier") {
		t.Errorf("explicit reference lacks the comparison:\n%s", referenceView)
	}
}
