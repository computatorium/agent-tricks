package main

import (
	"fmt"
	"strings"
	"time"

	"agenttricks/internal/dash"
	"agenttricks/internal/guide"
	"agenttricks/internal/host"
	"agenttricks/internal/ratings"
	"agenttricks/internal/research"
	"agenttricks/internal/settings"
	"agenttricks/internal/tips"
	"agenttricks/internal/tui"
	"agenttricks/internal/ui"
)

// reference renders the parts of a guide that come from a registry at run
// time, keyed by the name between "{{" and "}}" in the guide text (R12).
var reference = map[string]func(e *env){
	"capability-matrix": capabilityMatrix,
	"account-harnesses": accountHarnesses,
	"settings":          settingReference,
	"commands":          func(e *env) { commandReference(e.ui, e.table) },
	"research-sources":  researchSourceReference,
	"dashboard":         dashboardReference,
	"usage-tips":        tipReference,
	"models-dev-license": func(e *env) {
		for line := range strings.SplitSeq(strings.TrimRight(ratings.DataLicense(), "\n"), "\n") {
			e.ui.Line("%s", line)
		}
	},
}

type topicJSON struct {
	Name    string `json:"name"`
	Summary string `json:"summary"`
	Text    string `json:"text"`
}

// topicHelp prints one guide. JSON carries the text with the reference parts
// rendered plain, so a reader of either form sees the same content.
func (e *env) topicHelp(topic guide.Topic, asJSON bool) error {
	text, err := topic.Text()
	if err != nil {
		return err
	}
	if asJSON {
		var plain strings.Builder
		screen := e.ui
		e.ui = ui.New(&plain, ui.Caps{Width: 80})
		e.renderTopic(text)
		e.ui = screen
		e.ui.JSON(topicJSON{topic.Name, topic.Summary, plain.String()})
		return e.ui.Err()
	}
	e.renderTopic(text)
	return e.ui.Err()
}

func (e *env) renderTopic(text string) {
	for line := range strings.SplitSeq(strings.TrimRight(text, "\n"), "\n") {
		if name := guide.Placeholder(line); name != "" {
			if render, ok := reference[name]; ok {
				render(e)
				continue
			}
		}
		if title, ok := strings.CutPrefix(line, "# "); ok {
			e.ui.Heading(title)
			continue
		}
		e.ui.Line("%s", line)
	}
}

// capabilityMatrix renders the harness capability rows from the adapter table.
func capabilityMatrix(e *env) {
	p := e.ui
	yesNo := map[bool]string{true: "yes", false: "no"}
	for i, row := range host.Capabilities() {
		if i > 0 {
			p.Line("")
		}
		p.Heading(row.Harness + " (" + row.Name + ")")
		p.Paragraph("  In chat:     ", "               ", row.Skill)
		p.Paragraph("  ax run:      ", "               ", row.Sessions)
		p.Paragraph("  Hooks:       ", "               ", row.Hooks)
		p.Paragraph("  By hook:     ", "               ", "keep-awake "+yesNo[row.AwakeByHook]+", notifications "+yesNo[row.NotifyByHook])
		p.Paragraph("  Hook source: ", "               ", row.HookNote)
		p.Paragraph("  Accounts:    ", "               ", accountMatrixCell(row.Name))
	}
}

// settingReference renders every registered setting by category.
func settingReference(e *env) {
	p := e.ui
	for i, group := range settings.Groups() {
		if i > 0 {
			p.Line("")
		}
		p.Heading(group.Category)
		for _, spec := range group.Specs {
			value := spec.Default
			if value == "" {
				value = "unset"
			}
			p.Line("%s", spec.Name)
			p.Paragraph("    ", "    ", spec.Meaning)
			p.Paragraph("    Accepts ", "      ", spec.Accepts()+". Default: "+value+".")
		}
	}
}

// commandReference renders every command with its syntax, by category.
func commandReference(p *ui.Printer, table []*command) {
	first := true
	for _, group := range categories {
		for i, c := range commandsIn(table, group) {
			if i == 0 {
				if !first {
					p.Line("")
				}
				first = false
				p.Heading(string(group))
			}
			for syntax := range strings.SplitSeq(strings.TrimSpace("ax "+c.name+" "+c.usage), "\n") {
				p.Paragraph("", "      ", strings.TrimSpace(syntax))
			}
			p.Paragraph("    ", "    ", c.summary)
		}
	}
}

func commandsIn(table []*command, group category) []*command {
	var rows []*command
	for _, c := range table {
		if c.category == group {
			rows = append(rows, c)
		}
	}
	return rows
}

// researchSourceReference renders every research source by group from the registry.
func researchSourceReference(e *env) {
	p := e.ui
	group := ""
	for _, row := range research.Catalog(research.ScrapeAll, time.Time{}) {
		if row.Group != group {
			group = row.Group
			p.Line("")
			p.Heading(group)
		}
		p.Paragraph(fmt.Sprintf("  %-14s %-5s %-9s ", row.Name, row.Method, row.Availability), strings.Repeat(" ", 32), row.Description)
	}
}

// dashboardReference renders the dashboard's screens, keys and filter terms
// from static definitions without loading usage data.
func dashboardReference(e *env) {
	p := e.ui
	sections := dash.Reference()
	keyWidth := 0
	for _, section := range sections {
		for _, row := range section.Rows {
			keyWidth = max(keyWidth, tui.TextWidth(row.Keys))
		}
	}
	for i, section := range sections {
		if i > 0 {
			p.Line("")
		}
		p.Heading(section.Title)
		for _, row := range section.Rows {
			p.Paragraph(row.Keys+strings.Repeat(" ", keyWidth-tui.TextWidth(row.Keys)+1), strings.Repeat(" ", keyWidth+1), row.Text)
		}
	}
}

// tipReference renders each tip rule and when it applies.
func tipReference(e *env) {
	for _, entry := range tips.Catalog() {
		e.ui.Paragraph(fmt.Sprintf("%-16s %-5s ", entry.ID, entry.Level), strings.Repeat(" ", 23), entry.When)
	}
}
