package logs

import (
	"cmp"
	"slices"
	"time"

	"agenttricks/internal/usage"
)

type uidKey struct{ harness, uid string }

func (s *Store) paths() []string {
	paths := make([]string, 0, len(s.files))
	for path := range s.files {
		paths = append(paths, path)
	}
	slices.Sort(paths)
	return paths
}

// build derives every public list from the files. Resumed and forked sessions
// copy earlier messages into a new file, and streamed responses are logged
// several times; copies share a UID and the one with the most output, the
// finished response, is kept. The caller holds s.mu.
func (s *Store) build() *view {
	v := &view{requests: map[string]int{}}
	byUID := map[uidKey]usage.Event{}
	for _, path := range s.paths() {
		file := s.files[path]
		for _, r := range file.Records {
			e := toEvent(file, path, r)
			if e.UID == "" {
				v.events = append(v.events, e)
				continue
			}
			key := uidKey{e.Harness, e.UID}
			if old, ok := byUID[key]; !ok || e.Output >= old.Output {
				byUID[key] = e
			}
		}
	}
	for _, e := range byUID {
		v.events = append(v.events, e)
	}
	slices.SortFunc(v.events, compareEvents)
	for _, e := range v.events {
		v.requests[e.Harness]++
	}
	v.samples, v.hits = s.limits()
	return v
}

func compareEvents(a, b usage.Event) int {
	return cmp.Or(a.Time.Compare(b.Time), cmp.Compare(a.Harness, b.Harness), cmp.Compare(a.UID, b.UID),
		cmp.Compare(a.Session, b.Session), cmp.Compare(a.Model, b.Model), cmp.Compare(a.Output, b.Output))
}

func toEvent(file *fileRec, path string, r record) usage.Event {
	billing := usage.Billing(r.Billing)
	if billing == "" {
		billing = usage.BillingUnknown
	}
	session := r.Session
	if session == "" {
		session = path
	}
	return usage.Event{
		Time: time.UnixMilli(r.Time), Harness: file.Harness, Surface: usage.Surface(r.Surface), Provider: r.Provider,
		Billing: billing, Model: r.Model, Input: r.Input, Output: r.Output, CacheRead: r.CacheRead,
		CacheWrite: r.CacheWrite, CacheWrite1h: r.CacheHour, Reasoning: r.Reasoning, Cost: r.Cost, HasCost: r.HasCost,
		ServiceTier: r.Tier, UID: r.UID, Session: session, Project: r.Project, Root: file.Root,
		Subagent: r.Subagent || file.Subagent,
	}
}

// limits collects Codex limit records and Claude limit rejections. Every
// session that runs into a limit logs it, so a window is reported once, at the
// first rejection per login directory. The caller holds s.mu.
func (s *Store) limits() ([]usage.LimitSample, []usage.LimitHit) {
	var samples []usage.LimitSample
	type rejection struct {
		harness, root, kind string
		resets              int64
	}
	first := make(map[rejection]int64)
	providers := map[string]string{}
	for _, a := range s.all {
		providers[a.ID] = a.Provider
	}
	for _, path := range s.paths() {
		file := s.files[path]
		state := file.State
		owner := providers[file.Harness]
		for _, w := range state.Windows {
			samples = append(samples, usage.LimitSample{
				Time: time.UnixMilli(w.Time), Provider: owner, Plan: w.Plan, Minutes: w.Minutes,
				Harness: file.Harness, Root: file.Root,
				UsedPercent: w.Used, Resets: time.Unix(w.Resets, 0), Credits: creditsOf(w.Credits),
			})
		}
		for _, h := range state.Hits {
			key := rejection{file.Harness, file.Root, h.Kind, h.Resets}
			if old, ok := first[key]; !ok || h.Time < old {
				first[key] = h.Time
			}
		}
	}
	slices.SortStableFunc(samples, func(a, b usage.LimitSample) int { return a.Time.Compare(b.Time) })
	hits := make([]usage.LimitHit, 0, len(first))
	for k, at := range first {
		minutes := usage.WeekMinutes
		if k.kind == "five_hour" {
			minutes = usage.SessionMinutes
		}
		hits = append(hits, usage.LimitHit{
			Time: time.UnixMilli(at), Provider: providers[k.harness], Kind: k.kind, Minutes: minutes,
			Harness: k.harness, Root: k.root, Resets: time.UnixMilli(k.resets),
		})
	}
	slices.SortFunc(hits, func(a, b usage.LimitHit) int {
		return cmp.Or(a.Time.Compare(b.Time), cmp.Compare(a.Kind, b.Kind), a.Resets.Compare(b.Resets),
			cmp.Compare(a.Harness, b.Harness), cmp.Compare(a.Root, b.Root))
	})
	return samples, hits
}

func creditsOf(c *creditRecord) []usage.Credit {
	if c == nil {
		return nil
	}
	credit := usage.Credit{
		Kind: usage.CreditUsage, Unit: "credits", Enabled: c.Has, HasEnabled: true,
		Balance: c.Balance, HasBalance: c.HasBalance,
	}
	if c.Unlimited {
		credit.Note = "unlimited"
	}
	return []usage.Credit{credit}
}
