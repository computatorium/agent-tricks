package dash

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"agenttricks/internal/tui"
)

func TestEveryScreenShowsItsHeadingsAndData(t *testing.T) {
	cases := []struct {
		letter string
		want   []string
	}{
		{"o", []string{"Spend", "Tokens", "Requests", "claude-x", "Spend trend"}},
		{"p", []string{"provider", "accounts", "harnesses", "Anthropic"}},
		{"a", []string{"account", "reading", "usage cost"}},
		{"m", []string{"model", "per request", "cache hit", "reasoning", "max context", "mean context", "claude-x", "gpt-y"}},
		{"e", []string{"session", "subagents", "last active", "sess-a", "alpha"}},
		{"n", []string{"No limit readings"}},
		{"c", []string{"OUTPUT", "output.mode", "Detect the reader"}},
	}
	h := start(t, setup{})
	h.waitFor("claude-x")
	for _, c := range cases {
		h.press(tui.Char(rune(c.letter[0])))
		for _, want := range c.want {
			h.waitFor(want)
		}
	}
	// Every tab is on screen.
	for _, spec := range screenList() {
		if !strings.Contains(h.text(), spec.title) {
			t.Errorf("tab %q missing:\n%s", spec.title, h.text())
		}
	}
}

func TestTabAndShiftTabCycleScreens(t *testing.T) {
	h := start(t, setup{})
	h.waitFor("claude-x")
	h.press(tui.Key{Code: tui.KeyTab}, tui.Key{Code: tui.KeyTab}) // agents, then providers
	h.waitFor("accounts")
	h.press(tui.Key{Code: tui.KeyShiftTab}, tui.Key{Code: tui.KeyShiftTab}, tui.Key{Code: tui.KeyShiftTab})
	h.waitFor("OUTPUT") // settings, the last tab
}

func TestTypingAFilterChangesRowsAndHeader(t *testing.T) {
	h := start(t, setup{})
	h.press(tui.Char('m'))
	h.waitFor("gpt-y")
	h.press(tui.Char('/'))
	h.typeText("model:claude")
	h.waitFor("Claude models") // the live preview
	h.press(enter)
	h.waitUntil(func(s string) bool { return !strings.Contains(s, "gpt-y") }, "gpt-y filtered out")
	if !strings.Contains(strings.ToLower(h.dev.Lines()[0]), "claude models") {
		t.Errorf("header does not describe the filter: %q", h.dev.Lines()[0])
	}
	h.press(tui.Char('X'))
	h.waitFor("gpt-y")
}

func TestFilterInputShowsParseErrorsInline(t *testing.T) {
	h := start(t, setup{})
	h.press(tui.Char('/'))
	h.typeText("cost>lots")
	h.waitFor("bad filter term")
	h.press(enter) // refused: the box stays
	h.waitFor("Filter · Enter applies")
	h.press(tui.Key{Code: tui.KeyEscape})
	h.waitUntil(func(s string) bool { return !strings.Contains(s, "Enter applies") }, "box closed")
}

func TestRangeKeys(t *testing.T) {
	h := start(t, setup{})
	h.waitFor("[today]")
	h.press(tui.Char('2'))
	h.waitFor("[7d]")
	h.waitFor("Last 7 days")
	h.press(tui.Char(']'))
	h.waitFor("[30d]")
	h.press(tui.Char('['), tui.Char('['), tui.Char('['))
	h.waitFor("[all]") // wraps around from today
}

func TestSortAndReverse(t *testing.T) {
	h := start(t, setup{})
	h.press(tui.Char('m'))
	h.waitFor("gpt-y")
	order := func() (claude, gpt int) {
		for i, line := range h.dev.Lines() {
			if strings.Contains(line, "claude-x") && claude == 0 {
				claude = i
			}
			if strings.Contains(line, "gpt-y") && gpt == 0 {
				gpt = i
			}
		}
		return claude, gpt
	}
	if claude, gpt := order(); gpt > claude {
		t.Fatalf("natural order is highest spend first: gpt-y at %d, claude-x at %d", gpt, claude)
	}
	h.press(tui.Char('s')) // the model column, ascending by name
	h.waitUntil(func(string) bool { c, g := order(); return c < g && c > 0 }, "claude-x first")
	h.press(tui.Char('S'))
	h.waitUntil(func(string) bool { c, g := order(); return g < c && g > 0 }, "reversed")
}

func TestSessionsToggleToProjects(t *testing.T) {
	h := start(t, setup{})
	h.press(tui.Char('e'))
	h.waitFor("sess-a")
	h.press(tui.Char('v'))
	h.waitFor("/work/alpha")
	h.waitUntil(func(s string) bool { return !strings.Contains(s, "sess-a") }, "projects instead of sessions")
}

func TestEscClosesAnOverlayBeforeItQuits(t *testing.T) {
	h := start(t, setup{})
	h.press(tui.Char('?'))
	h.waitFor("Help")
	h.press(tui.Key{Code: tui.KeyEscape})
	h.waitUntil(func(s string) bool { return !strings.Contains(s, "Help") }, "help closed by Esc")
	select {
	case <-h.done:
		t.Fatal("Esc with an overlay open quit the dashboard")
	case <-time.After(100 * time.Millisecond):
	}
	h.press(tui.Key{Code: tui.KeyEscape})
	if err := <-h.done; err != nil {
		t.Fatal(err)
	}
}

func TestEveryQuitKeyRestoresTheTerminal(t *testing.T) {
	for _, key := range []tui.Key{tui.Char('q'), {Code: tui.KeyEscape}, tui.Ctrl('c')} {
		h := start(t, setup{})
		h.waitFor("claude-x")
		h.press(key)
		if err := <-h.done; err != nil {
			t.Fatal(err)
		}
		if got := h.dev.closes.Load(); got != 1 {
			t.Errorf("key %+v: device closed %d times, want once", key, got)
		}
	}
}

func TestContextCancelStopsAndCloses(t *testing.T) {
	h := start(t, setup{skipLogs: true})
	h.waitFor("ax dash")
	h.cancel()
	select {
	case err := <-h.done:
		h.done <- err
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not stop when its context was cancelled")
	}
	if err := <-h.done; err != nil || h.dev.closes.Load() != 1 {
		t.Errorf("err %v, closes %d", err, h.dev.closes.Load())
	}
}

func TestResizeRedrawsAtTheNewSize(t *testing.T) {
	h := start(t, setup{})
	h.waitFor("claude-x")
	h.dev.Resize(90, 30)
	h.waitUntil(func(string) bool { return len(h.dev.Lines()) == 30 }, "30 rows")
	h.waitFor("claude-x")
	h.dev.Resize(60, 20)
	h.waitUntil(func(string) bool { return len(h.dev.Lines()) == 20 }, "20 rows")
}

func TestNarrowTerminalNeverOverflowsOrPanics(t *testing.T) {
	for _, size := range [][2]int{{60, 20}, {40, 12}, {24, 6}, {20, 5}, {8, 3}} {
		h := start(t, setup{width: size[0], height: size[1]})
		for _, letter := range "ogpamenc" {
			h.press(tui.Char(letter))
			time.Sleep(20 * time.Millisecond)
			for _, line := range h.dev.Lines() {
				if utf8.RuneCountInString(line) > size[0] {
					t.Fatalf("%dx%d screen %c: line wider than the terminal: %q", size[0], size[1], letter, line)
				}
			}
		}
		h.press(tui.Char('?'), tui.Char('/'))
		time.Sleep(20 * time.Millisecond)
		select {
		case err := <-h.done:
			t.Fatalf("%dx%d: Run ended early: %v", size[0], size[1], err)
		default:
		}
	}
}

func TestFirstFrameShowsProgressBeforeAnyLogIsRead(t *testing.T) {
	h := start(t, setup{})
	h.waitFor("claude-x")
	h.dev.mu.Lock()
	first := strings.Join(h.dev.first, "\n")
	h.dev.mu.Unlock()
	if !strings.Contains(first, "reading usage logs") && !strings.Contains(first, "reading logs") {
		t.Errorf("the first frame should say the logs are being read:\n%s", first)
	}
}

func TestIdleSecondsWriteAlmostNothing(t *testing.T) {
	h := start(t, setup{})
	h.waitFor("claude-x")
	time.Sleep(400 * time.Millisecond) // let the first refresh settle
	before := len(h.dev.BytesWritten())
	time.Sleep(700 * time.Millisecond)
	for _, n := range h.dev.BytesWritten()[before:] {
		if n > 64 {
			t.Errorf("an idle frame wrote %d bytes", n)
		}
	}
}

func TestAnUnchangedFrameIsNotDrawn(t *testing.T) {
	h := start(t, setup{})
	h.waitFor("claude-x")
	time.Sleep(500 * time.Millisecond)
	before := len(h.dev.BytesWritten())
	time.Sleep(500 * time.Millisecond) // the injected clock does not move
	if after := len(h.dev.BytesWritten()); after != before {
		t.Errorf("%d frames were drawn although nothing changed", after-before)
	}
}

func TestBudgetAlertNotifiesOnceAndShowsInTheHeader(t *testing.T) {
	h := start(t, setup{options: map[string]string{"usage.budget.daily": "1", "usage.budget.basis": "value", "usage.budget.warn": "50"}})
	h.waitFor("daily budget")
	count := func() int {
		h.mu.Lock()
		defer h.mu.Unlock()
		return len(h.notified)
	}
	time.Sleep(500 * time.Millisecond) // several refreshes
	first := count()
	if first == 0 || first > 2 { // 50% and 100% at most
		t.Errorf("notifications = %d", first)
	}
	time.Sleep(500 * time.Millisecond)
	if again := count(); again != first {
		t.Errorf("a threshold was notified again: %d then %d", first, again)
	}
}

func TestSettingsEditorChangesTheConfigFile(t *testing.T) {
	h := start(t, setup{})
	h.press(tui.Char('c'))
	h.waitFor("OUTPUT") // the settings screen; most settings are below the first screenful
	selectSetting(h, "dash.logo")
	h.press(enter)
	h.waitFor("accepts auto | none")
	h.press(tui.Key{Code: tui.KeyDown}) // none
	h.press(enter)
	h.waitFor("saved dash.logo = none")
	data, err := os.ReadFile(filepath.Join(h.config, "config.toml"))
	if err != nil || !strings.Contains(string(data), "none") {
		t.Fatalf("config file = %q, %v", data, err)
	}
	h.press(tui.Char('o'))
	h.waitUntil(func(string) bool { return h.lineWith("Spend") != "" }, "overview")
}

// selectSetting moves the selection to a setting by name.
func selectSetting(h *harness, name string) {
	h.t.Helper()
	rows := settingRows()
	at := slices.IndexFunc(rows, func(r settingRow) bool { return r.spec.Name == name })
	first := slices.IndexFunc(rows, func(r settingRow) bool { return r.heading == "" })
	if at < 0 {
		h.t.Fatalf("no setting %s", name)
	}
	for i := first; i < at; i++ {
		if rows[i].heading == "" {
			h.press(tui.Key{Code: tui.KeyDown})
		}
	}
}

func TestSettingsEditorValidatesBeforeItWrites(t *testing.T) {
	var mu sync.Mutex // the write runs off the loop
	var written []string
	h := start(t, setup{write: func(_ context.Context, key, value string) error {
		mu.Lock()
		defer mu.Unlock()
		written = append(written, key+"="+value)
		return nil
	}})
	h.press(tui.Char('c'))
	h.waitFor("OUTPUT")
	selectSetting(h, "usage.poll")
	h.press(enter)
	h.waitFor("accepts duration")
	h.press(tui.Ctrl('u'))
	h.typeText("soon")
	h.waitFor("it takes a duration such as 90s, 10m or 12h")
	h.press(enter)
	time.Sleep(50 * time.Millisecond)
	mu.Lock()
	if len(written) != 0 {
		t.Errorf("an invalid value was written: %v", written)
	}
	mu.Unlock()
	h.press(tui.Ctrl('u'))
	h.typeText("90s")
	h.press(enter)
	h.waitFor("saved usage.poll = 90s")
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(written, []string{"usage.poll=90s"}) {
		t.Errorf("written = %v", written)
	}
}

func TestSettingsEditorShowsARefusedWrite(t *testing.T) {
	h := start(t, setup{write: func(context.Context, string, string) error { return errors.New("config is read-only") }})
	h.press(tui.Char('c'))
	selectSetting(h, "usage.range")
	h.press(enter)
	h.waitFor("accepts today | 7d")
	h.press(tui.Key{Code: tui.KeyDown}, enter)
	h.waitFor("refused: config is read-only")
}

func TestSettingsEditorTogglesAListMember(t *testing.T) {
	var mu sync.Mutex
	var written string
	h := start(t, setup{write: func(_ context.Context, key, value string) error {
		mu.Lock()
		written = value
		mu.Unlock()
		return nil
	}})
	h.press(tui.Char('c'))
	selectSetting(h, "usage.harnesses")
	h.press(enter)
	h.waitFor("[x] claude")
	h.press(tui.Char(' '), enter) // the cursor is on claude: switch it off
	h.waitFor("saved usage.harnesses")
	mu.Lock()
	defer mu.Unlock()
	if strings.Contains(written, "claude") || !strings.Contains(written, "codex") {
		t.Errorf("written = %q", written)
	}
}
