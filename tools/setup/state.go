package main

import (
	"context"
	"fmt"
	"os"
	"time"

	teardown "agenttricks/internal/uninstall"
)

// stateOptions are the uninstall choices, the same three `ax uninstall` takes.
type stateOptions struct {
	keepConfig, deleteBackups, deleteAccounts bool
}

// removeAxState undoes what ax created beyond the integrations (R2), by the
// same rules as ax uninstall.
func removeAxState(opts stateOptions) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return teardown.State(ctx, teardown.Options{
		KeepConfig: opts.keepConfig, DeleteBackups: opts.deleteBackups, DeleteAccounts: opts.deleteAccounts,
		DeleteCommand: "go run ./tools/setup uninstall --delete-backups",
		Report:        func(line string) { fmt.Fprintln(os.Stdout, line) },
	})
}
