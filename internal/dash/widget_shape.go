package dash

import (
	"strings"

	"agenttricks/internal/tui"
)

func visibleWidgetData(widget Widget) ([]WidgetMetric, []WidgetRow) {
	metrics, rows := widget.Data.Metrics, widget.Data.Rows
	maxRows := len(rows)
	switch widget.Placement.Size {
	case WidgetCompact:
		maxRows = 2
	case WidgetStandard:
		maxRows = 4
	case WidgetWide:
		maxRows = 6
	}
	return metrics, rows[:min(maxRows, len(rows))]
}

// In a tall tile detail belongs below its value. A large tile has space for
// evidence such as observation counts, reset times and estimate confidence.
func widgetDetailLines(size WidgetSize, detail string, width int) []string {
	if detail == "" || (size != WidgetTall && size != WidgetLarge) {
		return nil
	}
	var lines []string
	for _, word := range strings.Fields(detail) {
		last := len(lines) - 1
		if last < 0 || tui.TextWidth(lines[last])+1+tui.TextWidth(word) > width {
			lines = append(lines, word)
		} else {
			lines[last] += " " + word
		}
	}
	return lines
}
