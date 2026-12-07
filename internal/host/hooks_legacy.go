package host

import (
	"encoding/json"
	"fmt"
	"strings"

	"agenttricks/internal/hook"
)

// Old receipts saved the complete installed-file digest, but no command paths.
// Replaying the old encoder against the saved original authenticates the paths
// even if unrelated user settings have changed since installation.
func verifiedLegacyCommands(spec hookSpec, host string, rec *hookFileRecord, current []byte) (map[hook.Event]string, error) {
	unverified := map[hook.Event]string{}
	doc, err := parseHookDocument(current, rec.Path)
	if err != nil {
		return nil, err
	}
	unresolved := func() (map[hook.Event]string, error) {
		return unverified, doc.legacyConflict(spec, host, rec)
	}
	if rec.Edited {
		return unresolved()
	}
	original, err := parseHookDocument(rec.Original, rec.Path)
	if err != nil {
		return nil, err
	}
	legacy := spec
	legacy.extension = false
	commands := map[hook.Event]string{}
	for _, name := range rec.Events {
		event := hook.Event(name)
		native, ok := spec.native[event]
		if !ok || commands[event] != "" {
			return unresolved()
		}
		groups, err := doc.groups(native)
		if err != nil {
			return nil, err
		}
		prior, err := original.groups(native)
		if err != nil {
			return nil, err
		}
		userGroups := map[string]int{}
		for _, group := range prior {
			userGroups[groupDigest(group)]++
		}
		var added []json.RawMessage
		for _, group := range groups {
			key := groupDigest(group)
			if userGroups[key] > 0 {
				userGroups[key]--
				continue
			}
			added = append(added, group)
		}
		command := legacyCommand(added, legacy, event, host)
		if command == "" {
			return unresolved()
		}
		if err := original.add(legacy, event, command); err != nil {
			return nil, err
		}
		commands[event] = command
	}
	if legacy.layout == flatEntries {
		if _, ok := original.top.get("version"); !ok {
			original.top.set("version", json.RawMessage("1"))
		}
	}
	replay, err := original.encode()
	if err != nil {
		return nil, err
	}
	if rec.After != digest(current) && rec.After != digest(replay) {
		// With a single candidate, replay rules out that exact replacement.
		// With several candidates it cannot say which one changed.
		if len(commands) > 1 {
			return unresolved()
		}
		return unverified, nil
	}
	return commands, nil
}

// A legacy edited receipt discarded its original and cannot prove ownership.
// Keep the receipt while a recorded event can still invoke ax.
func (d *hookDocument) legacyConflict(spec hookSpec, host string, rec *hookFileRecord) error {
	for _, name := range rec.Events {
		event := hook.Event(name)
		native, ok := spec.native[event]
		if !ok {
			continue
		}
		groups, err := d.groups(native)
		if err != nil {
			return err
		}
		suffix := " hook run " + name + " --host " + host
		for _, group := range groups {
			entries, err := commandsOf(spec.layout, group)
			if err != nil {
				return err
			}
			for _, entry := range entries {
				for _, command := range []string{entry.Command, entry.PowerShell} {
					if strings.HasSuffix(strings.TrimSpace(command), suffix) {
						return fmt.Errorf("cannot verify ownership of the %s hook in %s: the legacy receipt has no matching original; inspect the %s entries, remove the ax hook commands manually, then run ax hook off %s", name, rec.Path, native, host)
					}
				}
			}
		}
	}
	return nil
}

func legacyCommand(groups []json.RawMessage, spec hookSpec, event hook.Event, host string) string {
	var command string
	for _, group := range groups {
		entries, err := commandsOf(spec.layout, group)
		if err != nil || len(entries) != 1 {
			continue
		}
		entry := entries[0]
		text := entry.Command + entry.PowerShell
		if !strings.HasSuffix(text, " hook run "+string(event)+" --host "+host) {
			continue
		}
		// Also recognize the marked form after an interrupted receipt migration.
		spec.extension = entry.Managed
		expect, err := newGroup(spec, text)
		if err != nil || groupDigest(expect) != groupDigest(group) {
			continue
		}
		if command != "" {
			return ""
		}
		command = text
	}
	return command
}

func resolvedHookSpec(spec hookSpec, host string, rec *hookFileRecord, current []byte) (hookSpec, error) {
	spec.managed = rec
	if rec == nil || rec.Groups != nil {
		return spec, nil
	}
	commands, err := verifiedLegacyCommands(spec, host, rec, current)
	if err != nil {
		return spec, err
	}
	resolved := *rec
	resolved.Groups = make(map[string]hookGroupRecord)
	spec.managed = &resolved
	doc, err := parseHookDocument(current, rec.Path)
	if err != nil {
		return spec, err
	}
	for event, command := range commands {
		groups, err := doc.groups(spec.native[event])
		if err != nil {
			return spec, err
		}
		for _, raw := range groups {
			if legacyCommand([]json.RawMessage{raw}, spec, event, host) == command {
				resolved.Groups[spec.native[event]] = recordHookGroup(groups, raw)
				break
			}
		}
	}
	return spec, nil
}
