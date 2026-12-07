package main

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"agenttricks/internal/failure"
	"agenttricks/internal/host"
	"agenttricks/internal/login"
	"agenttricks/internal/settings"
	"agenttricks/internal/ui"
)

// installAccountSkill puts the ax skill into an account directory through
// the harness integration, which records what it writes in a receipt. It
// returns the files left out because a shared link would carry them into a
// default directory that has no ax integration to own them.
func installAccountSkill(harness, skillDir string) ([]string, error) {
	var random [8]byte
	if _, err := rand.Read(random[:]); err != nil {
		return nil, fmt.Errorf("make an install id: %w", err)
	}
	_, skipped, err := host.IntegrationLocation{Host: harness, Dir: skillDir}.InstallForAccount(hex.EncodeToString(random[:]))
	return skipped, err
}

// accountShares are the shared parts the account.share setting names that
// this harness has. nil, from an empty setting, means the harness's defaults.
func accountShares(cfg settings.Config, a login.Adapter) []string {
	named := cfg.OptionList("account.share")
	if len(named) == 0 {
		return nil
	}
	shares := []string{} // not nil: only these, besides what the harness needs
	for _, share := range a.Share {
		if slices.ContainsFunc(named, func(name string) bool { return strings.EqualFold(name, share.Path) }) {
			shares = append(shares, share.Path)
		}
	}
	return shares
}

// accountAdded is what ax account add --json writes. It holds paths and
// names and no login.
type accountAdded struct {
	Account   login.Account  `json:"account"`
	Links     []login.Link   `json:"links,omitempty"`
	Skipped   []string       `json:"skipped,omitempty"`
	Skill     bool           `json:"skill_installed"`
	SignedIn  bool           `json:"signed_in"`
	Launchers login.ShimSync `json:"launchers"`
	Warnings  []string       `json:"warnings,omitempty"`
	Listed    *login.Listed  `json:"listed,omitempty"`
}

func (c accountCall) json() bool { return c.o.has("json") }

// say writes a status line unless the result is JSON.
func (c accountCall) say(state ui.State, format string, args ...any) {
	if !c.json() {
		c.out.Status(state, fmt.Sprintf(format, args...))
	}
}

// hint writes a remedy line unless the result is JSON.
func (c accountCall) hint(format string, args ...any) {
	if !c.json() {
		c.out.Note("hint: " + fmt.Sprintf(format, args...))
	}
}

// addTarget reads the harness and nickname of add. With --adopt the name
// may be left out: it is then the local part of the email the directory is
// signed in as.
func (c accountCall) addTarget(words []string) (login.Adapter, string, error) {
	if c.o.has("adopt") && len(words) <= 1 {
		harness := defaultAccountHarness
		if len(words) == 1 {
			if a, err := login.Lookup(words[0]); err == nil {
				harness, words = a.Name, nil
			}
		}
		if len(words) == 0 {
			return c.adoptedName(harness)
		}
	}
	a, args, err := c.target(accountAdd, words, 1)
	if err != nil {
		return login.Adapter{}, "", err
	}
	return a, args[0], nil
}

func (c accountCall) adoptedName(harness string) (login.Adapter, string, error) {
	a, err := login.Lookup(harness)
	if err != nil {
		return a, "", err
	}
	dir, err := filepath.Abs(c.o.get("adopt", ""))
	if err != nil {
		return a, "", failure.File("adopt an account directory", c.o.get("adopt", ""), err)
	}
	name := login.DefaultNickname(a.Identify(c.m.Machine(), dir))
	if name == "" {
		return a, "", failure.New("cannot name the account in "+dir, "it holds no sign-in to take a name from").Misuse().
			WithHint("ax account add %s NAME --adopt %s", a.Name, dir)
	}
	return a, name, nil
}

func (c accountCall) add(words []string) error {
	a, name, err := c.addTarget(words)
	if err != nil {
		return err
	}
	cfg, err := c.e.config()
	if err != nil {
		return err
	}
	added, err := c.m.Add(c.ctx, login.AddRequest{Harness: a.Name, Name: name, Adopt: c.o.get("adopt", ""), Share: accountShares(cfg, a)})
	if err != nil {
		return err
	}
	result := accountAdded{Account: added.Account, Links: added.Links, Skipped: added.Skipped, Warnings: added.Warnings}
	c.say(ui.StateOK, "added %s (%s)%s", added.Account.Nickname, a.DisplayName(), whereText(added.Account, len(added.Links)))
	if len(added.Skipped) > 0 && !c.json() {
		c.out.Note("not linked, because the default directory has none yet: " + strings.Join(added.Skipped, ", "))
	}
	for _, warning := range added.Warnings {
		c.say(ui.StateWarn, "%s", warning)
	}
	result.Skill = c.installSkill(a, added.Account)
	result.Launchers = c.refreshLaunchers(a, added.Account)
	var signInErr error
	result.SignedIn, signInErr = c.afterAdd(a, added, &result)
	if c.json() {
		c.out.JSON(result)
	}
	return errors.Join(signInErr, c.out.Err())
}

func whereText(account login.Account, links int) string {
	if account.Dir == "" {
		return ""
	}
	if links == 0 {
		return " in " + account.Dir
	}
	return fmt.Sprintf(" in %s, with %d shared parts linked", account.Dir, links)
}

// installSkill puts the ax skill into the account's directory. A skill that
// cannot go in is a warning, not a failure: the account works without it.
func (c accountCall) installSkill(a login.Adapter, account login.Account) bool {
	skills := a.SkillDir(account.Dir)
	if skills == "" {
		return false
	}
	skipped, err := accountInstalling(a.Name, skills)
	if err != nil {
		c.say(ui.StateWarn, "the ax skill is not in %s, so the account works without it: %s", skills, failure.Explain(err))
		return false
	}
	c.say(ui.StateOK, "ax skill installed in %s", skills)
	for _, path := range skipped {
		c.say(ui.StateInfo, "not installed: %s, because the shared folder is the default directory's, where ax is not installed", path)
		c.hint("ax install %s", a.Name)
	}
	return true
}

// refreshLaunchers makes the launchers match the registry and says what
// the person still has to do for them to take effect.
func (c accountCall) refreshLaunchers(a login.Adapter, account login.Account) login.ShimSync {
	if a.Env == "" {
		return login.ShimSync{}
	}
	exe := accountExecutable()
	if exe == "" {
		c.say(ui.StateWarn, "the launchers were not updated: ax cannot tell where its own program is")
		return login.ShimSync{}
	}
	synced, err := c.m.SyncShims(exe)
	if err != nil {
		c.say(ui.StateWarn, "the launchers were not updated: %s", failure.Explain(err))
		return synced
	}
	for _, warning := range synced.Warnings {
		c.say(ui.StateWarn, "%s", warning)
	}
	c.pathAdvice(a, account.ID, exe)
	return synced
}

// afterAdd signs the new account in, or says how to. It reports whether
// the account ended up signed in; a sign-in that fails is an error, but the
// account stays added.
func (c accountCall) afterAdd(a login.Adapter, added login.Added, result *accountAdded) (bool, error) {
	account := added.Account
	switch {
	case len(added.Login) == 0:
		c.say(ui.StateInfo, "%s has no sign-in command: sign in from %s", a.DisplayName(), a.Binary())
		c.hint("%s", a.Binary())
		return false, nil
	case c.o.has("no-login"):
		c.say(ui.StateInfo, "%s is not signed in yet", account.Nickname)
		c.hint("ax account login %s %s", a.Name, account.Nickname)
		return false, nil
	}
	listed, err := c.signIn(a, account)
	if err != nil {
		c.say(ui.StateWarn, "%s was added but not signed in", account.Nickname)
		return false, err
	}
	result.Listed = &listed
	return true, nil
}

// pathAdvice says, when the launcher directory is not first on PATH, that
// the launcher starts nothing yet and how to fix it.
func (c accountCall) pathAdvice(a login.Adapter, launcher, exe string) {
	status, err := c.m.CheckShims(exe, os.Getenv("PATH"))
	if err != nil || status.OnPath && len(status.Shadowed) == 0 {
		return
	}
	c.say(ui.StateInfo, "%s-%s works once the launcher directory is first on PATH", a.Binary(), launcher)
	c.hint("ax account init %s", shellForHint())
}
