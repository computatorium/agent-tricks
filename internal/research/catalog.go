package research

import (
	"errors"
	"time"
)

// SourceStatus is one row of ax research sources: what the source is, whether
// the current settings let it run, and any pause it is under.
type SourceStatus struct {
	Name         string `json:"name"`
	Description  string `json:"description"`
	Group        string `json:"group"`
	Method       string `json:"method"`
	Availability string `json:"availability"`
	Runs         bool   `json:"runs"`
	Note         string `json:"note,omitempty"`
	PausedUntil  string `json:"paused_until,omitempty"`
}

func (a Availability) String() string {
	switch a {
	case Automatic:
		return "default"
	case ExplicitOnly:
		return "explicit"
	}
	return "optional"
}

// Catalog lists every source in group order for the scrape mode. A zero time
// skips the pause lookup, which keeps help free of file access.
func Catalog(mode ScrapeMode, now time.Time) []SourceStatus {
	var rows []SourceStatus
	for _, group := range Groups() {
		for _, idx := range Indexes {
			if idx.Group != group {
				continue
			}
			row := SourceStatus{Name: idx.Name, Description: idx.Description, Group: group.String(), Method: idx.Method.String(), Availability: idx.Availability.String(), Runs: idx.Runs(mode)}
			if !row.Runs {
				row.Note = "off: research.scrape=" + string(mode) + " does not read this engine's results page"
			}
			if idx.Method == MethodPage && !now.IsZero() {
				var pause EnginePause
				if errors.As(CheckPause(idx.Name, now), &pause) {
					row.PausedUntil = pause.Until.UTC().Format(time.RFC3339)
					row.Note = pause.Error()
				}
			}
			rows = append(rows, row)
		}
	}
	return rows
}
