package dash

import (
	"context"
	"strings"
	"testing"
	"time"

	"agenttricks/internal/activity"
	"agenttricks/internal/usage"
)

func TestSameSnapshotIgnoresOnlyTheSecondsOfItsClock(t *testing.T) {
	a := rowsSnapshot()
	b := rowsSnapshot()
	b.Now = a.Now.Add(5 * time.Second)
	if !sameSnapshot(a, b) {
		t.Error("snapshots five seconds apart with the same data should be the same")
	}
	b.Now = a.Now.Add(time.Minute)
	if sameSnapshot(a, b) {
		t.Error("a new minute changes the ages on screen")
	}
	c := rowsSnapshot()
	c.Stats.Total.Cost++
	if sameSnapshot(a, c) {
		t.Error("different data must not be called the same")
	}
}

func TestSnapshotsThatDidNotChangeKeepTheCachesValid(t *testing.T) {
	m := testModel(t, 100, 30, true)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { m.snapshotLoop(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	request := func(f usage.Filter, posted int) {
		m.snapReq <- snapRequest{filter: f, key: f.String(), at: now}
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			m.postMu.Lock()
			n := len(m.posted)
			m.postMu.Unlock()
			if n == posted {
				return
			}
			time.Sleep(time.Millisecond)
		}
		t.Fatal("the snapshot was not posted")
	}
	m.haveAny = false
	request(usage.Filter{}, 1)
	request(usage.Filter{}, 2)
	m.applyPosted()
	if m.snapSeq != 1 || !m.haveAny {
		t.Errorf("two identical snapshots: sequence %d, want 1", m.snapSeq)
	}
	request(usage.Filter{Providers: []string{"zzz"}}, 1)
	m.applyPosted()
	if m.snapSeq != 2 {
		t.Errorf("a different snapshot: sequence %d, want 2", m.snapSeq)
	}
}

func TestActivityIsReadBeforeTheFirstLogScan(t *testing.T) {
	dir := t.TempDir()
	reader := activity.NewReader(activity.Options{StateDir: dir, HookDir: dir, Now: func() time.Time { return now }})
	m := testModel(t, 100, 30, true)
	m.o.Activity = reader
	m.loaded.Store(false)
	var seen bool
	m.o.beforeRefresh = func(context.Context) { seen = m.workSeen.Loaded }
	m.refreshOnce(context.Background())
	if !seen {
		t.Error("the first refresh scanned the logs before activity was read")
	}
	m.applyPosted()
	if !m.work.Loaded {
		t.Error("the model never learned that activity was read")
	}
}

func TestFilterDocsCoverEveryForm(t *testing.T) {
	var all []string
	for _, row := range filterRows() {
		all = append(all, row.Keys+" | "+row.Text)
	}
	text := strings.Join(all, "\n")
	wanted := []string{`project:"my project"`, `\"`, "bare word", "wildcards", "model:=gpt-5", "whole", "today 7d 30d all", "tool:", "period:", "tool is harness", "period is range"}
	for _, want := range wanted {
		if !strings.Contains(text, want) {
			t.Errorf("the filter reference lacks %q:\n%s", want, text)
		}
	}
	for _, d := range usage.Dimensions() {
		for _, alias := range d.Aliases() {
			if !strings.Contains(text, alias+" is "+string(d)) {
				t.Errorf("alias %s of %s is not documented", alias, d)
			}
		}
	}
}

func TestDetailHelpNamesTheOpenKeyFromTheKeyTable(t *testing.T) {
	entries := helpEntries(screenSpecOf(screenModels))
	for _, e := range entries {
		if strings.HasPrefix(e.heading, "Keys in the detail pane") {
			if want := "Keys in the detail pane, opened with " + openKeys(); e.heading != want || openKeys() != "Enter" {
				t.Errorf("heading %q, want %q", e.heading, want)
			}
			return
		}
	}
	t.Error("the help has no detail pane section")
}
