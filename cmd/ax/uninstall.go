package main

import (
	"context"

	"agenttricks/internal/uninstall"
)

var uninstallFlags = []flagSpec{
	{"keep-config", "", "Keep your ax settings file"},
	{"delete-backups", "", "Also delete reset backups, the only copy of what a reset cleared"},
	{"delete-accounts", "", "Also delete the account directories ax account made, with their logins and history"},
}

// axStateOptions are the uninstall choices the command line made.
func (a app) axStateOptions() uninstall.Options {
	return uninstall.Options{
		KeepConfig: a.o.has("keep-config"), DeleteBackups: a.o.has("delete-backups"), DeleteAccounts: a.o.has("delete-accounts"),
		DeleteCommand: "ax uninstall --delete-backups",
		Report:        func(line string) { a.printer().Line("%s", line) },
	}
}

// removeAxState undoes what ax created beyond the integrations (R2). It runs
// only when every harness is being removed.
func (a app) removeAxState(ctx context.Context) error {
	return uninstall.State(ctx, a.axStateOptions())
}

// previewAxState lists what a full uninstall would do to accounts, the part of
// it that deletes secrets and cannot be undone.
func (a app) previewAxState(ctx context.Context) error {
	lines, err := uninstall.PreviewAccounts(ctx, a.axStateOptions())
	for _, line := range lines {
		a.printer().Line("%s", line)
	}
	return err
}
