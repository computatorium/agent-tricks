package dash

import (
	"strings"
	"testing"

	"agenttricks/internal/activity"
	"agenttricks/internal/testenv"
	"agenttricks/internal/tui"
	"agenttricks/internal/usage"
)

// press sends one key and reports whether it asked the dashboard to quit.
func (m *model) press(key tui.Key) bool {
	return m.handle(tui.Event{Kind: tui.EventKey, Key: key})
}

// workModel is a model with the sample sessions, runs and usage on screen.
func workModel(t *testing.T, width, height int) *model {
	t.Helper()
	m := testModel(t, width, height, true)
	m.adopt(rowsSnapshot())
	m.work = sampleOverview()
	m.workSeq++
	return m
}

func TestEscGoesBackOneLevelAtEveryDrillLevel(t *testing.T) {
	m := workModel(t, 120, 30)
	m.press(tui.Char('p'))

	if !workModel(t, 120, 30).press(escape) {
		t.Error("Esc on an unfiltered table should quit")
	}
	if m.press(enter); m.mode != modeDetail {
		t.Fatalf("Enter on a table row opened mode %d, want the detail pane", m.mode)
	}
	if m.press(escape) {
		t.Fatal("Esc in the detail pane quit the dashboard")
	}
	if m.mode != modeNone || m.filter.String() != "" {
		t.Errorf("level 2 to 1: mode %d, filter %q", m.mode, m.filter.String())
	}
	m.press(enter)
	m.press(enter)
	if m.mode != modeNone || !strings.Contains(m.filter.String(), "provider:") {
		t.Fatalf("level 3: mode %d, filter %q, want every screen filtered", m.mode, m.filter.String())
	}
	if m.press(escape) {
		t.Fatal("Esc on a filtered screen quit the dashboard")
	}
	if m.filter.String() != "" {
		t.Errorf("Esc left the filter %q, want it removed", m.filter.String())
	}
	if !m.press(escape) {
		t.Error("Esc on the unfiltered table should quit")
	}
}

func TestGlobalKeysWorkInsideTheDetailPane(t *testing.T) {
	open := func() *model {
		m := workModel(t, 120, 30)
		m.press(tui.Char('p'))
		m.press(enter)
		return m
	}
	tests := []struct {
		name  string
		key   tui.Key
		check func(*testing.T, *model)
	}{
		{"Tab goes to the next screen", tui.Key{Code: tui.KeyTab}, func(t *testing.T, m *model) {
			if m.screen != screenAccounts || m.mode != modeNone {
				t.Errorf("screen %s mode %d", m.screen, m.mode)
			}
		}},
		{"a screen letter", tui.Char('m'), func(t *testing.T, m *model) {
			if m.screen != screenModels || m.mode != modeNone {
				t.Errorf("screen %s mode %d", m.screen, m.mode)
			}
		}},
		{"? opens the help", tui.Char('?'), func(t *testing.T, m *model) {
			if m.mode != modeHelp {
				t.Errorf("mode %d, want help", m.mode)
			}
		}},
		{": opens the palette", tui.Char(':'), func(t *testing.T, m *model) {
			if m.mode != modePalette {
				t.Errorf("mode %d, want the palette", m.mode)
			}
		}},
		{"a range key keeps the pane", tui.Char('2'), func(t *testing.T, m *model) {
			if m.mode != modeDetail || m.rng != usage.Range7d {
				t.Errorf("mode %d range %s", m.mode, m.rng)
			}
		}},
		{"scrolling keeps the pane", tui.Key{Code: tui.KeyDown}, func(t *testing.T, m *model) {
			if m.mode != modeDetail {
				t.Errorf("mode %d", m.mode)
			}
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			m := open()
			m.press(test.key)
			test.check(t, m)
		})
	}
}

func TestFooterKeepsTheScreensOwnHintsAt80Columns(t *testing.T) {
	tests := []struct {
		name   string
		keys   []tui.Key
		wanted []string
	}{
		{"overview", nil, []string{"d hide tip"}},
		{"providers", []tui.Key{tui.Char('p')}, []string{"Enter open", "s sort"}},
		{"agents", []tui.Key{tui.Char('g')}, []string{"Enter open"}},
		{"plans", []tui.Key{tui.Char('n')}, []string{"i sources"}},
		{"detail", []tui.Key{tui.Char('p'), enter}, []string{"Enter filter", "Esc back"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			m := workModel(t, 80, 24)
			m.send(test.keys...)
			lines := m.frame()
			footer := lines[len(lines)-1]
			for _, want := range test.wanted {
				if !strings.Contains(footer, want) {
					t.Errorf("the 80-column footer lacks %q: %q", want, footer)
				}
			}
			if tui.TextWidth(footer) > 80 {
				t.Errorf("the footer is %d columns wide", tui.TextWidth(footer))
			}
		})
	}
}

func TestFooterDropsGlobalHintsBeforeTheScreensOwn(t *testing.T) {
	spec := screenSpecOf(screenProviders)
	full := footerHints(spec, false, 200, true)
	for width := 120; width >= 20; width -= 10 {
		got := footerHints(spec, false, width, true)
		if tui.TextWidth(got) > width && strings.Contains(got, "q quit") {
			t.Errorf("width %d: %q is too wide but still keeps global hints", width, got)
		}
		if width <= 40 && !strings.HasPrefix(got, "Enter open") {
			t.Errorf("width %d: %q should lead with the screen's own hints", width, got)
		}
	}
	if !strings.HasSuffix(full, "r refresh") {
		t.Errorf("the roomy footer lacks the global hints: %q", full)
	}
}

func TestDrillMatchesTheRowExactly(t *testing.T) {
	s := rowsSnapshot()
	big := usage.Row{Input: 1000, Cost: 9, Requests: 3, Provider: "openai"}
	small := usage.Row{Input: 10, Cost: 1, Requests: 1, Provider: "openai"}
	s.Stats.Models = map[string]usage.Row{"gpt-5": big, "gpt-5-mini": small}
	m := testModel(t, 120, 30, true)
	m.adopt(s)
	m.press(tui.Char('m'))
	m.press(enter)
	m.press(enter)
	if got := m.filter.String(); got != "model:=gpt-5" {
		t.Fatalf("filter after a drill = %q, want model:=gpt-5", got)
	}
	if m.filter.Match(usage.Event{Model: "gpt-5-mini"}) || !m.filter.Match(usage.Event{Model: "gpt-5"}) {
		t.Error("a drill on gpt-5 must not bring in gpt-5-mini")
	}
}

func TestAgentsScreenRowsOpenADetail(t *testing.T) {
	m := workModel(t, 120, 40)
	m.press(tui.Char('g'))
	if text := strings.Join(m.frame(), "\n"); !strings.Contains(text, "Enter open") {
		t.Fatalf("the agents screen does not offer Enter:\n%s", text)
	}
	m.press(enter) // the waiting codex session comes first
	text := strings.Join(m.frame(), "\n")
	for _, want := range []string{"codex", "waiting", "/work/agent-tricks", "gpt-y", "Sources"} {
		if !strings.Contains(text, want) {
			t.Errorf("the session detail lacks %q:\n%s", want, text)
		}
	}
	m.press(escape)
	if m.mode != modeNone || m.screen != screenAgents {
		t.Fatalf("Esc left mode %d on screen %s", m.mode, m.screen)
	}
	m.send(tui.Key{Code: tui.KeyDown}, tui.Key{Code: tui.KeyDown}) // past the two sessions, onto the first run
	m.press(enter)
	text = strings.Join(m.frame(), "\n")
	for _, want := range []string{"ax run r1", "fix the build", "interrupted", "1 of 4 done", "ax resume r1"} {
		if !strings.Contains(text, want) {
			t.Errorf("the run detail lacks %q:\n%s", want, text)
		}
	}
	m.press(enter)
	if m.mode != modeDetail || !strings.Contains(m.status, "no usage to filter") {
		t.Errorf("Enter on a run: mode %d, status %q", m.mode, m.status)
	}
}

func TestAgentsSessionDrillFiltersToItsLog(t *testing.T) {
	m := workModel(t, 120, 40)
	m.press(tui.Char('g'))
	m.press(tui.Key{Code: tui.KeyDown}) // the working claude session
	m.press(enter)
	m.press(enter)
	if got := m.filter.String(); got != "session:=/logs/p/sess-a.jsonl" {
		t.Errorf("filter = %q, want the session's log", got)
	}

	m = workModel(t, 120, 40)
	m.press(tui.Char('g'))
	m.press(enter) // the codex session has no log
	m.press(enter)
	if m.mode != modeDetail || m.filter.String() != "" || !strings.Contains(m.status, "no usage is logged") {
		t.Errorf("a session with no log: mode %d filter %q status %q", m.mode, m.filter.String(), m.status)
	}
}

func TestAgentsSelectionIsMarkedAndFollowed(t *testing.T) {
	m := workModel(t, 100, 14)
	m.press(tui.Char('g'))
	m.frame()
	marked := func() int {
		count := 0
		for y := range 14 {
			for x := range 100 {
				if m.buf.At(x, y).Style.Attrs&tui.AttrReverse != 0 && y > 2 && y < 13 {
					count++
					break
				}
			}
		}
		return count
	}
	if marked() != 1 {
		t.Errorf("%d rows are marked, want exactly the selected one", marked())
	}
	for range 3 {
		m.press(tui.Key{Code: tui.KeyDown})
	}
	text := strings.Join(m.frame(), "\n")
	if !strings.Contains(text, "fix the build") || marked() != 1 {
		t.Errorf("the selected run should be in view and marked:\n%s", text)
	}
	m.press(tui.Key{Code: tui.KeyEnd})
	m.press(tui.Key{Code: tui.KeyEnd})
	if m.agentSel != 3 {
		t.Errorf("selection = %d after End, want the last row", m.agentSel)
	}
}

func TestAgentsEmptyStatesTellHooksOffFromNoSessions(t *testing.T) {
	tests := []struct {
		name         string
		work         activity.Overview
		wanted, kept []string
	}{
		{"still reading", activity.Overview{}, []string{"reading sessions"}, []string{"ax hook on", "no live sessions", "ax plan TASK"}},
		{"hooks on, none open", activity.Overview{Loaded: true, Hooks: []string{"claude"}}, []string{"no live sessions"}, []string{"ax hook on"}},
		{"hooks off", activity.Overview{Loaded: true}, []string{"ax hook on"}, []string{"no live sessions"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			text := strings.Join(plainOf(workOf(tui.DefaultTheme(), rowsSnapshot(), test.work, 100)), "\n")
			for _, want := range test.wanted {
				if !strings.Contains(text, want) {
					t.Errorf("lacks %q:\n%s", want, text)
				}
			}
			for _, not := range test.kept {
				if strings.Contains(text, not) {
					t.Errorf("shows %q:\n%s", not, text)
				}
			}
		})
	}
}

func TestPlansSourcesWrapAndTheStaleLineShows(t *testing.T) {
	snap := usage.Snapshot{Now: now, FactsStale: true, Plans: []usage.Plan{{Provider: "anthropic", Name: "Max",
		Notes: []string{"a long note about where the limits were read from, which must wrap and not be cut off at the edge of the screen"}}}}
	theme := tui.DefaultTheme()
	lines := plainOf(planLines(theme, snap, 60, true))
	text := strings.Join(lines, "\n")
	for _, want := range []string{"tier prices and allowances are old", "cut off at the edge of the screen", "unverified:"} {
		if !strings.Contains(strings.Join(strings.Fields(text), " "), want) {
			t.Errorf("the plans lines lack %q:\n%s", want, text)
		}
	}
	for _, text := range lines {
		if tui.TextWidth(text) > 60 && strings.Contains(strings.TrimSpace(text), " ") && !strings.Contains(text, "https://") {
			t.Errorf("%q is %d columns, want it wrapped to 60", text, tui.TextWidth(text))
		}
	}
	if shown := strings.Join(plainOf(planLines(theme, usage.Snapshot{Now: now}, 60, false)), "\n"); strings.Contains(shown, "are old") {
		t.Errorf("fresh facts should show no stale line:\n%s", shown)
	}
	for _, text := range plainOf(planLines(theme, snap, 80, false)) {
		if strings.Contains(text, "are old") {
			testenv.CheckProse(t, "plans stale line", text)
		}
	}
}
