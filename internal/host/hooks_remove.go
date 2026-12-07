package host

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
)

// RemoveHooks removes a harness's ax hooks from its current and recorded files.
// An unchanged recorded file is restored byte for byte, or removed if ax created it.
func RemoveHooks(ctx context.Context, name string, dryRun bool) (changes []string, err error) {
	changes, err = removeHooks(ctx, name, dryRun)
	if err == nil && !dryRun {
		// Clean idle locks and unused hook state after removal.
		err = CleanState()
	}
	return changes, err
}

func removeHooks(ctx context.Context, name string, dryRun bool) (changes []string, err error) {
	spec, _, err := hookSpecFor(name)
	if err != nil || spec.native == nil {
		return nil, err
	}
	current, err := spec.file()
	if err != nil {
		return nil, err
	}
	if !dryRun {
		unlock, err := lockHooks(name)
		if err != nil {
			return nil, err
		}
		defer unlock()
	}
	receipt, err := readHookReceipt(name) // after the lock: an install may have just written it
	if err != nil {
		return nil, err
	}
	paths := []string{resolveLink(current)}
	if receipt != nil {
		for _, file := range receipt.Files {
			if !slices.Contains(paths, file.Path) {
				paths = append(paths, file.Path)
			}
		}
	}
	var problems []error
	updated := false
	for _, path := range paths {
		var rec *hookFileRecord
		if receipt != nil {
			rec = receipt.record(path)
		}
		done, fileChanges, err := removeHooksFrom(spec, name, path, rec, dryRun)
		changes = append(changes, fileChanges...)
		if err != nil {
			problems = append(problems, err)
		} else if done && rec != nil && !dryRun {
			updated = true
			receipt.forget(path)
		}
	}
	if dryRun {
		return changes, errors.Join(append(problems, ctx.Err())...)
	}
	if receipt != nil && len(problems) != 0 && len(receipt.Files) != 0 {
		// Keep the records of files that could not be cleaned so a later uninstall retries them.
		if updated {
			problems = append(problems, writeHookReceipt(*receipt))
		}
		return changes, errors.Join(problems...)
	}
	return changes, errors.Join(append(problems, discardHookReceipt(name))...)
}

// removeHooksFrom removes ax's hooks from one file and reports whether its record is finished.
func removeHooksFrom(spec hookSpec, name, path string, rec *hookFileRecord, dryRun bool) (bool, []string, error) {
	data, mode, existed, err := readHookFile(path)
	if err != nil {
		return false, nil, err
	}
	doc, err := parseHookDocument(data, path)
	if err != nil {
		return false, nil, err
	}
	spec, err = resolvedHookSpec(spec, name, rec, data)
	if err != nil {
		return false, nil, err
	}
	if err := doc.checkExtensionOwnership(spec, name, path); err != nil {
		return false, nil, err
	}
	present, err := doc.installed(spec)
	if err != nil {
		return false, nil, err
	}
	var changes []string
	for _, event := range present {
		changes = append(changes, fmt.Sprintf("remove %s hook (%s) from %s", spec.native[event], event, path))
	}
	if dryRun {
		return false, changes, nil
	}
	if len(present) != 0 {
		if err := restoreHookFile(doc, spec, name, rec, path, data, existed, mode); err != nil {
			return false, nil, err
		}
	}
	if rec != nil {
		for _, dir := range slices.Backward(rec.Dirs) {
			// os.Remove refuses a directory that gained content, which is the safe outcome.
			if err := os.Remove(dir); err != nil && !errors.Is(err, os.ErrNotExist) {
				break
			}
		}
	}
	return true, changes, nil
}

func restoreHookFile(doc *hookDocument, spec hookSpec, name string, rec *hookFileRecord, path string, data []byte, existed bool, mode os.FileMode) error {
	if rec != nil && !rec.Edited && rec.After == digest(data) {
		if !rec.Existed {
			return os.Remove(path)
		}
		for _, edit := range slices.Backward(rec.Edits) {
			var err error
			data, err = edit.undo(data)
			if err != nil {
				return err
			}
		}
		if rec.Original != nil || len(rec.Edits) == 0 {
			data = rec.Original
		} // Legacy receipts stored the whole file.
		return writeFileAtomic(path, data, os.FileMode(rec.Mode))
	}
	if _, err := doc.remove(spec); err != nil {
		return err
	}
	if rec != nil && rec.AddedVersion && len(doc.hooks.keys) == 0 {
		if raw, ok := doc.top.get("version"); ok && string(bytes.TrimSpace(raw)) == "1" {
			doc.top.delete("version")
		}
	}
	if rec != nil && !rec.Existed && len(doc.hooks.keys) == 0 && len(doc.top.keys) == 0 {
		return os.Remove(path)
	}
	out, err := doc.encode()
	if err != nil {
		return err
	}
	return writeFileAtomic(path, out, mode)
}
