package main

import (
	"agenttricks/internal/failure"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"agenttricks/internal/core"
	"agenttricks/internal/settings"
)

func sharedOptions(args []string) (options, []string, error) {
	o := options{values: map[string][]string{}}
	rest := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		word := args[i]
		if word == "--" {
			rest = append(rest, args[i:]...)
			break
		}
		key, val, inline := strings.Cut(strings.TrimPrefix(word, "--"), "=")
		if !strings.HasPrefix(word, "--") || !isShared(key) {
			rest = append(rest, word)
			continue
		}
		if !inline {
			i++
			if i >= len(args) || strings.HasPrefix(args[i], "--") {
				return o, nil, failure.MissingValue(key, sharedPlaceholder(key))
			}
			val = args[i]
		}
		o.values[key] = []string{val}
	}
	return o, rest, nil
}
func positionalShapeCommand(word string) bool {
	if !core.LooksLikeShape(word) {
		return false
	}
	_, err := core.ParseShape(word)
	return err == nil || strings.ContainsAny(word, "0123456789")
}

func expandCommand(cwd string, args, shared []string, defaultHost string, aliasOnly bool, table []*command) ([]string, error) {
	seen := map[string]bool{}
	for {
		cmd := args[0]
		if folded := strings.ToLower(strings.TrimSpace(cmd)); folded != cmd && findIn(table, folded) != nil {
			cmd = folded
			args = append([]string{cmd}, args[1:]...)
		}
		// Preserve a leading invocation scope across chained aliases, including
		// aliases with their own task separator.
		scoped := args
		if len(shared) > 0 {
			scoped = slices.Concat(args[:1], shared, args[1:])
		}
		isCommand := findIn(table, cmd) != nil
		if isCommand || positionalShapeCommand(cmd) {
			if aliasOnly && len(seen) == 0 {
				return []string{}, nil
			}
			if isCommand {
				return scoped, nil
			}
			return append([]string{"plan"}, scoped...), nil
		}
		if seen[cmd] {
			return nil, failure.New(fmt.Sprintf("cannot expand the abbreviation %q", cmd), "it leads back to itself").WithHint("ax alias remove %s", cmd)
		}
		scope, tail, err := sharedOptions(scoped[1:])
		if err != nil {
			return nil, err
		}
		shared = sharedScope(scope)
		args = append([]string{cmd}, tail...)
		seen[cmd] = true
		prefix, err := abbreviation(cwd, cmd, defaultHost, scope)
		if err != nil {
			return nil, err
		}
		if len(prefix) == 0 {
			if aliasOnly && len(seen) == 1 {
				return []string{}, nil
			}
			return nil, unknownCommand(cmd, table)
		}
		presetScope, target, err := splitSharedPrefix(prefix)
		if err != nil {
			return nil, fmt.Errorf("abbreviation %s: %w", cmd, err)
		}
		if len(target) == 0 {
			return nil, failure.New(fmt.Sprintf("cannot expand the abbreviation %q", cmd), "it names no command").WithHint("ax alias remove %s", cmd)
		}
		args = slices.Concat(target[:1], presetScope, target[1:], args[1:])
	}
}

// sharedScope keeps shared options out of the tail so a later alias's task
// separator cannot turn scope flags into task arguments.
func sharedScope(scope options) []string {
	var shared []string
	for _, spec := range sharedFlags {
		if scope.has(spec.name) {
			shared = append(shared, "--"+spec.name+"="+scope.get(spec.name, ""))
		}
	}
	return shared
}

// abbreviation is the words the abbreviation cmd stands for in the settings
// of the scope's project, or none when it is not one.
func abbreviation(cwd, cmd, defaultHost string, scope options) ([]string, error) {
	dir, err := projectDirectory(scope, cwd)
	if err != nil {
		return nil, err
	}
	cfg, err := settings.LoadFor(dir, scope.get("profile", ""), "", scope.get("host", defaultHost))
	if err != nil {
		return nil, err
	}
	raw := cfg.Abbreviations[cmd]
	if !strings.HasPrefix(raw, "[") {
		return strings.Fields(raw), nil
	}
	var prefix []string
	if err = json.Unmarshal([]byte(raw), &prefix); err != nil {
		return nil, fmt.Errorf("abbreviation %s: %w", cmd, err)
	}
	return prefix, nil
}

// alias saves, lists, removes and resolves command abbreviations. --project
// and --profile say where to save; --host stays part of the abbreviation, so
// ax alias rr plan .x2 review --host codex keeps the host.
func (e *env) alias(ctx context.Context, o options) error {
	args := o.raw
	if len(args) > 1 && args[0] == "resolve" && args[1] == "--default-host" {
		return e.resolveAlias(args)
	}
	words, user := splitAliasArgs(args)
	cfg, err := e.config()
	if err != nil {
		return err
	}
	if !cfg.Enabled("alias") {
		return switchedOff("alias")
	}
	if len(words) == 0 {
		e.ui.JSON(cfg.Abbreviations)
		return e.ui.Err()
	}
	if len(words) == 2 && words[0] == "remove" {
		if _, found := cfg.Abbreviations[words[1]]; !found {
			return failure.New(fmt.Sprintf("cannot remove the abbreviation %q", words[1]), "no abbreviation has that name").WithHint("ax config show lists them as abbreviation.NAME")
		}
		return settings.UnsetContext(ctx, e.dir, e.profile, "abbreviation."+words[1], user)
	}
	if len(words) > 1 && words[1] == "--" {
		words = slices.Delete(words, 1, 2)
	}
	if len(words) < 2 {
		return failure.WrongArguments("alias", "alias "+firstSyntax(e.cmd.usage))
	}
	name := words[0]
	if findIn(e.table, name) != nil || positionalShapeCommand(name) {
		return failure.New(fmt.Sprintf("cannot name an abbreviation %q", name), "that name is reserved").Misuse()
	}
	if err := e.checkTarget(name, words[1:], cfg); err != nil {
		return err
	}
	encoded, err := json.Marshal(words[1:])
	if err != nil {
		return err
	}
	return settings.WriteContext(ctx, e.dir, e.profile, "abbreviation."+name, string(encoded), user)
}

// checkTarget refuses an abbreviation that would not run, so the mistake shows
// when it is made and not the first time the abbreviation is used.
func (e *env) checkTarget(name string, target []string, cfg settings.Config) error {
	_, words, err := splitSharedPrefix(target)
	if err != nil || len(words) == 0 {
		return failure.New("cannot set the abbreviation "+name, "it needs a command to run").Misuse().WithHint("ax alias %s plan .x2 review", name)
	}
	first := words[0]
	if first == "--" {
		return failure.New("cannot set the abbreviation "+name, "a command must come before --").Misuse().WithHint("ax alias %s plan .x2 review", name)
	}
	_, known := cfg.Abbreviations[first]
	if first == name || findIn(e.table, first) == nil && !positionalShapeCommand(first) && !known {
		return fmt.Errorf("abbreviation %s: %w", name, unknownCommand(first, e.table))
	}
	return nil
}

func (e *env) resolveAlias(args []string) error {
	if len(args) < 5 || args[2] == "" || args[3] != "--" {
		return failure.WrongArguments("alias resolve", "alias resolve --default-host HOST -- COMMAND [ARG ...]")
	}
	prefix, command, err := splitSharedPrefix(args[4:])
	if err != nil {
		return err
	}
	if len(command) == 0 {
		return failure.WrongArguments("alias resolve", "alias resolve --default-host HOST -- COMMAND [ARG ...]")
	}
	argv, err := expandCommand(e.cwd, command, prefix, args[2], true, e.table)
	if err != nil {
		return err
	}
	e.ui.JSON(argv)
	return e.ui.Err()
}

// splitAliasArgs removes the scope flags (--project, --profile) and a --user
// that sits in option position, before the target command. A --user later in
// the line belongs to the target.
func splitAliasArgs(args []string) (words []string, user bool) {
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			return append(words, args[i:]...), user
		}
		name, _, inline := strings.Cut(strings.TrimPrefix(arg, "--"), "=")
		switch {
		case strings.HasPrefix(arg, "--") && (name == "project" || name == "profile"):
			if !inline {
				i++
			}
		case arg == "--user" && len(words) <= optionPosition(words):
			user = true
		default:
			words = append(words, arg)
		}
	}
	return words, user
}

// optionPosition is how many words may precede a --user flag: the name for a
// definition, and "remove NAME" for a removal.
func optionPosition(words []string) int {
	if len(words) > 0 && words[0] == "remove" {
		return 2
	}
	return 1
}
