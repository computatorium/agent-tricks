package host

import (
	"agenttricks/internal/failure"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"agenttricks/internal/hook"
)

// hookTimeoutSeconds bounds a hook command in harnesses that support a timeout;
// `ax hook run` itself answers within 50 ms (R5).
const hookTimeoutSeconds = 5

// hookLayout is how a harness nests command hooks in its JSON file.
type hookLayout int

const (
	// matcherGroups is {"hooks": {"Event": [{"hooks": [{"type":"command",...}]}]}}.
	matcherGroups hookLayout = iota
	// flatEntries is {"version": 1, "hooks": {"event": [{"command": ...}]}}.
	flatEntries
)

// hookSpec describes one harness's hook file. Source records where the format was verified.
type hookSpec struct {
	file      func() (string, error)
	extension bool // ax owns this format and can mark entries for its event dispatcher.
	layout    hookLayout
	native    map[hook.Event]string
	note      string
	// powershell selects the explicit Windows command field in Copilot's flat layout.
	managed    *hookFileRecord
	powershell bool
	// readsOutput is true when the harness puts a hook's stdout into the model's context.
	readsOutput bool
}

func (s hookSpec) events() []hook.Event {
	var events []hook.Event
	for _, event := range hook.Events() {
		if _, ok := s.native[event]; ok {
			events = append(events, event)
		}
	}
	return events
}

func (s hookSpec) event(native string) (hook.Event, bool) {
	for event, name := range s.native {
		if name == native {
			return event, true
		}
	}
	return "", false
}

// hookBinary returns the ax executable that hooks call. Tests replace it.
var hookBinary = defaultHookBinary

func defaultHookBinary() (string, error) {
	path, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("find the ax executable: %w", err)
	}
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	}
	if strings.Contains(path, "go-build") {
		return "", failure.New("cannot install hooks", "they need an installed ax program to call, and this one was started by go run").WithHint("go run ./tools/setup install, then ax hook on")
	}
	return path, nil
}

func hookCommand(spec hookSpec, event hook.Event, host string) (string, error) {
	binary, err := hookBinary()
	if err != nil {
		return "", err
	}
	program := shellQuote(binary)
	if spec.powershell {
		// PowerShell needs the call operator and interprets both straight and curly quotes.
		escaped := strings.NewReplacer("'", "''", "‘", "‘‘", "’", "’’").Replace(binary)
		program = "& '" + escaped + "'"
	}
	return fmt.Sprintf("%s hook run %s --host %s", program, event, host), nil
}

// shellQuote quotes the binary path for the shell that runs the hook: single quotes on POSIX,
// double quotes on Windows, where backslashes are path separators and must not be escaped.
func shellQuote(path string) string {
	if runtime.GOOS == "windows" {
		return `"` + path + `"`
	}
	return "'" + strings.ReplaceAll(path, "'", `'\''`) + "'"
}

func hookSpecFor(name string) (hookSpec, string, error) {
	a, err := lookup(name)
	if err != nil {
		return hookSpec{}, "", err
	}
	if a.hooks == nil {
		return hookSpec{}, a.hookNote, nil
	}
	return *a.hooks, a.hooks.note, nil
}

// HookContext reports whether the harness feeds a hook's stdout to the model, so ax knows
// whether text it prints from a hook costs tokens. False when unknown or not verified.
func HookContext(name string) bool {
	spec, _, err := hookSpecFor(name)
	return err == nil && spec.readsOutput
}

// anyHooksInstalled reports whether ax's hooks are present in any harness.
func anyHooksInstalled() bool {
	for _, info := range List() {
		if installed, err := HookStatus(info.Name); err != nil || len(installed) != 0 {
			return true // an unreadable file may still hold hooks, so keep their state
		}
	}
	return false
}

// HookSupport lists the events ax can hook for a harness. With no events, note says why.
func HookSupport(name string) (events []hook.Event, note string) {
	spec, note, err := hookSpecFor(name)
	if err != nil {
		return nil, err.Error()
	}
	if spec.native == nil {
		return nil, note
	}
	return spec.events(), note
}

func managedHookSpec(spec hookSpec, name, path string, data []byte) (hookSpec, error) {
	spec.managed = nil
	receipt, err := readHookReceipt(name)
	if err == nil && receipt != nil {
		if rec := receipt.record(resolveLink(path)); rec != nil {
			return resolvedHookSpec(spec, name, rec, data)
		}
	}
	return spec, err
}

// HookStatus lists the events whose ax hook is currently in the harness's file.
func HookStatus(name string) (installed []hook.Event, err error) {
	spec, _, err := hookSpecFor(name)
	if err != nil || spec.native == nil {
		return nil, err
	}
	path, err := spec.file()
	if err != nil {
		return nil, err
	}
	data, _, _, err := readHookFile(path)
	if err != nil {
		return nil, err
	}
	doc, err := parseHookDocument(data, path)
	if err != nil {
		return nil, err
	}
	spec, err = managedHookSpec(spec, name, path, data)
	if err != nil {
		return nil, err
	}
	return doc.installed(spec)
}

// InstallHooks adds ax's hook for each event to the harness's hook file. It keeps the rest of the
// file in order and unescaped, records what it did in a receipt and returns one line per change.
func InstallHooks(ctx context.Context, name string, events []hook.Event, dryRun bool) (changes []string, err error) {
	spec, err := installableSpec(name, events)
	if err != nil {
		return nil, err
	}
	path, err := spec.file()
	if err != nil {
		return nil, err
	}
	path = resolveLink(path)
	if !dryRun {
		unlock, err := lockHooks(name)
		if err != nil {
			return nil, err
		}
		defer unlock()
		if err := migrateHookReceipt(spec, name); err != nil {
			return nil, err
		}
	}
	data, mode, existed, err := readHookFile(path)
	if err != nil {
		return nil, err
	}
	doc, err := parseHookDocument(data, path)
	if err != nil {
		return nil, err
	}
	spec, err = managedHookSpec(spec, name, path, data)
	if err != nil {
		return nil, err
	}
	if err := doc.checkExtensionOwnership(spec, name, path); err != nil {
		return nil, err
	}
	present, err := doc.installed(spec)
	if err != nil {
		return nil, err
	}
	added, changes, err := addMissingHooks(doc, spec, name, path, events, present)
	if err != nil {
		return nil, err
	}
	if len(added) == 0 || dryRun {
		return changes, ctx.Err()
	}
	file, err := buildHookWrite(spec, doc, path, data, mode, existed, added)
	if err != nil {
		return nil, err
	}
	if err := recordAndWriteHooks(name, file, added); err != nil {
		return nil, err
	}
	return changes, nil
}

// installableSpec returns the harness's hook spec once every event is known to be hookable.
func installableSpec(name string, events []hook.Event) (hookSpec, error) {
	spec, note, err := hookSpecFor(name)
	if err != nil {
		return spec, err
	}
	if spec.native == nil {
		return spec, failure.New("cannot install hooks into "+name, note).Wrapping(errors.ErrUnsupported).WithHint("ax help hosts")
	}
	for _, event := range events {
		if _, ok := spec.native[event]; !ok {
			return spec, failure.Newf("cannot install the "+string(event)+" hook into "+name, "%s has no such hook", name).Wrapping(errors.ErrUnsupported).WithHint("ax help hooks")
		}
	}
	return spec, nil
}

// addMissingHooks adds the hook of each event not yet present and returns those events with one
// change line each.
func addMissingHooks(doc *hookDocument, spec hookSpec, name, path string, events, present []hook.Event) (added []hook.Event, changes []string, err error) {
	for _, event := range slices.Compact(slices.Sorted(slices.Values(events))) {
		if slices.Contains(present, event) {
			continue
		}
		command, err := hookCommand(spec, event, name)
		if err != nil {
			return nil, nil, err
		}
		if err := doc.add(spec, event, command); err != nil {
			return nil, nil, err
		}
		added = append(added, event)
		changes = append(changes, fmt.Sprintf("add %s hook (%s) to %s", spec.native[event], event, path))
	}
	return added, changes, nil
}

// hookFileWrite is one hook file as it was and as ax is about to leave it.
type hookFileWrite struct {
	path          string
	before, after []byte
	edits         []hookInsertion
	groups        map[string]hookGroupRecord
	mode          os.FileMode
	existed       bool
	addedVersion  bool
}

// recordAndWriteHooks writes the receipt first and then the file, and puts the receipt back the
// way it was when the file cannot be written.
func recordAndWriteHooks(name string, file hookFileWrite, added []hook.Event) error {
	prior, err := readHookReceipt(name)
	if err != nil {
		return err
	}
	receipt := hookReceipt{Host: name}
	if prior != nil {
		receipt = prior.clone()
	}
	rec := receipt.record(file.path)
	switch {
	case rec == nil:
		receipt.Files = append(receipt.Files, hookFileRecord{Path: file.path, Existed: file.existed, Mode: uint32(file.mode),
			Dirs: missingDirs(filepath.Dir(file.path)), AddedVersion: file.addedVersion})
		rec = &receipt.Files[len(receipt.Files)-1]
	case rec.After != digest(file.before):
		// The user edited the file since the last install, so the recorded original is stale:
		// uninstall must remove ax's entries instead of restoring it.
		rec.Original, rec.Edits, rec.Edited = nil, nil, true
		rec.AddedVersion = rec.AddedVersion || file.addedVersion
	}
	for _, event := range added {
		rec.Events = append(rec.Events, string(event))
	}
	rec.Groups = maps.Clone(rec.Groups)
	if rec.Groups == nil {
		rec.Groups = make(map[string]hookGroupRecord)
	}
	maps.Copy(rec.Groups, file.groups)
	if !rec.Edited {
		rec.Edits = append(slices.Clone(rec.Edits), file.edits...)
	}
	rec.After = digest(file.after)
	if err := writeHookReceipt(receipt); err != nil {
		return err
	}
	if err := writeFileAtomic(file.path, file.after, file.mode); err != nil {
		// Put the receipt back the way it was, so a failed install keeps the earlier one.
		if prior == nil {
			return errors.Join(err, discardHookReceipt(name))
		}
		return errors.Join(err, writeHookReceipt(*prior))
	}
	return nil
}

// missingDirs lists the directories above and including dir that do not exist yet, parents first.
func missingDirs(dir string) []string {
	var missing []string
	for {
		if _, err := os.Lstat(dir); err == nil || filepath.Dir(dir) == dir {
			break
		}
		missing = append([]string{dir}, missing...)
		dir = filepath.Dir(dir)
	}
	return missing
}

func discardHookReceipt(host string) error {
	path, err := hookReceiptPath(host)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
