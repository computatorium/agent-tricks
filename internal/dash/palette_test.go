package dash

import (
	"strings"
	"testing"

	"agenttricks/internal/tui"
	"agenttricks/internal/usage"
)

func TestEveryPalettePresetParses(t *testing.T) {
	for _, p := range presets() {
		if _, err := usage.ParseFilter(p.query); err != nil {
			t.Errorf("preset %q: %v", p.question, err)
		}
		if !strings.HasSuffix(p.question, "?") {
			t.Errorf("preset %q should read as a question", p.question)
		}
		m := testModel(t, 100, 30, true)
		m.runPreset(p)
		if m.screen != p.screen || m.status != "" {
			t.Errorf("preset %q: screen %s, status %q", p.question, m.screen, m.status)
		}
	}
}

func TestPaletteListsScreensThenQuestionsThenRanges(t *testing.T) {
	items := paletteItems()
	screens, questions := len(screenList()), len(presets())
	for i, spec := range screenList() {
		if items[i].title != spec.title || items[i].hint != spec.question {
			t.Errorf("item %d = %q, want screen %q with its question", i, items[i].title, spec.title)
		}
	}
	if got := items[screens].title; got != "What did subagents cost this week?" {
		t.Errorf("first question = %q", got)
	}
	if got := items[screens+questions].title; got != "Range today" {
		t.Errorf("after the questions: %q", got)
	}
	if got := items[len(items)-1].title; got != "Refresh now" {
		t.Errorf("last item = %q", got)
	}
}

func typeInto(m *model, text string) {
	for _, r := range text {
		m.send(tui.Char(r))
	}
}

func TestPaletteFiltersByTypingAndEnterRunsTheQuestion(t *testing.T) {
	m := testModel(t, 100, 30, true)
	m.send(tui.Char(':'))
	if m.mode != modePalette || len(m.palette.shown) != len(paletteItems()) {
		t.Fatalf("mode %v with %d items", m.mode, len(m.palette.shown))
	}
	typeInto(m, "subagents")
	if len(m.palette.shown) != 1 {
		t.Fatalf("typing subagents leaves %d items", len(m.palette.shown))
	}
	if frame := strings.Join(m.frame(), "\n"); !strings.Contains(frame, "What did subagents cost this week?") {
		t.Errorf("palette does not show the match:\n%s", frame)
	}
	m.send(enter)
	if m.mode != modeNone || m.screen != screenSessions || m.rng != usage.Range7d || m.filter.String() != "subagent:yes" {
		t.Errorf("mode %v, screen %s, range %s, filter %q", m.mode, m.screen, m.rng, m.filter.String())
	}
}

func TestPaletteMovesWithArrowsAndRunsAScreen(t *testing.T) {
	m := testModel(t, 100, 30, true)
	m.send(tui.Char(':'), tui.Key{Code: tui.KeyDown}, enter)
	if m.screen != screenAgents {
		t.Errorf("the second item opened %s", m.screen)
	}
	m.send(tui.Char(':'))
	typeInto(m, "zzz")
	if len(m.palette.shown) != 0 {
		t.Error("nonsense should match nothing")
	}
	m.send(enter)
	if m.mode != modePalette {
		t.Error("Enter with no match should not close the palette")
	}
	m.send(escape)
	if m.mode != modeNone {
		t.Error("Esc closes the palette")
	}
}
