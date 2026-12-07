// Package ui writes ax output for whoever is reading it. A person at a
// terminal gets color, Unicode and motion; an agent or a pipe gets plain,
// stable, compact text (CLAUDE.md R8). Commands describe what to show and
// never write escape sequences themselves.
package ui

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// State is the outcome a status line reports.
type State string

const (
	StateOK   State = "ok"
	StateWarn State = "warn"
	StateFail State = "fail"
	StateInfo State = "info"
)

// Style is a text emphasis. It only has an effect where color is available.
type Style int

const (
	StylePlain Style = iota
	StyleBold
	StyleDim
	StyleGreen
	StyleYellow
	StyleRed
	StyleCyan
)

// styleTones maps each emphasis to the tone whose look it shares with the dash.
var styleTones = map[Style]Tone{
	StyleBold: ToneStrong, StyleDim: ToneDim, StyleGreen: ToneGood, StyleYellow: ToneWarn, StyleRed: ToneBad, StyleCyan: ToneAccent,
}

// Glyph is a symbol with an ASCII fallback.
type Glyph int

const (
	GlyphArrow    Glyph = iota // a change from one thing to another
	GlyphDot                   // a separator inside a line
	GlyphDash                  // a break in a sentence
	GlyphEllipsis              // text cut short
	GlyphRule                  // one cell of a horizontal rule
	GlyphMultiply              // times
)

var glyphs = map[Glyph][2]string{
	GlyphArrow: {"→", "->"}, GlyphDot: {"·", "-"}, GlyphDash: {"—", "-"},
	GlyphEllipsis: {"…", "..."}, GlyphRule: {"─", "-"}, GlyphMultiply: {"×", "x"},
}

// Printer writes to one destination with fixed capabilities. Its methods never
// return errors so call sites stay readable; Err reports the first failed write.
type Printer struct {
	mu    sync.Mutex
	out   io.Writer
	caps  Caps
	err   error
	delay time.Duration // how long work runs before Progress shows itself
}

// progressDelay is how long work may run before a spinner appears (R8).
const progressDelay = 150 * time.Millisecond

// New returns a Printer for out.
func New(out io.Writer, caps Caps) *Printer {
	return &Printer{out: out, caps: caps, delay: progressDelay}
}

// Caps returns the capabilities the Printer was built with.
func (p *Printer) Caps() Caps { return p.caps }

// Err returns the first write error, if any.
func (p *Printer) Err() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.err
}

// Glyph returns the symbol for g, or its ASCII form where Unicode is off.
func (p *Printer) Glyph(g Glyph) string {
	forms := glyphs[g]
	if p.caps.Unicode {
		return forms[0]
	}
	return forms[1]
}

// Paint wraps text in the style when color is on.
func (p *Printer) Paint(style Style, text string) string {
	tone, ok := styleTones[style]
	if !ok {
		return Clean(text)
	}
	return p.PaintTone(tone, text)
}

// PaintTone wraps text in the look of the tone at the detected colour depth.
// A writer that shows colour without a known depth gets the sixteen colours.
func (p *Printer) PaintTone(tone Tone, text string) string {
	text = Clean(text)
	if !p.caps.Color || text == "" {
		return text
	}
	depth := p.caps.Depth
	if depth == DepthNone {
		depth = Depth16
	}
	return LookOf(tone, depth).SGR(depth) + text + "\x1b[0m"
}

// Clean removes what could drive the reader's terminal instead of being
// shown: C0 controls other than newline and tab, ESC, DEL, C1 controls and the
// bidirectional override and isolate characters. Text that came from a log, a
// network response or a path may carry them.
func Clean(text string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\t':
			return r
		case r < 0x20, r >= 0x7f && r <= 0x9f, r >= 0x202a && r <= 0x202e, r >= 0x2066 && r <= 0x2069:
			return -1
		}
		return r
	}, text)
}

// cleanArgs cleans the string and error arguments of a format call.
func cleanArgs(args []any) []any {
	cleaned := make([]any, len(args))
	for i, arg := range args {
		switch v := arg.(type) {
		case string:
			cleaned[i] = Clean(v)
		case error:
			cleaned[i] = Clean(v.Error())
		case fmt.Stringer:
			cleaned[i] = Clean(v.String())
		default:
			cleaned[i] = arg
		}
	}
	return cleaned
}

func (p *Printer) write(text string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.err == nil {
		_, p.err = io.WriteString(p.out, text)
	}
}

// Line writes one formatted line.
func (p *Printer) Line(format string, args ...any) {
	p.write(fmt.Sprintf(format, cleanArgs(args)...) + "\n")
}

// Span is text rendered with one terminal tone.
type Span struct {
	Text string
	Tone Tone
}

// StyledLine cleans each span before applying its tone and writes the complete line.
func (p *Printer) StyledLine(spans ...Span) {
	var line strings.Builder
	for _, span := range spans {
		line.WriteString(p.PaintTone(span.Tone, span.Text))
	}
	p.line(line.String())
}

// line writes text the printer has already cleaned and styled itself.
func (p *Printer) line(text string) { p.write(text + "\n") }

// Print writes its operands separated by spaces and ends the line, as
// fmt.Println does, with every piece of text cleaned.
func (p *Printer) Print(operands ...any) { p.write(fmt.Sprintln(cleanArgs(operands)...)) }

// Text writes text that carries its own layout, such as a rendered plan or an
// export, cleaned and with no line end added.
func (p *Printer) Text(text string) { p.write(Clean(text)) }

// Heading writes a section title.
func (p *Printer) Heading(text string) { p.line(p.PaintTone(ToneHeading, text)) }

// Paragraph writes text wrapped to the width, at most 80 columns, with every
// line after the first indented by hang. Words are never broken, so a long
// URL stays whole.
func (p *Printer) Paragraph(first, hang, text string) {
	width := min(p.caps.Width, defaultWidth)
	if width <= 0 {
		width = defaultWidth
	}
	line := first
	empty := true
	for word := range strings.FieldsSeq(Clean(text)) {
		if !empty && utf8.RuneCountInString(line)+1+utf8.RuneCountInString(word) > width {
			p.line(line)
			line, empty = hang, true
		}
		if !empty {
			line += " "
		}
		line += word
		empty = false
	}
	p.line(line)
}

// Note writes secondary text that a reader may skip.
func (p *Printer) Note(text string) { p.line(p.Paint(StyleDim, text)) }

// Status writes one outcome line such as "ok  hooks installed". The label is
// a symbol on a Unicode terminal and the word elsewhere, so scripts can match
// on it.
func (p *Printer) Status(state State, text string) {
	label := fmt.Sprintf("%-4s", state)
	style := map[State]Style{StateOK: StyleGreen, StateWarn: StyleYellow, StateFail: StyleRed, StateInfo: StyleCyan}[state]
	if p.caps.Unicode {
		label = map[State]string{StateOK: "✓", StateWarn: "!", StateFail: "✗", StateInfo: "•"}[state]
		label += strings.Repeat(" ", 3)
	}
	p.line(p.Paint(style, label) + "  " + Clean(text))
}

// Pairs writes aligned "name  value" lines.
func (p *Printer) Pairs(pairs [][2]string) {
	rows := make([][]string, len(pairs))
	for i, pair := range pairs {
		rows[i] = pair[:]
	}
	p.table(nil, rows, StyleDim, nil)
}

// Table writes rows in aligned columns under optional headers. On a terminal
// a rule follows the headers, and a trailing cell can be shortened when
// enough room remains to show part of it. Plain output keeps full cells.
func (p *Printer) Table(headers []string, rows [][]string) { p.table(headers, rows, StylePlain, nil) }

// ToneTable is Table with a tone for each cell below the headers: tone(row,
// column) counts from the first data row. Cells that ask for ToneNormal keep
// the table's own look, and nothing is painted where colour is off.
func (p *Printer) ToneTable(headers []string, rows [][]string, tone func(row, column int) Tone) {
	p.table(headers, rows, StylePlain, tone)
}

func (p *Printer) table(headers []string, rows [][]string, firstColumn Style, tone func(row, column int) Tone) {
	all := cleanRows(rows)
	if len(headers) > 0 {
		all = append(cleanRows([][]string{headers}), all...)
	}
	widths := columnWidths(all)
	firstRow := min(len(headers), 1) // data rows start below the header row
	const gap = 2
	for r, row := range all {
		var line strings.Builder
		for i, cell := range row {
			last := i == len(row)-1
			if last {
				cell = p.fit(cell, widths, i, gap)
			}
			styled := cell
			switch {
			case len(headers) > 0 && r == 0:
				styled = p.PaintTone(ToneLabel, cell)
			case tone != nil && tone(r-firstRow, i) != ToneNormal:
				styled = p.PaintTone(tone(r-firstRow, i), cell)
			case i == 0:
				styled = p.Paint(firstColumn, cell)
			}
			line.WriteString(styled)
			if !last {
				line.WriteString(strings.Repeat(" ", widths[i]-utf8.RuneCountInString(cell)+gap))
			}
		}
		p.write(strings.TrimRight(line.String(), " ") + "\n")
		if len(headers) > 0 && r == 0 && p.caps.Terminal {
			p.write(p.Paint(StyleDim, strings.Repeat(p.Glyph(GlyphRule), min(p.caps.Width, totalWidth(widths, gap)))) + "\n")
		}
	}
}

func cleanRows(rows [][]string) [][]string {
	cleaned := make([][]string, len(rows))
	for i, row := range rows {
		cleaned[i] = make([]string, len(row))
		for j, cell := range row {
			cleaned[i][j] = Clean(cell)
		}
	}
	return cleaned
}

// fit shortens the last cell when the earlier columns leave it usable space.
func (p *Printer) fit(cell string, widths []int, column, gap int) string {
	if !p.caps.Terminal || column == 0 {
		return cell
	}
	room := p.caps.Width - (totalWidth(widths[:column], gap) + gap)
	if room < 8 || utf8.RuneCountInString(cell) <= room {
		return cell
	}
	ellipsis := p.Glyph(GlyphEllipsis)
	runes := []rune(cell)
	return string(runes[:room-utf8.RuneCountInString(ellipsis)]) + ellipsis
}

func totalWidth(widths []int, gap int) int {
	total := 0
	for _, w := range widths {
		total += w + gap
	}
	return max(total-gap, 0)
}

func columnWidths(rows [][]string) []int {
	var widths []int
	for _, row := range rows {
		for i, cell := range row {
			if i == len(widths) {
				widths = append(widths, 0)
			}
			widths[i] = max(widths[i], utf8.RuneCountInString(cell))
		}
	}
	return widths
}

// JSON writes v as indented JSON.
func (p *Printer) JSON(v any) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.err != nil {
		return
	}
	encoder := json.NewEncoder(p.out)
	encoder.SetIndent("", "  ")
	p.err = encoder.Encode(v)
}
