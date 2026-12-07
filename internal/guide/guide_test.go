package guide

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// Every guide exists, is non-empty, and reads in a plain 80-column terminal.
// A line may be longer only when it is one unbreakable word, such as a URL.
func TestEveryTopicHasTextThatFitsEightyColumns(t *testing.T) {
	seen := map[string]bool{}
	for _, topic := range Topics() {
		for _, name := range append([]string{topic.Name}, topic.Aliases...) {
			if seen[name] {
				t.Errorf("%s names two topics", name)
			}
			seen[name] = true
		}
		text, err := topic.Text()
		if err != nil || strings.TrimSpace(text) == "" {
			t.Errorf("%s: no text (%v)", topic.Name, err)
			continue
		}
		for number, line := range strings.Split(text, "\n") {
			if utf8.RuneCountInString(line) > 80 && strings.Contains(strings.TrimSpace(line), " ") {
				t.Errorf("%s line %d is %d columns: %s", topic.Name, number+1, utf8.RuneCountInString(line), line)
			}
			if strings.ContainsAny(line, "`\t") || strings.Contains(line, "](") {
				t.Errorf("%s line %d has markup a terminal would show raw: %s", topic.Name, number+1, line)
			}
		}
	}
}

func TestLookupAndPlaceholder(t *testing.T) {
	if topic, ok := Lookup(" Harnesses "); !ok || topic.Name != "hosts" {
		t.Errorf("Lookup(harnesses) = %v, %t", topic, ok)
	}
	if _, ok := Lookup("nothing"); ok {
		t.Error("an unknown name found a topic")
	}
	if topic, ok := ForCommand("dash"); !ok || topic.Name != "usage" {
		t.Errorf("ForCommand(dash) = %v, %t", topic, ok)
	}
	if Placeholder("{{settings}}") != "settings" || Placeholder("settings") != "" || Placeholder("{{x") != "" {
		t.Error("Placeholder misreads a line")
	}
}
