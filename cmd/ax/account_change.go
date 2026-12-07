package main

import (
	"fmt"
	"os"
	"strings"

	"agenttricks/internal/failure"
	"agenttricks/internal/login"
	"agenttricks/internal/ui"
)

// signInOrOut runs the harness's own sign-in or sign-out command for one
// account.
func (c accountCall) signInOrOut(action accountAction, words []string) error {
	a, args, err := c.target(action, words, 1)
	if err != nil {
		return err
	}
	if action == accountLogout {
		return c.signOut(a, args[0])
	}
	account, err := c.m.Find(a.Name, args[0])
	if err != nil {
		return err
	}
	listed, err := c.signIn(a, account)
	if err != nil {
		return err
	}
	if c.json() {
		c.out.JSON(listed)
	}
	return c.out.Err()
}

// signIn runs the sign-in command with the terminal attached and says who
// the account is signed in as afterwards.
func (c accountCall) signIn(a login.Adapter, account login.Account) (login.Listed, error) {
	session, err := c.m.SignIn(a.Name, account.ID)
	if err != nil {
		return login.Listed{}, err
	}
	c.e.errUI.Note("signing in: " + a.Binary() + " " + strings.Join(session.Argv[1:], " "))
	if err := accountSignIn(c.ctx, session.Argv, session.Environ(os.Environ())); err != nil {
		return login.Listed{}, failure.Newf("cannot sign in "+account.Nickname, "%s did not finish signing in: %s", a.Binary(), failure.Explain(err)).
			Wrapping(err).WithHint("ax account login %s %s", a.Name, account.Nickname)
	}
	listed := c.listedAccount(a, account)
	c.say(ui.StateOK, "%s is signed in as %s", account.Nickname, signedInAs(listed))
	return listed, nil
}

func (c accountCall) signOut(a login.Adapter, name string) error {
	account, err := c.m.Find(a.Name, name)
	if err != nil {
		return err
	}
	session, err := c.m.SignOut(a.Name, account.ID)
	if err != nil {
		return err
	}
	c.e.errUI.Note("signing out: " + a.Binary() + " " + strings.Join(session.Argv[1:], " "))
	if err := accountSignIn(c.ctx, session.Argv, session.Environ(os.Environ())); err != nil {
		return failure.Newf("cannot sign out of "+account.Nickname, "%s did not finish signing out: %s", a.Binary(), failure.Explain(err)).
			Wrapping(err).WithHint("ax account logout %s %s", a.Name, account.Nickname)
	}
	listed := c.listedAccount(a, account)
	if c.json() {
		c.out.JSON(listed)
		return c.out.Err()
	}
	c.say(ui.StateOK, "%s is %s", account.Nickname, listed.Login)
	return c.out.Err()
}

// listedAccount re-reads one account's listing line after its login changed.
func (c accountCall) listedAccount(a login.Adapter, account login.Account) login.Listed {
	listed, err := c.m.List(a.Name)
	if err == nil {
		if found, ok := accountsOf(listed, account.ID); ok {
			return found
		}
	}
	return login.Listed{Account: account, Login: login.LoginUnknown}
}

func (c accountCall) rename(words []string) error {
	a, args, err := c.target(accountRename, words, 2)
	if err != nil {
		return err
	}
	renamed, err := c.m.Rename(a.Name, args[0], args[1])
	if err != nil {
		return err
	}
	launchers := c.refreshLaunchers(a, renamed)
	if c.json() {
		c.out.JSON(struct {
			Account   login.Account  `json:"account"`
			Launchers login.ShimSync `json:"launchers"`
		}{renamed, launchers})
		return c.out.Err()
	}
	c.say(ui.StateOK, "%s is now called %s; its directory and login are unchanged", args[0], renamed.Nickname)
	return c.out.Err()
}

func (c accountCall) remove(words []string) error {
	a, args, err := c.target(accountRemove, words, 1)
	if err != nil {
		return err
	}
	removal, err := c.m.Remove(c.ctx, login.RemoveRequest{Harness: a.Name, Name: args[0], KeepDir: c.o.has("keep-dir"), Apply: c.o.has("apply")})
	if err != nil {
		return err
	}
	if removal.Applied {
		c.refreshLaunchers(a, removal.Account)
	}
	if c.json() {
		c.out.JSON(removal)
		return c.out.Err()
	}
	c.printRemoval(a, removal)
	return c.out.Err()
}

// printRemoval says what removing an account deletes, keeps and forgets,
// and that deleting cannot be undone. Secure-store entries are named, never
// read out.
func (c accountCall) printRemoval(a login.Adapter, removal login.Removal) {
	p, name := c.out, removal.Account.Nickname
	if removal.Applied {
		p.Status(ui.StateOK, fmt.Sprintf("removed %s (%s)", name, a.DisplayName()))
	} else {
		p.Status(ui.StateInfo, fmt.Sprintf("removing %s (%s) would change this; nothing was changed", name, a.DisplayName()))
	}
	rows := make([][]string, 0, len(removal.Paths)+len(removal.Logins))
	for _, path := range removal.Paths {
		rows = append(rows, []string{"delete", resetSize(path.Bytes), path.Path})
	}
	for _, entry := range removal.Logins {
		rows = append(rows, []string{"delete", "login", entry})
	}
	for _, choice := range removal.Choices {
		rows = append(rows, []string{"forget", "", choice})
	}
	for _, kept := range removal.Kept {
		rows = append(rows, []string{"keep", "", kept})
	}
	p.Table(nil, rows)
	if removal.Applied {
		return
	}
	if len(removal.Paths)+len(removal.Logins) > 0 {
		p.Line("This cannot be undone: the files and the sign-in listed above are deleted for good.")
	} else {
		p.Line("Nothing is deleted from disk, so this can be undone: ax account add %s NAME --adopt DIR registers the directory again.", a.Name)
	}
	keep := ""
	if c.o.has("keep-dir") {
		keep = " --keep-dir"
	}
	p.Note(fmt.Sprintf("hint: ax account remove %s %s%s --apply", a.Name, removal.Account.ID, keep))
}
