package notify

import (
	"agenttricks/internal/failure"
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
	"time"
)

type recorder struct {
	commands [][]string
	fail     map[string]bool
}

func (r *recorder) run(_ context.Context, argv []string) error {
	r.commands = append(r.commands, argv)
	if r.fail[argv[0]] {
		return errors.New("boom")
	}
	return nil
}

type buffer struct{ strings.Builder }

func (*buffer) Close() error { return nil }

func testNotifier(goos string, env map[string]string, have []string, r *recorder, tty *buffer) Notifier {
	return Notifier{
		GOOS:     goos,
		Getenv:   func(k string) string { return env[k] },
		Run:      r.run,
		Have:     func(b string) bool { return slices.Contains(have, b) },
		Terminal: func() (io.WriteCloser, error) { return tty, nil },
	}
}

func config(channel Channel) Config {
	return Config{Channel: channel, Events: Events(), Persist: PersistAlways, After: 10 * time.Second}
}

func TestDesktopCommands(t *testing.T) {
	msg := Message{Event: EventInputNeeded, Title: "T", Body: "it's \"b\"\n", Urgency: UrgencyCritical}
	cases := []struct {
		name  string
		goos  string
		env   map[string]string
		have  []string
		cfg   func(*Config)
		first string
		want  []string // substrings of the joined first command
	}{
		{"mac", "darwin", nil, nil, nil, "osascript", []string{"display notification (item 2 of argv)", "-- T it's \"b\""}},
		{"mac sound", "darwin", nil, nil, func(c *Config) { c.Sound = true }, "osascript", []string{`sound name "default"`}},
		{"linux persistent", "linux", nil, []string{"notify-send"}, nil, "notify-send", []string{"--urgency=critical", "--expire-time=0", "suppress-sound"}},
		{"linux transient", "linux", nil, []string{"notify-send"}, func(c *Config) { c.Persist = PersistNever }, "notify-send", []string{"--expire-time=8000"}},
		{"linux urgent only, normal message", "linux", nil, []string{"notify-send"}, func(c *Config) { c.Persist = PersistUrgent }, "notify-send", []string{"--expire-time=0"}},
		{"linux gdbus", "linux", nil, []string{"gdbus"}, nil, "gdbus", []string{"org.freedesktop.Notifications.Notify", `'it\'s "b"'`, "<byte 2>"}},
		{"windows", "windows", nil, nil, nil, "powershell", []string{"-NoProfile", "FromBase64String"}},
		{"wsl", "linux", map[string]string{"WSL_DISTRO_NAME": "Ubuntu"}, nil, nil, "powershell.exe", []string{"-Command"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := &recorder{}
			c := config(ChannelOut)
			if tc.cfg != nil {
				tc.cfg(&c)
			}
			if err := testNotifier(tc.goos, tc.env, tc.have, r, &buffer{}).Send(t.Context(), msg, c); err != nil {
				t.Fatal(err)
			}
			if len(r.commands) != 1 || r.commands[0][0] != tc.first {
				t.Fatalf("commands = %q, want one %s", r.commands, tc.first)
			}
			joined := strings.Join(r.commands[0], " ")
			for _, want := range tc.want {
				if !strings.Contains(joined, want) {
					t.Errorf("%q missing %q", joined, want)
				}
			}
		})
	}
}

func TestToastCarriesTextOnlyAsBase64(t *testing.T) {
	argv := toastCommand("powershell", Message{Title: "x'; Remove-Item *; '", Body: "b"}, true, false)
	if strings.Contains(argv[len(argv)-1], "Remove-Item") {
		t.Fatal("message text appears in the script")
	}
}

func TestLinuxFallsBackAndReportsMissing(t *testing.T) {
	r := &recorder{fail: map[string]bool{"notify-send": true}}
	n := testNotifier("linux", nil, []string{"notify-send", "gdbus"}, r, &buffer{})
	if err := n.Send(t.Context(), Message{Event: EventError, Body: "b"}, config(ChannelOut)); err != nil {
		t.Fatal(err)
	}
	if len(r.commands) != 2 || r.commands[1][0] != "gdbus" {
		t.Fatalf("commands = %q", r.commands)
	}
	err := testNotifier("linux", nil, nil, &recorder{}, &buffer{}).Send(t.Context(), Message{Event: EventError}, config(ChannelOut))
	if said := strings.Join(failure.Lines(err), "\n"); err == nil || !strings.Contains(said, "notify-send (or gdbus) is not installed") || !strings.Contains(said, "hint: install libnotify") {
		t.Fatalf("err = %v", err)
	}
}

func TestAllows(t *testing.T) {
	c := config(ChannelBoth)
	c.Events = []Event{EventAgentFinished}
	cases := []struct {
		name string
		c    Config
		m    Message
		want bool
	}{
		{"enabled", c, Message{Event: EventAgentFinished}, true},
		{"other event", c, Message{Event: EventError}, false},
		{"too short", c, Message{Event: EventAgentFinished, Took: time.Second}, false},
		{"long enough", c, Message{Event: EventAgentFinished, Took: time.Minute}, true},
		{"channel off", Config{Channel: ChannelOff, Events: Events()}, Message{Event: EventError}, false},
	}
	for _, tc := range cases {
		if got := tc.c.Allows(tc.m); got != tc.want {
			t.Errorf("%s: Allows = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestTerminalSequences(t *testing.T) {
	m := Message{Title: "ti;tle", Body: "bo\x1bdy"}
	none := func(string) string { return "" }
	cases := []struct {
		kind Terminal
		env  map[string]string
		want string
	}{
		{TerminalOSC9, nil, "\x1b]9;ti,tle: body\x07"},
		{TerminalOSC777, nil, "\x1b]777;notify;ti,tle;body\x07"},
		{TerminalOSC99, nil, "\x1b]99;i=1:d=0;ti,tle\x1b\\\x1b]99;i=1:p=body;body\x1b\\"},
		{TerminalBell, nil, "\x07"},
		{TerminalOff, nil, ""},
		{TerminalOSC777, map[string]string{"TMUX": "/tmp/x"}, "\x1bPtmux;\x1b\x1b]777;notify;ti,tle;body\x07\x1b\\"},
		{TerminalOSC777, map[string]string{"STY": "1"}, "\x1bP\x1b]777;notify;ti,tle;body\x07\x1b\\"},
	}
	for _, tc := range cases {
		get := none
		if tc.env != nil {
			get = func(k string) string { return tc.env[k] }
		}
		if got := tc.kind.sequence(m, get); got != tc.want {
			t.Errorf("%s %v: %q, want %q", tc.kind, tc.env, got, tc.want)
		}
	}
}

func TestResolveAuto(t *testing.T) {
	cases := map[string]Terminal{"KITTY_WINDOW_ID": TerminalOSC99, "ITERM_SESSION_ID": TerminalOSC9, "WEZTERM_PANE": TerminalOSC777, "": TerminalBell}
	for key, want := range cases {
		got := TerminalAuto.Resolve(func(k string) string {
			if k == key && key != "" {
				return "1"
			}
			return ""
		})
		if got != want {
			t.Errorf("%q: %s, want %s", key, got, want)
		}
	}
}

func TestInChannelWritesToTerminalNotDesktop(t *testing.T) {
	r, tty := &recorder{}, &buffer{}
	c := config(ChannelIn)
	c.Terminal = TerminalBell
	if err := testNotifier("darwin", nil, nil, r, tty).Send(t.Context(), Message{Event: EventError}, c); err != nil {
		t.Fatal(err)
	}
	if tty.String() != "\a" || len(r.commands) != 0 {
		t.Fatalf("tty %q commands %q", tty.String(), r.commands)
	}
}

func TestParsers(t *testing.T) {
	if _, err := ParseChannel("sideways"); err == nil || !strings.Contains(err.Error(), "off, in, out, both") {
		t.Fatal(err)
	}
	if _, err := ParsePersist("urgent"); err != nil {
		t.Fatal(err)
	}
	if _, err := ParseTerminal("OSC9"); err != nil {
		t.Fatal(err)
	}
}
