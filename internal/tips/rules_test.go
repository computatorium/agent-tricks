package tips

import (
	"slices"
	"strings"
	"testing"
	"time"

	"agenttricks/internal/activity"
	"agenttricks/internal/settings"
	"agenttricks/internal/testenv"
	"agenttricks/internal/usage"
)

var base = time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)

// quiet is a state in which no rule fires.
func quiet() Facts {
	return Facts{Snapshot: usage.Snapshot{Now: base}, Work: activity.Overview{At: base, Loaded: true}}
}

func plan(edit func(*usage.Plan)) usage.Plan {
	p := usage.Plan{Name: "Claude", Tier: "Max", Price: 100, HasPrice: true, MeasuredWeeks: 3}
	edit(&p)
	return p
}

// loud is a state in which every rule fires.
func loud() Facts {
	f := quiet()
	f.Option = func(name string) string {
		if name == "usage.accounts" {
			return "off"
		}
		return ""
	}
	f.Snapshot.Plans = []usage.Plan{plan(func(p *usage.Plan) {
		p.Windows = []usage.Window{{Label: "5-hour", Used: 0.5, HasPace: true, Pace: 1.4, RunsOut: base.Add(40 * time.Minute)}}
		p.Options = []usage.TierOption{{Name: "Max", Current: true, Price: 100}, {Name: "Pro", Price: 20, HasNeed: true, Need: 0.6}}
	})}
	f.Snapshot.Budgets = []usage.BudgetStatus{{Period: usage.BudgetWeekly, Limit: 50, Spent: 60, Level: usage.BudgetExceeded}}
	f.Snapshot.Forecast.DailyMean = 0
	f.Snapshot.Stats.Sessions = []usage.SessionRow{active("claude", "s9")}
	f.Snapshot.Harnesses = []usage.HarnessStatus{{ID: "pi", Name: "Pi", Installed: true, Files: 2}}
	f.Snapshot.Prices.Stale, f.Snapshot.FactsStale = true, true
	f.Snapshot.Stats.Models = map[string]usage.Row{"test": {Priced: usage.PricedExact}}
	f.Work.Live = []activity.Live{{Harness: "claude", Session: "s1", State: activity.LiveWaiting, Since: base.Add(-5 * time.Minute)}}
	f.Work.Runs = []activity.Run{{Task: "refactor", State: activity.RunInterrupted, Next: "ax run resume r1", Updated: base}}
	return f
}

// active is a session that logged a request a minute ago.
func active(harness, id string) usage.SessionRow {
	return usage.SessionRow{ID: id, Harness: harness, Row: usage.Row{Requests: 1, Last: base.Add(-time.Minute)}}
}

func hooked(f *Facts, sessions ...usage.SessionRow) {
	f.Snapshot.Stats.Sessions = sessions
}

func TestTipRules(t *testing.T) {
	waiting := func(since time.Duration) []activity.Live {
		return []activity.Live{{Harness: "claude", Session: "s1", State: activity.LiveWaiting, Since: base.Add(-since)}}
	}
	tests := []struct {
		name   string
		edit   func(*Facts)
		id     ID
		fires  bool
		do     string
		inText string
	}{
		{"limit-soon on pace to run out", func(f *Facts) {
			f.Snapshot.Plans = []usage.Plan{plan(func(p *usage.Plan) {
				p.Windows = []usage.Window{{Label: "5-hour", Used: 0.5, HasPace: true, Pace: 1.2, RunsOut: base.Add(time.Hour)}}
			})}
		}, LimitSoon, true, "ax usage plans", "runs out in 1h"},
		{"limit-soon names the reset", func(f *Facts) {
			f.Snapshot.Plans = []usage.Plan{plan(func(p *usage.Plan) {
				p.Name = "Claude Fable"
				p.Windows = []usage.Window{{Label: "weekly", Used: 0.5, HasPace: true, Pace: 1.3, RunsOut: base.Add(48 * time.Hour), Resets: base.Add(72 * time.Hour)}}
			})}
		}, LimitSoon, true, "ax usage plans", "Claude Fable weekly runs out in 2d" + Sep + "resets in 3d"},
		{"limit-soon nearly used", func(f *Facts) {
			f.Snapshot.Plans = []usage.Plan{plan(func(p *usage.Plan) { p.Windows = []usage.Window{{Label: "weekly", Used: 0.93}} })}
		}, LimitSoon, true, "ax usage plans", "93% used"},
		{"limit-soon pace under one", func(f *Facts) {
			f.Snapshot.Plans = []usage.Plan{plan(func(p *usage.Plan) {
				p.Windows = []usage.Window{{Label: "weekly", Used: 0.5, HasPace: true, Pace: 0.9}}
			})}
		}, LimitSoon, false, "", ""},
		{"budget-pace exceeded", func(f *Facts) {
			f.Snapshot.Budgets = []usage.BudgetStatus{{Period: usage.BudgetDaily, Limit: 10, Spent: 12, Level: usage.BudgetExceeded}}
		}, BudgetPace, true, "ax usage", "daily budget passed"},
		{"budget-pace forecast over", func(f *Facts) {
			f.Snapshot.Budgets = []usage.BudgetStatus{{Period: usage.BudgetMonthly, Limit: 100, Spent: 40, Forecast: 140}}
		}, BudgetPace, true, "ax usage", "on course for $140.00"},
		{"budget-pace within budget", func(f *Facts) {
			f.Snapshot.Budgets = []usage.BudgetStatus{{Period: usage.BudgetMonthly, Limit: 100, Spent: 40, Forecast: 90}}
		}, BudgetPace, false, "", ""},
		{"session-waiting long", func(f *Facts) { f.Work.Live = waiting(3 * time.Minute) },
			SessionWaiting, true, "ax usage activity", "claude has waited for you for 3m"},
		{"session-waiting just now", func(f *Facts) { f.Work.Live = waiting(30 * time.Second) }, SessionWaiting, false, "", ""},
		{"session-waiting answered, by the log", func(f *Facts) {
			f.Work.Live = waiting(3 * time.Minute)
			f.Snapshot.Stats.Sessions = []usage.SessionRow{active("claude", "s1")}
		}, SessionWaiting, false, "", ""},
		{"run-unfinished one", func(f *Facts) {
			f.Work.Runs = []activity.Run{{Task: "refactor", State: activity.RunStopped, Next: "ax run resume r1"}}
		}, RunUnfinished, true, "ax run resume r1", "unfinished run: refactor"},
		{"run-unfinished worked on", func(f *Facts) {
			f.Work.Runs = []activity.Run{{Task: "led", State: activity.RunExported, Active: true, Next: "ax progress r1"}}
		}, RunUnfinished, false, "", ""},
		{"run-unfinished old", func(f *Facts) {
			f.Work.Runs = []activity.Run{{Task: "ancient", State: activity.RunStopped, Old: true, Next: "ax run resume r1"}}
		}, RunUnfinished, false, "", ""},
		{"run-unfinished several", func(f *Facts) {
			f.Work.Runs = []activity.Run{
				{Task: "old", State: activity.RunStopped, Next: "ax run resume r1", Updated: base.Add(-time.Hour)},
				{Task: "new", State: activity.RunInterrupted, Next: "ax run resume r2", Updated: base},
			}
		}, RunUnfinished, true, "ax run resume r2", "2 runs are unfinished"},
		{"run-unfinished all done", func(f *Facts) {
			f.Work.Runs = []activity.Run{{Task: "x", State: activity.RunCompleted, Next: "ax run resume r1"}}
		}, RunUnfinished, false, "", ""},
		{"budget-unset rounds up", func(f *Facts) { f.Snapshot.Forecast.DailyMean = 4 }, // $28 a week, x1.25 = 35
			BudgetUnset, true, "ax config set usage.budget.weekly 40", "about $28.00 a week"},
		{"budget-unset low spend", func(f *Facts) { f.Snapshot.Forecast.DailyMean = 2 }, BudgetUnset, false, "", ""},
		{"budget-unset with a budget", func(f *Facts) {
			f.Snapshot.Forecast.DailyMean = 9
			f.Snapshot.Budgets = []usage.BudgetStatus{{Period: usage.BudgetDaily, Limit: 50}}
		}, BudgetUnset, false, "", ""},
		{"tier-fit cheaper tier", func(f *Facts) { *f = withTierOption(*f, 20, 0.6, 3) },
			TierFit, true, "ax usage plans", "Pro would fit"},
		{"tier-fit needs too much", func(f *Facts) { *f = withTierOption(*f, 20, 0.9, 3) }, TierFit, false, "", ""},
		{"tier-fit dearer tier", func(f *Facts) { *f = withTierOption(*f, 200, 0.5, 3) }, TierFit, false, "", ""},
		{"tier-fit too few weeks", func(f *Facts) { *f = withTierOption(*f, 20, 0.5, 1) }, TierFit, false, "", ""},
		{"hooks-off names the harness", func(f *Facts) {
			hooked(f, active("claude", "s1"))
			f.Snapshot.Harnesses = []usage.HarnessStatus{{ID: "claude", Name: "Claude Code"}}
		}, HooksOff, true, "ax hook on claude", "Claude Code sessions"},
		{"hooks-off with hooks installed", func(f *Facts) {
			hooked(f, active("claude", "s1"))
			f.Work.Hooks = []string{"claude"}
		}, HooksOff, false, "", ""},
		{"hooks-off maps the harness to its host", func(f *Facts) {
			hooked(f, active("copilot", "c1"))
			f.Work.Hooks = []string{"vscode"}
		}, HooksOff, false, "", ""},
		{"hooks-off for a harness without hooks", func(f *Facts) { hooked(f, active("gemini", "g1")) }, HooksOff, false, "", ""},
		{"hooks-off before the overview is read", func(f *Facts) {
			hooked(f, active("claude", "s1"))
			f.Work.Loaded = false
		}, HooksOff, false, "", ""},
		{"hooks-off for a quiet session", func(f *Facts) {
			quietSession := active("claude", "s1")
			quietSession.Last = base.Add(-10 * time.Minute)
			hooked(f, quietSession)
		}, HooksOff, false, "", ""},
		{"hooks-off for two harnesses", func(f *Facts) { hooked(f, active("claude", "s1"), active("codex", "x1"), active("codex", "x2")) },
			HooksOff, true, "ax hook on", "2 harnesses"},
		{"harness-unread opaque is never a tip", func(f *Facts) {
			f.Snapshot.Harnesses = []usage.HarnessStatus{{Name: "Zed", Installed: true, Opaque: true, Files: 1}}
		}, HarnessUnread, false, "", ""},
		{"harness-unread files without requests", func(f *Facts) {
			f.Snapshot.Harnesses = []usage.HarnessStatus{{Name: "Pi", Installed: true, Files: 3}, {Name: "Zed", Installed: true, Opaque: true}}
		}, HarnessUnread, true, "ax usage setup", "Pi logs"},
		{"harness-unread two readable", func(f *Facts) {
			f.Snapshot.Harnesses = []usage.HarnessStatus{{Name: "Pi", Installed: true, Files: 3}, {Name: "Codex", Installed: true, Files: 1}}
		}, HarnessUnread, true, "ax usage setup", "2 harnesses"},
		{"harness-unread readable", func(f *Facts) {
			f.Snapshot.Harnesses = []usage.HarnessStatus{{Name: "Pi", Installed: true, Files: 3, Requests: 9}, {Name: "Zed", Opaque: true}}
		}, HarnessUnread, false, "", ""},
		{"accounts-off with plans", func(f *Facts) {
			f.Option = func(string) string { return "off" }
			f.Snapshot.Plans = []usage.Plan{plan(func(*usage.Plan) {})}
		}, AccountsOff, true, "ax config set usage.accounts on", "account queries are off"},
		{"accounts-off without plans", func(f *Facts) { f.Option = func(string) string { return "off" } }, AccountsOff, false, "", ""},
		{"accounts-off when on", func(f *Facts) { f.Snapshot.Plans = []usage.Plan{plan(func(*usage.Plan) {})} }, AccountsOff, false, "", ""},
		{"prices-stale without priced usage", func(f *Facts) { f.Snapshot.Prices.Stale = true }, PricesStale, false, "", ""},
		{"prices-stale", func(f *Facts) {
			f.Snapshot.Prices.Stale = true
			f.Snapshot.Stats.Models = map[string]usage.Row{"test": {Priced: usage.PricedApprox}}
		},
			PricesStale, true, "ax models refresh --evidence prices", "price table"},
		{"prices fresh", func(*Facts) {}, PricesStale, false, "", ""},
		{"facts-stale without plans", func(f *Facts) { f.Snapshot.FactsStale = true }, FactsStale, false, "", ""},
		{"facts-stale", func(f *Facts) {
			f.Snapshot.FactsStale = true
			f.Snapshot.Plans = []usage.Plan{plan(func(*usage.Plan) {})}
		}, FactsStale, true, "ax help usage", "plan facts"},
		{"facts fresh", func(*Facts) {}, FactsStale, false, "", ""},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			f := quiet()
			test.edit(&f)
			var got *Tip
			for _, tip := range For(f, 0) {
				if tip.ID == test.id {
					got = &tip
				}
			}
			if (got != nil) != test.fires {
				t.Fatalf("fires = %v, want %v (tips %+v)", got != nil, test.fires, For(f, 0))
			}
			if got != nil && (got.Do != test.do || !strings.Contains(got.Text, test.inText)) {
				t.Errorf("tip = %+v, want do %q and text with %q", *got, test.do, test.inText)
			}
		})
	}
}

func withTierOption(f Facts, price, need float64, weeks int) Facts {
	f.Snapshot.Plans = []usage.Plan{plan(func(p *usage.Plan) {
		p.MeasuredWeeks = weeks
		p.Options = []usage.TierOption{{Name: "Max", Current: true, Price: 100}, {Name: "Pro", Price: price, HasNeed: true, Need: need}}
	})}
	return f
}

func TestTipsAreDedupedRankedAndCapped(t *testing.T) {
	f := loud()
	f.Work.Runs = append(f.Work.Runs, activity.Run{Task: "again", State: activity.RunStopped, Next: "ax run resume r2"})
	all := For(f, 0)
	// A budget and the lack of one cannot both hold.
	if want := len(IDs()) - 1; len(all) != want {
		t.Fatalf("%d tips, want one per ID that can hold together (%d): %+v", len(all), want, all)
	}
	seen := map[ID]bool{}
	levels, order := Levels(), IDs()
	for i, tip := range all {
		if seen[tip.ID] {
			t.Errorf("%s appears twice", tip.ID)
		}
		seen[tip.ID] = true
		if strings.HasSuffix(tip.Text, ".") || strings.Contains(tip.Text, "…") || tip.Do == "" {
			t.Errorf("tip %+v breaks the text rules", tip)
		}
		if i == 0 {
			continue
		}
		prev := all[i-1]
		li, lj := slices.Index(levels, prev.Level), slices.Index(levels, tip.Level)
		if li > lj || li == lj && slices.Index(order, prev.ID) > slices.Index(order, tip.ID) {
			t.Errorf("%s (%s) is ranked before %s (%s)", prev.ID, prev.Level, tip.ID, tip.Level)
		}
	}
	if got := For(f, 3); len(got) != 3 || got[0].ID != all[0].ID || got[2].ID != all[2].ID {
		t.Errorf("capped to 3: %+v", got)
	}
	if run := find(all, RunUnfinished); !strings.Contains(run.Text, "2 runs") {
		t.Errorf("several runs are one tip that says so: %+v", run)
	}
}

func find(tips []Tip, id ID) Tip {
	for _, tip := range tips {
		if tip.ID == id {
			return tip
		}
	}
	return Tip{}
}

func TestHiddenTipsAreLeftOut(t *testing.T) {
	f := loud()
	option := f.Option
	f.Option = func(name string) string {
		if name == "usage.tips.hidden" {
			return "limit-soon, nonsense"
		}
		return option(name)
	}
	shown := len(For(loud(), 0))
	got := For(f, 0)
	if len(got) != shown-1 || find(got, LimitSoon).ID != "" {
		t.Errorf("hidden tips shown: %+v", got)
	}
}

func TestHiddenTipValuesMirrorTheTipTable(t *testing.T) {
	spec, ok := settings.Lookup("usage.tips.hidden")
	if !ok {
		t.Fatal("usage.tips.hidden is not registered")
	}
	ids := make([]string, len(IDs()))
	for i, id := range IDs() {
		ids[i] = string(id)
	}
	if !slices.Equal(spec.Values, ids) {
		t.Errorf("values %v, want the tip IDs %v", spec.Values, ids)
	}
}

func TestEveryTipDoIsAKnownCommandOrSetting(t *testing.T) {
	for _, tip := range allTips() {
		words := strings.Fields(tip.Do)
		if len(words) < 2 || words[0] != "ax" {
			t.Errorf("%s: Do %q is not an ax command", tip.ID, tip.Do)
			continue
		}
		if words[1] != "config" || len(words) < 4 || words[2] != "set" {
			continue
		}
		spec, found := settings.Lookup(words[3])
		if !found {
			t.Errorf("%s: Do %q sets an unknown setting", tip.ID, tip.Do)
			continue
		}
		if len(words) != 5 {
			t.Errorf("%s: Do %q needs exactly one value", tip.ID, tip.Do)
		} else if err := spec.Check(words[4]); err != nil {
			t.Errorf("%s: Do %q: %v", tip.ID, tip.Do, err)
		}
	}
}

func TestTipTextHasNoProseGaps(t *testing.T) {
	for _, tip := range allTips() {
		testenv.CheckProse(t, string(tip.ID), tip.Text, tip.Do)
	}
	for _, entry := range Catalog() {
		testenv.CheckProse(t, string(entry.ID), entry.When)
	}
}

// allTips is every rule's tip, taken from the loud state and from the two
// states the loud one cannot hold together with it.
func allTips() []Tip {
	quietBudget := loud()
	quietBudget.Snapshot.Budgets = nil
	quietBudget.Snapshot.Forecast.DailyMean = 4
	return append(For(loud(), 0), For(quietBudget, 0)...)
}

func TestEveryTipScreenIsADashScreen(t *testing.T) {
	spec, ok := settings.Lookup("dash.screen")
	if !ok {
		t.Fatal("dash.screen is not registered")
	}
	for _, tip := range allTips() {
		if tip.Screen != "" && !slices.Contains(spec.Values, tip.Screen) {
			t.Errorf("%s: screen %q is not one of %v", tip.ID, tip.Screen, spec.Values)
		}
	}
}

func TestTipThresholdsReadInTheCatalog(t *testing.T) {
	when := map[ID]string{}
	for _, entry := range Catalog() {
		when[entry.ID] = entry.When
	}
	for id, figure := range map[ID]string{LimitSoon: "90%", SessionWaiting: "1m", BudgetUnset: "$20.00", TierFit: "80%", HooksOff: "5m"} {
		if !strings.Contains(when[id], figure) {
			t.Errorf("%s: %q does not name its threshold %s", id, when[id], figure)
		}
	}
}

// TestLongTextIsNeverCut checks that cutting is left to the renderer,
// which knows whether it may draw an ellipsis.
func TestLongTextIsNeverCut(t *testing.T) {
	f := quiet()
	task := strings.Repeat("rename the billing module ", 5)
	f.Work.Runs = []activity.Run{{Task: task, State: activity.RunStopped, Next: "ax resume r1"}}
	if got := find(For(f, 0), RunUnfinished).Text; !strings.Contains(got, task) {
		t.Errorf("text = %q, want the whole task", got)
	}
}
