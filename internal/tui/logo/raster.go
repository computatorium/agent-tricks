package logo

import (
	"slices"
	"strconv"
	"strings"
	"sync"

	"agenttricks/internal/tui"
)

// Cell is one character of a rendered logo. Blank cells have no colour.
type Cell struct {
	Rune  rune
	Color tui.Color
}

// quadrants is indexed by bits: 1 upper left, 2 upper right, 4 lower left, 8 lower right.
const quadrants = " ▘▝▀▖▌▞▛▗▚▐▜▄▙▟█"

var quadrantRunes = []rune(quadrants)

var (
	cacheMu sync.Mutex
	cache   = map[gridKey][][]Cell{}
)

type gridKey struct {
	name string
	rows int
}

// Grid is the logo as rows of cells. Grids are made on first use and kept; the
// result is shared and must not be modified.
func Grid(name string, rows int) [][]Cell {
	e := find(name)
	key := gridKey{e.name, rows}
	cacheMu.Lock()
	defer cacheMu.Unlock()
	if cells, ok := cache[key]; ok {
		return cells
	}
	cells := rasterise(e, rows)
	cache[key] = cells
	return cells
}

func rasterise(e entry, rows int) [][]Cell {
	columns := Columns(rows)
	width, height := columns*2, rows*2
	step := 1.0 / samples
	// A quarter-cell is filled when at least half of its samples are inside the shape.
	filled := func(px, py int) bool {
		hits := 0
		for i := 0; i < samples; i++ {
			x := ((float64(px)+(float64(i)+0.5)*step)/float64(width)*2 - 1) * aspect
			for j := 0; j < samples; j++ {
				y := (float64(py)+(float64(j)+0.5)*step)/float64(height)*2 - 1
				if e.shape(x, y) {
					hits++
				}
			}
		}
		return float64(hits) >= samples*samples/2.0
	}
	white, black := tui.RGB(255, 255, 255), tui.RGB(0, 0, 0)
	out := make([][]Cell, rows)
	for r := range out {
		y := (float64(r)+0.5)/float64(rows)*2 - 1
		out[r] = make([]Cell, columns)
		for c := range out[r] {
			bits := 0
			for i, quarter := range [4][2]int{{2 * c, 2 * r}, {2*c + 1, 2 * r}, {2 * c, 2*r + 1}, {2*c + 1, 2*r + 1}} {
				if filled(quarter[0], quarter[1]) {
					bits |= 1 << i
				}
			}
			if bits == 0 {
				out[r][c] = Cell{Rune: ' '}
				continue
			}
			base := tui.Hex(e.color)
			if e.colorAt != nil {
				base = e.colorAt(((float64(c)+0.5)/float64(columns)*2-1)*aspect, y)
			}
			// The shared shading: lighter toward the top, deeper toward the bottom.
			shade := base.Blend(black, 0.16*y)
			if y < 0 {
				shade = base.Blend(white, 0.22*-y)
			}
			out[r][c] = Cell{Rune: quadrantRunes[bits], Color: shade}
		}
	}
	return out
}

// Render returns the logo. With progress below 1 it is a frame of the
// transition from previous (or from an empty canvas when previous is ""): a
// diagonal sweep with a bright edge.
func Render(name string, rows int, previous string, progress float64) [][]Cell {
	fresh := Grid(name, rows)
	var old [][]Cell
	if previous != "" {
		old = Grid(previous, rows)
	}
	columns := Columns(rows)
	clamped := min(max(progress, 0), 1)
	eased := 1 - (1-clamped)*(1-clamped)*(1-clamped)
	const band = 0.16
	front := eased * (1 + band)
	if progress >= 1 {
		front = 2.0
	}
	white, black := tui.RGB(255, 255, 255), tui.RGB(0, 0, 0)
	out := make([][]Cell, rows)
	for r := range out {
		out[r] = make([]Cell, columns)
		for c := range out[r] {
			depth := 0.72*float64(c)/float64(columns) + 0.28*float64(r)/float64(rows) // position along the sweep, 0 to 1
			switch {
			case depth <= front-band:
				out[r][c] = fresh[r][c]
			case depth <= front:
				cell := fresh[r][c]
				cell.Color = cell.Color.Blend(white, 0.75*(1-(front-depth)/band))
				out[r][c] = cell
			case old != nil:
				cell := old[r][c]
				cell.Color = cell.Color.Blend(black, 0.45*eased)
				out[r][c] = cell
			default:
				out[r][c] = Cell{Rune: ' '}
			}
		}
	}
	return out
}

// Lines is the characters of a rendered logo without colour, one string per row.
func Lines(cells [][]Cell) []string {
	lines := make([]string, len(cells))
	for i, row := range cells {
		var line strings.Builder
		for _, cell := range row {
			line.WriteRune(cell.Rune)
		}
		lines[i] = line.String()
	}
	return lines
}

// Plain is the logo as text without colour, for the card.
func Plain(name string, rows int) []string { return Lines(Grid(name, rows)) }

// Draw puts a rendered logo in the buffer with its top left corner at the
// region's.
func Draw(b *tui.Buffer, r tui.Rect, cells [][]Cell) {
	for y, row := range cells {
		for x, cell := range row {
			if cell.Rune != ' ' {
				b.Text(r, r.X+x, r.Y+y, string(cell.Rune), tui.Style{FG: cell.Color})
			}
		}
	}
}

// Caption describes the two lines under a logo: a row of dots marking the
// position of the choice among the choices, then the position (or "auto")
// and the name of the logo showing.
func Caption(choice, name string) (at, total int, position, label string) {
	choices := Choices()
	at = max(slices.Index(choices, choice), 0)
	position = "auto"
	if choice != Auto {
		position = "#" + strconv.Itoa(at)
	}
	return at, len(choices), position, Label(name)
}

// DrawCaption draws the caption centred on the first two rows of the region.
func DrawCaption(b *tui.Buffer, r tui.Rect, choice, name string, theme tui.Theme) {
	at, total, position, label := Caption(choice, name)
	tint := tui.Style{FG: Tint(name)}
	x := r.X + (r.W-total)/2
	for i := 0; i < total; i++ {
		if i == at {
			b.Text(r, x+i, r.Y, theme.Glyph(tui.GlyphDot), tint)
		} else {
			b.Text(r, x+i, r.Y, theme.Glyph(tui.GlyphSparkUnknown), theme.Faint)
		}
	}
	x = r.X + (r.W-tui.TextWidth(position)-2-tui.TextWidth(label))/2
	x += b.Text(r, x, r.Y+1, position+"  ", theme.Dim)
	b.Text(r, x, r.Y+1, label, tint.With(tui.AttrBold))
}
