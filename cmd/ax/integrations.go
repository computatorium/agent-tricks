package main

import (
	"agenttricks/internal/failure"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"agenttricks/internal/host"
	"agenttricks/internal/settings"
)

func (a app) integration(ctx context.Context, cmd string) error {
	cmd, words, handled, err := a.routeIntegration(ctx, cmd, slices.Clone(a.o.words))
	if handled || err != nil {
		return err
	}
	if h := a.o.get("host", ""); h != "" {
		if len(words) > 0 {
			return failure.New("cannot tell which harness is meant", "both --host and harness names were given").Misuse().WithHint("harness names, or --host NAME")
		}
		if _, e := host.Probe(h); e != nil {
			return e
		}
		words = []string{h}
	}
	if cmd == "doctor" {
		return a.doctor(words)
	}
	named := len(words) > 0 && !slices.Equal(words, []string{"auto"})
	words, err = expandHarnessWords(cmd, words)
	if err != nil {
		return err
	}
	targets, err := a.integrationTargets(cmd, words, named)
	if err != nil {
		return err
	}
	if a.o.has("dry-run") {
		if cmd == "uninstall" && removesEveryHost(targets) {
			return a.previewAxState(ctx)
		}
		return nil
	}
	return a.applyIntegration(ctx, cmd, targets)
}

// routeIntegration maps the skill and harness subcommands onto install,
// uninstall and doctor. handled is true when the command already ran.
func (a app) routeIntegration(ctx context.Context, cmd string, words []string) (string, []string, bool, error) {
	if cmd != "skill" && cmd != "harness" {
		return cmd, words, false, nil
	}
	if len(words) == 0 {
		if cmd == "skill" {
			a.printer().Text(host.Skill())
			return cmd, words, true, nil
		}
		return "doctor", words, false, nil
	}
	sub := words[0]
	words = words[1:]
	if cmd == "harness" && (sub == "show" || sub == "native") {
		return cmd, words, true, a.harnessSubcommand(ctx, sub, words)
	}
	switch sub {
	case "show":
		if cmd != "skill" {
			return cmd, words, true, a.showUsage(cmd)
		}
		a.printer().Text(host.Skill())
		return cmd, words, true, nil
	case "list":
		return "doctor", words, false, nil
	case "install":
		return "install", words, false, nil
	case "remove", "uninstall":
		return "uninstall", words, false, nil
	}
	return cmd, words, true, a.showUsage(cmd)
}

func (a app) harnessSubcommand(ctx context.Context, sub string, words []string) error {
	name, e := a.harnessName(words)
	if e != nil {
		return e
	}
	if sub == "native" {
		if a.o.has("dry-run") || a.o.has("json") {
			return failure.New("cannot pass --dry-run or --json to ax harness native", "its own options stop at --, and the rest goes to the harness").Misuse().WithHint("ax harness native NAME -- ARGS")
		}
		return a.native(ctx, name)
	}
	return a.hostInfo(name)
}

func (a app) doctor(words []string) error {
	var states []host.Status
	for _, h := range host.List() {
		if len(words) > 0 && !slices.Contains(words, h.Name) {
			continue
		}
		s, e := host.Probe(h.Name)
		if e != nil {
			return e
		}
		states = append(states, s)
		if !a.o.has("json") {
			if s.SkillIssue != "" {
				a.logPrinter().Print(s.Name, s.SkillIssue)
			}
			a.printer().Line("%-9s detected=%-5t cli=%-5t installed=%-5t %-12s %s", h.Name, s.Present, s.Available, s.SkillInstalled, h.SkillCommand, s.Path)
		}
	}
	for _, name := range words {
		if !slices.ContainsFunc(states, func(s host.Status) bool { return s.Name == name }) {
			return failure.UnknownValue("harness", name, harnessNames())
		}
	}
	if a.o.has("json") {
		return a.writeJSON(states)
	}
	return nil
}

// expandHarnessWords turns no words, "all" and "auto" into harness names: the
// detected ones, or every one for "all" and for uninstall.
func expandHarnessWords(cmd string, words []string) ([]string, error) {
	if len(words) != 0 && !slices.Equal(words, []string{"all"}) && !slices.Equal(words, []string{"auto"}) {
		return words, nil
	}
	all := slices.Equal(words, []string{"all"})
	var names []string
	for _, h := range host.List() {
		s, e := host.Probe(h.Name)
		if e != nil {
			return nil, e
		}
		if all || cmd == "uninstall" || s.Present {
			names = append(names, h.Name)
		}
	}
	return names, nil
}

// A disabled install is skipped during automatic discovery and reported as an
// error when the user explicitly named the harness.
func (a app) integrationTargets(cmd string, words []string, named bool) ([]string, error) {
	var targets []string
	for _, name := range words {
		s, e := host.Probe(name)
		if e != nil {
			return nil, e
		}
		if cmd == "install" {
			disabled, e := a.disabledInstall(name)
			if e != nil {
				return nil, e
			}
			if disabled != "" {
				if named {
					return nil, failure.SwitchedOff("install "+name, disabled)
				}
				a.logPrinter().Line("skipping %s: %s is disabled", name, disabled)
				a.logPrinter().Note("hint: ax enable " + disabled)
				continue
			}
			if e := host.CheckInstall(name); e != nil {
				return nil, e
			}
		}
		targets = append(targets, name)
		if a.o.has("dry-run") {
			a.printer().Print(cmd, name, s.SkillPath)
		}
	}
	return targets, nil
}

func (a app) applyIntegration(ctx context.Context, cmd string, names []string) error {
	var problems []error
	for _, name := range names {
		var paths []string
		var e error
		if cmd == "install" {
			paths, e = host.Install(name, "")
		} else {
			paths, e = host.Remove(name, "")
		}
		if len(paths) > 0 {
			a.printer().Print(name, strings.Join(paths, "\n  "))
		}
		if e != nil {
			problems = append(problems, fmt.Errorf("%s: %w", name, e))
		}
	}
	if cmd == "uninstall" && removesEveryHost(names) {
		problems = append(problems, a.removeAxState(ctx))
	}
	return errors.Join(problems...)
}

// removesEveryHost reports whether names cover every harness ax supports, which
// is what makes an uninstall a full one (R2). The count of words a user typed
// says nothing: --host codex fills the same list as the word codex.
func removesEveryHost(names []string) bool {
	return !slices.ContainsFunc(host.List(), func(h host.Info) bool { return !slices.Contains(names, h.Name) })
}

// disabledInstall returns the feature switch that blocks installing into name,
// or "" when none does.
func (a app) disabledInstall(name string) (string, error) {
	cfg, err := settings.LoadFor(a.dir, a.o.get("profile", ""), a.o.get("workflow", ""), name)
	if err != nil {
		return "", err
	}
	for _, feature := range []string{"install." + name, "harness." + name + ".install"} {
		if !cfg.Enabled(feature) {
			return feature, nil
		}
	}
	return "", nil
}
