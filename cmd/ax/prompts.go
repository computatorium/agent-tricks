package main

import (
	"agenttricks/internal/failure"
	"fmt"
	"strings"

	"agenttricks/internal/prompts"
)

func (a app) prompts() error {
	words := a.o.words
	action := words[0]
	writes := action == "set" || action == "reset"
	for flag := range a.o.values {
		if contains("project host profile", flag) || (flag == "user" && writes) || (flag == "json" && (action == "list" || action == "show")) {
			continue
		}
		return failure.New(fmt.Sprintf("cannot use --%s with ax prompt %s", flag, action), "that subcommand does not take it").Misuse().WithHint("ax help prompt")
	}
	var key string
	if len(words) > 1 {
		key = words[1]
		if err := prompts.Validate(key); err != nil {
			return err
		}
	}
	if writes {
		return a.writePrompt(action, key)
	}
	if a.o.task != nil || len(words) > 2 {
		return a.showUsage("prompt")
	}
	set, err := prompts.Load(a.dir, a.cfg.Harness)
	if err != nil {
		return err
	}
	switch action {
	case "list":
		return a.listPrompts(set, key)
	case "show":
		return a.showPrompt(set, key)
	case "diff":
		a.diffPrompts(set, key)
		return nil
	}
	return a.showUsage("prompt")
}

func (a app) writePrompt(action, key string) error {
	words := a.o.words
	var value *string
	switch action {
	case "set":
		if len(words) < 2 || a.o.task != nil && len(words) != 2 {
			return a.showUsage("prompt")
		}
		text := a.o.text()
		if a.o.task == nil {
			text = strings.Join(words[2:], " ")
		}
		value = &text
	case "reset":
		if len(words) != 2 || a.o.task != nil {
			return a.showUsage("prompt")
		}
	}
	path, err := prompts.Update(a.dir, a.o.get("host", ""), a.o.has("user"), key, value)
	if err != nil {
		return err
	}
	a.printer().Line("%s %s", action, path)
	return nil
}

func (a app) listPrompts(set prompts.Set, key string) error {
	if key != "" {
		return a.showUsage("prompt")
	}
	if a.o.has("json") {
		return a.writeJSON(set)
	}
	for _, k := range set.Keys() {
		a.printer().Line("%s\t%s", k, set[k].Source)
	}
	return nil
}

func (a app) showPrompt(set prompts.Set, key string) error {
	if key == "" {
		return a.showUsage("prompt")
	}
	entry, found := set[key]
	if !found {
		return failure.New("cannot show the prompt "+key, "it has no instructions yet").WithHint("ax prompt set %s -- TEXT", key)
	}
	if a.o.has("json") {
		return a.writeJSON(entry)
	}
	a.printer().Line("%s (%s)\n%s", key, entry.Source, strings.TrimSuffix(entry.Text, "\n"))
	return nil
}

func (a app) diffPrompts(set prompts.Set, key string) {
	keys := set.Keys()
	if key != "" {
		keys = []string{key}
	}
	defaults := prompts.Defaults()
	changed := false
	for _, k := range keys {
		current, base := set[k], defaults[k]
		if current.Text == base.Text {
			continue
		}
		a.printer().Line("--- %s (built-in)\n+++ %s (%s)", k, k, current.Source)
		for _, item := range []struct{ mark, text string }{{"-", base.Text}, {"+", current.Text}} {
			if item.text == "" {
				continue
			}
			for _, line := range strings.Split(strings.TrimSuffix(item.text, "\n"), "\n") {
				a.printer().Print(item.mark + line)
			}
		}
		changed = true
	}
	if !changed {
		a.printer().Print("Effective instructions match the built-ins.")
	}
}
