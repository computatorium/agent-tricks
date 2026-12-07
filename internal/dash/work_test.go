package dash

import (
	"strings"
	"testing"

	"agenttricks/internal/activity"
	"agenttricks/internal/tips"
	"agenttricks/internal/tui"
	"agenttricks/internal/usage"
)

func asciiTheme() tui.Theme {
	theme := tui.DefaultTheme()
	theme.Unicode = false
	return theme
}

func TestTipLinesKeepTheCommandVisible(t *testing.T) {
	list := []tips.Tip{
		{ID: tips.LimitSoon, Level: tips.LevelWarn, Text: strings.Repeat("the weekly limit runs out soon ", 3), Do: "ax usage plans", Screen: "plans"},
		{ID: tips.HooksOff, Level: tips.LevelAct, Text: strings.Repeat("hooks are off ", 6), Do: "ax hook on"},
	}
	wants := []string{"n", "ax hook on"}
	for _, width := range []int{80, 40, 30} {
		for _, theme := range []tui.Theme{tui.DefaultTheme(), asciiTheme()} {
			lines := plainOf(tipLines(theme, list, width, 0))
			if len(lines) != len(list) {
				t.Fatalf("%d lines for %d tips", len(lines), len(list))
			}
			for i, text := range lines {
				if !strings.HasSuffix(text, wants[i]) || tui.TextWidth(text) > width {
					t.Errorf("width %d: %q should end with %q within the width", width, text, wants[i])
				}
			}
		}
	}
	if got := tipLines(tui.DefaultTheme(), list, 80, 1); len(got) != 1 {
		t.Errorf("limit 1 gave %d lines", len(got))
	}
}

func TestWorkLinesHaveEverySectionAndTheNextCommands(t *testing.T) {
	theme := tui.DefaultTheme()
	text := strings.Join(plainOf(workOf(theme, rowsSnapshot(), sampleOverview(), 100)), "\n")
	for _, want := range []string{"Now", "Sessions", "ax runs", "Keep-awake", "Research", "1 working", "1 waiting", "ax resume r1", "ax resume r2",
		"fix the build", "ax awake on", "how do caches bill?"} {
		if !strings.Contains(text, want) {
			t.Errorf("the agents screen lacks %q:\n%s", want, text)
		}
	}
	if strings.Index(text, "codex") > strings.Index(text, "claude") {
		t.Errorf("the waiting session should come first:\n%s", text)
	}
}

func TestWorkLinesEmptyStatesNameTheCommand(t *testing.T) {
	text := strings.Join(plainOf(workOf(tui.DefaultTheme(), rowsSnapshot(), activity.Overview{Loaded: true}, 100)), "\n")
	for _, want := range []string{"ax hook on", "ax plan TASK", "ax awake on", "ax research QUESTION"} {
		if !strings.Contains(text, want) {
			t.Errorf("an empty agents screen lacks %q:\n%s", want, text)
		}
	}
}

func TestWorkLinesFitNarrowWidths(t *testing.T) {
	for _, width := range []int{40, 60} {
		for _, text := range plainOf(workOf(tui.DefaultTheme(), rowsSnapshot(), sampleOverview(), width)) {
			if tui.TextWidth(text) > width {
				t.Errorf("width %d: %q is %d columns", width, text, tui.TextWidth(text))
			}
		}
	}
}

func TestWorkSummaryIsOneDenseLine(t *testing.T) {
	theme := tui.DefaultTheme()
	got := plainOf(workSummary(theme, rowsSnapshot(), sampleOverview(), 120, 1))
	want := "1 working · 1 waiting (codex agent-tricks 4m) · 2 runs unfinished"
	if len(got) != 1 || got[0] != want {
		t.Errorf("summary = %q, want %q", got, want)
	}
	if more := workSummary(theme, rowsSnapshot(), sampleOverview(), 120, 3); len(more) != 3 {
		t.Errorf("with room for three lines the runs' commands follow: %d", len(more))
	}
	if none := workSummary(theme, rowsSnapshot(), activity.Overview{}, 120, 3); len(none) != 0 {
		t.Errorf("nothing going on should show nothing: %q", plainOf(none))
	}
}

func TestTheASCIIThemeDrawsOnlyASCIIOnTheAgentsScreen(t *testing.T) {
	theme := asciiTheme()
	var all []line
	all = append(all, workOf(theme, rowsSnapshot(), sampleOverview(), 100)...)
	all = append(all, workSummary(theme, rowsSnapshot(), sampleOverview(), 100, 3)...)
	all = append(all, tipLines(theme, sampleTips(), 100, 0)...)
	for _, d := range everyDrill() {
		all = append(all, detailLines(theme, rowsSnapshot(), sampleOverview(), nil, d, 60)...)
	}
	for _, text := range plainOf(all) {
		for _, r := range text {
			if r > 0x7e {
				t.Fatalf("%U in %q", r, text)
			}
		}
	}
}

// workOf is the agents screen's lines with nothing selected.
func workOf(theme tui.Theme, s usage.Snapshot, w activity.Overview, width int) []line {
	lines, _ := workLines(theme, s, w, width, -1)
	return lines
}
