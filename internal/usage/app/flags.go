package app

import "agenttricks/internal/usage"

// Flag is one option of ax usage and ax dash, for the command table.
type Flag struct{ Name, Value, Summary string }

// Flags lists every option: the fixed ones, then one per filter dimension
// that has a flag, worded from the dimension's own summary.
func Flags() []Flag {
	flags := []Flag{
		{"range", "today|7d|30d|all", "Period to report"},
		{"offline", "", "Make no request and read no credential"},
		{"json", "", "Write JSON"},
		{"no-cache", "", "Read every log again and leave the usage cache untouched"},
		{"logo", "NAME", "Logo beside the card (auto, none, or a logo name)"},
		{"filter", "TEXT", "Filter in the filter language, such as \"provider:anthropic cost>1\""},
	}
	for _, d := range usage.Dimensions() {
		if name := FlagFor(d); name != "" {
			flags = append(flags, Flag{name, "VALUE", "Filter " + d.Summary() + " (for example " + d.Example() + ")"})
		}
	}
	return flags
}

// FlagNames lists the names of Flags.
func FlagNames() []string {
	var names []string
	for _, f := range CommandFlags() {
		names = append(names, f.Name)
	}
	return names
}

// CommandFlags includes the flags exclusive to ax usage.
func CommandFlags() []Flag {
	return append(Flags(),
		Flag{"window", "LABEL", "Exact quota window label for usage resets record"},
		Flag{"at", "RFC3339", "When the gifted reset was observed (defaults to now)"},
	)
}
