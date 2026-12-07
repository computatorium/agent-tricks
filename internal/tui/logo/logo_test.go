package logo

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"agenttricks/internal/settings"
	"agenttricks/internal/tui"
)

func TestEveryLogoRendersAFullGridAtEachSize(t *testing.T) {
	for _, name := range Names() {
		for _, rows := range []int{8, 10, 14, 18} {
			lines := Lines(Render(name, rows, "", 1))
			if len(lines) != rows {
				t.Fatalf("%s at %d rows has %d lines", name, rows, len(lines))
			}
			ink := 0
			for _, line := range lines {
				if got := len([]rune(line)); got != Columns(rows) {
					t.Fatalf("%s at %d rows: a line is %d columns, want %d", name, rows, got, Columns(rows))
				}
				ink += len(strings.ReplaceAll(line, " ", ""))
			}
			if ink <= rows {
				t.Errorf("%s at %d rows is nearly empty: %d characters", name, rows, ink)
			}
		}
	}
}

func TestTransitionStartsAtTheOldLogoAndEndsAtTheNew(t *testing.T) {
	old, fresh := Lines(Render("moon", 10, "", 1)), Lines(Render("pi", 10, "", 1))
	if got := Lines(Render("pi", 10, "moon", 0)); !reflect.DeepEqual(got, old) {
		t.Error("progress 0 must show the old logo")
	}
	if got := Lines(Render("pi", 10, "moon", 1)); !reflect.DeepEqual(got, fresh) {
		t.Error("progress 1 must show the new logo")
	}
	if got := strings.TrimSpace(strings.Join(Lines(Render("pi", 10, "", 0)), "")); got != "" {
		t.Errorf("a transition from nothing starts empty, got %q", got)
	}
	if got := Lines(Render("pi", 10, "moon", 0.3)); reflect.DeepEqual(got, old) || reflect.DeepEqual(got, fresh) {
		t.Error("a mid-transition frame is neither logo")
	}
}

func TestTransitionBrightensTheEdge(t *testing.T) {
	frame := Render("pi", 10, "moon", 0.3)
	plain := Grid("pi", 10)
	bright := 0
	for r := range frame {
		for c := range frame[r] {
			if frame[r][c].Rune == plain[r][c].Rune && frame[r][c].Color != plain[r][c].Color && frame[r][c].Color.R > plain[r][c].Color.R {
				bright++
			}
		}
	}
	if bright == 0 {
		t.Error("the sweep must leave some cells lighter than their final colour")
	}
}

func TestSizeFollowsTheTerminal(t *testing.T) {
	sizes := [][2]int{{80, 50}, {90, 30}, {120, 40}, {140, 50}, {200, 70}}
	var got []int
	for _, size := range sizes {
		got = append(got, RowsFor(size[0], size[1]))
	}
	if want := []int{0, 8, 10, 14, 18}; !reflect.DeepEqual(got, want) {
		t.Errorf("RowsFor = %v, want %v", got, want)
	}
}

func TestAutoPicksTheProviderLogo(t *testing.T) {
	got := []string{NameFor("openai"), NameFor("unheard-of"), NameFor("")}
	if want := []string{"openai", "moon", "moon"}; !reflect.DeepEqual(got, want) {
		t.Errorf("NameFor = %v, want %v", got, want)
	}
	for choice, want := range map[string]string{Auto: "openai", None: "", "pi": "pi", "nonsense": DefaultName} {
		if got := Resolve(choice, "openai"); got != want {
			t.Errorf("Resolve(%q) = %q, want %q", choice, got, want)
		}
	}
}

func TestChoicesMatchTheSetting(t *testing.T) {
	spec, ok := settings.Lookup("dash.logo")
	if !ok {
		t.Fatal("dash.logo is not registered")
	}
	if !slices.Equal(Choices(), spec.Values) {
		t.Errorf("Choices() = %v, setting values = %v", Choices(), spec.Values)
	}
	if spec.Default != Auto {
		t.Errorf("default = %q", spec.Default)
	}
}

func TestLabelsAndTints(t *testing.T) {
	if Label(DefaultName) != "ax" {
		t.Errorf("default label = %q", Label(DefaultName))
	}
	for _, name := range Names() {
		if Label(name) == "" || !Tint(name).Set {
			t.Errorf("%s needs a label and a tint", name)
		}
	}
	if Tint("claude").String() != "#d97757" {
		t.Errorf("claude tint = %s", Tint("claude"))
	}
}

func TestGridsAreCachedAndPlainHasNoColour(t *testing.T) {
	a, b := Grid("eye", 8), Grid("eye", 8)
	if &a[0][0] != &b[0][0] {
		t.Error("the same grid must be reused")
	}
	if plain := Plain("eye", 8); len(plain) != 8 || !strings.ContainsAny(plain[4], "▘▝▀▖▌▞▛▗▚▐▜▄▙▟█") {
		t.Errorf("plain = %q", plain)
	}
}

func TestCaptionAndDraw(t *testing.T) {
	at, total, position, label := Caption(Auto, "claude")
	if at != 0 || total != len(Choices()) || position != "auto" || label != "Claude" {
		t.Errorf("auto caption = %d %d %q %q", at, total, position, label)
	}
	if _, _, position, _ := Caption("pi", "pi"); position != "#12" {
		t.Errorf("fixed caption position = %q", position)
	}
	b := tui.NewBuffer(30, 4)
	Draw(b, tui.Rect{X: 1, Y: 0, W: Columns(8), H: 8}, Render("moon", 8, "", 1))
	DrawCaption(b, tui.Rect{X: 0, Y: 2, W: 30, H: 2}, "pi", "pi", tui.DefaultTheme())
	lines := b.Lines()
	if !strings.Contains(lines[3], "#12  pi") || !strings.Contains(lines[2], "●") {
		t.Errorf("caption lines = %q", lines[2:])
	}
}
