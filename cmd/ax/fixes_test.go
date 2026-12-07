package main

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestDisabledFeatureStopsEveryRow(t *testing.T) {
	rows := []struct {
		name string
		args []string
	}{
		{"awake", []string{"on"}}, {"notify", []string{"test"}}, {"reset", nil},
		{"suggest", []string{"--", "task"}}, {"usage", []string{"--offline"}}, {"dash", nil}, {"hook", []string{"on"}},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			call := testCLI(t)
			if _, err := call("disable", row.name, "--user"); err != nil {
				t.Fatal(err)
			}
			_, err := call(append([]string{row.name}, row.args...)...)
			if err == nil || !strings.Contains(said(err), "is disabled") {
				t.Fatalf("ax %s ran although it is disabled: %v", row.name, err)
			}
		})
	}
}

func TestMalformedShapeIsNotAWorkflow(t *testing.T) {
	call := testCLI(t)
	for _, word := range []string{"2y5", " 2y5 ", ".y2"} {
		_, err := call("plan", word, "--", "t")
		if err == nil || !strings.Contains(said(err), "2x5") {
			t.Errorf("plan %q: want an error with a shape example, got %v", word, err)
		}
	}
	_, err := call("plan", "reviw", "--", "t")
	if err == nil || !strings.Contains(said(err), "hint: review is the nearest") {
		t.Errorf("typo of a workflow: %v", err)
	}
	if _, err := call("plan", "_", "bootstrap", "--", "t"); err != nil {
		t.Errorf("a custom workflow word still works: %v", err)
	}
	_, err = call("2y5")
	if err == nil || !strings.Contains(said(err), "2x5") {
		t.Errorf("bare 2y5: %v", err)
	}
}

func TestCommandNameIsTrimmedAndCaseFolded(t *testing.T) {
	call := testCLI(t)
	for _, name := range []string{"PLAN", " plan "} {
		if _, err := call(name, ".x2", "--", "t"); err != nil {
			t.Errorf("%q: %v", name, err)
		}
	}
}

func TestJSONModeSkipsRowsThatCannotTakeIt(t *testing.T) {
	call := testCLI(t)
	if _, err := call("config", "set", "output.mode", "json", "--user"); err != nil {
		t.Fatal(err)
	}
	if out, err := call("prompt", "diff"); err != nil {
		t.Errorf("prompt diff in json mode: %v %s", err, out)
	}
	if _, err := call("harness", "native", "nosuchharness", "--", "x"); err != nil && strings.Contains(said(err), "native host flags") {
		t.Errorf("json mode injected --json into harness native: %v", err)
	}
	if _, err := call("history", "context", "x", "--json"); err == nil || !strings.Contains(said(err), "cannot write JSON for ax history context") {
		t.Errorf("explicit --json on history context: %v", err)
	}
}

func TestModelsSuggestIsSuggest(t *testing.T) {
	call := testCLI(t)
	direct, err := call("suggest", "--role", "builder", "--", "prove the theorem")
	if err != nil {
		t.Fatal(err)
	}
	routed, err := call("models", "suggest", "--role", "builder", "--", "prove the theorem")
	if err != nil {
		t.Fatal(err)
	}
	if direct != routed {
		t.Errorf("models suggest differs from suggest:\n%s\n%s", routed, direct)
	}
}

func TestInstallAutoSkipsSwitchedOffHost(t *testing.T) {
	call := testCLI(t)
	if _, err := call("disable", "install.pi", "--user"); err != nil {
		t.Fatal(err)
	}
	if _, err := call("install", "--dry-run"); err != nil {
		t.Errorf("auto install aborted on a switched-off host: %v", err)
	}
	if _, err := call("install", "pi", "--dry-run"); err == nil {
		t.Error("naming the switched-off host still has to fail")
	}
}

func TestAnnouncementContextOutlivesCancelledRun(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	fresh, stop := freshContext(ctx)
	defer stop()
	if fresh.Err() != nil {
		t.Fatalf("notification context ended with the run: %v", fresh.Err())
	}
	if deadline, ok := fresh.Deadline(); !ok || time.Until(deadline) > announceTimeout {
		t.Fatal("notification context needs a short deadline")
	}
}

// A disabled invasive feature can still be stopped and inspected, and cannot
// be started.
func TestDisabledFeatureStillStopsAndReports(t *testing.T) {
	for _, feature := range []string{"awake", "notify", "hook"} {
		t.Run(feature, func(t *testing.T) {
			call := testCLI(t)
			if _, err := call("disable", feature, "--user"); err != nil {
				t.Fatal(err)
			}
			for _, args := range [][]string{{feature}, {feature, "status"}, {feature, "off"}} {
				if _, err := call(args...); err != nil {
					t.Errorf("%v with %s disabled: %v", args, feature, err)
				}
			}
			if _, err := call(feature, "on"); err == nil || !strings.Contains(said(err), "disabled") {
				t.Errorf("%s on ran although the feature is disabled: %v", feature, err)
			}
		})
	}
}

func TestUnknownSubcommandSuggestsTheNearestName(t *testing.T) {
	call := testCLI(t)
	_, err := call("models", "ladr")
	if err == nil || !strings.Contains(said(err), "hint: ax models ladder") {
		t.Errorf("models ladr: %v", err)
	}
	_, err = call("command", "remov", "x")
	if err == nil || !strings.Contains(said(err), "hint: ax command remove") {
		t.Errorf("command remov: %v", err)
	}
	_, err = call("models", "zzzzzz")
	if err == nil || !strings.Contains(said(err), `unknown subcommand "zzzzzz" of ax models`) || !strings.Contains(said(err), "hint: ax help models") {
		t.Errorf("models zzzzzz: %v", err)
	}
}

func TestModelsRefreshEvidenceRoutesToRefresh(t *testing.T) {
	var got [][]string
	old := refreshEvidence
	refreshEvidence = func(args []string) error { got = append(got, args); return nil }
	t.Cleanup(func() { refreshEvidence = old })
	call := testCLI(t)
	for _, args := range [][]string{
		{"models", "refresh", "--evidence", "prices", "--cache"},
		{"models", "refresh", "--cache", "--evidence=scores"},
		// The installed binary has no checkout: the cache is the default.
		{"models", "refresh", "--evidence", "prices"},
		{"models", "refresh", "--evidence", "scores", "--scores", "copy.json"},
	} {
		if _, err := call(args...); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
	}
	want := []string{"prices --cache", "scores --cache", "prices --cache", "scores --scores copy.json"}
	if len(got) != len(want) || strings.Join(got[0], " ") != want[0] || strings.Join(got[1], " ") != want[1] || strings.Join(got[2], " ") != want[2] || strings.Join(got[3], " ") != want[3] {
		t.Errorf("refresh calls = %v", got)
	}
}

func TestPlanFormatIsTyped(t *testing.T) {
	call := testCLI(t)
	_, err := call("plan", ".x2", "--format", "yaml", "--", "t")
	if err == nil || !strings.Contains(said(err), "plan format") {
		t.Errorf("plan --format yaml: %v", err)
	}
}
