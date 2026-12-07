package uninstall

import (
	"context"
	"fmt"

	"agenttricks/internal/login"
)

// Accounts is the part of ax account that uninstalling uses. *login.Manager
// is the real one; tests pass a Manager over a fake secure store.
type Accounts interface {
	Teardown(ctx context.Context, req login.TeardownRequest) (login.Teardown, error)
}

func (o Options) accounts() (Accounts, error) {
	if o.Accounts != nil {
		return o.Accounts, nil
	}
	return login.New(login.Options{})
}

// removeAccounts deletes every login ax stored, the launchers, the links and
// the registry, and reports each.
func removeAccounts(ctx context.Context, o Options) error {
	accounts, err := o.accounts()
	if err != nil {
		return fmt.Errorf("open the account registry: %w", err)
	}
	done, err := accounts.Teardown(ctx, login.TeardownRequest{DeleteAccounts: o.DeleteAccounts, Apply: true})
	if o.Report != nil && done.Applied {
		for _, line := range AccountLines(done) {
			o.Report(line)
		}
	}
	return err
}

// PreviewAccounts lists what an uninstall would do to accounts, without
// doing any of it.
func PreviewAccounts(ctx context.Context, o Options) ([]string, error) {
	accounts, err := o.accounts()
	if err != nil {
		return nil, fmt.Errorf("open the account registry: %w", err)
	}
	plan, err := accounts.Teardown(ctx, login.TeardownRequest{DeleteAccounts: o.DeleteAccounts})
	return AccountLines(plan), err
}

// AccountLines describes a teardown, planned or done, one thing a line. It
// names places and never a login.
func AccountLines(t login.Teardown) []string {
	var lines []string
	verb := "will "
	if t.Applied {
		verb = ""
	}
	if t.Recover {
		lines = append(lines, verb+"finish an interrupted account switch first")
	}
	for _, harness := range t.Restore {
		lines = append(lines, verb+"put the default "+harness+" login back in its place")
	}
	for _, place := range t.Logins {
		lines = append(lines, verb+"delete the stored login in "+place)
	}
	for _, path := range t.Launchers {
		lines = append(lines, verb+"remove the launcher "+path)
	}
	for _, path := range t.Links {
		lines = append(lines, verb+"remove the shared link "+path)
	}
	for _, dir := range t.Deleted {
		lines = append(lines, fmt.Sprintf("%sdelete the account directory %s (%d bytes)", verb, dir.Path, dir.Bytes))
	}
	if t.Registry != "" {
		lines = append(lines, verb+"remove the account registry "+t.Registry)
	}
	return append(lines, t.Kept...)
}
