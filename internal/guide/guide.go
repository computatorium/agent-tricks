// Package guide holds the ax documentation that ships inside the binary
// (CLAUDE.md R12): one text file per topic, read only when a topic is shown.
package guide

import (
	"embed"
	"fmt"
	"strings"
)

//go:embed topics/*.txt
var files embed.FS

// Topic is one guide. Its text is plain, wrapped at 80 columns, with two
// kinds of marked line: "# Title" is a section heading and "{{name}}" stands
// for reference text the caller renders from a registry at run time.
type Topic struct {
	Name    string
	Aliases []string
	Summary string
	// Commands are the commands whose help points to this guide. A command
	// with the topic's own name shows the guide in full after its syntax.
	Commands []string
}

// topics is the one table of guides, in the order help lists them.
var topics = []Topic{
	{"start", []string{"quickstart", "tour"}, "First steps: chat, plans, runs, settings, output and removal", []string{"run"}},
	{"plan", []string{"planning", "plans"}, "Teams, shapes, workflows per lead, recommendations, warnings and estimates", []string{"expand"}},
	{"goals", nil, "Track the project outcome, acceptance checks and evidence across sessions", []string{"goal"}},
	{"hosts", []string{"harnesses"}, "What ax can do in each harness, and where each fact comes from", []string{"harness", "install", "uninstall", "doctor", "skill"}},
	{"hooks", nil, "What each hook event does, its limits and guarantees", []string{"hook"}},
	{"keep-awake", []string{"keepawake"}, "How ax awake holds the computer awake on each platform", []string{"awake"}},
	{"notifications", []string{"notification"}, "Desktop and terminal notifications, events and persistence", []string{"notify"}},
	{"reset", nil, "What ax reset clears and keeps for each harness, with sources", []string{"reset"}},
	{"sources", []string{"research-sources"}, "ax research, the indexes it searches and the rules it follows", []string{"research"}},
	{"models", []string{"evidence"}, "Model evidence: prices, scores, the ladder and how they refresh", []string{"models", "suggest"}},
	{"accounts", []string{"logins"}, "Several logins per harness: adding, switching, launchers, secrets and removal", []string{"account"}},
	{"usage", []string{"dashboard"}, "Usage accounting, provider rules, filters and the dashboard", []string{"usage", "dash"}},
	{"settings", nil, "Every setting, its values and default; layers and profiles", []string{"config", "enable", "disable", "features", "profile"}},
	{"commands", nil, "Every command with its syntax, by category", nil},
	{"licenses", []string{"license", "licence", "licences"}, "Notices for data embedded in ax", nil},
}

// Topics lists every guide in help order.
func Topics() []Topic { return topics }

// Names lists the topic names, without aliases.
func Names() []string {
	names := make([]string, len(topics))
	for i, topic := range topics {
		names[i] = topic.Name
	}
	return names
}

// Lookup finds a topic by name or alias, ignoring case.
func Lookup(name string) (Topic, bool) {
	name = strings.ToLower(strings.TrimSpace(name))
	for _, topic := range topics {
		if topic.Name == name {
			return topic, true
		}
		for _, alias := range topic.Aliases {
			if alias == name {
				return topic, true
			}
		}
	}
	return Topic{}, false
}

// ForCommand returns the guide a command's help points to.
func ForCommand(command string) (Topic, bool) {
	for _, topic := range topics {
		for _, name := range topic.Commands {
			if name == command {
				return topic, true
			}
		}
	}
	return Topic{}, false
}

// Text returns the guide's text.
func (t Topic) Text() (string, error) {
	data, err := files.ReadFile("topics/" + t.Name + ".txt")
	if err != nil {
		return "", fmt.Errorf("read guide %s: %w", t.Name, err)
	}
	return string(data), nil
}

// Placeholder returns the name inside a "{{name}}" line, or "".
func Placeholder(line string) string {
	name, found := strings.CutPrefix(strings.TrimSpace(line), "{{")
	if name, closed := strings.CutSuffix(name, "}}"); found && closed {
		return name
	}
	return ""
}
