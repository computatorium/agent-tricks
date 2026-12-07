package tui

import (
	"strings"
	"unicode"

	"golang.org/x/text/width"
)

// Cell is one character position. A wide character occupies a lead cell
// holding the rune and a following continuation cell whose Rune is 0.
type Cell struct {
	Rune  rune
	Style Style
}

const continuation rune = 0

// Size is a width and height in cells.
type Size struct{ W, H int }

// Rect is a region of a Buffer.
type Rect struct{ X, Y, W, H int }

// Empty reports whether the region has no cells.
func (r Rect) Empty() bool { return r.W <= 0 || r.H <= 0 }

// Inset shrinks the region by n cells on every side.
func (r Rect) Inset(n int) Rect {
	return Rect{X: r.X + n, Y: r.Y + n, W: max(r.W-2*n, 0), H: max(r.H-2*n, 0)}
}

// Row is the single line at offset y inside the region.
func (r Rect) Row(y int) Rect { return Rect{X: r.X, Y: r.Y + y, W: r.W, H: 1} }

// Columns splits the region into a left part of the given width and the rest.
func (r Rect) Columns(left int) (Rect, Rect) {
	left = min(max(left, 0), r.W)
	return Rect{X: r.X, Y: r.Y, W: left, H: r.H}, Rect{X: r.X + left, Y: r.Y, W: r.W - left, H: r.H}
}

// Rows splits the region into a top part of the given height and the rest.
func (r Rect) Rows(top int) (Rect, Rect) {
	top = min(max(top, 0), r.H)
	return Rect{X: r.X, Y: r.Y, W: r.W, H: top}, Rect{X: r.X, Y: r.Y + top, W: r.W, H: r.H - top}
}

// Buffer is a grid of cells that widgets draw into. Drawing outside it is
// ignored, so widgets need no bounds checks of their own.
type Buffer struct {
	size  Size
	cells []Cell
}

// NewBuffer returns a blank buffer.
func NewBuffer(w, h int) *Buffer {
	b := &Buffer{}
	b.Resize(w, h)
	return b
}

// Resize changes the size and clears the contents.
func (b *Buffer) Resize(w, h int) {
	w, h = max(w, 0), max(h, 0)
	b.size = Size{w, h}
	b.cells = make([]Cell, w*h)
	b.Clear(Style{})
}

// Size is the buffer's width and height.
func (b *Buffer) Size() Size { return b.size }

// Bounds is the whole buffer as a Rect.
func (b *Buffer) Bounds() Rect { return Rect{W: b.size.W, H: b.size.H} }

// Clear blanks every cell with the style.
func (b *Buffer) Clear(style Style) { b.Fill(b.Bounds(), ' ', style) }

// At returns the cell at a position; outside the buffer it is a blank.
func (b *Buffer) At(x, y int) Cell {
	if x < 0 || y < 0 || x >= b.size.W || y >= b.size.H {
		return Cell{Rune: ' '}
	}
	return b.cells[y*b.size.W+x]
}

// Fill sets every cell of a region to one character and style.
func (b *Buffer) Fill(r Rect, ch rune, style Style) {
	for y := r.Y; y < r.Y+r.H; y++ {
		for x := r.X; x < r.X+r.W; x++ {
			b.put(x, y, Cell{Rune: ch, Style: style})
		}
	}
}

// AddAttrs adds attributes to every cell of a region and keeps the text.
func (b *Buffer) AddAttrs(r Rect, attrs Attr) {
	for y := r.Y; y < r.Y+r.H; y++ {
		for x := r.X; x < r.X+r.W; x++ {
			if x >= 0 && y >= 0 && x < b.size.W && y < b.size.H {
				b.cells[y*b.size.W+x].Style.Attrs |= attrs
			}
		}
	}
}

// put stores one cell, repairing a wide character it cuts in half.
func (b *Buffer) put(x, y int, c Cell) {
	if x < 0 || y < 0 || x >= b.size.W || y >= b.size.H {
		return
	}
	i := y*b.size.W + x
	if b.cells[i].Rune == continuation && x > 0 {
		b.cells[i-1] = Cell{Rune: ' ', Style: b.cells[i-1].Style}
	}
	if x+1 < b.size.W && b.cells[i+1].Rune == continuation && c.Rune != continuation {
		b.cells[i+1] = Cell{Rune: ' ', Style: b.cells[i+1].Style}
	}
	b.cells[i] = c
}

// RuneWidth is how many columns a character takes: 0 for combining marks and
// control characters (C0, DEL and C1), 2 for East Asian wide characters and 1 otherwise.
func RuneWidth(r rune) int {
	switch {
	case r < ' ' || r == 0x7f:
		return 0
	case r >= 0x80 && r <= 0x9f:
		// C1 controls: a terminal reads UTF-8 U+009B and U+009D as CSI and
		// OSC, so they must never reach it as text.
		return 0
	case r < 0x7f:
		return 1
	case unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r) || unicode.Is(unicode.Cf, r):
		return 0
	}
	switch width.LookupRune(r).Kind() {
	case width.EastAsianWide, width.EastAsianFullwidth:
		return 2
	}
	return 1
}

// TextWidth is the number of columns text occupies.
func TextWidth(text string) int {
	total := 0
	for _, r := range text {
		total += RuneWidth(r)
	}
	return total
}

// Text draws text at (x, y), clipped to clip, and returns the columns it
// advanced. A wide character that does not fit the clip is replaced by a
// blank so the next cell stays aligned.
func (b *Buffer) Text(clip Rect, x, y int, text string, style Style) int {
	start := x
	for _, r := range text {
		w := RuneWidth(r)
		if w == 0 {
			continue
		}
		inside := y >= clip.Y && y < clip.Y+clip.H && x >= clip.X && x+w <= clip.X+clip.W
		if inside {
			b.put(x, y, Cell{Rune: r, Style: style})
			if w == 2 {
				b.put(x+1, y, Cell{Rune: continuation, Style: style})
			}
		} else if y >= clip.Y && y < clip.Y+clip.H && x >= clip.X && x < clip.X+clip.W {
			b.put(x, y, Cell{Rune: ' ', Style: style})
		}
		x += w
	}
	return x - start
}

// Lines returns the buffer as text, one string per row with trailing spaces
// removed. Tests use it to compare what widgets drew.
func (b *Buffer) Lines() []string {
	lines := make([]string, b.size.H)
	for y := range lines {
		var line strings.Builder
		for x := 0; x < b.size.W; x++ {
			if c := b.cells[y*b.size.W+x]; c.Rune != continuation {
				line.WriteRune(c.Rune)
			}
		}
		lines[y] = strings.TrimRight(line.String(), " ")
	}
	return lines
}
