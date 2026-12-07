package dash

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"agenttricks/internal/tui"
	"agenttricks/internal/tui/logo"
	"agenttricks/internal/usage/report"
)

type overviewCache struct {
	snap, work, logins uint64
	raw                string
	widgets            []Widget
	valid              bool
}

func (m *model) overviewWidgets() []Widget {
	raw := m.cfg.Option(LayoutSetting)
	cache := &m.overviewMemo
	if !cache.valid || cache.snap != m.snapSeq || cache.work != m.workSeq || cache.logins != m.loginSeq || cache.raw != raw {
		layout := ResolveLayout(raw, m.snap, m.work, m.logins)
		*cache = overviewCache{snap: m.snapSeq, work: m.workSeq, logins: m.loginSeq, raw: raw,
			widgets: WidgetsWithLogins(m.snap, m.work, m.logins, layout), valid: true}
	}
	return cache.widgets
}

func (m *model) drawOverview(b *tui.Buffer, r tui.Rect, theme tui.Theme, now time.Time) {
	if !m.ready() {
		text := fmt.Sprintf("reading usage logs%s %d%%", theme.Glyph(tui.GlyphEllipsis), int(m.fraction()*100))
		tui.DrawText(b, r.Row(0), text, theme.Dim, tui.AlignLeft, theme)
		return
	}
	var tipsArea tui.Rect
	tips := tipLines(theme, m.currentTips(), r.W, m.tipsShown())
	if len(tips) > 0 && r.H >= len(tips)+8 {
		r, tipsArea = r.Rows(r.H - len(tips))
		drawLines(b, tipsArea, theme, tips, 0)
	}
	widgets := m.overviewWidgets()
	if len(widgets) == 0 {
		tui.DrawText(b, r.Row(0), "No widgets shown. Press w to choose.", theme.Dim, tui.AlignLeft, theme)
		return
	}
	if r.W >= 112 && r.H >= 20 && m.logoShown != "" && theme.Unicode {
		r = m.drawOverviewLogo(b, r, theme, now)
	}
	grid, height := widgetGrid(widgets, r.W)
	if height > r.H {
		r, tipsArea = r.Rows(r.H - 1)
	}
	offset := min(m.scroll[screenOverview], max(height-r.H, 0))
	m.scroll[screenOverview] = offset
	for _, tile := range grid {
		drawWidget(b, r, tile, offset, theme)
	}
	if height > r.H {
		hint := fmt.Sprintf("Rows %d-%d of %d  Up/Down scroll", offset+1, offset+r.H, height)
		tui.DrawText(b, tipsArea, hint, theme.Dim, tui.AlignRight, theme)
	}
}

func (m *model) drawOverviewLogo(b *tui.Buffer, r tui.Rect, theme tui.Theme, now time.Time) tui.Rect {
	const rows = 6
	width := logo.Columns(rows)
	main, side := r.Columns(r.W - width - 2)
	side.X += 2
	side.W = width
	art, caption := side.Rows(rows)
	progress := float64(now.Sub(m.sweepStart)) / float64(sweepDuration)
	logo.Draw(b, art, logo.Render(m.logoShown, rows, m.logoPrevious, progress))
	logo.DrawCaption(b, caption, m.choice, m.logoShown, theme)
	return main
}

type widgetTile struct {
	box    tui.Rect
	widget Widget
}

func widgetGrid(widgets []Widget, width int) ([]widgetTile, int) {
	const gap, minWidth = 2, 25
	columns := min(max((width+gap)/(minWidth+gap), 1), 4)
	cell, remainder := (width-(columns-1)*gap)/columns, (width-(columns-1)*gap)%columns
	var tiles []widgetTile
	column, y, rowHeight := 0, 0, 0
	for _, widget := range widgets {
		span := widgetSpan(widget.Placement.Size, columns)
		if column+span > columns {
			column, y, rowHeight = 0, y+rowHeight+1, 0
		}
		x := column * (cell + gap)
		w := span*cell + (span-1)*gap
		if column+span == columns {
			w += remainder
		}
		height := widgetHeight(widget, w)
		tiles = append(tiles, widgetTile{tui.Rect{X: x, Y: y, W: w, H: height}, widget})
		column += span
		rowHeight = max(rowHeight, height)
	}
	return tiles, y + rowHeight
}

func widgetSpan(size WidgetSize, columns int) int {
	switch size {
	case WidgetWide:
		return columns
	case WidgetLarge:
		return min(columns, 3)
	case WidgetStandard:
		return min(columns, 2)
	default:
		return 1
	}
}

func widgetHeight(widget Widget, width int) int {
	data := widget.Data
	columns := metricColumns(widget, width)
	metrics, entries := visibleWidgetData(widget)
	rows := (len(metrics)+columns-1)/columns + len(entries)
	if len(entries) < len(data.Rows) {
		rows++
	}
	for _, r := range entries {
		rows += len(widgetDetailLines(widget.Placement.Size, r.Detail, width-3))
	}
	if len(data.Series) != 0 {
		rows += 2
	}
	if data.Empty != "" {
		rows++
	}
	return max(rows, 1) + 2
}

func metricColumns(widget Widget, width int) int {
	if widget.Placement.Size == WidgetWide || widget.Placement.Size == WidgetLarge {
		return min(max((width-2)/30, 1), 3)
	}
	return 1
}

func drawWidget(b *tui.Buffer, viewport tui.Rect, tile widgetTile, offset int, theme tui.Theme) {
	box := tile.box
	if box.Y+box.H <= offset || box.Y >= offset+viewport.H {
		return
	}
	widget := tile.widget
	box.X += viewport.X
	box.Y += viewport.Y - offset
	widgetLine := func(x, y, width int, label, value string, style tui.Style) {
		if y < viewport.Y || y >= viewport.Y+viewport.H {
			return
		}
		row := tui.Rect{X: x, Y: y, W: width, H: 1}
		right := min(tui.TextWidth(value), row.W/2)
		left, values := row.Columns(row.W - right)
		if right > 0 {
			left.W--
		}
		if label == "Usage at API prices" && tui.TextWidth(label) > left.W {
			label = "API-price value"
		}
		tui.DrawText(b, left, label, style, tui.AlignLeft, theme)
		tui.DrawText(b, values, value, theme.Text, tui.AlignRight, theme)
	}
	widgetLine(box.X+1, box.Y, box.W-2, widget.Spec.Title, "", theme.Header)
	if box.Y+1 >= viewport.Y && box.Y+1 < viewport.Y+viewport.H {
		rule := strings.Repeat(theme.Glyph(tui.GlyphHorizontal), box.W-2)
		widgetLine(box.X+1, box.Y+1, box.W-2, rule, "", theme.BorderStyle)
	}
	columns := metricColumns(widget, box.W)
	columnWidth := (box.W - 2) / columns
	metrics, entries := visibleWidgetData(widget)
	for index, metric := range metrics {
		x := box.X + 1 + (index%columns)*columnWidth
		y := box.Y + 2 + index/columns
		widgetLine(x, y, columnWidth-1, metric.Label, widgetNumber(metric.Value, metric.Unit), theme.Dim)
	}
	y := box.Y + 2 + (len(metrics)+columns-1)/columns
	if len(widget.Data.Series) > 0 {
		widgetLine(box.X+1, y, box.W-2, widget.Data.SeriesLabel, "", theme.Dim)
		if y++; y >= viewport.Y && y < viewport.Y+viewport.H {
			tui.DrawSparkline(b, tui.Rect{X: box.X + 1, Y: y, W: box.W - 2, H: 1}, widget.Data.Series, theme.Accent, 0, theme)
		}
		y++
	}
	for _, row := range entries {
		detail := widgetDetailLines(widget.Placement.Size, row.Detail, box.W-3)
		if len(detail) > 0 || (widget.Placement.Size == WidgetCompact && box.W < 34) {
			row.Detail = ""
		}
		label, value := widgetRowText(row, theme.Unicode)
		widgetLine(box.X+1, y, box.W-2, label, value, theme.Text)
		y++
		for _, line := range detail {
			if !theme.Unicode {
				line = strings.ReplaceAll(line, "·", "/")
			}
			widgetLine(box.X+2, y, box.W-3, line, "", theme.Dim)
			y++
		}
	}
	if remaining := len(widget.Data.Rows) - len(entries); remaining > 0 {
		widgetLine(box.X+1, y, box.W-2, fmt.Sprintf("+%d more", remaining), "", theme.Dim)
		y++
	}
	if widget.Data.Empty != "" {
		widgetLine(box.X+1, y, box.W-2, widget.Data.Empty, "", theme.Dim)
	}
}

func widgetRowText(row WidgetRow, unicode bool) (label, value string) {
	label = row.Label
	if row.Detail != "" {
		detail := row.Detail
		if !unicode {
			detail = strings.ReplaceAll(detail, report.Dot(true), report.Dot(false))
		}
		label += report.Dot(unicode) + detail
	}
	if row.Unit != "" {
		value = widgetNumber(row.Value, row.Unit)
	}
	return label, value
}

func widgetNumber(value float64, unit string) string {
	switch unit {
	case unitMoney:
		return report.Money(value)
	case unitBurn:
		return report.Money(value) + "/h"
	case unitTokens:
		return report.Tokens(value)
	case unitRate:
		return report.Tokens(value) + " tok/min"
	case unitPercent:
		return report.Percent(value / 100)
	case "requests/session":
		return strconv.FormatFloat(value, 'f', 1, 64)
	case unitCount:
		return report.Count(int64(value))
	default:
		return strings.TrimSpace(strconv.FormatFloat(value, 'f', -1, 64) + " " + unit)
	}
}
