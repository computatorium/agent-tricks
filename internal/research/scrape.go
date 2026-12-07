package research

import "agenttricks/internal/enum"

// ScrapeMode is the research.scrape setting: which results-page rows may run.
type ScrapeMode string

const (
	ScrapeOff  ScrapeMode = "off"
	ScrapeOpen ScrapeMode = "open"
	ScrapeAll  ScrapeMode = "all"
)

var scrapeModes = []ScrapeMode{ScrapeOff, ScrapeOpen, ScrapeAll}

// ParseScrapeMode lists the valid values when text is not one.
func ParseScrapeMode(text string) (ScrapeMode, error) {
	return enum.Parse("research.scrape", text, scrapeModes)
}

// Runs reports whether the mode lets the row be searched. API rows always run.
func (i Index) Runs(mode ScrapeMode) bool {
	if i.Method != MethodPage {
		return true
	}
	return mode == ScrapeAll || mode == ScrapeOpen && i.Automation
}
