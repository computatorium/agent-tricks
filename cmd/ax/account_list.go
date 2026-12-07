package main

import (
	"fmt"
	"strings"

	"agenttricks/internal/login"
	"agenttricks/internal/ui"
)

// optionalHarness reads the words of a subcommand that takes an optional
// HARNESS: none means the default, "all" means every harness.
func (c accountCall) optionalHarness(action accountAction, words []string) (string, error) {
	switch len(words) {
	case 0:
		return defaultAccountHarness, nil
	case 1:
		if strings.EqualFold(words[0], accountAll) {
			return "", nil
		}
		a, err := login.Lookup(words[0])
		if err != nil {
			return "", harnessFailure(err)
		}
		return a.Name, nil
	}
	return "", c.wrongArguments(action)
}

func (c accountCall) list(words []string) error {
	harness, err := c.optionalHarness(accountList, words)
	if err != nil {
		return err
	}
	accounts, err := c.m.List(harness)
	if err != nil {
		return err
	}
	if c.o.has("json") {
		c.out.JSON(accounts)
		return c.out.Err()
	}
	printAccounts(c.out, accounts)
	return c.out.Err()
}

// accountColumns says which columns a listing has, so the row builder and
// the tone of a cell agree on where the login state is.
type accountColumns struct {
	mark, harness bool
}

// printAccounts lists accounts: a table with a mark on the selected one and
// the login state in colour on a terminal, one compact line each elsewhere.
func printAccounts(p *ui.Printer, accounts []login.Listed) {
	columns := accountColumns{mark: p.Caps().Terminal}
	for _, listed := range accounts {
		columns.harness = columns.harness || listed.Harness != accounts[0].Harness
	}
	var headers []string
	if columns.mark {
		headers = columns.headers()
	}
	rows := make([][]string, len(accounts))
	for i, listed := range accounts {
		rows[i] = columns.row(p, listed)
	}
	state := columns.stateColumn()
	p.ToneTable(headers, rows, func(row, column int) ui.Tone {
		switch {
		case column == state:
			return loginTone(accounts[row].Login)
		case column == 0 && columns.mark && accounts[row].Selected:
			return ui.ToneAccent
		}
		return ui.ToneNormal
	})
}

func (c accountColumns) headers() []string {
	headers := []string{""}
	if c.harness {
		headers = append(headers, "HARNESS")
	}
	return append(headers, "NAME", "SIGNED IN AS", "PLAN", "LOGIN", "NOTES")
}

func (c accountColumns) stateColumn() int {
	column := 3 // name, label, plan, then the state
	if c.mark {
		column++
	}
	if c.harness {
		column++
	}
	return column
}

func (c accountColumns) row(p *ui.Printer, listed login.Listed) []string {
	var cells []string
	if c.mark {
		mark := ""
		if listed.Selected {
			mark = p.Glyph(ui.GlyphArrow)
		}
		cells = append(cells, mark)
	}
	if c.harness {
		cells = append(cells, listed.Harness)
	}
	return append(cells, listed.Nickname, orDash(listed.Label), orDash(listed.Identity.Plan), string(listed.Login), accountNotes(listed, !c.mark))
}

func orDash(text string) string {
	if text == "" {
		return "-"
	}
	return text
}

// accountNotes are the facts about an account that the columns do not hold.
// Where there is no mark column, being selected is a note.
func accountNotes(listed login.Listed, selected bool) string {
	var notes []string
	if selected && listed.Selected {
		notes = append(notes, "selected")
	}
	if listed.Everywhere && !listed.Default() {
		notes = append(notes, "default login")
	}
	if listed.Adopted {
		notes = append(notes, "adopted")
	}
	return orDash(strings.Join(notes, ", "))
}

func loginTone(state login.LoginState) ui.Tone {
	switch state {
	case login.LoginSignedIn:
		return ui.ToneGood
	case login.LoginSignedOut:
		return ui.ToneBad
	case login.LoginParked:
		return ui.ToneWarn
	}
	return ui.ToneDim
}

// accountsOf finds one account in a harness's listing by id.
func accountsOf(listed []login.Listed, id string) (login.Listed, bool) {
	for _, l := range listed {
		if l.ID == id {
			return l, true
		}
	}
	return login.Listed{}, false
}

// signedInAs says who an account is signed in as, from its files alone.
func signedInAs(listed login.Listed) string {
	if listed.Label == "" {
		return string(listed.Login)
	}
	if listed.Identity.Plan != "" {
		return fmt.Sprintf("%s (%s)", listed.Label, listed.Identity.Plan)
	}
	return listed.Label
}
