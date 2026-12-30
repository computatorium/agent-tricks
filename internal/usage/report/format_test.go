package report

import (
	"math"
	"strings"
	"testing"
	"time"

	"agenttricks/internal/usage"
)

func TestTokens(t *testing.T) {
	tests := []struct {
		n    float64
		want string
	}{{0, "0"}, {950, "950"}, {1000, "1.0k"}, {1500, "1.5k"}, {99950, "100k"}, {999960, "1.0M"}, {2.3e6, "2.3M"}, {108e6, "108M"}, {4.2e9, "4.2B"}}
	for _, test := range tests {
		if got := Tokens(test.n); got != test.want {
			t.Errorf("Tokens(%v) = %q, want %q", test.n, got, test.want)
		}
	}
	if Tokens(int64(1500)) != "1.5k" || Tokens(12) != "12" {
		t.Error("Tokens accepts integers")
	}
}

func TestMoney(t *testing.T) {
	tests := []struct {
		x    float64
		want string
	}{{0, "$0.00"}, {0.004, "<$0.01"}, {0.01, "$0.010"}, {0.123, "$0.123"}, {0.75, "$0.750"}, {0.996, "$1.00"},
		{12.34, "$12.34"}, {999.99, "$999.99"}, {1234, "$1,234"}, {1234567.4, "$1,234,567"}}
	for _, test := range tests {
		if got := Money(test.x); got != test.want {
			t.Errorf("Money(%v) = %q, want %q", test.x, got, test.want)
		}
	}
}

func TestSpan(t *testing.T) {
	tests := []struct {
		d    time.Duration
		want string
	}{{-time.Second, "0s"}, {45 * time.Second, "45s"}, {12 * time.Minute, "12m"}, {3*time.Hour + 5*time.Minute, "3h 05m"},
		{2 * time.Hour, "2h"}, {48 * time.Hour, "2d"}}
	for _, test := range tests {
		if got := Span(test.d); got != test.want {
			t.Errorf("Span(%v) = %q, want %q", test.d, got, test.want)
		}
	}
}

func TestSmallFormatters(t *testing.T) {
	if Percent(0.424) != "42%" || Count(1234567) != "1,234,567" || Count(12) != "12" || Price(20) != "$20" || Price(7.5) != "$7.5" {
		t.Error("Percent, Count or Price is off")
	}
	if Plural(1, "session") != "session" || Plural(2, "session") != "sessions" {
		t.Error("Plural")
	}
	if CostCell(usage.PricedNone, 0, true) != "—" || CostCell(usage.PricedNone, 0, false) != "-" ||
		CostCell(usage.PricedApprox, 1.5, true) != "≈$1.50" || CostCell(usage.PricedApprox, 1.5, false) != "~$1.50" ||
		CostCell(usage.PricedExact, 1.5, true) != "$1.50" {
		t.Error("CostCell")
	}
}

func TestBarAndSpark(t *testing.T) {
	if got := Bar(0.5, 10, ToneNormal, true).Plain(); got != "━━━━━━━━━━" {
		t.Errorf("unicode bar = %q", got)
	}
	bar := Bar(0.3, 10, ToneBad, false)
	if bar.Plain() != "===-------" || bar[0].Tone != ToneBad || bar[1].Tone != ToneFaint {
		t.Errorf("ascii bar = %+v", bar)
	}
	if got := Bar(0.001, 10, ToneNormal, false).Plain(); got != "=---------" {
		t.Errorf("a small share fills one cell: %q", got)
	}
	spark := Spark([]float64{0, 4, 8, math.NaN()}, 0, ToneAccent, true)
	if spark.Plain() != "▁▅█·" || len(spark) != 3 {
		t.Errorf("spark = %+v", spark)
	}
	if got := Spark([]float64{1, 2}, 0, ToneNormal, false).Plain(); len(got) != 2 {
		t.Errorf("ascii spark = %q", got)
	}
}

func TestChange(t *testing.T) {
	tests := []struct {
		name     string
		previous float64
		cost     float64
		want     string
		trend    Trend
	}{
		{"nothing to compare", 0, 5, "", TrendNone},
		{"up", 10, 13.2, "▲ 32% vs the week before", TrendUp},
		{"down", 10, 5, "▼ 50% vs the week before", TrendDown},
		{"same", 10, 10.01, "same as the week before", TrendSame},
		{"many times", 1, 12, "▲ 12× vs the week before", TrendUp},
	}
	for _, test := range tests {
		stats := usage.Stats{Range: usage.Range7d, Previous: test.previous, Total: usage.Row{Cost: test.cost}}
		parts, trend := Change(stats, true)
		if parts.Plain() != test.want || trend != test.trend {
			t.Errorf("%s: %q (%d), want %q (%d)", test.name, parts.Plain(), trend, test.want, test.trend)
		}
	}
	stats := usage.Stats{Range: usage.RangeToday, Previous: 10, Total: usage.Row{Cost: 15}}
	if parts, _ := Change(stats, false); parts.Plain() != "^ 50% vs yesterday by this time" {
		t.Errorf("ascii change = %q", parts.Plain())
	}
}

func TestCreditText(t *testing.T) {
	soon := testNow.Add(10 * 24 * time.Hour)
	tests := []struct {
		name   string
		credit usage.Credit
		want   string
	}{
		{"usage credits on with a cap", usage.Credit{Kind: usage.CreditUsage, Unit: "USD", Enabled: true, HasEnabled: true, Used: 3, HasUsed: true, Limit: 50, HasLimit: true, Balance: 47, HasBalance: true},
			"usage credits on · $3.00 of $50.00 monthly cap used · $47.00 left"},
		{"usage credits off with a reason", usage.Credit{Kind: usage.CreditUsage, Unit: "USD", Note: "disabled by admin"}, "usage credits off (disabled by admin)"},
		{"promo with balance", usage.Credit{Kind: usage.CreditPromo, Unit: "USD", Balance: 12, HasBalance: true, Limit: 50, HasLimit: true}, "promo $12.00 left of $50.00"},
		{"promo with a note", usage.Credit{Kind: usage.CreditPromo, Note: "expires soon"}, "promo credits: expires soon"},
		{"no promo", usage.Credit{Kind: usage.CreditPromo, Note: "none"}, "no promo credits"},
		{"unlimited credits", usage.Credit{Kind: usage.CreditUsage, Unit: "credits", Note: "unlimited"}, "unlimited credits"},
		{"unknown balance", usage.Credit{Kind: usage.CreditUsage, Unit: "credits"}, "credit balance unknown"},
		{"credit count", usage.Credit{Kind: usage.CreditUsage, Unit: "credits", Balance: 12345, HasBalance: true}, "12,345 credits left"},
		{"prepaid", usage.Credit{Kind: usage.CreditPrepaid, Unit: "USD", Balance: 8.5, HasBalance: true}, "prepaid balance $8.50 left"},
		{"grant with expiry", usage.Credit{Kind: usage.CreditGrant, Unit: "USD", Balance: 100, HasBalance: true, Limit: 100, HasLimit: true, Expires: soon}, "grant $100.00 left of $100.00 · expires in 10d"},
		{"expired grant", usage.Credit{Kind: usage.CreditGrant, Unit: "USD", Expires: testNow.Add(-time.Hour)}, "grant unknown · expired"},
		{"another currency", usage.Credit{Kind: usage.CreditPrepaid, Unit: "CNY", Balance: 5, HasBalance: true}, "prepaid balance CNY 5.00 left"},
	}
	for _, test := range tests {
		if got := CreditText(test.credit, testNow, true); got != test.want {
			t.Errorf("%s: %q, want %q", test.name, got, test.want)
		}
	}
}

func TestWindowLine(t *testing.T) {
	tests := []struct {
		name   string
		window usage.Window
		want   string
	}{
		{"on pace", usage.Window{Used: 0.42, Resets: testNow.Add(3*time.Hour + 5*time.Minute), Pace: 0.8, HasPace: true}, "  42% · resets in 3h 05m · on pace for 80%"},
		{"runs out", usage.Window{Used: 0.95, Resets: testNow.Add(48 * time.Hour), RunsOut: testNow.Add(40 * time.Minute)}, "  95% · resets in 2d · runs out in 40m"},
		{"about to run out", usage.Window{Used: 0.99, Resets: testNow.Add(time.Hour), RunsOut: testNow.Add(30 * time.Second)}, "  99% · resets in 1h · about to run out"},
		{"reset", usage.Window{Used: 0, Resets: testNow.Add(-time.Minute)}, "   0% · window has reset"},
		{"no reset time", usage.Window{Used: 0.1}, "  10%"},
		{"forecast", usage.Window{Used: 0.2, Resets: testNow.Add(time.Hour), Forecast: 0.5, HasForecast: true}, "  20% · resets in 1h · recent use points to 50%"},
	}
	for _, test := range tests {
		if got := WindowLine(test.window, testNow, true).Plain(); got != test.want {
			t.Errorf("%s: %q, want %q", test.name, got, test.want)
		}
	}
	if line := WindowLine(usage.Window{Used: 0.95, Resets: testNow.Add(time.Hour), RunsOut: testNow.Add(10 * time.Minute)}, testNow, true); line[len(line)-1].Tone != ToneWarn {
		t.Error("running out is a warning")
	}
	if LimitTone(0.95) != ToneBad || LimitTone(0.7) != ToneWarn || LimitTone(0.1) != ToneNormal {
		t.Error("LimitTone")
	}
}

func TestAdvice(t *testing.T) {
	base := usage.Plan{Price: 100, HasPeak: true, Peak: 0.4, Options: []usage.TierOption{
		{Name: "Max", Price: 100, Current: true},
		{Name: "Pro", Price: 20, Verdict: "cheaper", Good: true, HasGood: true},
		{Name: "Ultra", Price: 200, Verdict: "would help", Good: true, HasGood: true},
	}}
	tests := []struct {
		name string
		edit func(*usage.Plan)
		want string
	}{
		{"nearest good tier wins", func(*usage.Plan) {}, "Pro $20/mo · cheaper"},
		{"a farther good tier when the nearer is not good", func(p *usage.Plan) { p.Options[1].Good = false }, "Ultra $200/mo · would help"},
		{"no catalog", func(p *usage.Plan) { p.Options = nil }, "tier not in the plan catalog"},
		{"right tier", func(p *usage.Plan) { p.Options = p.Options[:1] }, "on the right tier · peak week 40%"},
		{"no history", func(p *usage.Plan) { p.Options, p.HasPeak = p.Options[:1], false }, "not enough limit history yet"},
	}
	for _, test := range tests {
		plan := base
		plan.Options = append([]usage.TierOption(nil), base.Options...)
		test.edit(&plan)
		if got := Advice(plan, true).Plain(); got != test.want {
			t.Errorf("%s: %q, want %q", test.name, got, test.want)
		}
	}
}

func TestPartsCut(t *testing.T) {
	parts := Parts{{Text: "hello ", Tone: ToneStrong}, {Text: "wonderful world", Tone: ToneDim}}
	cut := parts.Cut(12, "…")
	if cut.Plain() != "hello wonde…" || cut.Width() != 12 {
		t.Errorf("cut = %q", cut.Plain())
	}
	if parts.Cut(100, "…").Plain() != parts.Plain() {
		t.Error("text that fits is not cut")
	}
	if got := strings.Count(parts.Cut(3, "…").Plain(), "…"); got != 1 {
		t.Error("a hard cut ends in one ellipsis")
	}
}

func TestPlanRowsStatus(t *testing.T) {
	tests := []struct {
		name string
		edit func(*usage.Plan)
		want string
	}{
		{"current", func(p *usage.Plan) { p.Seen = testNow.Add(-time.Minute) }, "Max · $100/mo · current"},
		{"old reading", func(p *usage.Plan) { p.Seen = testNow.Add(-30 * time.Minute) }, "Max · $100/mo · as of 30m ago"},
		{"stale", func(p *usage.Plan) { p.State = usage.ReadingStale }, "Max · $100/mo · stale fallback"},
		{"unavailable", func(p *usage.Plan) { p.State, p.Seen = usage.ReadingUnavailable, time.Time{} }, "Max · $100/mo · unavailable"},
		{"offline without a reading", func(p *usage.Plan) { p.State, p.Seen = usage.ReadingOffline, time.Time{} }, "Max · $100/mo · offline"},
		{"no price", func(p *usage.Plan) { p.HasPrice = false; p.Seen = testNow }, "Max · current"},
	}
	for _, test := range tests {
		plan := usage.Plan{Name: "Claude", Tier: "Max", Price: 100, HasPrice: true, State: usage.ReadingLive, Seen: testNow}
		test.edit(&plan)
		rows := PlanRows(plan, PlanOptions{Now: testNow, BarWidth: 10, Unicode: true})
		if got := rows[0].Value.Plain(); got != test.want {
			t.Errorf("%s: %q, want %q", test.name, got, test.want)
		}
	}
}

func TestPlanRowsDetail(t *testing.T) {
	plan := richSnapshot().Plans[0]
	count := func(detail Detail) int {
		return len(PlanRows(plan, PlanOptions{Now: testNow, BarWidth: 10, Detail: detail, Unicode: true}))
	}
	if count(DetailLimits) != 3 || count(DetailCredits) != 4 || count(DetailFull) != 6 {
		t.Errorf("rows per detail = %d %d %d", count(DetailLimits), count(DetailCredits), count(DetailFull))
	}
	rows := PlanRows(plan, PlanOptions{Now: testNow, BarWidth: 10, Detail: DetailFull, Unicode: true})
	if got := rows[1].Value.Plain(); !strings.HasPrefix(got, "━━━━") || !strings.Contains(got, "  42% · resets in 3h 05m") {
		t.Errorf("window row = %q", got)
	}
	if got := rows[4].Value.Plain(); !strings.Contains(got, "weekly limit used, last 3 weeks") {
		t.Errorf("weeks row = %q", got)
	}
	if _, ok := WeeksRow(usage.Plan{Weeks: []usage.WeekShare{{}, {}}}, true, false); ok {
		t.Error("no known week, no row")
	}
}

func TestOptionsTable(t *testing.T) {
	table := OptionsTable(richSnapshot().Plans[0], true)
	if len(table.Rows) != 3 || len(table.Columns) != 7 {
		t.Fatalf("table = %d rows, %d columns", len(table.Rows), len(table.Columns))
	}
	cells := func(row int) []string {
		out := make([]string, len(table.Rows[row]))
		for i, c := range table.Rows[row] {
			out[i] = c.Plain()
		}
		return out
	}
	want := [][]string{
		{"  Pro", "$20 (−$80)", "1/5", "", "", "5h limit", ""},
		{"▸ Max", "$100", "current", "", "", "5h limit · $100 API", ""},
		{"  Ultra", "$200 (+$100)", "≈2× measured", "≈$300.00", "120%", "no 5h limit", "would help: 2 limit hits in 30d"},
	}
	for i := range want {
		if got := cells(i); strings.Join(got, "|") != strings.Join(want[i], "|") {
			t.Errorf("row %d = %q, want %q", i, got, want[i])
		}
	}
	if table.Rows[2][4][0].Tone != ToneBad || table.Rows[2][6][0].Tone != ToneGood {
		t.Error("a peak over 100% is bad and a recommendation is good")
	}
	unpublished := usage.Plan{Options: []usage.TierOption{{Name: "X", Price: 5}}}
	if got := OptionsTable(unpublished, false).Rows[0][2].Plain(); got != "unpublished" {
		t.Errorf("allowance = %q", got)
	}
}

func TestCostCoverageSeparatesUnknownFreeAndPartial(t *testing.T) {
	for _, tt := range []struct {
		row  usage.Row
		want string
	}{
		{usage.Row{Priced: usage.PricedNone, Requests: 2, UnpricedRequests: 2}, "—"},
		{usage.Row{Priced: usage.PricedExact, Requests: 1}, Money(0)},
		{usage.Row{Priced: usage.PricedRecorded, Requests: 3, Cost: 4, UnpricedRequests: 1}, Money(4) + " known"},
		{usage.Row{Priced: usage.PricedApprox, Requests: 1, Cost: 4}, "≈" + Money(4)},
	} {
		if got := RowCost(tt.row, true); got != tt.want {
			t.Errorf("cost for %+v = %q, want %q", tt.row, got, tt.want)
		}
		if usageOf(tt.row).UnpricedRequests != tt.row.UnpricedRequests {
			t.Errorf("JSON lost unpriced requests: %+v", tt.row)
		}
	}
}
