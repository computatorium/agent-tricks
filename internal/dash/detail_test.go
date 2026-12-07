package dash

import (
	"strings"
	"testing"

	"agenttricks/internal/tui"
	"agenttricks/internal/usage"
)

func plainOf(lines []line) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		var text strings.Builder
		for _, span := range l {
			text.WriteString(span.Text)
		}
		out[i] = text.String()
	}
	return out
}

func TestDetailEndsWithSources(t *testing.T) {
	theme := tui.DefaultTheme()
	s := rowsSnapshot()
	for _, d := range everyDrill() {
		if d.dimension == usage.DimProject {
			continue // a project has no sources: it is computed from the sessions above
		}
		lines := plainOf(detailLines(theme, s, sampleOverview(), nil, d, 80))
		last := -1
		for i, text := range lines {
			if text != "" && !strings.HasPrefix(text, " ") {
				last = i
			}
		}
		if last < 0 || lines[last] != "Sources" || last == len(lines)-1 {
			t.Errorf("%s %s: the last section is %q, want Sources with something under it", d.dimension, d.value, lines[max(last, 0)])
		}
	}
}

func TestProviderDetailShowsAccountsModelsAndLimits(t *testing.T) {
	theme := tui.DefaultTheme()
	all := strings.Join(plainOf(detailLines(theme, rowsSnapshot(), sampleOverview(), nil, drill{usage.DimProvider, "anthropic"}, 100)), "\n")
	for _, want := range []string{"Accounts", "me@example.com", "Models", "claude-x", "5-hour", "prepaid balance", "Sources", "ax help usage"} {
		if !strings.Contains(all, want) {
			t.Errorf("the provider detail lacks %q:\n%s", want, all)
		}
	}
	if strings.Contains(all, "funding unverified") || strings.Contains(all, "registry checked") {
		t.Error("the provider detail shows static billing facts")
	}
}

func TestAccountDetailShowsTheCredentialSourceAndFailures(t *testing.T) {
	theme := tui.DefaultTheme()
	all := strings.Join(plainOf(detailLines(theme, rowsSnapshot(), sampleOverview(), nil, drill{usage.DimAccount, "google/key-1"}, 100)), "\n")
	for _, want := range []string{"env GEMINI_API_KEY", "the key was refused; check GEMINI_API_KEY"} {
		if !strings.Contains(all, want) {
			t.Errorf("the account detail lacks %q:\n%s", want, all)
		}
	}
}

func TestDetailOfAMissingRowSaysSo(t *testing.T) {
	got := strings.Join(plainOf(detailLines(tui.DefaultTheme(), rowsSnapshot(), sampleOverview(), nil, drill{usage.DimModel, "nope"}, 80)), "\n")
	if !strings.Contains(got, "no longer in the data") {
		t.Errorf("detail = %q", got)
	}
}

func TestDetailTitles(t *testing.T) {
	s := rowsSnapshot()
	tests := []struct {
		d    drill
		want string
	}{
		{drill{usage.DimProvider, "anthropic"}, "Anthropic"},
		{drill{usage.DimAccount, "anthropic/max-1"}, "me@example.com"},
		{drill{usage.DimModel, "claude-x"}, "claude-x"},
		{drill{usage.DimSession, "/logs/p/sess-a.jsonl"}, "sess-a"},
		{drill{usage.DimProject, "/work/alpha"}, "alpha"},
	}
	for _, tc := range tests {
		if got := detailTitle(s, nil, tc.d); got != tc.want {
			t.Errorf("detailTitle(%v) = %q, want %q", tc.d, got, tc.want)
		}
	}
}
