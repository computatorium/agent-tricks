package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"agenttricks/internal/dash"
	"agenttricks/internal/guide"
	"agenttricks/internal/tips"
	usageapp "agenttricks/internal/usage/app"
)

// A placeholder without a renderer would print as a bare "{{name}}" line.
func TestEveryGuidePlaceholderHasARenderer(t *testing.T) {
	for _, topic := range guide.Topics() {
		text, err := topic.Text()
		if err != nil {
			t.Fatalf("%s: %v", topic.Name, err)
		}
		for line := range strings.SplitSeq(text, "\n") {
			if name := guide.Placeholder(line); name != "" {
				if _, ok := reference[name]; !ok {
					t.Errorf("guide %s uses {{%s}}, which has no renderer", topic.Name, name)
				}
			}
		}
	}
}

func filesUnder(t *testing.T, root string) []string {
	t.Helper()
	var found []string
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err == nil {
			found = append(found, path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(found)
	return found
}

// The usage guide is static: it reads the dashboard and tip tables, not logs,
// accounts or model data, and it leaves no cache behind.
func TestHelpUsageRendersWithoutLoadingUsageData(t *testing.T) {
	call := testCLI(t)
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	// Malformed usage data must not break help, expose the key or create a cache.
	writeTestFile(t, filepath.Join(home, ".claude", "projects", "p", "s.jsonl"), "not json\n")
	t.Setenv("ANTHROPIC_ADMIN_KEY", "must-not-be-read")
	before := filesUnder(t, home)

	out := commandOutput(t, call, "help", "usage")
	for _, want := range []string{"Agents and runs", "ax usage activity", "dash.tips", "usage.tips.hidden", "usage.stale_after"} {
		if !strings.Contains(out, want) {
			t.Errorf("ax help usage lacks %q", want)
		}
	}
	if strings.Contains(out, "{{") || strings.Contains(out, "must-not-be-read") {
		t.Errorf("ax help usage left a placeholder or leaked a key: %q", out)
	}
	for _, entry := range tips.Catalog() {
		if !strings.Contains(out, string(entry.ID)) {
			t.Errorf("ax help usage lacks the tip %s", entry.ID)
		}
	}
	if after := filesUnder(t, home); !slices.Equal(before, after) {
		t.Errorf("ax help usage changed the home directory: %v -> %v", before, after)
	}
}

// The usage guide names every ax usage subcommand, so a new view cannot be
// left out of it, and says what the new behaviour is rather than a fixed age.
func TestHelpUsageNamesEverySubcommandAndTheStaleSetting(t *testing.T) {
	out := commandOutput(t, testCLI(t), "help", "usage")
	for _, view := range usageapp.Views() {
		if view == usageapp.ViewCard {
			continue
		}
		if !strings.Contains(out, string(view)) {
			t.Errorf("ax help usage does not name the subcommand %s", view)
		}
	}
	if !strings.Contains(out, "ax usage tips") {
		t.Error("ax help usage lacks the line for ax usage tips")
	}
	if strings.Contains(out, "90 days") {
		t.Error("ax help usage hard-codes an age that usage.stale_after sets")
	}
	for _, want := range []string{"older than usage.stale_after", "provider rules and plan facts", "0 means they are never stale",
		"sends no notifications", "the recent session logs", "one merged sessions list", "Esc one level back"} {
		if !strings.Contains(strings.Join(strings.Fields(out), " "), want) {
			t.Errorf("ax help usage lacks %q", want)
		}
	}
}

// Keys and their explanations form two columns whatever the longest key is.
func TestHelpDashboardReferenceIsAligned(t *testing.T) {
	out := commandOutput(t, testCLI(t), "help", "usage")
	lines := strings.Split(out, "\n")
	column := -1
	for _, section := range dash.Reference() {
		for _, row := range section.Rows {
			for _, line := range lines {
				rest, ok := strings.CutPrefix(line, row.Keys+" ")
				if !ok || !strings.HasPrefix(strings.TrimLeft(rest, " "), strings.Fields(row.Text)[0]) {
					continue
				}
				at := len(line) - len(strings.TrimLeft(rest, " "))
				if column < 0 {
					column = at
				}
				if at != column {
					t.Errorf("%q starts its text at column %d, others at %d", row.Keys, at, column)
				}
				break
			}
		}
	}
	if column < 0 {
		t.Fatal("no dashboard reference row was found in ax help usage")
	}
}
