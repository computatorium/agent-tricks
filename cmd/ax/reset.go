package main

import (
	"agenttricks/internal/failure"
	"context"
	"fmt"
	"os"
	"runtime"
	"slices"
	"strings"
	"time"

	"agenttricks/internal/process"
	"agenttricks/internal/reset"
	"agenttricks/internal/ui"
)

var resetCommand = command{
	name:     "reset",
	category: categorySystem,
	summary:  "Clear a harness's memory, settings, plugins, caches and history.",
	usage:    "[HOST ...|all] [--what LIST] [--apply] [--no-backup] [--force] | undo [BACKUP] | backups",
	flags: []flagSpec{
		{"what", "LIST", "Categories to clear: memory, settings, plugins, cache, history (default all)"},
		{"apply", "", "Clear the listed paths; without it reset only previews"},
		{"no-backup", "", "Do not keep a backup to undo from"},
		{"force", "", "Apply even though the harness is running"},
		{"json", "", "Write JSON"},
	},
	run: runReset,
}

func runReset(ctx context.Context, e *env, o options) error {
	cfg, err := e.config()
	if err != nil {
		return err
	}
	manager := reset.DefaultManager(cfg.OptionInt("reset.backups"))
	words := o.words
	if len(words) > 0 {
		switch words[0] {
		case "backups":
			return resetBackups(e, o, manager)
		case "undo":
			id := ""
			if len(words) > 1 {
				id = words[1]
			}
			return resetUndo(ctx, e, o, manager, id)
		}
	}
	return resetPlan(ctx, e, o, manager, words)
}

func resetTargets(e *env, words []string) ([]string, error) {
	switch {
	case slices.Contains(words, "all"):
		if len(words) != 1 {
			return nil, failure.New("cannot select reset targets", "all must be used on its own").Misuse().WithHint("ax reset all")
		}
		return reset.Names(), nil
	case len(words) > 0:
		return words, nil
	case e.host != "":
		return []string{e.host}, nil
	}
	return nil, failure.New("cannot tell which harness to reset", "none was named; the names are "+strings.Join(reset.Names(), ", ")+" and all").Misuse().WithHint("ax reset all previews everything and changes nothing")
}

func resetEnv() (reset.Env, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return reset.Env{}, fmt.Errorf("find home directory: %w", err)
	}
	return reset.Env{Home: home, GOOS: reset.OS(runtime.GOOS), Getenv: os.Getenv}, nil
}

func resetPlan(ctx context.Context, e *env, o options, manager *reset.Manager, words []string) error {
	names, err := resetTargets(e, words)
	if err != nil {
		return err
	}
	if o.has("what") && strings.TrimSpace(strings.ReplaceAll(o.get("what", ""), ",", "")) == "" {
		return failure.New("cannot select reset categories", "--what requires a category").Misuse().WithHint("ax help reset")
	}
	categories, err := reset.ParseCategories(o.get("what", ""))
	if err != nil {
		return err
	}
	env, err := resetEnv()
	if err != nil {
		return err
	}
	// Files that may hold credentials are cleared only when the user names
	// the settings category; the default (no --what) keeps them.
	var opts []reset.PreviewOption
	if o.has("what") && slices.Contains(categories, reset.CategorySettings) {
		opts = append(opts, reset.IncludeSensitive())
	}
	plan, err := reset.Preview(env, names, categories, opts...)
	if err != nil {
		return err
	}
	running := reset.Running(ctx, reset.OS(runtime.GOOS), resetRunner, names)
	apply := o.has("apply")
	if apply && len(running) > 0 && !o.has("force") {
		return failure.New("cannot clear a running harness", strings.Join(running, ", ")+" is running").WithHint("close it, or add --force")
	}
	if !apply {
		printResetPlan(e, o, plan, running)
		return nil
	}
	backup, err := manager.Apply(ctx, plan, !o.has("no-backup"))
	if err != nil {
		return err
	}
	if o.has("json") {
		e.ui.JSON(map[string]any{"cleared": plan.Clear, "backup": backup.ID})
		return nil
	}
	e.ui.Status(ui.StateOK, fmt.Sprintf("cleared %d paths (%s)", len(plan.Clear), resetSize(plan.Total())))
	if backup.ID != "" {
		e.ui.Line("backup %s; ax reset undo restores it", backup.ID)
	} else if len(plan.Clear) > 0 {
		e.ui.Line("no backup was kept; this cannot be undone")
	}
	return nil
}

func resetRunner(ctx context.Context, argv []string) ([]byte, error) {
	return process.Output(ctx, process.Command(ctx, argv[0], argv[1:]...))
}

func printResetPlan(e *env, o options, plan reset.Plan, running []string) {
	if o.has("json") {
		e.ui.JSON(map[string]any{"clear": plan.Clear, "kept": plan.Kept, "unverified": plan.Unverified, "running": running, "bytes": plan.Total()})
		return
	}
	if len(running) > 0 {
		e.ui.Note("running now: " + strings.Join(running, ", ") + " (close it before --apply)")
	}
	rows := make([][]string, 0, len(plan.Clear))
	for _, item := range plan.Clear {
		rows = append(rows, []string{item.Harness, string(item.Category), resetSize(item.Size), item.Path, string(item.Source)})
	}
	if len(rows) > 0 {
		e.ui.Table([]string{"harness", "category", "size", "path", "source"}, rows)
	}
	for _, item := range plan.Kept {
		e.ui.Line("keep  %s  (%s)", item.Path, item.Note)
	}
	for _, text := range plan.Unverified {
		e.ui.Line("skip  %s", text)
	}
	e.ui.Line("preview: %d paths, %s. Add --apply to clear them (a backup is kept for ax reset undo).", len(plan.Clear), resetSize(plan.Total()))
}

func resetBackups(e *env, o options, manager *reset.Manager) error {
	backups, err := manager.List()
	if err != nil {
		return err
	}
	if o.has("json") {
		e.ui.JSON(backups)
		return nil
	}
	rows := make([][]string, 0, len(backups))
	for _, b := range backups {
		var size int64
		for _, item := range b.Items {
			size += item.Size
		}
		rows = append(rows, []string{b.ID, b.Created.Local().Format(time.DateTime), fmt.Sprint(len(b.Items)), resetSize(size)})
	}
	if len(rows) == 0 {
		e.ui.Line("no reset backups")
		return nil
	}
	e.ui.Table([]string{"backup", "created", "paths", "size"}, rows)
	return nil
}

// resetUndo refuses while a harness whose files the backup holds is running,
// as --apply does, unless --force.
func resetUndo(ctx context.Context, e *env, o options, manager *reset.Manager, id string) error {
	if !o.has("force") {
		if running := runningForBackup(ctx, manager, id); len(running) > 0 {
			return failure.New("cannot restore under a running harness", strings.Join(running, ", ")+" is running").WithHint("close it, or add --force")
		}
	}
	b, err := manager.Undo(ctx, id)
	if err != nil {
		return err
	}
	e.ui.Status(ui.StateOK, fmt.Sprintf("restored %d paths from backup %s", len(b.Items), b.ID))
	return nil
}

// resetSize writes a byte count in the largest unit that keeps it short.
func resetSize(n int64) string {
	units := []string{"B", "KB", "MB", "GB", "TB"}
	f, i := float64(n), 0
	for f >= 1024 && i < len(units)-1 {
		f /= 1024
		i++
	}
	if i == 0 {
		return fmt.Sprintf("%d B", n)
	}
	return fmt.Sprintf("%.1f %s", f, units[i])
}

// runningForBackup names the harnesses with a live process among those the
// backup (the newest when id is empty) came from; a backup that predates the
// recorded harness name checks every harness.
func runningForBackup(ctx context.Context, manager *reset.Manager, id string) []string {
	backups, err := manager.List()
	if err != nil {
		return nil // Undo reports the same failure
	}
	for _, b := range backups {
		if id != "" && b.ID != id {
			continue
		}
		var names []string
		for _, item := range b.Items {
			if item.Harness == "" {
				names = reset.Names()
				break
			}
			if !slices.Contains(names, item.Harness) {
				names = append(names, item.Harness)
			}
		}
		return reset.Running(ctx, reset.OS(runtime.GOOS), resetRunner, names)
	}
	return nil
}
