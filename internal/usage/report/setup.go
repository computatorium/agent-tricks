package report

import (
	"strings"

	"agenttricks/internal/tui"
	"agenttricks/internal/ui"
	"agenttricks/internal/usage"
)

const (
	// wideSetup is the width from which the setup table shows where each
	// harness's logs are read from.
	wideSetup   = 100
	setupIndent = 2
)

// SetupStatus is what ax can tell about one harness.
type SetupStatus int

const (
	SetupReady        SetupStatus = iota // usage was read
	SetupNoUsage                         // installed, nothing read yet
	SetupOpaque                          // installed, but it stores no token counts on disk
	SetupNotInstalled                    // neither the command nor its data directory exists
)

// StatusOf classifies a harness.
func StatusOf(h usage.HarnessStatus) SetupStatus {
	switch {
	case h.Opaque && h.Installed:
		return SetupOpaque
	case h.Requests > 0:
		return SetupReady
	case h.Installed && !h.Opaque:
		return SetupNoUsage
	}
	return SetupNotInstalled
}

// SetupTable is the status of every harness: ready, installed with no usage
// yet, stores no token counts on disk, or not installed, with log files,
// requests and, when wide, where the logs are read from.
func SetupTable(harnesses []usage.HarnessStatus, wide, unicode bool) Table {
	theme := glyphs(unicode)
	table := Table{Columns: []Column{{Title: "harness"}, {Title: "status"}, {Title: "log files", Right: true}, {Title: "requests", Right: true}}}
	if wide {
		table.Columns = append(table.Columns, Column{Title: "reading from"})
	}
	for _, h := range harnesses {
		files, requests := P(ToneNormal, Count(h.Files)), P(ToneNormal, Count(h.Requests))
		if h.Files == 0 {
			files = nil
		}
		if h.Requests == 0 {
			requests = nil
		}
		var status Part
		name := P(ToneNormal, h.Name)
		switch StatusOf(h) {
		case SetupReady:
			status = Part{Text: theme.Glyph(tui.GlyphDot) + " ready", Tone: ToneGood}
		case SetupNoUsage:
			status = Part{Text: theme.Glyph(tui.GlyphRing) + " installed" + Dot(unicode) + "no usage yet", Tone: ToneWarn}
		case SetupOpaque:
			status = Part{Text: theme.Glyph(tui.GlyphRing) + " stores no token counts on disk", Tone: ToneDim}
			requests = nil
		default:
			status = Part{Text: strings.TrimSpace(Dot(unicode)) + " not installed", Tone: ToneFaint}
			name, files, requests = P(ToneDim, h.Name), nil, nil
		}
		row := []Parts{name, {status}, files, requests}
		if wide {
			row = append(row, P(ToneDim, strings.Join(h.Roots, ", ")))
		}
		table.Rows = append(table.Rows, row)
	}
	return table
}

// Setup prints each harness's status and, for installed harnesses with no
// usage yet, the command that signs in.
func Setup(p *ui.Printer, harnesses []usage.HarnessStatus) {
	unicode := p.Caps().Unicode
	p.Line("")
	writeLines(p, tableLines(p, SetupTable(harnesses, p.Caps().Width >= wideSetup, unicode), setupIndent))
	p.Line("")
	for _, note := range []string{
		"ax reads the usage logs these harnesses already write.",
		"With a sign-in it also asks each provider for plan limits and credits; --offline makes no request and reads no credential.",
	} {
		writeLine(p, P(ToneDim, strings.Repeat(" ", setupIndent)+note))
	}
	first := true
	for _, h := range harnesses {
		if StatusOf(h) == SetupNoUsage && len(h.Login) > 0 {
			if first {
				p.Line("")
				first = false
			}
			writeLine(p, join(P(ToneNormal, strings.Repeat(" ", setupIndent)+h.Name+": to sign in, run "), P(ToneStrong, strings.Join(h.Login, " "))))
		}
	}
}

// Cleaned reports the result of deleting the usage cache.
func Cleaned(p *ui.Printer, removed []string, dir string) {
	if len(removed) == 0 {
		p.Line("Nothing to remove in %s", dir)
		return
	}
	p.Line("Removed ax's usage cache from %s", dir)
	for _, name := range removed {
		p.Note("  " + name)
	}
}
