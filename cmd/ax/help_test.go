package main

import (
	"encoding/json"
	"strings"
	"testing"

	"agenttricks/internal/guide"
	"agenttricks/internal/host"
	"agenttricks/internal/settings"
)

func TestHelpOverviewAndGuideIndex(t *testing.T) {
	call := testCLI(t)
	out := commandOutput(t, call, "help")
	count := 0
	for _, c := range allCommands() {
		listed := strings.Contains(out, "\n"+c.name+" ")
		if listed != c.primary {
			t.Errorf("overview listing for %s = %t", c.name, listed)
		}
		if listed {
			count++
		}
	}
	if count != 10 || !strings.Contains(out, "ax help commands") || !strings.Contains(out, "ax help guides") {
		t.Fatalf("overview lacks the short command list or reference links:\n%s", out)
	}
	index := commandOutput(t, call, "help", "guides")
	for _, topic := range guide.Topics() {
		if topic.Name != "guides" && !strings.Contains(index, "\n"+topic.Name+" ") {
			t.Errorf("index lacks the guide %s", topic.Name)
		}
	}
}

// Every guide prints as text and as JSON, with no placeholder left unrendered.
func TestEveryGuidePrints(t *testing.T) {
	call := testCLI(t)
	for _, topic := range guide.Topics() {
		for _, name := range append([]string{topic.Name}, topic.Aliases...) {
			if findIn(allCommands(), name) != nil {
				continue // a command's help shows the guide after the syntax
			}
			out := commandOutput(t, call, "help", name)
			if len(out) < 200 || strings.Contains(out, "{{") {
				t.Errorf("ax help %s printed %d bytes; placeholders left: %t", name, len(out), strings.Contains(out, "{{"))
			}
		}
		var decoded topicJSON
		raw := commandOutput(t, call, "help", topic.Name, "--json")
		if findIn(allCommands(), topic.Name) != nil {
			continue
		}
		if err := json.Unmarshal([]byte(raw), &decoded); err != nil || decoded.Name != topic.Name || decoded.Text == "" {
			t.Errorf("ax help %s --json: %v, %+v", topic.Name, err, decoded.Name)
		}
	}
}

// The reference parts of the guides are rendered from the registries when
// help runs, so they cannot drift from the code (R12).
func TestGuideReferenceComesFromTheRegistries(t *testing.T) {
	call := testCLI(t)
	commands := commandOutput(t, call, "help", "commands")
	for _, c := range allCommands() {
		first, _, _ := strings.Cut(strings.TrimSpace("ax "+c.name+" "+c.usage), "\n")
		if !strings.Contains(squeeze(commands), squeeze(first)) || !strings.Contains(squeeze(commands), squeeze(c.summary)) {
			t.Errorf("ax help commands lacks the syntax or summary of %s", c.name)
		}
	}
	reference := commandOutput(t, call, "help", "settings")
	for _, spec := range settings.Specs() {
		if !strings.Contains(reference, "\n"+spec.Name+"\n") || !strings.Contains(squeeze(reference), squeeze(spec.Meaning)) {
			t.Errorf("ax help settings lacks %s", spec.Name)
		}
	}
	hosts := commandOutput(t, call, "help", "hosts")
	for _, row := range host.Capabilities() {
		if !strings.Contains(hosts, row.Harness+" ("+row.Name+")") || !strings.Contains(squeeze(hosts), squeeze(row.HookNote)) {
			t.Errorf("ax help hosts lacks the row or the hook source of %s", row.Name)
		}
	}
	if licenses := commandOutput(t, call, "help", "licenses"); !strings.Contains(licenses, "Copyright (c) 2025 models.dev") {
		t.Errorf("ax help licenses lacks the models.dev notice: %q", licenses)
	}
}

// A command's help points to its guide, or shows it when they share a name.
func TestCommandHelpLeadsToItsGuide(t *testing.T) {
	call := testCLI(t)
	if out := commandOutput(t, call, "help", "awake"); !strings.Contains(out, "Guide: ax help keep-awake") {
		t.Errorf("ax help awake does not name its guide: %q", out)
	}
	out := commandOutput(t, call, "help", "reset")
	if !strings.Contains(out, "ax reset [HOST") || !strings.Contains(out, "What is disposable and what is kept, per harness") {
		t.Errorf("ax help reset lacks its syntax or its guide")
	}
	if _, err := call("help", "keep-awak"); err == nil || !strings.Contains(said(err), "keep-awake") {
		t.Errorf("a mistyped guide name is not corrected: %v", err)
	}
}

// squeeze joins words with single spaces, so wrapped text can be compared.
func squeeze(text string) string { return strings.Join(strings.Fields(text), " ") }
