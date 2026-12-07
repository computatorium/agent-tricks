package tui

import (
	"math"
	"reflect"
	"strings"
	"testing"
)

var (
	unicodeTheme = DefaultTheme()
	asciiTheme   = Theme{}
)

func TestTruncateAndPad(t *testing.T) {
	tests := []struct {
		text  string
		limit int
		want  string
	}{
		{"hello", 10, "hello"},
		{"hello world", 8, "hello w…"},
		{"日本語のテキスト", 7, "日本語…"},
		{"hello", 0, ""},
		{"hello", 1, "…"},
	}
	for _, test := range tests {
		if got := Truncate(test.text, test.limit, "…"); got != test.want {
			t.Errorf("Truncate(%q, %d) = %q, want %q", test.text, test.limit, got, test.want)
		}
	}
	if got := Truncate("hello world", 8, "..."); got != "hello..." {
		t.Errorf("ascii ellipsis: %q", got)
	}
	for align, want := range map[Align]string{AlignLeft: "ab   ", AlignRight: "   ab", AlignCenter: " ab  "} {
		if got := Pad("ab", 5, align, "…"); got != want {
			t.Errorf("align %d: %q, want %q", align, got, want)
		}
	}
}

func TestDrawTextAligns(t *testing.T) {
	b := NewBuffer(12, 3)
	DrawText(b, Rect{0, 0, 12, 1}, "left", Style{}, AlignLeft, unicodeTheme)
	DrawText(b, Rect{0, 1, 12, 1}, "right", Style{}, AlignRight, unicodeTheme)
	DrawText(b, Rect{0, 2, 12, 1}, "a very long line", Style{}, AlignLeft, asciiTheme)
	want := []string{"left", "       right", "a very lo..."}
	if got := b.Lines(); !reflect.DeepEqual(got, want) {
		t.Errorf("lines = %q, want %q", got, want)
	}
}

func TestDrawSpansCutsTheWholeLine(t *testing.T) {
	b := NewBuffer(10, 1)
	used := DrawSpans(b, b.Bounds(), []Span{{Text: "abcdef"}, {Text: "ghijkl", Style: unicodeTheme.Dim}}, unicodeTheme)
	if got := b.Lines()[0]; got != "abcdefghi…" || used != 10 {
		t.Errorf("line = %q (%d columns)", got, used)
	}
}

func TestBar(t *testing.T) {
	tests := []struct {
		frac  float64
		width int
		fill  int
	}{{0, 10, 0}, {0.001, 10, 1}, {0.5, 10, 5}, {1, 10, 10}, {2, 10, 10}, {math.NaN(), 10, 0}, {0.5, 0, 0}}
	for _, test := range tests {
		if got := BarFill(test.frac, test.width); got != test.fill {
			t.Errorf("BarFill(%v, %d) = %d, want %d", test.frac, test.width, got, test.fill)
		}
	}
	b := NewBuffer(6, 1)
	DrawBar(b, b.Bounds(), 0.5, unicodeTheme.Good, asciiTheme)
	if got := b.Lines()[0]; got != "===---" {
		t.Errorf("ascii bar = %q", got)
	}
	if b.At(0, 0).Style != unicodeTheme.Good || b.At(5, 0).Style != asciiTheme.Track {
		t.Error("fill and track must use their styles")
	}
}

func TestSparkline(t *testing.T) {
	values := []float64{0, 1, 4, 8, math.NaN()}
	if got := SparkString(values, 0, unicodeTheme); got != "▁▂▅█·" {
		t.Errorf("spark = %q", got)
	}
	if got := SparkString([]float64{1, 2}, 16, asciiTheme); got != ".:" {
		t.Errorf("ascii spark with a higher ceiling = %q", got)
	}
	b := NewBuffer(3, 1)
	DrawSparkline(b, b.Bounds(), []float64{8, 0, 8, 4, 8}, unicodeTheme.Accent, 0, unicodeTheme)
	if got := b.Lines()[0]; got != "█▅█" {
		t.Errorf("only the newest values are kept: %q", got)
	}
}

func TestTabsMarkTheSelectedOne(t *testing.T) {
	b := NewBuffer(30, 1)
	used := DrawTabs(b, b.Bounds(), []string{"today", "7d", "30d"}, 1, unicodeTheme)
	if got := b.Lines()[0]; got != " today   7d   30d" || used != 19 {
		t.Errorf("tabs = %q (%d)", got, used)
	}
	if b.At(9, 0).Style.Attrs&AttrReverse == 0 || b.At(1, 0).Style.Attrs&AttrReverse != 0 {
		t.Error("only the selected tab is reversed")
	}
}

func TestBoxAndOverlay(t *testing.T) {
	b := NewBuffer(20, 6)
	b.Fill(b.Bounds(), 'x', Style{})
	inner := DrawOverlay(b, b.Bounds(), 14, 4, "Title", asciiTheme)
	if inner != (Rect{4, 2, 12, 2}) {
		t.Errorf("inner = %+v", inner)
	}
	want := []string{
		"xxxxxxxxxxxxxxxxxxxx",
		"xxx+- Title ----+xxx",
		"xxx|            |xxx",
		"xxx|            |xxx",
		"xxx+------------+xxx",
		"xxxxxxxxxxxxxxxxxxxx",
	}
	if got := b.Lines(); !reflect.DeepEqual(got, want) {
		t.Errorf("box = %q", got)
	}
	if got := DrawBox(b, Rect{0, 0, 1, 1}, "", Style{}, asciiTheme); !got.Empty() {
		t.Error("a box of one cell has no inside")
	}
}

func TestInputEditing(t *testing.T) {
	in := NewInput("")
	for _, r := range "helo" {
		in.Handle(Char(r))
	}
	in.Handle(Key{Code: KeyLeft})
	in.Handle(Char('l'))
	if in.Value() != "hello" || in.Cursor() != 4 {
		t.Fatalf("after inserting in the middle: %q at %d", in.Value(), in.Cursor())
	}
	steps := []struct {
		key   Key
		value string
		pos   int
	}{
		{Key{Code: KeyBackspace}, "helo", 3},
		{Key{Code: KeyDelete}, "hel", 3},
		{Key{Code: KeyHome}, "hel", 0},
		{Key{Code: KeyBackspace}, "hel", 0},
		{Ctrl('e'), "hel", 3},
		{Ctrl('a'), "hel", 0},
		{Key{Code: KeyRight}, "hel", 1},
		{Ctrl('k'), "h", 1},
		{Ctrl('u'), "", 0},
	}
	for _, step := range steps {
		in.Handle(step.key)
		if in.Value() != step.value || in.Cursor() != step.pos {
			t.Fatalf("after %+v: %q at %d, want %q at %d", step.key, in.Value(), in.Cursor(), step.value, step.pos)
		}
	}
	in.SetValue("model:claude opus")
	in.Handle(Ctrl('w'))
	if in.Value() != "model:claude " {
		t.Errorf("Ctrl-W left %q", in.Value())
	}
	for _, key := range []Key{{Code: KeyEnter}, {Code: KeyEscape}, {Code: KeyTab}, {Code: KeyUp}, Ctrl('c')} {
		if in.Handle(key) {
			t.Errorf("%+v must be left to the caller", key)
		}
	}
	in.SetValue("日本")
	in.Handle(Key{Code: KeyBackspace})
	if in.Value() != "日" {
		t.Errorf("backspace removes one character, left %q", in.Value())
	}
}

func TestInputDrawScrollsToTheCursor(t *testing.T) {
	in := NewInput("abcdefghij")
	b := NewBuffer(6, 1)
	in.Draw(b, b.Bounds(), true, unicodeTheme)
	if got := b.Lines()[0]; got != "fghij" {
		t.Errorf("focused field = %q", got)
	}
	if b.At(5, 0).Style.Attrs&AttrReverse == 0 {
		t.Error("the cursor cell is reversed")
	}
	empty := &Input{Placeholder: "filter"}
	b = NewBuffer(10, 1)
	empty.Draw(b, b.Bounds(), false, unicodeTheme)
	if got := b.Lines()[0]; got != "filter" {
		t.Errorf("placeholder = %q", got)
	}
}

func TestPickList(t *testing.T) {
	list := &PickList{Items: []string{"auto", "rich", "plain", "json"}}
	b := NewBuffer(12, 2)
	list.Draw(b, b.Bounds(), asciiTheme)
	if got := b.Lines(); !reflect.DeepEqual(got, []string{"> auto", "  rich"}) {
		t.Errorf("first page = %q", got)
	}
	list.Handle(Key{Code: KeyEnd})
	list.Draw(b, b.Bounds(), asciiTheme)
	if got := b.Lines(); !reflect.DeepEqual(got, []string{"  plain", "> json"}) || list.Value() != "json" {
		t.Errorf("scrolled = %q selecting %q", got, list.Value())
	}
	list.Handle(Key{Code: KeyDown})
	if list.Value() != "json" || list.Handle(Char('x')) {
		t.Error("the selection stops at the end and other keys are not consumed")
	}
	if !list.Select("rich") || list.Selected != 1 || list.Select("nope") {
		t.Error("Select finds an item by value")
	}
}

func tableCells(rows ...[]string) [][]TableCell {
	out := make([][]TableCell, len(rows))
	for i, row := range rows {
		for _, text := range row {
			out[i] = append(out[i], TableCell{Text: text})
		}
	}
	return out
}

func TestColumnWidths(t *testing.T) {
	columns := []Column{{Title: "model"}, {Title: "tokens", Align: AlignRight}, {Title: "spend", Align: AlignRight}}
	rows := tableCells([]string{"claude-opus-4", "1.5M", "$12.34"}, []string{"gpt", "950", "$0.50"})
	tests := []struct {
		name      string
		available int
		want      []int
	}{
		{"spare room goes to the first column", 40, []int{24, 6, 6}},
		{"exactly the natural width", 13 + 6 + 6 + 4, []int{13, 6, 6}},
		{"the flexible column gives way", 24, []int{8, 6, 6}},
		{"a trailing column drops first", 22, []int{14, 6}},
		{"trailing columns drop when it cannot give enough", 12, []int{12}},
	}
	for _, test := range tests {
		if got := columnWidths(columns, rows, test.available); !reflect.DeepEqual(got, test.want) {
			t.Errorf("%s: %v, want %v", test.name, got, test.want)
		}
	}
	flexSecond := []Column{{Title: "a"}, {Title: "b", Flex: true}}
	if got := columnWidths(flexSecond, tableCells([]string{"x", "y"}), 20); !reflect.DeepEqual(got, []int{1, 17}) {
		t.Errorf("explicit flexible column: %v", got)
	}
}

func TestTableDrawAndScroll(t *testing.T) {
	table := &Table{
		Columns:  []Column{{Title: "name"}, {Title: "n", Align: AlignRight}},
		Rows:     tableCells([]string{"alpha", "1"}, []string{"beta", "22"}, []string{"gamma", "333"}, []string{"delta", "4"}),
		Selected: 0,
	}
	b := NewBuffer(14, 4) // header and three rows, so the list scrolls
	table.Draw(b, b.Bounds(), asciiTheme)
	want := []string{"name        n  ", "alpha       1 ", "beta       22 ", "gamma     333 "}
	for i, line := range b.Lines() {
		if !strings.HasPrefix(line, strings.TrimRight(want[i], " ")) {
			t.Errorf("row %d = %q, want prefix %q", i, line, want[i])
		}
	}
	if b.At(13, 1).Rune != '#' {
		t.Errorf("a scroll handle is shown, got %q", b.At(13, 1).Rune)
	}
	if b.At(0, 1).Style.Attrs&AttrReverse == 0 || b.At(0, 2).Style.Attrs&AttrReverse != 0 {
		t.Error("only the selected row is reversed")
	}
	table.Handle(Key{Code: KeyEnd})
	table.Draw(b, b.Bounds(), asciiTheme)
	if lines := b.Lines(); !strings.HasPrefix(lines[1], "beta") || !strings.HasPrefix(lines[3], "delta") {
		t.Errorf("scrolled to the end: %q", lines)
	}
	table.Handle(Key{Code: KeyPageUp})
	if table.Selected != 0 {
		t.Errorf("page up moves by the visible rows, selected %d", table.Selected)
	}
	table.Selected = -1
	table.Handle(Key{Code: KeyDown})
	if table.Selected != 0 || table.Handle(Char('x')) {
		t.Error("down from no selection selects the first row; other keys are left alone")
	}
}

func TestTableWithoutRowsDrawsTheHeader(t *testing.T) {
	table := &Table{Columns: []Column{{Title: "model"}}, Selected: -1}
	b := NewBuffer(10, 3)
	table.Draw(b, b.Bounds(), unicodeTheme)
	if got := b.Lines(); got[0] != "model" || got[1] != "" {
		t.Errorf("lines = %q", got)
	}
}
