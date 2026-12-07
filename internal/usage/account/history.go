package account

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"agenttricks/internal/filelock"
	"agenttricks/internal/usage"
)

const (
	limitsVersion = 1
	limitsKeep    = 4000 // newest samples kept for each account
	quietGap      = 30 * time.Minute
	lockWait      = 2 * time.Second
)

// sample is the stored form of a usage.LimitSample.
type sample struct {
	Time     time.Time `json:"t"`
	Account  string    `json:"account"`
	Provider string    `json:"provider,omitempty"`
	Plan     string    `json:"plan"`
	Minutes  int       `json:"minutes"`
	Label    string    `json:"label,omitempty"`
	Percent  float64   `json:"percent"`
	Resets   time.Time `json:"resets"`
}

type limitsFile struct {
	Version int      `json:"v"`
	Claude  []sample `json:"claude"`
	Samples []sample `json:"samples,omitempty"`
}

// history keeps subscription quota readings across invocations when the
// provider and harness expose only the latest one.
type history struct {
	path       string
	persist    bool
	samples    []sample
	loaded     bool
	generation uint64
}

func newHistory(dir string, persist bool) *history {
	return &history{path: filepath.Join(dir, usage.LimitsCacheName), persist: persist}
}

// read decodes the file; a missing, unreadable or foreign-version file is empty.
func (h *history) read() []sample {
	data, err := os.ReadFile(h.path)
	if err != nil {
		return nil
	}
	var file limitsFile
	if json.Unmarshal(data, &file) != nil || file.Version != limitsVersion {
		return nil
	}
	for _, legacy := range file.Claude {
		legacy.Provider = "anthropic"
		file.Samples = append(file.Samples, legacy)
	}
	return trim(slices.DeleteFunc(file.Samples, func(s sample) bool {
		return s.Time.IsZero() || s.Minutes < 0 || s.Minutes == 0 && s.Label == ""
	}))
}

func (h *history) load() {
	if !h.loaded {
		h.loaded = true
		if h.persist {
			h.samples = h.read()
		}
	}
}

func (h *history) all() []usage.LimitSample {
	h.load()
	out := make([]usage.LimitSample, len(h.samples))
	for i, s := range h.samples {
		out[i] = usage.LimitSample{Time: s.Time, Provider: s.Provider, Account: s.Account, Plan: s.Plan,
			Minutes: s.Minutes, Label: s.Label, UsedPercent: s.Percent, Resets: s.Resets}
	}
	return out
}

// record adds the limit windows of one account reading unless that reading is
// already held. It reports a write failure; the samples stay in memory.
func (h *history) record(account usage.Account, plan string, seen time.Time, windows []usage.Window) error {
	if seen.IsZero() {
		return nil
	}
	h.load()
	var fresh []sample
	for _, w := range windows {
		if w.Label != "" && w.Resets.After(seen) && w.Used >= 0 && w.Used <= 1 {
			s := sample{Time: seen, Account: account.Key, Provider: account.Provider, Plan: plan,
				Minutes: w.Minutes, Label: w.Label, Percent: w.Used * 100, Resets: w.Resets}
			if !h.unchanged(s) {
				fresh = append(fresh, s)
			}
		}
	}
	if len(fresh) == 0 {
		return nil
	}
	h.samples = trim(append(h.samples, fresh...))
	h.generation++
	if !h.persist {
		return nil
	}
	return h.save(fresh)
}

func sameScope(a, b sample) bool {
	return a.Provider == b.Provider && a.Account == b.Account && a.Minutes == b.Minutes &&
		strings.EqualFold(sampleLabel(a), sampleLabel(b))
}

func sampleLabel(s sample) string {
	if s.Label == "" {
		return minutesLabel(s.Minutes)
	}
	return s.Label
}

// unchanged reports whether the newest sample of the same window already says
// this, recently enough that a repeat adds nothing.
func (h *history) unchanged(next sample) bool {
	at, found := slices.BinarySearchFunc(h.samples, next.Time, func(s sample, at time.Time) int {
		return s.Time.Compare(at)
	})
	if found {
		for ; at < len(h.samples) && h.samples[at].Time.Equal(next.Time); at++ {
			if sameScope(h.samples[at], next) {
				return true
			}
		}
	}
	for i := len(h.samples) - 1; i >= 0; i-- {
		s := h.samples[i]
		if sameScope(s, next) {
			gap := next.Time.Sub(s.Time)
			return s.Plan == next.Plan && s.Percent == next.Percent &&
				s.Resets.Equal(next.Resets) && gap >= 0 && gap < quietGap
		}
	}
	return false
}

// trim sorts the samples and keeps the newest limitsKeep of each account.
func trim(samples []sample) []sample {
	slices.SortStableFunc(samples, func(a, b sample) int { return a.Time.Compare(b.Time) })
	kept := map[string]int{}
	out := make([]sample, 0, len(samples))
	for i := len(samples) - 1; i >= 0; i-- {
		if kept[samples[i].Account]++; kept[samples[i].Account] <= limitsKeep {
			out = append(out, samples[i])
		}
	}
	slices.Reverse(out)
	return out
}

// save merges the new samples into the file under a lock, since another ax
// process may write it too.
func (h *history) save(fresh []sample) error {
	if err := os.MkdirAll(filepath.Dir(h.path), 0o700); err != nil {
		return fmt.Errorf("create %s: %w", filepath.Dir(h.path), err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), lockWait)
	defer cancel()
	lock, err := filelock.AcquireContext(ctx, h.path+".lock")
	switch {
	case err == nil:
		defer lock.Close() // closing releases the lock; the file holds nothing
	case !errors.Is(err, errors.ErrUnsupported):
		return fmt.Errorf("lock %s: %w", h.path, err)
	}
	merged := h.read()
	added := false
	for _, s := range fresh {
		if !slices.ContainsFunc(merged, func(m sample) bool {
			return sameScope(m, s) && m.Time.Equal(s.Time)
		}) {
			merged, added = append(merged, s), true
		}
	}
	h.samples = trim(merged)
	if !added {
		return nil // another process already wrote them
	}
	data, err := json.Marshal(limitsFile{Version: limitsVersion, Samples: h.samples})
	if err != nil {
		return fmt.Errorf("encode %s: %w", h.path, err)
	}
	return usage.WriteCache(h.path, data)
}
