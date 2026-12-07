package measure

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"agenttricks/internal/catalog"
	"agenttricks/internal/record"
)

func TestInventoryFixtureLoadsOffline(t *testing.T) {
	dir := t.TempDir()
	source, err := seedFixture(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	inventory, err := catalog.Load(dir, source)
	if err != nil {
		t.Fatal(err)
	}
	if len(inventory.Models) != fixtureModels {
		t.Fatalf("cached %d models, want %d", len(inventory.Models), fixtureModels)
	}
	selected, err := catalog.Resolve("builder", catalog.Options{
		Provider: "openai", Model: fixtureFamily + "@latest", Models: inventory.Models,
	})
	if err != nil || selected.ID != fixtureID(fixtureModels) {
		t.Fatalf("selected %q, %v", selected.ID, err)
	}
}

func TestPercentilesUseWarmNearestRanks(t *testing.T) {
	warm := make([]sample, 20)
	for i := range warm {
		warm[i].Elapsed = time.Duration(len(warm)-i) * time.Millisecond
	}
	p50, p95 := percentiles(warm)
	if p50 != 10*time.Millisecond || p95 != 19*time.Millisecond || warm[0].Elapsed != 20*time.Millisecond {
		t.Fatalf("p50 %s, p95 %s, original first %s", p50, p95, warm[0].Elapsed)
	}
}

func TestEvalRequiresMatchedTaskAndShowsEvidenceGaps(t *testing.T) {
	input := 120
	repairs := 0
	a := record.Run{
		ID: "a", Base: "same", Task: "Implement parser", Status: "completed",
		Plan: []byte(`{"profile":"daily"}`), Duration: time.Second, Calls: 4,
		ReviewTime: 500 * time.Millisecond, InputTokens: &input, RepairSessions: &repairs,
		Checks: []string{"go test ./..."},
	}
	b := record.Run{
		ID: "b", Base: "different", Task: a.Task, Status: "completed",
		Plan: []byte(`{"profile":"budget"}`), Duration: 1500 * time.Millisecond, Calls: 3,
		Checks: []string{"go test ./..."},
	}
	var out bytes.Buffer
	if err := Eval(a, b, &out); err == nil {
		t.Fatal("comparison accepted differing base revisions")
	}
	savedBase := a.Base
	a.Base, b.Base = "", ""
	if err := Eval(a, b, &out); err == nil {
		t.Fatal("comparison accepted unknown base revisions")
	}
	a.Base, b.Base = savedBase, savedBase
	b.Task = "Change default colors"
	if err := Eval(a, b, &out); err == nil {
		t.Fatal("comparison accepted differing tasks")
	}
	b.Task = a.Task
	if err := Eval(a, b, &out); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"daily", "budget", "+500ms", "-1", "Input tokens", "Completed repair sessions", "unavailable", "go test ./..."} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("report lacks %q\n%s", want, out.String())
		}
	}
}

func TestBenchRejectsAbsurdSampleCount(t *testing.T) {
	err := Command([]string{"--samples", "1000000000000"}, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "at most") {
		t.Fatalf("error = %v, want a bound instead of a panic", err)
	}
}

func TestPeakRSSReportsUnsupportedPlatform(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	rss, err := peakRSS(cmd.ProcessState)
	if err != nil && !errors.Is(err, errors.ErrUnsupported) {
		t.Fatal(err)
	}
	if err == nil && rss <= 0 {
		t.Fatalf("peak RSS = %d with no error", rss)
	}
}
