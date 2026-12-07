package settings

// Settings for ax research (CLAUDE.md R15). The values mirror ScrapeMode in
// internal/research; a test there checks them against each other.
var researchKeys = []Spec{
	{"research.scrape", "Research", KindEnum, []string{"off", "open", "all"}, "open", "Read search engines' results pages: never, only engines whose own rules permit automated reading, or every engine."},
}
