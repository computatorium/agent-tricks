package dash

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"agenttricks/internal/settings"
	"agenttricks/internal/tui"
	"agenttricks/internal/ui"
	"agenttricks/internal/usage"
	"agenttricks/internal/usage/app"
)

// hostile is text a log writer could plant: OSC (clipboard write, title) and
// CSI (clear screen), each in its 7-bit and its C1 form.
const hostile = "m\x1b]52;c;ZXZpbA==\x07\x1b[2J\u009d52;c;ZXZpbA==\u009c\u009b2J\u0090x\u009ey"

// neverReaches fails when the bytes written to the terminal contain a control
// the terminal would act on: an OSC introducer, BEL, or any C1 character. (The screen's own clears are legitimate, so an ESC
// [ 2 J cannot be told apart; the ESC byte itself never survives into a cell.)
func neverReaches(t *testing.T, what, written string) {
	t.Helper()
	if strings.Contains(written, "\x1b]") || strings.Contains(written, "\x07") {
		t.Errorf("%s: an OSC sequence or BEL reached the terminal", what)
	}
	for _, r := range written {
		if r >= 0x80 && r <= 0x9f {
			t.Errorf("%s: C1 control %U reached the terminal", what, r)
			return
		}
	}
}

func testSession(t *testing.T) *app.Session {
	t.Helper()
	dir := t.TempDir()
	session, err := app.Open(app.Config{
		Home: filepath.Join(dir, "home"), GOOS: "linux", CacheDir: filepath.Join(dir, "cache"), Now: func() time.Time { return now },
		Env:      func(string) string { return "" },
		LookPath: func(string) (string, error) { return "", os.ErrNotExist },
		Client:   &http.Client{Transport: failTransport{t}}, Offline: true,
	}.WithSettings(settings.Default()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { session.Close() })
	return session
}

func TestControlCharactersNeverReachTheTerminal(t *testing.T) {
	// a model name from a log, drawn on the models screen
	h := start(t, setup{model: hostile})
	h.press(tui.Char('m'))
	h.waitFor("gpt-y")
	time.Sleep(100 * time.Millisecond)
	neverReaches(t, "model name", h.dev.Written())

	// the header and the error note, drawn by the model directly
	fake := tui.NewFake(100, 20)
	o := Options{Device: fake, Session: testSession(t), Settings: settings.Default(), Now: func() time.Time { return now }}.withDefaults()
	m, err := newModel(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	m.filter.Models = []string{hostile}
	m.setNote("reading logs failed: " + hostile)
	if err := m.drawIfChanged(); err != nil {
		t.Fatal(err)
	}
	neverReaches(t, "header and note", fake.Written())
	if !strings.Contains(fake.Lines()[0], "reading logs failed") {
		t.Errorf("the note is not shown: %q", fake.Lines()[0])
	}
}

func TestAPanicOnTheRefreshGoroutineRestoresTheTerminal(t *testing.T) {
	h := start(t, setup{beforeRefresh: func(context.Context) { panic("boom") }})
	select {
	case err := <-h.done:
		if err == nil || !strings.Contains(err.Error(), "boom") || !strings.Contains(err.Error(), "hint:") {
			t.Errorf("Run returned %v, want an error naming the panic and a hint", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not end after a panic in the refresh goroutine")
	}
	if h.dev.closes.Load() < 1 {
		t.Error("the terminal was not restored")
	}
}

func TestTheTerminalIsRestoredBeforeAScanFinishes(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	h := start(t, setup{beforeRefresh: func(context.Context) {
		once.Do(func() { close(entered) })
		<-release // a scan that ignores the cancel for a while
	}})
	<-entered
	h.press(tui.Char('q'))
	deadline := time.Now().Add(5 * time.Second)
	for h.dev.closes.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if h.dev.closes.Load() == 0 {
		t.Error("the terminal stayed on the alternate screen while the scan was still running")
	}
	close(release)
	if err := <-h.done; err != nil {
		t.Fatal(err)
	}
	if got := h.dev.closes.Load(); got != 1 {
		t.Errorf("device closed %d times", got)
	}
}

func TestABooleanSettingCanBeTurnedOn(t *testing.T) {
	var mu sync.Mutex
	var written []string
	h := start(t, setup{write: func(_ context.Context, key, value string) error {
		mu.Lock()
		defer mu.Unlock()
		written = append(written, key+"="+value)
		return nil
	}})
	h.press(tui.Char('c'))
	h.waitFor("OUTPUT")
	selectSetting(h, "preview") // false by default
	h.press(enter)
	h.waitFor("saved preview = true")
	mu.Lock()
	defer mu.Unlock()
	if len(written) != 1 || written[0] != "preview=true" {
		t.Errorf("written = %v", written)
	}
}

func TestPatternSettingsAreNotEditable(t *testing.T) {
	var names []string
	for _, row := range settingRows() {
		if row.heading == "" {
			names = append(names, row.spec.Name)
			if isPattern(row.spec.Name) {
				t.Errorf("%s is a pattern: it needs a concrete name", row.spec.Name)
			}
		}
	}
	for _, want := range []string{"preview", "usage.poll", "dash.logo"} {
		found := false
		for _, name := range names {
			found = found || name == want
		}
		if !found {
			t.Errorf("%s is missing from the editable settings", want)
		}
	}
	for _, name := range []string{"feature.NAME", "role.ROLE.model", "alias.NAME"} {
		if !isPattern(name) {
			t.Errorf("%s should be a pattern", name)
		}
	}
	if isPattern("usage.budget.daily") {
		t.Error("usage.budget.daily is a setting")
	}
}

func TestTheKeyboardDoesNotWaitForASettingsWrite(t *testing.T) {
	release := make(chan struct{})
	h := start(t, setup{write: func(context.Context, string, string) error { <-release; return nil }})
	defer func() { close(release) }()
	h.press(tui.Char('c'))
	h.waitFor("OUTPUT")
	selectSetting(h, "preview")
	h.press(enter)
	h.waitFor("saving preview")
	h.press(tui.Char('?')) // the write is still blocked
	h.waitFor("Help")
}

func TestInteractiveFollowsTheCallersCapabilities(t *testing.T) {
	getenv := func(string) string { return "xterm" }
	for name, caps := range map[string]ui.Caps{
		"plain, a harness or output.mode=plain": {},
		"json":                                  {JSON: true, Terminal: true},
	} {
		if Interactive(os.Stdin, os.Stdout, getenv, caps) {
			t.Errorf("%s: the dashboard must not start", name)
		}
	}
}

func TestAConsoleThatCannotOpenFallsBackToThePlainCard(t *testing.T) {
	if ui.Detect(os.Stdout, os.Getenv, ui.ModeAuto).Terminal {
		t.Skip("stdout is a terminal here")
	}
	fell := false
	err := RunTerminal(context.Background(), Options{
		Session: testSession(t), Settings: settings.Default(),
		Fallback: func(context.Context) error { fell = true; return nil },
	})
	if err != nil || !fell {
		t.Errorf("err %v, fallback ran %v", err, fell)
	}
	if err := RunTerminal(context.Background(), Options{Session: testSession(t), Settings: settings.Default()}); !errors.Is(err, tui.ErrUnavailable) {
		t.Errorf("without a fallback the error should wrap ErrUnavailable, got %v", err)
	}
}

func TestTheASCIIThemeDrawsOnlyASCII(t *testing.T) {
	h := start(t, setup{ascii: true})
	h.waitFor("claude-x")
	for _, letter := range "opamenc?" {
		h.press(tui.Char(letter))
		time.Sleep(60 * time.Millisecond)
		for _, line := range h.dev.Lines() {
			for _, r := range line {
				if r > 0x7e {
					t.Fatalf("screen %c: %U in %q", letter, r, line)
				}
			}
		}
		if letter == '?' {
			h.press(tui.Char('?'))
		}
	}
	if strings.ContainsAny(h.dev.Written(), "▀▄█▌▐▖▗▘▙▚▛▜▝▞▟") {
		t.Error("logo blocks were drawn in the ASCII theme")
	}
}

func TestXRemovesTheTermTypedLast(t *testing.T) {
	h := start(t, setup{})
	h.press(tui.Char('m'))
	h.waitFor("gpt-y")
	h.press(tui.Char('/'))
	h.typeText("model:gpt provider:openai") // the filter prints provider first
	h.press(enter)
	h.waitUntil(func(string) bool { return strings.Contains(strings.ToLower(h.dev.Lines()[0]), "openai") }, "filter applied")
	h.press(tui.Char('x'))
	h.waitUntil(func(string) bool { return !strings.Contains(strings.ToLower(h.dev.Lines()[0]), "openai") }, "provider removed")
	if !strings.Contains(strings.ToLower(h.dev.Lines()[0]), "gpt") {
		t.Errorf("x removed the wrong term: %q", h.dev.Lines()[0])
	}
}

func TestAListSettingKeepsMembersTheRegistryDoesNotName(t *testing.T) {
	cfg := settings.Default()
	cfg.Options = map[string]string{"usage.harnesses": "claude,zzz-new"}
	e := &editor{spec: mustSpec(t, "usage.harnesses"), checked: map[string]bool{"claude": true}, extra: []string{"zzz-new"}}
	value, _ := e.value()
	if !strings.Contains(value, "zzz-new") || !strings.Contains(value, "claude") {
		t.Errorf("saved %q dropped a member", value)
	}
}

func mustSpec(t *testing.T, name string) settings.Spec {
	t.Helper()
	spec, ok := settings.Lookup(name)
	if !ok {
		t.Fatalf("no setting %s", name)
	}
	return spec
}

func TestAnUnknownEnumValueIsNotReplacedSilently(t *testing.T) {
	cfg := settings.Default()
	cfg.Options = map[string]string{"dash.logo": "old-logo"}
	h := &model{cfg: cfg, selected: 0}
	rows := settingRows()
	for i, row := range rows {
		if row.spec.Name == "dash.logo" {
			h.selected = i
		}
	}
	h.openEditor()
	if h.edit == nil || h.edit.pick.Value() != "old-logo" {
		t.Fatalf("the editor should stand on the current value, got %+v", h.edit)
	}
	if value, _ := h.edit.value(); value != "old-logo" {
		t.Errorf("Enter would save %q", value)
	}
}

func TestAPickAndADrillOnAnAccountMakeTheSameFilter(t *testing.T) {
	snap := usage.Snapshot{
		Accounts: []usage.Account{{Key: "pi:work", Label: "Work login", Provider: "openai"}},
		Stats:    usage.Stats{Accounts: map[string]usage.Row{"pi:work": {Cost: 3}}},
	}
	rows := accountsGrid(snap, nil, true).rows
	if len(rows) != 1 {
		t.Fatalf("rows = %d", len(rows))
	}
	var drilled usage.Filter
	if err := drilled.Set(string(rows[0].drill.dimension), rows[0].drill.value); err != nil {
		t.Fatal(err)
	}
	values, labels := pickValuesOf(snap, usage.DimAccount)
	if len(values) != 1 || len(labels) != 1 || labels[0] != "Work login" {
		t.Fatalf("values %v labels %v: the picker should set the key and show the label", values, labels)
	}
	var picked usage.Filter
	if err := picked.Set(string(usage.DimAccount), values[0]); err != nil {
		t.Fatal(err)
	}
	if picked.String() != drilled.String() {
		t.Errorf("pick %q differs from drill %q", picked.String(), drilled.String())
	}
}

func TestHostileTextStaysOneLineInTheBuffer(t *testing.T) {
	b := tui.NewBuffer(60, 1)
	b.Text(b.Bounds(), 0, 0, hostile, tui.Style{})
	if line := b.Lines()[0]; !utf8.ValidString(line) || strings.ContainsAny(line, "\x1b\x07\u009b\u009d") {
		t.Errorf("line = %q", line)
	}
}
