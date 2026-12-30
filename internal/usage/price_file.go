package usage

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"agenttricks/internal/ratings"
)

// Only the default pricer follows ax's cache. A caller that supplies its own
// table keeps full control of when to replace it.
type livePricer struct {
	Pricer
	file       os.FileInfo
	staleAfter time.Duration
	expires    time.Time
}

func priceFile() os.FileInfo {
	if dir := ratings.Dir(); dir != "" {
		// The ratings reader handles diagnostics and the embedded fallback.
		info, _ := os.Stat(filepath.Join(dir, "prices.json"))
		return info
	}
	return nil
}

// DefaultPricer prices from the embedded or refreshed table in internal/ratings.
func DefaultPricer(now time.Time, staleAfter time.Duration) (Pricer, error) {
	p := &livePricer{file: priceFile(), staleAfter: staleAfter}
	rows, err := ratings.ReadPrices("")
	if err != nil {
		return nil, err
	}
	p.Pricer = NewPricer(rows, now, staleAfter)
	if date, err := time.Parse(time.DateOnly, p.Status().AsOf); err == nil && staleAfter > 0 {
		p.expires = date.Add(staleAfter)
	}
	return p, nil
}

func (p *livePricer) changed(now time.Time) bool {
	if !p.expires.IsZero() && p.Status().Stale != now.After(p.expires) {
		return true
	}
	next := priceFile()
	if p.file == nil || next == nil {
		return p.file != next
	}
	return !os.SameFile(p.file, next) || !p.file.ModTime().Equal(next.ModTime()) || p.file.Size() != next.Size()
}

// Replace the table as a unit between snapshots. Account identities and
// parsed logs survive a price update, but all derived costs must be recomputed.
func (e *Engine) refreshPrices() (bool, error) {
	e.mu.Lock()
	current, ok := e.opts.Pricer.(*livePricer)
	e.mu.Unlock()
	if !ok || !current.changed(e.opts.Now()) {
		return false, nil
	}
	next, err := DefaultPricer(e.opts.Now(), current.staleAfter)
	if err != nil {
		return false, fmt.Errorf("reload model prices: %w", err)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.opts.Pricer == current {
		e.opts.Pricer = next
		e.shared = sharedState{}
		e.hasSnapshot = false
	}
	return true, nil
}
