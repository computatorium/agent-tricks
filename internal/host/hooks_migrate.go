package host

import (
	"bytes"
	"errors"
	"os"

	"agenttricks/internal/hook"
)

// migrateHookReceipt replaces legacy full-file originals with reversible
// insertions. Rebuild unchanged files from the original so its formatting can
// still be restored. For an edited file, migrate only attributable hooks.
func migrateHookReceipt(spec hookSpec, host string) error {
	receipt, err := readHookReceipt(host)
	if err != nil || receipt == nil {
		return err
	}
	var writes []hookFileWrite
	changed := false
	for i := range receipt.Files {
		rec := &receipt.Files[i]
		if rec.Groups != nil {
			continue
		}
		changed = true
		file, err := migrateHookFile(spec, host, rec)
		if err != nil {
			return err
		}
		if file != nil {
			writes = append(writes, *file)
		}
	}
	if !changed {
		return nil
	}
	for i, file := range writes {
		if err := writeFileAtomic(file.path, file.after, file.mode); err != nil {
			return errors.Join(err, rollbackHookWrites(writes[:i]))
		}
	}
	if err := writeHookReceipt(*receipt); err != nil {
		return errors.Join(err, rollbackHookWrites(writes))
	}
	return nil
}

func rollbackHookWrites(writes []hookFileWrite) error {
	var errs []error
	for _, file := range writes {
		errs = append(errs, writeFileAtomic(file.path, file.before, file.mode))
	}
	return errors.Join(errs...)
}

func migrateHookFile(spec hookSpec, host string, rec *hookFileRecord) (*hookFileWrite, error) {
	current, mode, exists, err := readHookFile(rec.Path)
	if err != nil {
		return nil, err
	}
	if !exists {
		rec.Original = nil
		rec.Edited = true
		rec.Groups = map[string]hookGroupRecord{}
		return nil, nil
	}
	commands, err := verifiedLegacyCommands(spec, host, rec, current)
	if err != nil {
		return nil, err
	}
	if len(commands) == 0 {
		rec.Original = nil
		rec.Edited = true
		rec.Events = nil
		rec.Groups = map[string]hookGroupRecord{}
		return nil, nil
	}
	file, err := rebuildLegacyHooks(spec, rec, rec.Original, mode, commands)
	if err != nil {
		return nil, err
	}
	if rec.After != digest(current) && !bytes.Equal(current, file.after) {
		doc, err := parseHookDocument(current, rec.Path)
		if err != nil {
			return nil, err
		}
		spec, err = resolvedHookSpec(spec, host, rec, current)
		if err != nil {
			return nil, err
		}
		if _, err := doc.remove(spec); err != nil {
			return nil, err
		}
		rec.Edited = true
		baseline, err := doc.encode()
		if err != nil {
			return nil, err
		}
		file, err = rebuildLegacyHooks(spec, rec, baseline, mode, commands)
		if err != nil {
			return nil, err
		}
	}
	rec.Original = nil
	rec.Edits, rec.Groups = file.edits, file.groups
	rec.After = digest(file.after)
	if bytes.Equal(current, file.after) {
		return nil, nil
	}
	file.before = current
	return &file, nil
}

func rebuildLegacyHooks(spec hookSpec, rec *hookFileRecord, original []byte, mode os.FileMode, commands map[hook.Event]string) (hookFileWrite, error) {
	doc, err := parseHookDocument(original, rec.Path)
	if err != nil {
		return hookFileWrite{}, err
	}
	var added []hook.Event
	for _, name := range rec.Events {
		event := hook.Event(name)
		if err := doc.add(spec, event, commands[event]); err != nil {
			return hookFileWrite{}, err
		}
		added = append(added, event)
	}
	return buildHookWrite(spec, doc, rec.Path, original, mode, rec.Existed, added)
}

// When integration updates replace an extension, its already enabled hooks
// must acquire the marker the new dispatcher reads.
func migrateExtensionHooks(a adapter) error {
	if a.hooks == nil || !a.hooks.extension {
		return nil
	}
	receipt, err := readHookReceipt(a.Name)
	if err != nil || receipt == nil {
		return err
	}
	for _, file := range receipt.Files {
		if file.Groups != nil {
			continue
		}
		unlock, err := lockHooks(a.Name)
		if err != nil {
			return err
		}
		defer unlock()
		return migrateHookReceipt(*a.hooks, a.Name)
	}
	return nil
}
