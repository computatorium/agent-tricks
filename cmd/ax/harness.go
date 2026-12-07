package main

import (
	"agenttricks/internal/failure"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"

	"agenttricks/internal/catalog"
	"agenttricks/internal/host"
	"agenttricks/internal/process"
	"agenttricks/internal/settings"
	"agenttricks/internal/ui"
)

type nativeExit struct{ code int }

func (e nativeExit) Error() string { return fmt.Sprintf("host exited with status %d", e.code) }
func (a app) harnessName(words []string) (string, error) {
	if len(words) > 1 || len(words) == 1 && a.o.has("host") {
		return "", failure.New("cannot tell which harness is meant", "more than one was named").Misuse().WithHint("one harness name, or --host NAME")
	}
	if len(words) == 1 {
		return words[0], nil
	}
	return a.o.get("host", a.cfg.Harness), nil
}
func (a app) native(ctx context.Context, name string) error {
	if !a.cfg.Enabled("harness." + name + ".native") {
		return switchedOff("harness." + name + ".native")
	}
	native := false
	for _, h := range host.List() {
		if name == h.Name {
			native = true
			break
		}
	}
	if !native && len(a.o.words) != 2 && !a.o.has("host") {
		return failure.New("cannot launch "+name, "ax has no integration for it and no program was named").Misuse().WithHint("ax harness native NAME -- ARGS; ax harness list shows the names")
	}
	if !validCommandName(name) {
		return failure.UnknownValue("harness", name, harnessNames())
	}
	lookup := exec.LookPath
	if native {
		lookup = host.Executable
	}
	binary, err := lookup(name)
	if err != nil {
		return err
	}
	// Through internal/process so the whole tree stops with ax, and with the
	// terminal handed to the child so an interactive harness can read it.
	ctx = passthroughContext(ctx)
	cmd := process.Command(ctx, binary, host.CommandArgs(name, binary, a.o.task)...)
	cmd.Dir = a.dir
	cmd.Stdin = os.Stdin
	cmd.Stdout = a.out
	cmd.Stderr = a.log
	giveTerminal(cmd)
	if err = process.Start(cmd); err != nil {
		return err
	}
	defer passthroughEnd(cmd)()
	if err = process.Wait(ctx, cmd); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() > 0 {
			return nativeExit{exit.ExitCode()}
		}
	}
	return err
}
func (a app) hostInfo(name string) error {
	s, err := host.Probe(name)
	if err != nil {
		return err
	}
	cfg, err := settings.LoadFor(a.dir, a.cfg.Profile, "", name)
	if err != nil {
		return err
	}
	if a.o.has("json") {
		return a.writeJSON(struct {
			Host     host.Status     `json:"host"`
			Defaults settings.Config `json:"defaults"`
		}{s, cfg})
	}
	dot := a.printer().Glyph(ui.GlyphDot)
	a.printer().Print(s.Name, dot, s.Description)
	a.printer().Print("Chat       ", s.SkillCommand)
	a.printer().Print("Executable ", s.Path)
	if s.DesktopPath != "" {
		a.printer().Print("Desktop    ", s.DesktopPath)
	}
	a.printer().Print("Skill      ", s.SkillPath)
	if s.SkillIssue != "" {
		a.printer().Print("Skill issue", s.SkillIssue)
	}
	if err := a.showHostWorkers(s, cfg, dot); err != nil {
		return err
	}
	a.printer().Line("Native help ax harness native %s -- --help", name)
	return nil
}

func (a app) showHostWorkers(s host.Status, cfg settings.Config, dot string) error {
	if s.RunNote != "" {
		a.printer().Print("Workers     ", s.RunNote)
		return nil
	}
	write := "returns a patch from a read-only session"
	if s.WorkspaceWrite {
		write = "isolated writable workspace"
	}
	a.printer().Line("Workers     %s\nProvider    %s", write, cfg.Provider)
	a.cfg = cfg
	models, err := a.inventoryModels()
	if err != nil {
		return err
	}
	for _, role := range catalog.Roles() {
		m, err := catalog.Resolve(role, cfg.RoleOptions(role, models))
		if err != nil {
			return err
		}
		effort := m.NativeEffort
		if effort == "" {
			effort = "endpoint default"
		}
		a.printer().Line("%-12s %s/%s %s %s", role, m.Route, m.ID, dot, effort)
	}
	return nil
}

// harnessNames are the names of the adapter table, for messages.
func harnessNames() []string {
	names := make([]string, len(host.List()))
	for i, info := range host.List() {
		names[i] = info.Name
	}
	return names
}
