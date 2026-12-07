package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"agenttricks/internal/notify"
	"agenttricks/internal/usage"
	"agenttricks/internal/usage/logs"
)

func TestCardShowsModelAndRecordedCost(t *testing.T) {
	f := newFixture(t)
	f.recordPi()
	out, err := f.run(map[string]string{"offline": "true"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"claude-x", "$0.750"} {
		if !strings.Contains(out, want) {
			t.Errorf("card lacks %q:\n%s", want, out)
		}
	}
}

func TestEmptyCardSuggestsAWiderRange(t *testing.T) {
	f := newFixture(t)
	out, err := f.run(map[string]string{"offline": "true"}, "card")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "no usage in this range") || strings.Contains(out, "press tab") {
		t.Errorf("empty card = %q", out)
	}
}

func TestJSONReportsTotalsModelsAndTools(t *testing.T) {
	f := newFixture(t)
	f.recordPi()
	out, err := f.run(map[string]string{"offline": "true", "json": "true", "range": "week"})
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Range string `json:"range"`
		Total struct {
			Input  int64 `json:"input"`
			Tokens int64 `json:"tokens"`
		} `json:"total"`
		Models map[string]struct {
			Priced string `json:"priced"`
		} `json:"models"`
		Tools map[string]json.RawMessage `json:"tools"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out)
	}
	tools := make([]string, 0, len(doc.Tools))
	for name := range doc.Tools {
		tools = append(tools, name)
	}
	if doc.Range != "7d" || doc.Total.Input != 1000 || doc.Total.Tokens != 1500 || doc.Models["claude-x"].Priced != "recorded" || !slices.Equal(tools, []string{"pi/cli"}) {
		t.Errorf("document = %+v tools %v", doc, tools)
	}
}

func TestEveryListingHonoursJSON(t *testing.T) {
	f := newFixture(t)
	f.recordPi()
	for _, view := range Views() {
		if view == ViewClean {
			continue
		}
		out, err := f.run(map[string]string{"offline": "true", "json": "true"}, string(view))
		if err != nil {
			t.Fatalf("%s: %v", view, err)
		}
		if view == ViewTips {
			var list []json.RawMessage
			if err := json.Unmarshal([]byte(out), &list); err != nil {
				t.Errorf("tips --json = %q, %v", out, err)
			}
			continue
		}
		var doc map[string]json.RawMessage
		if err := json.Unmarshal([]byte(out), &doc); err != nil || len(doc) == 0 {
			t.Errorf("%s --json = %q, %v", view, out, err)
		}
	}
}

func TestJSONFollowsTheOutputMode(t *testing.T) {
	f := newFixture(t)
	f.recordPi()
	f.json = true
	out, err := f.run(map[string]string{"offline": "true"}, "models")
	if err != nil || !strings.HasPrefix(out, "{") || !strings.Contains(out, `"claude-x"`) {
		t.Errorf("models in json mode = %q, %v", out, err)
	}
}

func TestSetupListsEveryHarness(t *testing.T) {
	f := newFixture(t)
	f.recordPi()
	out, err := f.run(map[string]string{"offline": "true"}, "setup")
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range logs.Adapters() {
		if !strings.Contains(out, a.Name) {
			t.Errorf("setup lacks %s", a.Name)
		}
	}
}

func TestSetupOffersSignInOnlyAtATerminal(t *testing.T) {
	cases := []struct {
		name        string
		interactive bool
		answer      string
		offline     bool
		wantRun     bool
		wantHint    bool
	}{
		{"piped prints the hint", false, "y\n", false, false, true},
		{"terminal, yes", true, "y\n", false, true, false},
		{"offline, yes", true, "y\n", true, false, true},
		{"terminal, no", true, "n\n", false, false, false},
		{"terminal, input ends", true, "", false, false, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			if err := os.MkdirAll(filepath.Join(f.home, ".codex"), 0o755); err != nil {
				t.Fatal(err)
			}
			var ran []string
			req := f.request(map[string]string{}, "setup")
			if c.offline {
				req.Flags["offline"] = "true"
			}
			req.Base.LookPath = func(name string) (string, error) {
				if name == "codex" {
					return "/bin/codex", nil
				}
				return "", os.ErrNotExist
			}
			req.Interactive, req.In = c.interactive, strings.NewReader(c.answer)
			req.Login = func(_ context.Context, argv []string) error { ran = argv; return nil }
			if err := Run(context.Background(), req); err != nil {
				t.Fatal(err)
			}
			if got := ran != nil; got != c.wantRun {
				t.Errorf("sign-in ran = %v (%v), want %v", got, ran, c.wantRun)
			}
			if c.wantRun && !slices.Equal(ran, []string{"/bin/codex", "login"}) {
				t.Errorf("argv = %v", ran)
			}
			if hint := strings.Contains(f.out.String(), "to sign in, run"); hint != c.wantHint {
				t.Errorf("hint shown = %v, want %v\n%s", hint, c.wantHint, f.out.String())
			}
		})
	}
}

func TestCleanRemovesOnlyOurFiles(t *testing.T) {
	f := newFixture(t)
	f.recordPi()
	if _, err := f.run(map[string]string{"offline": "true"}); err != nil {
		t.Fatal(err)
	}
	names := func() []string {
		entries, err := os.ReadDir(f.cache)
		if err != nil {
			return nil
		}
		var out []string
		for _, entry := range entries {
			out = append(out, entry.Name())
		}
		return out
	}
	if got := names(); !slices.Equal(got, []string{usage.EventsCacheName, usage.EventsCacheName + ".lock"}) {
		t.Fatalf("cache holds %v", got)
	}
	if err := os.WriteFile(filepath.Join(f.cache, "keep.txt"), []byte("not ours"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := f.run(nil, "clean"); err != nil {
		t.Fatal(err)
	}
	if got := names(); !slices.Equal(got, []string{"keep.txt"}) {
		t.Errorf("after clean the directory holds %v", got)
	}
	if err := os.Remove(filepath.Join(f.cache, "keep.txt")); err != nil {
		t.Fatal(err)
	}
	if _, err := f.run(nil, "clean"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(f.cache); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the empty directory should be gone: %v", err)
	}
}

func TestBadArgumentsNameTheValidValues(t *testing.T) {
	cases := []struct {
		name  string
		flags map[string]string
		words []string
		want  string
	}{
		{"range", map[string]string{"range": "fortnight"}, nil, "today, 7d, 30d, all"},
		{"filter", map[string]string{"filter": "cost>lots"}, nil, "dollar"},
		{"filter quote", map[string]string{"filter": `project:"x`}, nil, "quote"},
		{"flag", map[string]string{"billing": "free-ish"}, nil, "subscription"},
		{"subcommand", nil, []string{"dance"}, "card, plans, providers"},
		{"two words", nil, []string{"card", "plans"}, "one subcommand"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			_, err := f.run(c.flags, c.words...)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("error = %v, want it to mention %q", err, c.want)
			}
		})
	}
}

func TestFilterFlagsFoldIntoOneFilter(t *testing.T) {
	f := newFixture(t)
	f.recordPi()
	cases := []struct {
		flags map[string]string
		want  string
	}{
		{map[string]string{"range": "7d", "provider": "anthropic", "min-cost": "1"}, "7d provider:anthropic cost>1"},
		{map[string]string{"filter": "model:claude* 30d", "min-tokens": "100k"}, "30d model:claude* tokens>100k"},
		{map[string]string{"filter": "7d", "range": "all"}, "all"},
	}
	for _, c := range cases {
		filter, err := BuildFilter(f.request(c.flags).Settings, c.flags)
		if err != nil {
			t.Fatal(err)
		}
		if got := filter.String(); got != c.want {
			t.Errorf("flags %v gave %q, want %q", c.flags, got, c.want)
		}
	}
}

func TestMinCostHidesCheapRows(t *testing.T) {
	f := newFixture(t)
	f.recordPi()
	out, err := f.run(map[string]string{"offline": "true", "min-cost": "5"}, "models")
	if err != nil || strings.Contains(out, "claude-x") {
		t.Errorf("a $0.75 model should be hidden by --min-cost 5: %q, %v", out, err)
	}
}

func TestOfflineMakesNoRequestAndReadsNoCredential(t *testing.T) {
	f := newFixture(t)
	f.recordPi()
	f.env["OPENAI_API_KEY"] = "sk-never-sent"
	f.env["ANTHROPIC_API_KEY"] = "sk-never-sent"
	for _, flags := range []map[string]string{{"offline": "true"}} {
		if _, err := f.run(flags, "accounts"); err != nil {
			t.Fatal(err) // the transport fails the test on any request
		}
	}
	if strings.Contains(f.out.String(), "sk-never-sent") {
		t.Error("a credential reached the output")
	}
}

func TestAccountsOffSendsNothing(t *testing.T) {
	f := newFixture(t)
	f.recordPi()
	f.env["OPENAI_API_KEY"] = "sk-never-sent"
	req := f.request(nil, "accounts")
	setOption(&req, "usage.accounts", "off")
	if err := Run(context.Background(), req); err != nil {
		t.Fatal(err)
	}
}

func TestBudgetAlertsNotifyOnceAndFailuresAreNotes(t *testing.T) {
	f := newFixture(t)
	f.recordPi()
	var sent []notify.Message
	fail := false
	run := func() {
		req := f.request(map[string]string{"offline": "true"})
		setOption(&req, "usage.budget.daily", "1")
		setOption(&req, "usage.budget.basis", "value")
		setOption(&req, "usage.budget.warn", "50")
		req.Notify = func(_ context.Context, m notify.Message) error {
			sent = append(sent, m)
			if fail {
				return errors.New("no notification service")
			}
			return nil
		}
		if err := Run(context.Background(), req); err != nil {
			t.Fatal(err)
		}
	}
	run()
	if len(sent) != 1 || sent[0].Event != notify.EventBudget || !strings.Contains(sent[0].Title, "daily budget at 50%") {
		t.Fatalf("notifications = %+v", sent)
	}
	run() // the threshold is remembered in the cache
	if len(sent) != 1 {
		t.Errorf("the same threshold notified again: %d", len(sent))
	}
	fail = true
	f.errOut.Reset()
	req := f.request(map[string]string{"offline": "true"})
	setOption(&req, "usage.budget.daily", "0")
	setOption(&req, "usage.budget.weekly", "1")
	setOption(&req, "usage.budget.basis", "value")
	setOption(&req, "usage.budget.warn", "50")
	req.Notify = func(context.Context, notify.Message) error { return errors.New("no notification service") }
	if err := Run(context.Background(), req); err != nil {
		t.Fatalf("a failed notification must not fail the command: %v", err)
	}
	if !strings.Contains(f.errOut.String(), "no notification service") {
		t.Errorf("the failure should be a note: %q", f.errOut.String())
	}
}

func TestParseDirsAndKeys(t *testing.T) {
	dirs, err := ParseDirs("claude=/a, claude=/b,pi=/c")
	if err != nil || !slices.Equal(dirs["claude"], []string{"/a", "/b"}) || !slices.Equal(dirs["pi"], []string{"/c"}) {
		t.Errorf("ParseDirs = %v, %v", dirs, err)
	}
	keys, err := ParseKeys("openai=WORK_OPENAI_KEY")
	if err != nil || !slices.Equal(keys["openai"], []string{"WORK_OPENAI_KEY"}) {
		t.Errorf("ParseKeys = %v, %v", keys, err)
	}
	bad := []struct {
		parse func(string) (map[string][]string, error)
		text  string
		want  string
		never string
	}{
		{ParseDirs, "claude", "entry 1", ""},
		{ParseDirs, "vim=/x", "the values are claude, codex", ""},
		{ParseKeys, "openai=sk-live-0123456789", "environment variable", "sk-live-0123456789"},
		{ParseKeys, "nobody=KEY", "unknown provider", ""},
	}
	for _, c := range bad {
		_, err := c.parse(c.text)
		if err == nil || !strings.Contains(err.Error(), c.want) || c.never != "" && strings.Contains(err.Error(), c.never) {
			t.Errorf("parse %q: error %v, want %q and never %q", c.text, err, c.want, c.never)
		}
	}
}

func TestOpenRejectsBadDirsAndKeys(t *testing.T) {
	f := newFixture(t)
	for _, c := range []Config{{Dirs: "claude"}, {Keys: "openai=bad key"}} {
		c.Home, c.GOOS = f.home, "linux"
		if _, err := Open(c); err == nil {
			t.Errorf("Open(%+v) accepted a bad setting", c)
		}
	}
}
