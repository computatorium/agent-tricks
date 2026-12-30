package dash

import (
	"cmp"
	"math"
	"slices"
	"strings"

	"agenttricks/internal/tui"
	"agenttricks/internal/usage"
	"agenttricks/internal/usage/report"
)

// dataRow separates the numeric sort keys and detail target from the rendered
// cells. NaN marks a cell without a numeric sort key.
type dataRow struct {
	cells []report.Parts
	sort  []float64
	drill drill
}

type drill struct {
	dimension usage.Dimension
	value     string
}

// Sessions with the same ID from two different harnesses need both terms.
func sessionValue(s usage.SessionRow) string {
	if s.SharedID {
		return s.Harness + workSeparator + s.ID
	}
	return s.ID
}

func (d drill) apply(f *usage.Filter) error {
	if d.dimension == usage.DimSession {
		if harness, id, ok := splitWork(d.value); ok {
			if err := f.SetExact(string(usage.DimHarness), harness); err != nil {
				return err
			}
			d.value = id
		}
	}
	return f.SetExact(string(d.dimension), d.value)
}

// grid is the rows of a table screen before sorting.
type grid struct {
	columns []report.Column
	rows    []dataRow
	flex    int // the column that shrinks to fit; the first by default
}

// sortState names the sort column. Column -1 preserves the grid builder's order
// before applying reverse.
type sortState struct {
	column  int
	reverse bool
}

var naturalOrder = sortState{column: -1}

// text is a text cell's value for sorting, lower case.
func text(parts report.Parts) string { return strings.ToLower(parts.Plain()) }

// rowOf builds a row from cells and their numeric keys; a missing key is NaN.
func rowOf(d drill, cells []report.Parts, keys map[int]float64) dataRow {
	row := dataRow{cells: cells, drill: d, sort: make([]float64, len(cells))}
	for i := range row.sort {
		key, ok := keys[i]
		if !ok {
			key = math.NaN()
		}
		row.sort[i] = key
	}
	return row
}

// sorted returns the rows in the order the state asks for. Text columns sort
// ascending and number columns descending; reverse flips either.
func (g grid) sorted(s sortState) []dataRow {
	rows := slices.Clone(g.rows)
	if s.column >= 0 && s.column < len(g.columns) {
		slices.SortStableFunc(rows, func(a, b dataRow) int {
			x, y := a.sort[s.column], b.sort[s.column]
			if math.IsNaN(x) || math.IsNaN(y) {
				return cmp.Compare(text(a.cells[s.column]), text(b.cells[s.column]))
			}
			return cmp.Compare(y, x)
		})
	}
	if s.reverse {
		slices.Reverse(rows)
	}
	return rows
}

// next moves to the following sort column, ending at the natural order.
func (s sortState) next(columns int) sortState {
	s.column++
	if s.column >= columns {
		s.column = -1
	}
	return s
}

// tableOf prepares a tui.Table for the rows, keeping the selection.
func tableOf(t *tui.Table, theme tui.Theme, g grid, rows []dataRow, s sortState) {
	t.Columns = make([]tui.Column, len(g.columns))
	for i, c := range g.columns {
		title := c.Title
		if i == s.column {
			title += " " + sortArrow(theme, s)
		}
		align := tui.AlignLeft
		if c.Right {
			align = tui.AlignRight
		}
		t.Columns[i] = tui.Column{Title: title, Align: align, Flex: i == g.flex}
	}
	t.Rows = make([][]tui.TableCell, len(rows))
	for i, row := range rows {
		t.Rows[i] = make([]tui.TableCell, len(row.cells))
		for j, cell := range row.cells {
			t.Rows[i][j] = cellOf(theme, cell)
		}
	}
	t.Selected = min(max(t.Selected, 0), max(len(rows)-1, 0))
	if len(rows) == 0 {
		t.Selected = -1
	}
}

// sortArrow marks the sorted column: down for the default direction.
func sortArrow(theme tui.Theme, s sortState) string {
	if s.reverse {
		return theme.Glyph(tui.GlyphUp)
	}
	return theme.Glyph(tui.GlyphDown)
}
