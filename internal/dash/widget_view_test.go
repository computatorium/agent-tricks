package dash

import (
	"bytes"
	"context"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"agenttricks/internal/activity"
	"agenttricks/internal/dash/layout"
	"agenttricks/internal/login"
	"agenttricks/internal/settings"
	"agenttricks/internal/tui"
	"agenttricks/internal/ui"
	"agenttricks/internal/usage"
	"agenttricks/internal/usage/app"
)

func TestOverviewWidgetPreferencesAndScroll(t *testing.T) {
	m := testModel(t, 80, 24, false)
	m.cfg.Options = map[string]string{LayoutSetting: "models:wide,!spend:compact,usage:wide,inventory:wide,providers:wide"}
	m.adopt(rowsSnapshot())
	top := strings.Join(m.frame(), "\n")
	if !strings.Contains(top, "Top models") || !strings.Contains(top, "claude-x") || !strings.Contains(top, "Up/Down scroll") {
		t.Fatalf("wide first widget or scroll affordance missing:\n%s", top)
	}
	if strings.Contains(top, "Estimated paid") {
		t.Fatal("hidden Spend widget is visible")
	}
	m.send(tui.Key{Code: tui.KeyEnd})
	end := strings.Join(m.frame(), "\n")
	if !strings.Contains(end, "Subscription limits") || m.scroll[screenOverview] == 0 {
		t.Fatalf("end did not reach the rest of the layout:\n%s", end)
	}
	m.send(tui.Key{Code: tui.KeyHome})
	if m.frame()[2] != " Top models" {
		t.Errorf("home did not return to the first widget:\n%s", strings.Join(m.frame(), "\n"))
	}
}

func TestWidgetSizesHaveDistinctWidthsAt80Columns(t *testing.T) {
	var widgets []Widget
	for _, size := range WidgetSizes() {
		widgets = append(widgets, Widget{Placement: WidgetPlacement{Size: size}})
	}
	tiles, _ := widgetGrid(widgets, 80)
	if tiles[0].box.W >= tiles[1].box.W || tiles[1].box.W >= tiles[2].box.W || tiles[2].box.W != 80 {
		t.Errorf("compact, standard and wide widgets should expand at 80 columns: %v", tiles)
	}
}

func TestWidgetEditorSavesAndRestoresAdaptiveLayout(t *testing.T) {
	m := testModel(t, 80, 24, false)
	m.adopt(rowsSnapshot())
	cfg := settings.Default()
	cfg.Options = make(map[string]string)
	m.o.WriteLayout = func(_ context.Context, expected, value string) error {
		if expected != cfg.Option(LayoutSetting) {
			return settings.ErrLayoutChanged
		}
		cfg.Options[LayoutSetting] = value
		return nil
	}
	m.o.Reload = func() (settings.Config, error) { return cfg, nil }
	m.send(tui.Char('w'))
	initial := m.layoutEdit.layout[0]
	m.send(tui.Key{Code: tui.KeyRight}, tui.Char(' '), tui.Char('+'), enter)
	m.wg.Wait()
	m.applyPosted()
	if m.mode != modeNone {
		t.Fatalf("editor stayed open after save: %d", m.mode)
	}
	layout, err := ParseLayout(cfg.Option(LayoutSetting))
	if err != nil {
		t.Fatal(err)
	}
	if item := layout[1]; item.ID != initial.ID || item.Hidden == initial.Hidden || item.Size == initial.Size {
		t.Fatalf("first widget wasn't moved, resized and toggled: %v -> %v", initial, item)
	}
	m.send(tui.Char('w'), tui.Char('R'))
	m.wg.Wait()
	m.applyPosted()
	if cfg.Option(LayoutSetting) != "" {
		t.Errorf("R preserved the override: %q", cfg.Option(LayoutSetting))
	}
}

func TestOverviewAppliesExternalLayoutWithoutChangingCurrentScreen(t *testing.T) {
	m := testModel(t, 80, 24, false)
	m.send(tui.Char('m'))
	cfg := settings.Default()
	cfg.Options = map[string]string{LayoutSetting: "providers:wide,!models:standard"}
	m.o.Reload = func() (settings.Config, error) { return cfg, nil }
	m.pollLayout(time.Now())
	m.wg.Wait()
	m.applyPosted()
	if m.screen != screenModels || m.cfg.Option(LayoutSetting) != cfg.Option(LayoutSetting) {
		t.Errorf("external layout changed screen or wasn't adopted: %s %s", m.screen, m.cfg.Option(LayoutSetting))
	}
}

func TestPlainOverviewShowsWidgetsInSavedOrder(t *testing.T) {
	var stdout bytes.Buffer
	p := ui.New(&stdout, ui.Caps{})
	snapshot := rowsSnapshot()
	layout, err := ParseLayout("providers:wide,!spend:compact,models:compact")
	if err != nil {
		t.Fatal(err)
	}
	m := testModel(t, 90, 25, false)
	printOverview(p, snapshot, Widgets(snapshot, m.work, layout), nil)
	lines := strings.Split(stdout.String(), "\n")
	providers, models := slices.Index(lines, "Top providers"), slices.Index(lines, "Top models")
	if providers < 0 || models <= providers || slices.Contains(lines, "Spend") {
		t.Errorf("wrong order or visibility in plain overview:\n%s", stdout.String())
	}
}

func TestWidgetEditorKeepsDraftOnConcurrentWrite(t *testing.T) {
	m := testModel(t, 80, 24, false)
	m.adopt(rowsSnapshot())
	m.o.WriteLayout = func(_ context.Context, expected, _ string) error {
		if expected != "" {
			t.Errorf("expected baseline = %q, want adaptive layout", expected)
		}
		return settings.ErrLayoutChanged
	}
	m.send(tui.Char('w'), tui.Char(' '))
	draft := m.layoutEdit.layout.String()
	m.send(enter)
	m.wg.Wait()
	m.applyPosted()
	if m.mode != modeLayout || m.layoutEdit.layout.String() != draft || m.status != layoutChangedHint {
		t.Fatalf("conflicting layout save lost its draft or showed the wrong status: %s", m.status)
	}
}

type plainActivityFunc func(context.Context) (activity.Overview, error)

func (f plainActivityFunc) Read(ctx context.Context) (activity.Overview, error) { return f(ctx) }

func TestPlainExplicitSpendOnlySkipsActivityAndManagedAccounts(t *testing.T) {
	entries := DefaultLayout()
	for i := range entries {
		entries[i].Hidden = entries[i].ID != layout.Spend
	}
	cfg := settings.Default()
	cfg.Options = map[string]string{LayoutSetting: entries.String(), "dash.tips": "0"}
	var stdout bytes.Buffer
	printer := ui.New(&stdout, ui.Caps{})
	req := app.Request{Settings: cfg, Out: printer, Progress: printer}
	reader := plainActivityFunc(func(context.Context) (activity.Overview, error) {
		t.Fatal("spend-only dashboard read activity")
		return activity.Overview{}, nil
	})
	readLogins := func() ([]login.HarnessStatus, error) {
		t.Fatal("spend-only dashboard read managed accounts")
		return nil, nil
	}
	if err := showPlainOverview(context.Background(), req, reader, readLogins, rowsSnapshot()); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout.String(), "\nSpend\n") {
		t.Errorf("spend heading missing:\n%s", stdout.String())
	}
}

func TestCompactOverviewMetricsReachableAt80Columns(t *testing.T) {
	m := testModel(t, 80, 8, false)
	s := rowsSnapshot()
	s.Stats.SessionCount = 3
	s.Stats.Total.Input = 80
	s.Stats.Total.CacheRead = 20
	m.adopt(s)
	var visible strings.Builder
	for range 200 {
		visible.WriteString(strings.Join(m.frame(), "\n") + "\n")
		last := m.scroll[screenOverview]
		m.send(tui.Key{Code: tui.KeyDown})
		m.frame()
		if m.scroll[screenOverview] == last {
			break
		}
	}
	text := visible.String()
	for _, pattern := range []string{`Sessions\s+3`, `Cache hit\s+20%`, `API-price value\s+\$4(?:\.00)?`} {
		if !regexp.MustCompile(pattern).MatchString(text) {
			t.Fatalf("missing %s in overview:\n%s", pattern, text)
		}
	}
}

func TestHeaderUsesExceededBudgetLabelAndTone(t *testing.T) {
	m := testModel(t, 100, 15, false)
	s := rowsSnapshot()
	s.Budgets = []usage.BudgetStatus{
		{Period: usage.BudgetDaily, Level: usage.BudgetExceeded, Spent: 12, Limit: 10},
		{Period: usage.BudgetMonthly, Level: usage.BudgetWarn, Spent: 85, Limit: 100},
	}
	m.adopt(s)
	header := m.frame()[0]
	at := strings.Index(header, "daily budget 120%")
	if at < 0 || strings.Contains(header, "monthly") || m.buf.At(at, 0).Style != m.o.Device.Theme().Bad {
		t.Fatalf("budget header %q", header)
	}
}
