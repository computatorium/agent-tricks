package usage

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func localDate(year int, month time.Month, day int) time.Time {
	return time.Date(year, month, day, 0, 0, 0, 0, time.Local)
}

func TestParseFilterForms(t *testing.T) {
	tests := []struct {
		text string
		want Filter
		out  string // canonical text
	}{
		{"", Filter{}, ""},
		{"  today  ", Filter{Range: RangeToday}, "today"},
		{"7d", Filter{Range: Range7d}, "7d"},
		{"week", Filter{Range: Range7d}, "7d"},
		{"month", Filter{Range: Range30d}, "30d"},
		{"all", Filter{Range: RangeAll}, "all"},
		{"range:30d", Filter{Range: Range30d}, "30d"},
		{"period:all", Filter{Range: RangeAll}, "all"},
		{"provider:anthropic", Filter{Providers: []string{"anthropic"}}, "provider:anthropic"},
		{"provider:anthropic,openai", Filter{Providers: []string{"anthropic", "openai"}}, "provider:anthropic,openai"},
		{"PROVIDER:Anthropic", Filter{Providers: []string{"Anthropic"}}, "provider:Anthropic"},
		{"account:work", Filter{Accounts: []string{"work"}}, "account:work"},
		{"model:opus*", Filter{Models: []string{"opus*"}}, "model:opus*"},
		{"harness:claude", Filter{Harnesses: []string{"claude"}}, "harness:claude"},
		{"tool:claude", Filter{Harnesses: []string{"claude"}}, "harness:claude"},
		{"harness:claude/cli", Filter{Harnesses: []string{"claude/cli"}}, "harness:claude/cli"},
		{"project:ax", Filter{Projects: []string{"ax"}}, "project:ax"},
		{`project:"my project"`, Filter{Projects: []string{"my project"}}, `project:"my project"`},
		{"session:3f2a", Filter{Sessions: []string{"3f2a"}}, "session:3f2a"},
		{"billing:subscription", Filter{Billing: []Billing{BillingSubscription}}, "billing:subscription"},
		{"billing:metered,free", Filter{Billing: []Billing{BillingMetered, BillingFree}}, "billing:metered,free"},
		{"billing:!free", Filter{Billing: []Billing{BillingSubscription, BillingMetered, BillingUnknown}}, "billing:subscription,metered,unknown"},
		{"subagent:yes", Filter{Subagent: true, HasSubagent: true}, "subagent:yes"},
		{"subagent:no", Filter{HasSubagent: true}, "subagent:no"},
		{"!subagent:yes", Filter{HasSubagent: true}, "subagent:no"},
		{"!provider:openai", Filter{Providers: []string{"!openai"}}, "!provider:openai"},
		{"-model:haiku*", Filter{Models: []string{"!haiku*"}}, "!model:haiku*"},
		{"model:opus*,!opus-3", Filter{Models: []string{"opus*", "!opus-3"}}, "model:opus*,!opus-3"},
		{"!provider:a,b", Filter{Providers: []string{"!a", "!b"}}, "!provider:a,b"},
		{"provider:a provider:b", Filter{Providers: []string{"a", "b"}}, "provider:a,b"},
		{"since:2026-11-01", Filter{Since: localDate(2026, 11, 1)}, "since:2026-11-01"},
		{"until:2026-11-30", Filter{Until: localDate(2026, 12, 1).Add(-time.Nanosecond)}, "until:2026-11-30"},
		{"since:2026-11-01T10:30:00Z", Filter{Since: time.Date(2026, 11, 1, 10, 30, 0, 0, time.UTC)}, "since:2026-11-01T10:30:00Z"},
		{"cost>1", Filter{MinCost: 1}, "cost>1"},
		{"cost>=0.5", Filter{MinCost: 0.5}, "cost>0.5"},
		{"cost<20", Filter{MaxCost: 20}, "cost<20"},
		{"cost>$2", Filter{MinCost: 2}, "cost>2"},
		{"tokens>100k", Filter{MinTokens: 100_000}, "tokens>100k"},
		{"tokens<2M", Filter{MaxTokens: 2_000_000}, "tokens<2M"},
		{"tokens>1.5m", Filter{MinTokens: 1_500_000}, "tokens>1500k"},
		{"tokens>1234", Filter{MinTokens: 1234}, "tokens>1234"},
		{"cost>1 cost<5", Filter{MinCost: 1, MaxCost: 5}, "cost>1 cost<5"},
		{"opus ax", Filter{Any: []string{"opus", "ax"}}, "opus ax"},
		{"!haiku", Filter{Any: []string{"!haiku"}}, "!haiku"},
		{`account:"Smith, Jane"`, Filter{Accounts: []string{"Smith, Jane"}}, `account:"Smith, Jane"`},
		{`project:"a \"b\" c",d`, Filter{Projects: []string{`a "b" c`, "d"}}, `project:"a \"b\" c",d`},
		{`"x,y"`, Filter{Any: []string{"x,y"}}, `"x,y"`},
		{"7d provider:anthropic model:opus* cost>1", Filter{Range: Range7d, Providers: []string{"anthropic"}, Models: []string{"opus*"}, MinCost: 1},
			"7d provider:anthropic model:opus* cost>1"},
	}
	for _, test := range tests {
		t.Run(test.text, func(t *testing.T) {
			got, err := ParseFilter(test.text)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, test.want) {
				t.Fatalf("ParseFilter(%q) = %+v, want %+v", test.text, got, test.want)
			}
			if got.String() != test.out {
				t.Fatalf("String = %q, want %q", got.String(), test.out)
			}
			again, err := ParseFilter(got.String())
			if err != nil || !reflect.DeepEqual(again, got) {
				t.Fatalf("round trip of %q gave %+v, %v", got.String(), again, err)
			}
		})
	}
}

func TestFilterInstantRoundTrip(t *testing.T) {
	local := time.Local
	zone, err := time.LoadLocation("America/Sao_Paulo")
	if err != nil {
		t.Fatal(err)
	}
	time.Local = zone
	t.Cleanup(func() { time.Local = local })
	f, err := ParseFilter("until:2018-11-04T23:59:59.999999999-02:00")
	if err != nil {
		t.Fatal(err)
	}
	civil, err := ParseFilter("until:2018-11-04")
	if err != nil || !civil.Until.Equal(f.Until) {
		t.Fatalf("civil day ended at %v: %v", civil.Until, err)
	}
	reopened, err := ParseFilter(f.String())
	event := time.Date(2018, 11, 4, 23, 30, 0, 0, zone)
	if err != nil || !reopened.Contains(event, event) || !reopened.Until.Equal(f.Until) {
		t.Errorf("reopened %q lost late event: %v", f.String(), err)
	}

	for _, instant := range []string{"2026-11-01T00:00:00+03:00", "2026-11-01T00:00:00-07:00", "2026-11-01T12:30:45.123456789Z"} {
		for _, dim := range []string{"since:", "until:"} {
			original, err := ParseFilter(dim + instant)
			if err != nil {
				t.Fatal(err)
			}
			got, err := ParseFilter(original.String())
			if err != nil || !got.Since.Equal(original.Since) || !got.Until.Equal(original.Until) {
				t.Errorf("%s%s round trip through %q changed the instant: %v", dim, instant, original.String(), err)
			}
		}
	}
}

func TestParseFilterErrors(t *testing.T) {
	tests := []struct {
		text string
		want []string // fragments the error must contain
	}{
		{"colour:red", []string{`"colour:red"`, "unknown dimension", "provider:anthropic"}},
		{"billing:gold", []string{`"billing:gold"`, "gold", "subscription"}},
		{"7d 30d", []string{`"30d"`, "two periods", "range:7d"}},
		{"7d range:all", []string{`"range:all"`, "given twice"}},
		{"since:yesterday", []string{`"since:yesterday"`, "since:2026-11-01"}},
		{"subagent:maybe", []string{`"subagent:maybe"`, "yes or no", "subagent:no"}},
		{"subagent:yes subagent:no", []string{"given twice"}},
		{"cost>abc", []string{`"cost>abc"`, "dollar amount", "cost>1"}},
		{"tokens<lots", []string{`"tokens<lots"`, "tokens>100k"}},
		{"!7d", []string{`"!7d"`, "cannot be excluded"}},
		{"provider:", []string{`"provider:"`, "at least one name", "provider:anthropic"}},
		{"range:fortnight", []string{`"range:fortnight"`, "today, 7d, 30d or all"}},
		{`project:"open`, []string{"quote is not closed"}},
		{"cost>-1", []string{"dollar amount"}},
	}
	for _, test := range tests {
		t.Run(test.text, func(t *testing.T) {
			_, err := ParseFilter(test.text)
			if err == nil {
				t.Fatal("expected an error")
			}
			for _, fragment := range test.want {
				if !strings.Contains(err.Error(), fragment) {
					t.Errorf("error %q lacks %q", err, fragment)
				}
			}
		})
	}
}

func TestSetAndClear(t *testing.T) {
	var f Filter
	steps := []struct {
		dimension, value string
		want             string
	}{
		{"provider", "anthropic,openai", "provider:anthropic,openai"},
		{"provider", "google", "provider:google"},
		{"tool", "claude/cli", "provider:google harness:claude/cli"},
		{"range", "30d", "30d provider:google harness:claude/cli"},
		{"cost", ">1", "30d provider:google harness:claude/cli cost>1"},
		{"tokens", "<2M", "30d provider:google harness:claude/cli cost>1 tokens<2M"},
		{"model", "!haiku*", "30d provider:google !model:haiku* harness:claude/cli cost>1 tokens<2M"},
		{"provider", "", "30d !model:haiku* harness:claude/cli cost>1 tokens<2M"},
		{"subagent", "no", "30d !model:haiku* harness:claude/cli subagent:no cost>1 tokens<2M"},
		{"cost", "", "30d !model:haiku* harness:claude/cli subagent:no tokens<2M"},
		{"since", "2026-11-01", "30d since:2026-11-01 !model:haiku* harness:claude/cli subagent:no tokens<2M"},
	}
	for _, step := range steps {
		if err := f.Set(step.dimension, step.value); err != nil {
			t.Fatalf("Set(%s, %q): %v", step.dimension, step.value, err)
		}
		if got := f.String(); got != step.want {
			t.Fatalf("after Set(%s, %q): %q, want %q", step.dimension, step.value, got, step.want)
		}
	}
	for _, dimension := range Dimensions() {
		f.Clear(dimension)
	}
	if !f.IsZero() {
		t.Fatalf("filter not empty after clearing every dimension: %q", f)
	}
	for _, bad := range [][2]string{{"colour", "red"}, {"billing", "gold"}, {"cost", "1"}, {"range", "never"}, {"since", "soon"}} {
		if err := f.Set(bad[0], bad[1]); err == nil {
			t.Errorf("Set(%s, %q) did not fail", bad[0], bad[1])
		}
	}
}

func TestDimensions(t *testing.T) {
	for _, d := range Dimensions() {
		if d.Summary() == "" || d.Example() == "" {
			t.Errorf("%s lacks a summary or example", d)
		}
		if _, err := ParseFilter(d.Example()); err != nil {
			t.Errorf("example %q of %s does not parse: %v", d.Example(), d, err)
		}
		if parsed, err := ParseDimension(string(d)); err != nil || parsed != d {
			t.Errorf("ParseDimension(%q) = %q, %v", d, parsed, err)
		}
	}
	if d, err := ParseDimension(" Tool "); err != nil || d != DimHarness {
		t.Errorf("alias tool gave %q, %v", d, err)
	}
	if _, err := ParseDimension("nope"); err == nil || !strings.Contains(err.Error(), "provider") {
		t.Errorf("error should list the valid dimensions, got %v", err)
	}
}

func TestMatch(t *testing.T) {
	event := Event{Provider: "anthropic", Account: "anthropic/max-1a2b", Billing: BillingSubscription, Model: "claude-opus-4-8",
		Harness: "claude", Surface: SurfaceCLI, Project: "/work/ax", Session: "3f2a9", Subagent: true}
	labels := func(key string) string {
		if key == "anthropic/max-1a2b" {
			return "me@example.test"
		}
		return ""
	}
	tests := []struct {
		filter string
		want   bool
	}{
		{"", true},
		{"provider:anthropic", true},
		{"provider:openai,anthropic", true},
		{"provider:openai", false},
		{"!provider:openai", true},
		{"!provider:anthropic", false},
		{"model:opus*", true},
		{"model:claude-opus-4-?", true},
		{"model:claude*8", true},
		{"model:haiku*", false},
		{"model:opus", true},
		{"model:OPUS", true},
		{"harness:claude", true},
		{"harness:claude/cli", true},
		{"harness:claude/ide", false},
		{"harness:cli", false},
		{"account:max-1a2b", true},
		{"account:me@example", true},
		{"account:other", false},
		{"project:ax", true},
		{"project:other", false},
		{"session:3f2a", true},
		{"billing:subscription", true},
		{"billing:metered", false},
		{"subagent:yes", true},
		{"subagent:no", false},
		{"opus", true},
		{"ax", true},
		{"me@example", true},
		{"cursor", false},
		{"opus !ax", false},
		{"!cursor", true},
		{"7d provider:anthropic model:opus* subagent:yes", true},
		{"provider:anthropic model:haiku*", false},
	}
	for _, test := range tests {
		t.Run(test.filter, func(t *testing.T) {
			f, err := ParseFilter(test.filter)
			if err != nil {
				t.Fatal(err)
			}
			if got := f.MatchWith(event, labels); got != test.want {
				t.Errorf("MatchWith = %v, want %v", got, test.want)
			}
		})
	}
	f, _ := ParseFilter("account:me@example")
	if f.Match(event) {
		t.Error("Match without a label lookup must not match a label")
	}
}

func TestKeepRow(t *testing.T) {
	row := Row{Input: 600_000, Output: 400_000, Cost: 3}
	for _, test := range []struct {
		filter string
		want   bool
	}{
		{"", true}, {"cost>1", true}, {"cost>3", true}, {"cost>4", false}, {"cost<5", true}, {"cost<2", false},
		{"tokens>100k", true}, {"tokens>2M", false}, {"tokens<2M", true}, {"tokens<500k", false},
		{"cost>1 tokens<500k", false},
	} {
		f, err := ParseFilter(test.filter)
		if err != nil {
			t.Fatal(err)
		}
		if got := f.KeepRow(row); got != test.want {
			t.Errorf("%q: KeepRow = %v, want %v", test.filter, got, test.want)
		}
	}
}

func TestDescribe(t *testing.T) {
	for _, test := range []struct{ filter, want string }{
		{"", "Today"},
		{"provider:anthropic model:opus* 7d cost>1", "Anthropic · opus models · last 7 days · rows over $1"},
		{"30d !model:haiku* harness:claude billing:subscription", "Not haiku models · claude harness · subscription billing · last 30 days"},
		{"all tokens>100k tokens<2M", "All time · rows over 100k tokens · rows under 2M tokens"},
		{"since:2026-11-01 subagent:no opus", "Matching opus · main thread only · since 2026-11-01"},
	} {
		f, err := ParseFilter(test.filter)
		if err != nil {
			t.Fatal(err)
		}
		got := f.Describe()
		if got != test.want {
			t.Errorf("Describe(%q) = %q, want %q", test.filter, got, test.want)
		}
	}
}

func TestPeriodAndContains(t *testing.T) {
	now := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)
	for _, test := range []struct {
		filter string
		start  time.Time
		end    time.Time
	}{
		{"", time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC), now},
		{"7d", time.Date(2026, 1, 9, 0, 0, 0, 0, time.UTC), now},
		{"30d", time.Date(2025, 12, 17, 0, 0, 0, 0, time.UTC), now},
		{"all", time.Time{}, now},
		{"7d since:2026-01-10", localDate(2026, 1, 10), now},
		{"until:2026-01-12", time.Time{}, localDate(2026, 1, 13).Add(-time.Nanosecond)},
	} {
		f, err := ParseFilter(test.filter)
		if err != nil {
			t.Fatal(err)
		}
		start, end := f.Period(now)
		if !start.Equal(test.start) || !end.Equal(test.end) {
			t.Errorf("%q: Period = %v..%v, want %v..%v", test.filter, start, end, test.start, test.end)
		}
	}
	today, _ := ParseFilter("")
	if today.Contains(now.Add(-13*time.Hour), now) || !today.Contains(now.Add(time.Hour), now) {
		t.Error("today covers the local day and tolerates a clock slightly ahead")
	}
}

func TestNonFiniteThresholdsAreRefused(t *testing.T) {
	for _, text := range []string{"cost>NaN", "cost<Inf", "tokens>NaN", "tokens>1e30"} {
		if _, err := ParseFilter(text); err == nil {
			t.Errorf("%q was accepted", text)
		}
	}
}

func TestExactTermsMatchWholeValuesOnly(t *testing.T) {
	tests := []struct {
		text  string
		model string
		want  bool
	}{
		{"model:=gpt-5", "gpt-5", true},
		{"model:=GPT-5", "gpt-5", true},
		{"model:=gpt-5", "gpt-5-mini", false},
		{"model:gpt-5", "gpt-5-mini", true},
		{"!model:=gpt-5", "gpt-5-mini", true},
		{"!model:=gpt-5", "gpt-5", false},
		{"=gpt-5", "gpt-5-mini", false},
	}
	for _, test := range tests {
		f, err := ParseFilter(test.text)
		if err != nil {
			t.Fatalf("%q: %v", test.text, err)
		}
		if got := f.Match(Event{Model: test.model}); got != test.want {
			t.Errorf("%q on %q = %v, want %v", test.text, test.model, got, test.want)
		}
		if again, err := ParseFilter(f.String()); err != nil || again.String() != f.String() {
			t.Errorf("%q does not read back as itself: %q, %v", f.String(), again.String(), err)
		}
	}
}

func TestSetExactKeepsTheWholeValue(t *testing.T) {
	var f Filter
	if err := f.SetExact("project", "/work/a,b c"); err != nil {
		t.Fatal(err)
	}
	if !f.Match(Event{Project: "/work/a,b c"}) || f.Match(Event{Project: "/work/a,b c/sub"}) {
		t.Errorf("exact project filter matched wrongly: %q", f.String())
	}
	back, err := ParseFilter(f.String())
	if err != nil || back.String() != f.String() {
		t.Errorf("filter %q does not read back: %q, %v", f.String(), back.String(), err)
	}
	if err := f.SetExact("nonsense", "x"); err == nil {
		t.Error("an unknown dimension is refused")
	}
	if err := f.SetExact("project", " "); err != nil || len(f.Projects) != 0 {
		t.Errorf("an empty value clears: %v %v", err, f.Projects)
	}
}

func TestDescribeExactTermHidesThePrefix(t *testing.T) {
	f, err := ParseFilter("model:=gpt-5")
	if err != nil {
		t.Fatal(err)
	}
	if got := f.Describe(); !strings.HasPrefix(got, "Gpt-5 models") {
		t.Errorf("Describe = %q", got)
	}
}
