package dash

import (
	"strings"
	"sync"

	"agenttricks/internal/settings"
	"agenttricks/internal/tui"
)

// settingRow is a group heading or one setting.
type settingRow struct {
	heading string
	spec    settings.Spec
}

// settingRows lists every registered setting under its category heading,
// built once; callers must not change it.
var settingRows = sync.OnceValue(func() []settingRow {
	var rows []settingRow
	for _, group := range settings.Groups() {
		var specs []settings.Spec
		for _, spec := range group.Specs {
			if !isPattern(spec.Name) { // feature.NAME and the like need a concrete name; ax config set takes one
				specs = append(specs, spec)
			}
		}
		if len(specs) == 0 {
			continue
		}
		rows = append(rows, settingRow{heading: group.Category})
		for _, spec := range specs {
			rows = append(rows, settingRow{spec: spec})
		}
	}
	return rows
})

// isPattern reports a registry name that stands for a family, such as
// feature.NAME or role.ROLE.model: a segment written in capitals.
func isPattern(name string) bool {
	for _, segment := range strings.Split(name, ".") {
		if segment != "" && segment == strings.ToUpper(segment) && segment != strings.ToLower(segment) {
			return true
		}
	}
	return false
}

// clampSetting keeps the selection on a setting, not a heading.
func clampSetting(rows []settingRow, selected int) int {
	selected = min(max(selected, 0), len(rows)-1)
	for selected < len(rows)-1 && rows[selected].heading != "" {
		selected++
	}
	return selected
}

// moveSetting moves the selection over settings, skipping headings.
func (m *model) moveSetting(key tui.Key) {
	rows := settingRows()
	step := scrollBy(key)
	target := min(max(m.selected+step, 0), len(rows)-1)
	switch {
	case step < 0:
		for target > 0 && rows[target].heading != "" {
			target--
		}
		if rows[target].heading != "" {
			target = m.selected
		}
	default:
		target = clampSetting(rows, target)
	}
	m.selected = target
}

// drawSettings lists every setting with its value, default and meaning.
func (m *model) drawSettings(b *tui.Buffer, r tui.Rect, theme tui.Theme) {
	rows := settingRows()
	m.selected = clampSetting(rows, m.selected)
	offset := min(max(m.selectedOffset(r.H), 0), max(len(rows)-r.H, 0))
	for y := 0; y < r.H && offset+y < len(rows); y++ {
		row, line := rows[offset+y], r.Row(y)
		if row.heading != "" {
			tui.DrawText(b, line, strings.ToUpper(row.heading), theme.Header, tui.AlignLeft, theme)
			continue
		}
		m.drawSetting(b, line, theme, row.spec)
		if offset+y == m.selected {
			b.AddAttrs(line, tui.AttrReverse)
		}
	}
}

// Widths of the columns of a setting row; the default column needs a wide
// terminal and the meaning takes what is left.
const (
	nameWidth    = 30
	valueWidth   = 20
	defaultWidth = 18
	wideDefaults = 110
)

func (m *model) drawSetting(b *tui.Buffer, line tui.Rect, theme tui.Theme, spec settings.Spec) {
	value := m.cfg.Option(spec.Name)
	valueStyle := theme.Text
	if value != spec.Default {
		valueStyle = theme.Accent
	}
	type cell struct {
		text  string
		width int // 0 takes the rest of the line
		style tui.Style
	}
	cells := []cell{{spec.Name, nameWidth, theme.Text}, {value, valueWidth, valueStyle}}
	if line.W >= wideDefaults {
		cells = append(cells, cell{"default " + spec.Default, defaultWidth, theme.Faint})
	}
	cells = append(cells, cell{spec.Meaning, 0, theme.Dim})
	x := line.X + 2
	for _, c := range cells {
		room := line.X + line.W - x
		if room <= 0 {
			return
		}
		width := room
		if c.width > 0 {
			width = min(c.width, room)
		}
		tui.DrawText(b, tui.Rect{X: x, Y: line.Y, W: width, H: 1}, c.text, c.style, tui.AlignLeft, theme)
		x += width + 1
	}
}

// selectedOffset is the first row to show so that the selection is visible,
// with its heading when it is the first setting of a group.
func (m *model) selectedOffset(height int) int {
	offset := m.scroll[screenSettings]
	offset = min(offset, m.selected)
	offset = max(offset, m.selected-height+1)
	m.scroll[screenSettings] = offset
	return offset
}
