package main

import (
	"strings"

	"agenttricks/internal/login"
)

// accountKind says in a few words how a harness keeps its accounts apart, from
// the adapter table.
func accountKind(a login.Adapter) string {
	switch {
	case a.Supports(login.PlacementDir) && a.Supports(login.PlacementSlot):
		return "a directory each (" + a.Env + "), side by side; the default login can also be switched everywhere"
	case a.Supports(login.PlacementDir):
		return "a directory each (" + a.Env + "), side by side"
	}
	return "one login per computer, switched in place, never side by side; no launcher"
}

// accountMatrixCell is the Accounts line of a harness's capability rows: how
// ax account keeps its logins, or why it cannot.
func accountMatrixCell(name string) string {
	a, err := login.Lookup(name)
	if err != nil {
		return "none: ax account covers " + strings.Join(login.Names(), ", ")
	}
	return accountKind(a)
}

// accountHarnesses renders, for each harness ax account covers, how accounts
// are kept apart, what is linked and what cannot be done, all from the
// adapter table so the guide cannot drift from it.
func accountHarnesses(e *env) {
	p := e.ui
	const indent = "               "
	for i, a := range login.Adapters() {
		if i > 0 {
			p.Line("")
		}
		p.Heading(a.DisplayName() + " (" + a.Name + ")")
		p.Paragraph("  Accounts:    ", indent, accountKind(a))
		byMode := map[login.ShareMode][]string{}
		for _, share := range a.Share {
			byMode[share.Mode] = append(byMode[share.Mode], share.Path)
		}
		labels := map[login.ShareMode]string{
			login.ShareAlways:   "  Always:      ",
			login.ShareDefault:  "  Shared:      ",
			login.ShareOptional: "  On request:  ",
		}
		for _, mode := range login.ShareModes() {
			if len(byMode[mode]) > 0 {
				p.Paragraph(labels[mode], indent, strings.Join(byMode[mode], ", "))
			}
		}
		for _, note := range a.Cannot {
			p.Paragraph("  Limit:       ", indent, note)
		}
	}
}
