package dash

import (
	"slices"
	"strings"
	"testing"

	"agenttricks/internal/settings"
	"agenttricks/internal/tui"
	"agenttricks/internal/tui/logo"
)

func TestSettingsRegistryAgreesWithTheDashboard(t *testing.T) {
	spec, ok := settings.Lookup("dash.screen")
	if !ok || !slices.Equal(spec.Values, namesOf(screenIDs())) {
		t.Errorf("dash.screen values %v differ from the screens %v", spec.Values, screenIDs())
	}
	logoSpec, _ := settings.Lookup("dash.logo")
	if !slices.Equal(logoSpec.Values, logo.Choices()) {
		t.Errorf("dash.logo values %v differ from the logos %v", logoSpec.Values, logo.Choices())
	}
}

func TestOpensOnTheConfiguredScreen(t *testing.T) {
	h := start(t, setup{options: map[string]string{"dash.screen": "models"}})
	h.waitFor("per request")
}

func TestKeyTableHasNoConflicts(t *testing.T) {
	for _, spec := range screenList() {
		seen := map[tui.Key]string{}
		for _, b := range bindings() {
			if !b.appliesTo(spec) {
				continue
			}
			for _, k := range b.keys {
				if other, dup := seen[k]; dup {
					t.Errorf("screen %s: key %+v is bound to %q and %q", spec.id, k, other, b.text)
				}
				seen[k] = b.text
			}
		}
	}
	seen := map[tui.Key]string{}
	for _, b := range bindings() {
		if b.scope != scopeDetail {
			continue
		}
		for _, k := range b.keys {
			if other, dup := seen[k]; dup {
				t.Errorf("detail pane: key %+v is bound to %q and %q", k, other, b.text)
			}
			seen[k] = b.text
		}
	}
}

func TestEveryBindingHasANameAndText(t *testing.T) {
	for _, b := range bindings() {
		if b.name == "" || b.text == "" || len(b.keys) == 0 {
			t.Errorf("incomplete binding %+v", b)
		}
	}
}

func TestSplitTermsKeepsQuotes(t *testing.T) {
	got := splitTerms(`7d project:"my project" cost>1`)
	if !slices.Equal(got, []string{"7d", `project:"my project"`, "cost>1"}) {
		t.Errorf("terms = %q", got)
	}
}

func TestHelpIsTheQuestionThenThisScreenThenEverywhereThenTerms(t *testing.T) {
	for _, spec := range screenList() {
		entries := helpEntries(spec)
		if entries[0].heading != spec.question {
			t.Errorf("%s: help starts with %q, want the screen's question", spec.id, entries[0].heading)
		}
		text := ""
		for _, e := range entries {
			text += e.heading + "|" + e.keys + "|" + e.text + "\n"
		}
		for _, b := range bindings() {
			applies := b.appliesTo(spec) || (b.scope == scopeDetail && spec.kind == kindTable)
			if applies != strings.Contains(text, "|"+b.name+"|"+b.text+"\n") {
				t.Errorf("%s: help lists %q = %v, but the binding applies = %v", spec.id, b.name, !applies, applies)
			}
		}
		everywhere := slices.IndexFunc(entries, func(e helpEntry) bool { return e.heading == "Keys everywhere" })
		terms := slices.IndexFunc(entries, func(e helpEntry) bool { return strings.HasPrefix(e.heading, "Filter terms") })
		if everywhere < 1 || terms < everywhere {
			t.Errorf("%s: sections out of order: keys everywhere at %d, filter terms at %d", spec.id, everywhere, terms)
		}
	}
}

func TestHelpOverlayShowsTheScreensQuestionAndKeys(t *testing.T) {
	h := start(t, setup{width: 120, height: 80})
	h.press(tui.Char('m'), tui.Char('?'))
	h.waitFor("Which models cost the most?")
	h.waitFor("Keys everywhere")
	for _, want := range []string{"Keys in the detail pane", "filter every screen to this row", "provider:anthropic,openai", "cost>1"} {
		h.waitFor(want)
	}
	h.press(tui.Char('?'))
	h.waitUntil(func(s string) bool { return !strings.Contains(s, "Keys everywhere") }, "help closed")
}

func TestAgentsScreenIsReachableByLetterAndTab(t *testing.T) {
	m := testModel(t, 100, 30, true)
	m.send(tui.Char('g'))
	if m.screen != screenAgents {
		t.Errorf("g opened %s", m.screen)
	}
	m.send(tui.Char('o'), tui.Key{Code: tui.KeyTab})
	if m.screen != screenAgents {
		t.Errorf("Tab from the overview opened %s", m.screen)
	}
	m.send(tui.Key{Code: tui.KeyShiftTab})
	if m.screen != screenOverview {
		t.Errorf("Shift-Tab from the agents opened %s", m.screen)
	}
	m.send(tui.Char('g'), tui.Key{Code: tui.KeyDown}, tui.Key{Code: tui.KeyEnd})
	if m.scroll[screenAgents] == 0 {
		t.Error("the agents screen should scroll with the movement keys")
	}
}

func TestEveryTabIsOnScreenAt24Columns(t *testing.T) {
	m := testModel(t, 24, 8, true)
	for _, spec := range screenList() {
		m.send(tui.Char(spec.letter))
		tabs := m.frame()[1]
		if tui.TextWidth(tabs) > 24 {
			t.Errorf("%s: tab strip %q is wider than the terminal", spec.id, tabs)
		}
	}
}

func TestDismissWithNoTipSaysSo(t *testing.T) {
	m := testModel(t, 100, 30, true)
	m.send(tui.Char('d'))
	if m.status != "no tip to hide" {
		t.Errorf("status = %q", m.status)
	}
}
