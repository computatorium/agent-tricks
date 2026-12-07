package settings

import (
	"context"
	"errors"
	"testing"

	"agenttricks/internal/dash/layout"
)

func TestCompetingLayoutSavesRejectOutdatedBaseline(t *testing.T) {
	project := t.TempDir()
	t.Setenv("AX_CONFIG_HOME", t.TempDir())
	ctx := context.Background()
	values := []string{"activity:wide", "!spend:compact"}
	start := make(chan struct{})
	type outcome struct {
		value string
		err   error
	}
	results := make(chan outcome, len(values))
	for _, value := range values {
		go func() {
			<-start
			results <- outcome{value, WriteLayoutContext(ctx, project, "custom", "codex", "", value)}
		}()
	}
	close(start)
	var winner string
	var conflicts int
	for range values {
		result := <-results
		switch {
		case result.err == nil && winner == "":
			winner = result.value
		case errors.Is(result.err, ErrLayoutChanged):
			conflicts++
		default:
			t.Fatalf("unexpected save result for %q: %v", result.value, result.err)
		}
	}
	if winner == "" || conflicts != 1 {
		t.Fatalf("winner=%q, conflicts=%d", winner, conflicts)
	}
	cfg, err := LoadFor(project, "custom", "", "codex")
	if err != nil {
		t.Fatal(err)
	}
	winnerLayout, err := layout.Parse(winner)
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Option(layout.Setting); got != winnerLayout.String() {
		t.Fatalf("saved layout = %q, want %q", got, winnerLayout)
	}
	if err := WriteLayoutContext(ctx, project, "custom", "codex", winner, ""); err != nil {
		t.Fatalf("reset with equivalent canonical baseline: %v", err)
	}
}

func TestLayoutSavePreservesLayerPrecedenceAndValidates(t *testing.T) {
	project := t.TempDir()
	t.Setenv("AX_CONFIG_HOME", t.TempDir())
	ctx := context.Background()
	const profile = "custom"
	const forced = "activity:wide"
	if err := Write(project, profile, "harness.codex."+layout.Setting, forced, false); err != nil {
		t.Fatal(err)
	}
	if err := WriteLayoutContext(ctx, project, profile, "codex", "", "!spend:compact"); !errors.Is(err, ErrLayoutChanged) {
		t.Fatalf("baseline omitted effective harness override: %v", err)
	}
	if err := WriteLayoutContext(ctx, project, profile, "codex", forced, "!spend:compact"); !errors.Is(err, ErrLayoutOverridden) {
		t.Fatalf("layout shadowed by harness override: %v", err)
	}
	if err := WriteLayoutContext(ctx, project, profile, "codex", forced, "spend:smallish"); err == nil {
		t.Fatal("accepted an invalid widget size")
	}
	if err := WriteLayoutContext(ctx, project, profile, "codex", forced, forced); err != nil {
		t.Fatalf("save matching effective layout should succeed as a no-op: %v", err)
	}
	cfg, err := LoadUser(profile, "", "claude")
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Option(layout.Setting); got != "" {
		t.Fatalf("rejected writes changed the user profile: %q", got)
	}
}
