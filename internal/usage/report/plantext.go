package report

import (
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"time"

	"agenttricks/internal/usage"
)

// amount writes a credit amount in the credit's unit.
func amount(c usage.Credit, value float64) string {
	switch c.Unit {
	case "USD", "":
		return Money(value)
	case "credits":
		return fmt.Sprintf("%s credits", group(fmt.Sprintf("%.0f", value)))
	}
	return fmt.Sprintf("%s %.2f", c.Unit, value)
}

// CreditText is one credit balance in words.
func CreditText(c usage.Credit, now time.Time, unicode bool) string {
	var text string
	switch c.Kind {
	case usage.CreditPromo:
		text = promoText(c)
	case usage.CreditPrepaid:
		text = balanceText(c, "prepaid balance")
	case usage.CreditGrant:
		text = balanceText(c, "grant")
	default:
		text = usageCreditText(c, unicode)
	}
	if !c.Expires.IsZero() {
		if left := c.Expires.Sub(now); left > 0 {
			text += Dot(unicode) + "expires in " + Span(left)
		} else {
			text += Dot(unicode) + "expired"
		}
	}
	return text
}

func promoText(c usage.Credit) string {
	switch {
	case c.HasBalance && c.Balance != 0:
		text := "promo " + amount(c, c.Balance) + " left"
		if c.HasLimit && c.Limit != 0 {
			text += " of " + amount(c, c.Limit)
		}
		return text
	case c.Note != "" && c.Note != "none":
		return "promo credits: " + c.Note
	}
	return "no promo credits"
}

func balanceText(c usage.Credit, name string) string {
	switch {
	case c.HasBalance && c.HasLimit:
		return fmt.Sprintf("%s %s left of %s", name, amount(c, c.Balance), amount(c, c.Limit))
	case c.HasBalance:
		return fmt.Sprintf("%s %s left", name, amount(c, c.Balance))
	case c.HasLimit:
		return fmt.Sprintf("%s of %s", name, amount(c, c.Limit))
	}
	return name + " unknown"
}

func usageCreditText(c usage.Credit, unicode bool) string {
	if c.Unit != "USD" && c.Unit != "" {
		switch {
		case c.Note == "unlimited":
			return "unlimited credits"
		case !c.HasBalance:
			return "credit balance unknown"
		}
		return amount(c, c.Balance) + " left"
	}
	state := "off"
	if c.Enabled {
		state = "on"
	}
	first := "usage credits " + state
	if c.Note != "" && !c.Enabled {
		first += " (" + c.Note + ")"
	}
	parts := []string{first}
	if c.HasLimit {
		parts = append(parts, fmt.Sprintf("%s of %s monthly cap used", Money(c.Used), Money(c.Limit)))
	}
	if c.HasBalance {
		parts = append(parts, Money(c.Balance)+" left")
	}
	return strings.Join(parts, Dot(unicode))
}

// WindowLine is the text after a limit bar: the share used, when the window
// resets and where it is heading.
func WindowLine(w usage.Window, now time.Time, unicode bool) Parts {
	line := P(ToneNormal, fmt.Sprintf(" %4s", Percent(w.Used)))
	if w.GiftedReset != nil {
		return join(line, P(ToneDim, Dot(unicode)+"gifted reset awaiting a new quota reading"))
	}
	if w.Resets.IsZero() {
		return line
	}
	if !w.Resets.After(now) {
		return join(line, P(ToneDim, Dot(unicode)+"window has reset"))
	}
	line = join(line, P(ToneDim, Dot(unicode)+"resets in "+Span(w.Resets.Sub(now))))
	dot := Dot(unicode)
	if f := w.Exhaustion; f != nil {
		evidence := fmt.Sprintf(" (%s confidence, %d intervals)", f.Confidence, f.Samples)
		if f.ExhaustsAt != nil && f.ExhaustsAt.After(now) {
			return join(line, P(ToneWarn, dot+"estimated to run out in "+Span(f.ExhaustsAt.Sub(now))+evidence))
		}
		return join(line, P(ToneDim, dot+"estimated "+Percent(f.ProjectedUsed)+" at reset"+evidence))
	}
	switch {
	case !w.RunsOut.IsZero():
		if left := w.RunsOut.Sub(now); left > time.Minute {
			return join(line, P(ToneWarn, dot+"runs out in "+Span(left)))
		}
		return join(line, P(ToneWarn, dot+"about to run out"))
	case w.HasPace:
		line = join(line, P(ToneDim, dot+"on pace for "+Percent(w.Pace)))
	}
	if w.HasForecast {
		line = join(line, P(ToneDim, dot+"recent use points to "+Percent(w.Forecast)))
	}
	return line
}

// Advice is the one change of tier worth mentioning, or that there is none.
func Advice(p usage.Plan, unicode bool) Parts {
	options := slices.Clone(p.Options)
	sort.SliceStable(options, func(i, j int) bool {
		return math.Abs(options[i].Price-p.Price) < math.Abs(options[j].Price-p.Price)
	})
	for _, o := range options {
		if o.HasGood && o.Good && !o.Current {
			return Parts{{Text: o.Name + " ", Tone: ToneStrong}, {Text: Price(o.Price) + "/mo" + Dot(unicode) + o.Verdict, Tone: ToneDim}}
		}
	}
	if len(p.Options) == 0 {
		return P(ToneDim, "tier not in the plan catalog")
	}
	if !p.HasPeak {
		return P(ToneDim, "not enough limit history yet")
	}
	return P(ToneDim, "on the right tier"+Dot(unicode)+"peak week "+Percent(p.Peak))
}

// Detail is how much of a plan PlanRows shows.
type Detail int

const (
	DetailLimits  Detail = iota // the limit bars alone
	DetailCredits               // plus credits
	DetailFull                  // plus the weekly trend and tier advice
)

// PlanOptions say how PlanRows draws a plan.
type PlanOptions struct {
	Now      time.Time
	BarWidth int
	Detail   Detail
	Unicode  bool
}

// planStatus says how fresh the plan's reading is.
func planStatus(p usage.Plan, now time.Time) Part {
	age := now.Sub(p.Seen)
	switch {
	case p.State == usage.ReadingUnavailable || (p.Seen.IsZero() && p.State == usage.ReadingLive):
		return Part{Text: "unavailable", Tone: ToneWarn}
	case p.State == usage.ReadingStale:
		return Part{Text: "stale fallback", Tone: ToneWarn}
	case p.Seen.IsZero():
		return Part{Text: string(p.State), Tone: ToneDim}
	case age >= 10*time.Minute:
		tone := ToneDim
		if age >= 6*time.Hour {
			tone = ToneWarn
		}
		return Part{Text: "as of " + Span(age) + " ago", Tone: tone}
	}
	return Part{Text: "current", Tone: ToneDim}
}

// PlanRows is a plan as labelled rows: its name with tier, price and
// freshness, a bar for each limit window, and at higher detail the credits,
// the weekly trend and tier advice.
func PlanRows(p usage.Plan, o PlanOptions) []Entry {
	dot := Dot(o.Unicode)
	head := Parts{{Text: p.Tier}}
	if p.HasPrice {
		head = append(head, Part{Text: dot + Price(p.Price) + "/mo", Tone: ToneDim})
	}
	status := planStatus(p, o.Now)
	head = append(head, Part{Text: dot, Tone: status.Tone}, status)
	rows := []Entry{{Label: P(ToneStrong, p.Name), Value: head}}
	if p.Problem != "" {
		rows = append(rows, Entry{Value: P(ToneWarn, p.Problem)})
	}
	for _, w := range p.Windows {
		bar := Bar(w.Used, o.BarWidth, LimitTone(w.Used), o.Unicode)
		rows = append(rows, Entry{Label: P(ToneNormal, "  "+w.Label), Value: join(bar, WindowLine(w, o.Now, o.Unicode))})
	}
	if o.Detail >= DetailCredits && len(p.Credits) > 0 {
		texts := make([]string, len(p.Credits))
		for i, c := range p.Credits {
			texts[i] = CreditText(c, o.Now, o.Unicode)
		}
		rows = append(rows, Entry{Label: P(ToneNormal, "  credits"), Value: P(ToneDim, strings.Join(texts, Dot(o.Unicode)))})
	}
	if o.Detail >= DetailFull {
		if row, ok := WeeksRow(p, o.Unicode, false); ok {
			rows = append(rows, row)
		}
		rows = append(rows, Entry{Label: P(ToneNormal, "  tier"), Value: Advice(p, o.Unicode)})
	}
	return rows
}

// WeeksRow is the trend of the share of the weekly limit used in recent
// weeks; ok is false when no week is known. full gives the longer caption of
// the plans report.
func WeeksRow(p usage.Plan, unicode, full bool) (Entry, bool) {
	values := make([]float64, len(p.Weeks))
	known := false
	for i, w := range p.Weeks {
		values[i] = math.NaN()
		if w.Known {
			values[i], known = w.Used, true
		}
	}
	if !known {
		return Entry{}, false
	}
	caption := Dot(unicode) + fmt.Sprintf("weekly limit used, last %d weeks", len(p.Weeks))
	partly := "≈ partly from logs"
	if full {
		caption = Dot(unicode) + fmt.Sprintf("share of the weekly limit used, last %d weeks, this week last", len(p.Weeks))
		partly = "≈ partly estimated from the usage logs"
	}
	if p.Estimated {
		caption += Dot(unicode) + partly
	}
	if !unicode {
		caption = strings.ReplaceAll(caption, "≈", "~")
	}
	return Entry{Label: P(ToneNormal, "  weeks"), Value: join(Spark(values, 1, ToneNormal, unicode), P(ToneDim, caption))}, true
}

// Pulse is the last hour's throughput: a sparkline of tokens per minute and
// the rate now against the peak.
func Pulse(s usage.Stats, width int, unicode bool) []Entry {
	n := max(min(width-16, 60), 16)
	minutes := make([]float64, len(s.Minutes))
	peak := int64(0)
	for i, m := range s.Minutes {
		minutes[i] = float64(m)
		peak = max(peak, m)
	}
	minutes = minutes[len(minutes)-min(n, len(minutes)):]
	return []Entry{
		{Label: P(ToneDim, "last hour"), Value: Spark(minutes, 0, ToneAccent, unicode)},
		{Value: P(ToneDim, fmt.Sprintf("%s tok/min now"+Dot(unicode)+"peak %s tok/min", Tokens(s.Rate), Tokens(peak)))},
	}
}

// OptionsTable is the provider's tiers side by side: what each costs and
// includes, and how the busiest recent week would sit in it.
func OptionsTable(p usage.Plan, unicode bool) Table {
	table := Table{Columns: []Column{{Title: "  tier"}, {Title: "per month", Right: true}, {Title: "allowance"},
		{Title: "a week ≈", Right: true}, {Title: "peak week", Right: true}, {Title: "includes"}, {}}}
	marker := "▸ "
	if !unicode {
		marker, table.Columns[3].Title = "> ", "a week ~"
	}
	for _, o := range p.Options {
		tone := ToneNormal
		if o.Current {
			tone = ToneStrong
		}
		name := "  " + o.Name
		if o.Current {
			name = marker + o.Name
		}
		table.Rows = append(table.Rows, []Parts{
			P(tone, name), optionPrice(o, p.Price, unicode), optionAllowance(o, unicode), optionWeekly(o, unicode),
			optionNeed(o), P(ToneDim, optionIncludes(o, unicode)), optionVerdict(o),
		})
	}
	return table
}

func optionPrice(o usage.TierOption, current float64, unicode bool) Parts {
	tone := ToneNormal
	if o.Current {
		tone = ToneStrong
	}
	out := P(tone, Price(o.Price))
	switch diff := o.Price - current; {
	case o.Current:
	case diff > 0:
		out = join(out, P(ToneDim, " (+"+Price(diff)+")"))
	default:
		minus := "−"
		if !unicode {
			minus = "-"
		}
		out = join(out, P(ToneDim, " ("+minus+Price(-diff)+")"))
	}
	return out
}

func optionAllowance(o usage.TierOption, unicode bool) Parts {
	if o.Current {
		return P(ToneDim, "current")
	}
	if o.Multiple <= 0 {
		return P(ToneDim, "unpublished")
	}
	size := fmt.Sprintf("%.3g%s", o.Multiple, glyphsMultiply(unicode))
	if o.Multiple < 1 {
		size = fmt.Sprintf("1/%.3g", 1/o.Multiple)
	}
	if o.Basis == "published" {
		return P(ToneNormal, size)
	}
	return P(ToneNormal, Approx(unicode)+size+" measured")
}

func optionWeekly(o usage.TierOption, unicode bool) Parts {
	if o.WeeklyValue <= 0 {
		return nil
	}
	return P(ToneDim, Approx(unicode)+Money(o.WeeklyValue))
}

func optionNeed(o usage.TierOption) Parts {
	if !o.HasNeed {
		return nil
	}
	tone := ToneNormal
	if o.Need > 1 {
		tone = ToneBad
	}
	return P(tone, Percent(o.Need))
}

func optionIncludes(o usage.TierOption, unicode bool) string {
	text := "no 5h limit"
	if o.FiveHour {
		text = "5h limit"
	}
	if o.APICredit > 0 {
		text += Dot(unicode) + Price(o.APICredit) + " API"
	}
	return text
}

func optionVerdict(o usage.TierOption) Parts {
	if o.HasGood && o.Good {
		return P(ToneGood, o.Verdict)
	}
	return P(ToneDim, o.Verdict)
}
