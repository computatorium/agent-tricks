package main

import (
	"agenttricks/internal/failure"
	"context"
	"fmt"
	"strings"

	"agenttricks/internal/catalog"
	"agenttricks/internal/settings"
)

func (a app) settings(ctx context.Context, cmd string) error {
	words := a.o.words
	sub := "show"
	if len(words) > 0 {
		sub = words[0]
	}
	if a.o.has("host") && a.o.has("workflow") && (cmd == "enable" || cmd == "disable" || contains("set unset", sub)) {
		return failure.New("cannot scope the setting", "both --host and --workflow were given, and a setting has one scope").Misuse().WithHint("--host NAME or --workflow NAME")
	}
	switch cmd {
	case "enable", "disable":
		if len(words) != 1 {
			return a.showUsage(cmd)
		}
		if err := a.checkFeature(words[0]); err != nil {
			return err
		}
		return a.setSetting(ctx, "feature."+words[0], fmt.Sprint(cmd == "enable"))
	case "profile":
		return a.profileCommand(cmd, sub)
	case "config":
		return a.configCommand(ctx, cmd, sub)
	}
	return a.showUsage(cmd)
}

// scopedKey puts a key under the harness or workflow the user named, unless
// it already names one.
func (a app) scopedKey(key string) string {
	if strings.HasPrefix(key, "harness.") || strings.HasPrefix(key, "workflow.") || strings.HasPrefix(key, "override.") {
		return key
	}
	if a.o.has("host") {
		return "harness." + a.o.get("host", "") + "." + key
	}
	if a.o.has("workflow") {
		return "workflow." + a.o.get("workflow", "") + "." + key
	}
	return key
}

func (a app) setSetting(ctx context.Context, key, value string) error {
	key = a.scopedKey(key)
	if err := settings.WriteContext(ctx, a.dir, a.o.get("profile", ""), key, value, a.o.has("user")); err != nil {
		return err
	}
	a.printer().Print(key, "=", value)
	return nil
}

func (a app) profileCommand(cmd, sub string) error {
	if sub == "list" {
		p, e := settings.Profiles(a.dir)
		if e != nil {
			return e
		}
		if a.o.has("json") {
			return a.writeJSON(p)
		}
		a.printer().Print(strings.Join(p, "\n"))
		return nil
	}
	if sub != "show" {
		return a.showUsage(cmd)
	}
	return a.writeJSON(a.cfg)
}

func (a app) configCommand(ctx context.Context, cmd, sub string) error {
	words := a.o.words
	switch sub {
	case "keys":
		if len(words) != 1 {
			return a.showUsage(cmd)
		}
		if a.o.has("json") {
			return a.writeJSON(settings.Groups())
		}
		a.printSettingGroups()
		return nil
	case "get":
		if len(words) != 2 {
			return a.showUsage(cmd)
		}
		return a.configGet(words[1])
	case "unset":
		if len(words) != 2 {
			return a.showUsage(cmd)
		}
		return settings.UnsetContext(ctx, a.dir, a.o.get("profile", ""), a.scopedKey(words[1]), a.o.has("user"))
	case "set":
		if len(words) != 3 {
			return a.showUsage(cmd)
		}
		return a.setSetting(ctx, words[1], words[2])
	case "path":
		p, e := settings.Path(a.dir, a.o.has("user"))
		if e == nil {
			a.printer().Print(p)
		}
		return e
	case "show":
		return a.configShow()
	}
	return a.showUsage(cmd)
}

func (a app) configGet(key string) error {
	var models []catalog.Model
	if settings.UsesModels(key) {
		var err error
		models, err = a.inventoryModels()
		if err != nil {
			return err
		}
	}
	v, e := a.cfg.Inspect(key, models)
	if e != nil {
		return e
	}
	if a.o.has("json") {
		return a.writeJSON(v)
	}
	a.printer().Line("%s = %v\nSource  %s\nValues  %s", v.Key, v.Value, v.Source, v.Values)
	if v.Native != "" {
		a.printer().Print("Native ", v.Native)
	}
	return nil
}

func (a app) configShow() error {
	entries := a.cfg.Entries()
	if a.o.has("json") {
		return a.writeJSON(entries)
	}
	rows := make([][]string, len(entries))
	for i, entry := range entries {
		rows[i] = []string{entry.Name, entry.Value}
		if a.o.has("explain") {
			rows[i] = append(rows[i], entry.Source)
		}
	}
	a.printer().Table(nil, rows)
	return a.printer().Err()
}

// printSettingGroups lists the registered settings by category.
func (a app) printSettingGroups() {
	p := a.printer()
	for i, group := range settings.Groups() {
		if i > 0 {
			p.Line("")
		}
		p.Heading(group.Category)
		rows := make([][]string, len(group.Specs))
		for j, spec := range group.Specs {
			accepts := string(spec.Kind)
			if len(spec.Values) > 0 {
				accepts = strings.Join(spec.Values, "|")
			}
			rows[j] = []string{spec.Name, accepts, spec.Meaning}
		}
		p.Table(nil, rows)
	}
}
