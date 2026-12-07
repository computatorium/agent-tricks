package tui

import (
	"bytes"
	"io"
	"strconv"
)

// Screen turns buffers into the smallest terminal output that makes the
// terminal show them: it remembers the last frame and writes only the cells
// that differ, moving the cursor and changing style as needed.
type Screen struct {
	out   io.Writer
	depth Depth
	prev  *Buffer
	frame bytes.Buffer
}

// NewScreen returns a Screen writing to out. The first frame, and the first
// after Invalidate or a size change, repaints everything.
func NewScreen(out io.Writer, depth Depth) *Screen { return &Screen{out: out, depth: depth} }

// Invalidate makes the next Render repaint the whole screen, for when
// something else may have drawn over it.
func (s *Screen) Invalidate() { s.prev = nil }

// Render shows b and returns the number of bytes written; an identical frame
// writes nothing. The whole frame goes out in one write.
func (s *Screen) Render(b *Buffer) (int, error) {
	s.frame.Reset()
	if s.prev == nil || s.prev.Size() != b.Size() {
		s.frame.WriteString("\x1b[0m\x1b[2J")
		s.prev = NewBuffer(b.Size().W, b.Size().H)
	}
	s.diff(b)
	if s.frame.Len() == 0 {
		return 0, nil
	}
	count, err := s.out.Write(s.frame.Bytes())
	return count, err
}

// diff appends the changes from the remembered frame to b and remembers b.
func (s *Screen) diff(b *Buffer) {
	size := b.Size()
	cursorX, cursorY := -1, -1
	var current Style
	for y := 0; y < size.H; y++ {
		for x := 0; x < size.W; x++ {
			cell := b.At(x, y)
			if cell.Rune == continuation || cell == s.prev.At(x, y) {
				continue
			}
			if cursorX != x || cursorY != y {
				s.frame.WriteString("\x1b[" + strconv.Itoa(y+1) + ";" + strconv.Itoa(x+1) + "H")
			}
			if cell.Style != current {
				s.frame.WriteString(cell.Style.sgr(s.depth))
				current = cell.Style
			}
			s.frame.WriteRune(cell.Rune)
			cursorX, cursorY = x+RuneWidth(cell.Rune), y
			if cursorX >= size.W {
				cursorX = -1 // the cursor is parked at the margin; force a move
			}
		}
	}
	if current != (Style{}) {
		s.frame.WriteString("\x1b[0m")
	}
	copy(s.prev.cells, b.cells)
}
