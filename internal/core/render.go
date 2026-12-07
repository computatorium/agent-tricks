package core

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"text/tabwriter"
	"unicode"
	"unicode/utf8"

	"agenttricks/internal/catalog"
)

// Capabilities describes the reader of a rendered plan. The zero value is a
// Unicode-capable reader.
type Capabilities struct {
	// ASCII asks for plain ASCII separators and arrows (a terminal or locale
	// without Unicode). The JSON format is never altered.
	ASCII bool
}

var asciiGlyphs = strings.NewReplacer("\u00b7", "|", "\u2192", "->", "\u2014", "-", "\u2013", "-", "\u2026", "...", "\u2018", "'", "\u2019", "'", "\u201c", "\"", "\u201d", "\"")

// Render renders the plan for a Unicode-capable reader.
func Render(p Plan, format string) (string, error) {
	return RenderFor(p, format, Capabilities{})
}

// RenderFor renders the plan for a reader with the given capabilities.
func RenderFor(p Plan, format string, caps Capabilities) (string, error) {
	text, err := render(p, format)
	if err != nil || !caps.ASCII || strings.ToLower(strings.TrimSpace(format)) == "json" {
		return text, err
	}
	return asciiGlyphs.Replace(text), nil
}

func render(p Plan, format string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "compact":
		return renderTable(p, true), nil
	case "", "table", "text":
		return renderTable(p, false), nil
	case "markdown", "md", "prompt", "plain":
		return renderPrompt(p), nil
	case "json":
		var b strings.Builder
		encoder := json.NewEncoder(&b)
		encoder.SetEscapeHTML(false)
		encoder.SetIndent("", "  ")
		if err := encoder.Encode(p); err != nil {
			return "", err
		}
		return b.String(), nil
	default:
		return "", fmt.Errorf("unknown plan format %q (choose compact, table, text, markdown, md, prompt, plain, or json)", format)
	}
}

func writePlanSummary(b *strings.Builder, p Plan) {
	fmt.Fprintf(b, "%s %s", displayText(p.Workflow), displayText(p.Shape))
	if p.Profile != "" {
		fmt.Fprintf(b, " · profile %s", displayText(p.Profile))
	}
	fmt.Fprintf(b, "\nAgents  %d required + %d conditional, plus root · %d waves · %d live max including root\n", p.Delegated, p.Conditional, p.Waves, p.MaxParallel)
	if CountMode(p.CountMode) == CountTotal {
		b.WriteString("Counts  total across owners")
	} else {
		b.WriteString("Counts  each owner")
	}
	if p.TargetAgents != nil {
		fmt.Fprintf(b, " · exact headcount %d includes leads and required phases", *p.TargetAgents)
	}
	b.WriteByte('\n')
	if p.Language != "" {
		fmt.Fprintf(b, "Language  %s\n", displayText(p.Language))
	}
	if p.Mode != "" {
		fmt.Fprintf(b, "Review mode  %s\n", displayText(p.Mode))
	}
	if len(p.Phases) > 0 {
		fmt.Fprintf(b, "Phases  %s\n", displayText(strings.Join(p.Phases, ", ")))
	}
}

func renderTable(p Plan, compact bool) string {
	var b strings.Builder
	b.WriteString("Plan  ")
	writePlanSummary(&b, p)
	if p.Task != "" {
		fmt.Fprintf(&b, "Task  %s\n", displayText(p.Task))
	}
	if r := p.Recommended; r != nil {
		fmt.Fprintf(&b, "Recommended  %s %s: %s\nAccept  %s\n", displayText(r.Shape), displayText(r.Workflow), displayText(r.Reason), displayText(r.Accept))
	}
	if p.Research != "" {
		title, _, _ := strings.Cut(p.Research, "\n")
		fmt.Fprintf(&b, "Research  %s\n", displayText(title))
	}
	for _, check := range p.Checks {
		fmt.Fprintf(&b, "Check  %s\n", displayText(check))
	}
	b.WriteByte('\n')
	if compact {
		writeCompact(&b, p)
	} else {
		table := tabwriter.NewWriter(&b, 0, 0, 2, ' ', tabwriter.DiscardEmptyColumns)
		fmt.Fprintln(table, "WAVE\tOWNER\tASSIGNMENT\tDOES\tCONTEXT\tMODEL / NATIVE EFFORT\tWRITES\tCHECKS\tPHASE\tSTART CONDITION\tFOLLOWS\tESTIMATE")
		writeRow := func(a Assignment) {
			name := a.ID
			if a.Phase == "root" {
				name += " (" + a.Role + ")"
			}
			fmt.Fprintf(table, "%d\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n", a.Wave, displayText(a.Owner), displayText(name), displayText(a.Does),
				sessionContext(a), displayText(modelSummary(a.Model)), displayText(a.Writes), checkSummary(a), displayText(a.Phase), displayText(a.Condition),
				followSummary(a.Node), estimateCell(p, a.ID))
		}
		writeRow(p.Root)
		for _, a := range p.Nodes {
			writeRow(a)
		}
		table.Flush()
	}

	notes := make(map[catalog.Selection]bool)
	writeNotes := func(a Assignment) {
		m := a.Model
		if notes[m] {
			return
		}
		notes[m] = true
		for _, note := range []string{m.Notice, m.Alternative} {
			if note != "" {
				fmt.Fprintf(&b, "Model note  %s · %s\n", displayText(m.ID), displayText(note))
			}
		}
	}
	writeNotes(p.Root)
	for _, a := range p.Nodes {
		writeNotes(a)
	}
	writeEstimates(&b, p)
	for _, warning := range p.Warnings {
		fmt.Fprintf(&b, "Warning  %s\n", displayText(warning.Message))
		if warning.Fix != "" {
			fmt.Fprintf(&b, "Fix  %s\n", displayText(warning.Fix))
		}
	}
	for _, a := range p.Suggestions {
		fmt.Fprintf(&b, "Suggest  %s: %s\n", a.Role, displayText(a.Text()))
	}
	return b.String()
}

func writeCompact(b *strings.Builder, p Plan) {
	type group struct {
		Owner, Role, Phase, Context, Condition, Does, Writes, Workflow string
		Lead, Follows, Checks                                          int
		Model                                                          catalog.Selection
	}
	type row struct {
		key                        group
		count, firstWave, lastWave int
		ids                        []string
	}
	var rows []row
	indices := map[group]int{}
	for _, a := range p.Nodes {
		k := group{a.Owner, a.Role, a.Phase, sessionContext(a), a.Condition, a.Does, a.Writes, a.Workflow, a.Lead, a.Follows, len(a.Checks), a.Model}
		i, ok := indices[k]
		if !ok {
			i = len(rows)
			indices[k] = i
			rows = append(rows, row{key: k, firstWave: a.Wave})
		}
		rows[i].count++
		rows[i].lastWave = a.Wave
		rows[i].ids = append(rows[i].ids, a.ID)
	}
	fmt.Fprintf(b, "root (%s)  %s · %s", p.Root.Role, displayText(modelSummary(p.Root.Model)), sessionContext(p.Root))
	writeScopeAndChecks(b, p.Root)
	fmt.Fprintf(b, "\n  %s\n", displayText(p.Root.Does))
	for _, r := range rows {
		k := r.key
		role := k.Role
		if r.count != 1 {
			role += "s"
		}
		waves := fmt.Sprint(r.firstWave)
		if r.lastWave != r.firstWave {
			waves += fmt.Sprintf("–%d", r.lastWave)
		}
		fmt.Fprintf(b, "%s → %d %s  %s", k.Owner, r.count, role, displayText(modelSummary(k.Model)))
		fmt.Fprintf(b, " · %s · wave %s", k.Context, waves)
		if k.Condition != "" {
			fmt.Fprintf(b, " · %s · if %s", displayText(k.Phase), displayText(k.Condition))
		}
		if k.Lead > 0 {
			fmt.Fprintf(b, " · lead %d %s", k.Lead, displayText(k.Workflow))
		}
		if k.Follows > 0 {
			fmt.Fprintf(b, " · after lead %d", k.Follows)
		}
		fmt.Fprintf(b, " · writes %s", displayText(k.Writes))
		if k.Checks > 0 {
			fmt.Fprintf(b, " · checks %d", k.Checks)
		}
		if est := estimateCell(p, r.ids...); est != "" {
			fmt.Fprintf(b, " · %s", est)
		}
		fmt.Fprintf(b, "\n  %s\n", displayText(k.Does))
	}
}
func writeScopeAndChecks(b *strings.Builder, a Assignment) {
	fmt.Fprintf(b, " · writes %s", displayText(a.Writes))
	if len(a.Checks) > 0 {
		fmt.Fprintf(b, " · checks %d", len(a.Checks))
	}
}

func checkSummary(a Assignment) string {
	if len(a.Checks) == 0 {
		return ""
	}
	return fmt.Sprintf("%d", len(a.Checks))
}

func followSummary(n Node) string {
	if n.Follows == 0 {
		return ""
	}
	return fmt.Sprintf("lead %d", n.Follows)
}

// estimateCell is the estimate for the named assignments, as "~12k tokens ~$0.40",
// or "" when the plan has no estimates.
func estimateCell(p Plan, ids ...string) string {
	if p.Estimates == nil {
		return ""
	}
	var tokens int
	var cost float64
	priced := true
	for _, id := range ids {
		for _, e := range p.Estimates.Assignments {
			if e.ID != id {
				continue
			}
			tokens += e.InputTokens + e.OutputTokens
			if e.CostUSD == nil {
				priced = false
			} else {
				cost += *e.CostUSD
			}
		}
	}
	if tokens == 0 {
		return ""
	}
	text := "~" + tokenCount(tokens) + " tokens"
	if priced {
		text += fmt.Sprintf(" ~$%.2f", cost)
	}
	return text
}

func tokenCount(n int) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1_000_000)
	case n >= 1000:
		return fmt.Sprintf("%dk", (n+500)/1000)
	}
	return strconv.Itoa(n)
}

func writeEstimates(b *strings.Builder, p Plan) {
	e := p.Estimates
	if e == nil {
		return
	}
	fmt.Fprintf(b, "Estimate  ~%s in + ~%s out tokens", tokenCount(e.InputTokens), tokenCount(e.OutputTokens))
	if e.CostUSD != nil {
		fmt.Fprintf(b, " · ~$%.2f", *e.CostUSD)
	}
	if e.Seconds > 0 {
		fmt.Fprintf(b, " · ~%s", duration(e.Seconds))
	}
	b.WriteString(" (estimate)\n")
}

func duration(seconds int) string {
	if seconds < 90 {
		return fmt.Sprintf("%ds", seconds)
	}
	if seconds < 90*60 {
		return fmt.Sprintf("%dm", (seconds+30)/60)
	}
	return fmt.Sprintf("%.1fh", float64(seconds)/3600)
}

func sessionContext(a Assignment) string {
	if a.Role == "reviewer" {
		if a.Fresh {
			return "fresh, read-only"
		}
		return "inherited, fresh read-only required"
	}
	if a.Fresh {
		return "fresh"
	}
	if a.ID == "root" {
		return "current session"
	}
	return "assigned brief"
}

func modelSummary(m catalog.Selection) string {
	var b strings.Builder
	if m.Requested != "" && m.Requested != m.ID && m.Requested != m.Route+"/"+m.ID {
		b.WriteString(m.Requested)
		b.WriteString(" → ")
	}
	if m.Route != "" {
		b.WriteString(m.Route)
		b.WriteByte('/')
	}
	b.WriteString(m.ID)
	if m.NativeEffort != "" {
		b.WriteString(" · ")
		b.WriteString(m.NativeEffort)
	} else if m.Route == "current-session" {
		b.WriteString(" · effort unreported")
	} else {
		b.WriteString(" · endpoint default")
	}
	if m.Moving {
		b.WriteString(" · moving")
	}
	return b.String()
}

type promptGroup struct {
	owner, role, phase, condition, context string
	does, writes, workflow                 string
	checks, lead, follows, wave            int
	model                                  catalog.Selection
}

func renderPrompt(p Plan) string {
	var b strings.Builder
	b.WriteString("# Agent plan\n\n")
	writePlanSummary(&b, p)
	b.WriteString("\n## Execution\n\n")
	writeParagraph(&b, p.direction("frame.execution"))
	if p.Conditional > 0 {
		writeParagraph(&b, p.direction("frame.conditional"))
	}
	if p.Root.Role == "reviewer" {
		writeParagraph(&b, p.direction("frame.root-reviewer"))
	}
	directions := p.selectPrompts(p.Prompts)
	if keys := guidanceKeys(directions); len(keys) > 0 {
		b.WriteString("## Assignment guidance\n\n")
		for _, key := range keys {
			fmt.Fprintf(&b, "**%s**\n\n", key)
			writeDirection(&b, directions[key])
			b.WriteByte('\n')
		}
	}
	if len(p.Checks) > 0 {
		b.WriteString("## Acceptance checks\n\n")
		for _, check := range p.Checks {
			fmt.Fprintf(&b, "- %s\n", strings.ReplaceAll(check, "\n", "\n  "))
		}
		b.WriteByte('\n')
	}
	if len(p.Warnings) > 0 {
		b.WriteString("## Warnings\n\n")
		for _, warning := range p.Warnings {
			fmt.Fprintf(&b, "- %s", displayText(warning.Message))
			if warning.Fix != "" {
				fmt.Fprintf(&b, " Fix: %s", displayText(warning.Fix))
			}
			b.WriteByte('\n')
		}
		b.WriteByte('\n')
	}
	writePromptAssignments(&b, p)
	if p.Research != "" {
		b.WriteString("\n## Research evidence\n\n")
		writeParagraph(&b, p.direction("frame.research-evidence"))
		b.WriteString(p.Research)
	}
	b.WriteString("\n## Task\n\n")
	b.WriteString(p.Task)
	if !strings.HasSuffix(p.Task, "\n") {
		b.WriteByte('\n')
	}
	return b.String()
}

func writePromptAssignments(b *strings.Builder, p Plan) {
	type row struct {
		promptGroup
		ids []string
	}
	rows := make([]row, 0)
	indices := make(map[promptGroup]int)
	add := func(a Assignment) {
		key := promptGroup{owner: a.Owner, role: a.Role, phase: a.Phase, condition: a.Condition,
			context: sessionContext(a), wave: a.Wave, model: a.Model, does: a.Does, writes: a.Writes, checks: len(a.Checks),
			lead: a.Lead, workflow: a.Workflow, follows: a.Follows}
		i, ok := indices[key]
		if !ok {
			i = len(rows)
			indices[key] = i
			rows = append(rows, row{promptGroup: key})
		}
		rows[i].ids = append(rows[i].ids, a.ID)
	}
	add(p.Root)
	for _, a := range p.Nodes {
		add(a)
	}
	b.WriteString("## Assignments\n\n| Wave | Owner | Count | Assignment IDs | Role | Does | Context | Phase | Route, model ID and effort | Writes | Checks | Start condition |\n| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |\n")
	for _, row := range rows {
		condition := row.condition
		if row.follows > 0 {
			condition = strings.TrimSpace(fmt.Sprintf("starts after lead %d finishes. %s", row.follows, condition))
		}
		fmt.Fprintf(b, "| %d | %s | %d | %s | %s | %s | %s | %s | %s | %s | %d | %s |\n", row.wave, markdownCell(row.owner),
			len(row.ids), markdownCell(strings.Join(row.ids, ", ")), markdownCell(row.role), markdownCell(row.does), row.context, markdownCell(row.phase),
			markdownCell(modelSummary(row.model)), markdownCell(row.writes), row.checks, markdownCell(condition))
	}
	writePromptModelDetails(b, p.Root.Model, p.Nodes)
}

func writePromptModelDetails(b *strings.Builder, root catalog.Selection, nodes []Assignment) {
	seen := make(map[catalog.Selection]bool)
	write := func(m catalog.Selection) {
		if seen[m] {
			return
		}
		if len(seen) == 0 {
			b.WriteString("\n## Model bindings\n\n")
		}
		seen[m] = true
		fmt.Fprintf(b, "- %s", displayText(modelSummary(m)))
		for _, item := range [][2]string{{"selector", m.Requested}, {"provider", m.Provider}, {"effort", m.Effort}, {"native parameter", m.EffortParameter}, {"snapshot", m.Snapshot}, {"digest", m.Digest}} {
			if item[1] != "" {
				fmt.Fprintf(b, " · %s %s", item[0], displayText(item[1]))
			}
		}
		for _, item := range []string{m.Notice, m.Alternative} {
			if item != "" {
				fmt.Fprintf(b, " · %s", displayText(item))
			}
		}
		b.WriteByte('\n')
	}
	write(root)
	for _, a := range nodes {
		write(a.Model)
	}
}

var markdownTableEscapes = strings.NewReplacer(`\`, `\\`, `|`, `\|`)

func markdownCell(s string) string {
	return markdownTableEscapes.Replace(displayText(s))
}

func displayText(s string) string {
	var b strings.Builder
	start := 0
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == utf8.RuneError && size == 1:
			b.WriteString(s[start:i])
			fmt.Fprintf(&b, `\x%02x`, s[i])
			start = i + size
		case !unicode.IsPrint(r):
			b.WriteString(s[start:i])
			quoted := strconv.QuoteRune(r)
			b.WriteString(quoted[1 : len(quoted)-1])
			start = i + size
		}
		i += size
	}
	if start == 0 {
		return s
	}
	b.WriteString(s[start:])
	return b.String()
}
