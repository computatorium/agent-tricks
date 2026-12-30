package report

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"agenttricks/internal/tui"
	"agenttricks/internal/usage"
)

// Number is any count or amount Tokens can shorten.
type Number interface{ ~int | ~int64 | ~float64 }

// Tokens is a token count in short form: 950, 1.5k, 2.3M, 108M.
func Tokens[N Number](n N) string {
	value := float64(n)
	units := []struct {
		divisor float64
		suffix  string
	}{{1e9, "B"}, {1e6, "M"}, {1e3, "k"}}
	for i, unit := range units {
		if value < unit.divisor {
			continue
		}
		scaled := value / unit.divisor
		if i > 0 && math.Round(scaled*10)/10 >= 1000 { // 999.96k reads as 1.0M
			unit = units[i-1]
			scaled = value / unit.divisor
		}
		if math.Round(scaled*10)/10 >= 100 {
			return fmt.Sprintf("%.0f%s", scaled, unit.suffix)
		}
		return fmt.Sprintf("%.1f%s", scaled, unit.suffix)
	}
	return fmt.Sprintf("%.0f", value)
}

// Money is dollars: $1,234 from a thousand, $12.34 from a dollar (and for
// zero), $0.123 from a cent, otherwise <$0.01.
func Money(x float64) string {
	switch {
	case x >= 1000:
		return "$" + group(strconv.FormatFloat(x, 'f', 0, 64))
	case x >= 0.995 || x == 0:
		return "$" + group(strconv.FormatFloat(x, 'f', 2, 64))
	case x >= 0.01:
		return fmt.Sprintf("$%.3f", x)
	}
	return "<$0.01"
}

// group inserts thousands separators into the integer part of a non-negative number.
func group(number string) string {
	whole, fraction, hasFraction := strings.Cut(number, ".")
	var out strings.Builder
	for i, digit := range whole {
		if i > 0 && (len(whole)-i)%3 == 0 {
			out.WriteByte(',')
		}
		out.WriteRune(digit)
	}
	if hasFraction {
		out.WriteString("." + fraction)
	}
	return out.String()
}

// Count is a whole number with thousands separators.
func Count[N ~int | ~int64](n N) string { return group(strconv.FormatInt(int64(n), 10)) }

// Plural is word with an s unless n is one.
func Plural(n int, word string) string {
	if n == 1 {
		return word
	}
	return word + "s"
}

// Span is a duration in short form: 45s, 12m, 3h 05m, 2d.
func Span(d time.Duration) string {
	seconds := math.Max(d.Seconds(), 0)
	switch {
	case seconds < 60:
		return fmt.Sprintf("%.0fs", seconds)
	case seconds < 3600:
		return fmt.Sprintf("%.0fm", seconds/60)
	case seconds < 86400:
		hours, minutes := int(seconds/60)/60, int(seconds/60)%60
		if minutes != 0 {
			return fmt.Sprintf("%dh %02dm", hours, minutes)
		}
		return fmt.Sprintf("%dh", hours)
	}
	return fmt.Sprintf("%.0fd", seconds/86400)
}

// Percent is a fraction as a whole percentage.
func Percent(fraction float64) string { return fmt.Sprintf("%.0f%%", fraction*100) }

// Price is a plan price in dollars without trailing zeros.
func Price(dollars float64) string { return "$" + strconv.FormatFloat(dollars, 'f', -1, 64) }

// Spark is a sparkline: one character per value, scaled to the largest or to
// top if that is larger. NaN stands for a value that is not known.
func Spark(values []float64, top float64, tone Tone, unicode bool) Parts {
	theme := glyphs(unicode)
	var out Parts
	for _, level := range tui.SparkLevels(values, top) {
		part := Part{Tone: tone}
		switch level {
		case -2:
			part = Part{Text: theme.Glyph(tui.GlyphSparkUnknown), Tone: ToneFaint}
		case -1:
			part = Part{Text: theme.Glyph(tui.GlyphSparkZero), Tone: ToneFaint}
		default:
			part.Text = theme.SparkLevel(level)
		}
		if last := len(out) - 1; last >= 0 && out[last].Tone == part.Tone {
			out[last].Text += part.Text
			continue
		}
		out = append(out, part)
	}
	return out
}

// Bar is a bar width cells wide with frac of it filled; any share above zero
// fills at least one cell.
func Bar(frac float64, width int, tone Tone, unicode bool) Parts {
	theme := glyphs(unicode)
	fill := tui.BarFill(frac, width)
	return Parts{
		{Text: strings.Repeat(theme.Glyph(tui.GlyphBarFill), fill), Tone: tone},
		{Text: strings.Repeat(theme.Glyph(tui.GlyphBarTrack), width-fill), Tone: ToneFaint},
	}
}

// LimitTone is the tone of a limit bar: red from 90% used, yellow from 70%.
func LimitTone(used float64) Tone {
	switch {
	case used >= 0.9:
		return ToneBad
	case used >= 0.7:
		return ToneWarn
	}
	return ToneNormal
}

// Trend is the direction spend moved against the previous period.
type Trend int

const (
	TrendNone Trend = iota // nothing to compare
	TrendUp
	TrendDown
	TrendSame
)

// Before names the period spend is compared with.
func Before(r usage.Range) string {
	switch r {
	case usage.RangeToday:
		return "yesterday by this time"
	case usage.Range7d:
		return "the week before"
	case usage.Range30d:
		return "the 30 days before"
	}
	return "the period before"
}

// Change is spend against the previous period: "▲ 32% vs the week before",
// empty when there is nothing to compare.
func Change(s usage.Stats, unicode bool) (Parts, Trend) {
	change, ok := s.Change()
	if !ok {
		return nil, TrendNone
	}
	before := Before(s.Range)
	if math.Abs(change) < 0.005 {
		return P(ToneDim, "same as "+before), TrendSame
	}
	size := Percent(math.Abs(change))
	if change >= 9.5 {
		size = fmt.Sprintf("%.0f%s", change+1, glyphsMultiply(unicode))
	}
	arrow, tone, trend := glyphs(unicode).Glyph(tui.GlyphDown), ToneGood, TrendDown
	if change > 0 {
		arrow, tone, trend = glyphs(unicode).Glyph(tui.GlyphUp), ToneWarn, TrendUp
	}
	return Parts{{Text: arrow + " ", Tone: tone}, {Text: size + " vs " + before, Tone: ToneDim}}, trend
}

func glyphsMultiply(unicode bool) string {
	if unicode {
		return "×"
	}
	return "x"
}

// Dash is the em dash, or a hyphen without Unicode.
func Dash(unicode bool) string {
	if unicode {
		return "—"
	}
	return "-"
}

// Dot is the separator between items in a line.
func Dot(unicode bool) string {
	if unicode {
		return " · "
	}
	return " - "
}

// RowCost separates a subtotal of known requests from a complete charge.
func RowCost(row usage.Row, unicode bool) string {
	return costText(row.Priced, row.Cost, row.UnpricedRequests, unicode)
}

func costText(priced usage.Priced, amount float64, unpriced int, unicode bool) string {
	text := CostCell(priced, amount, unicode)
	if unpriced > 0 && priced != usage.PricedNone {
		return text + " known"
	}
	return text
}

// CostCell is a row's spend: a dash if it has no price, with ≈ in front if
// the price is approximate.
func CostCell(priced usage.Priced, cost float64, unicode bool) string {
	switch priced {
	case usage.PricedNone:
		return Dash(unicode)
	case usage.PricedApprox:
		return Approx(unicode) + Money(cost)
	}
	return Money(cost)
}

// Approx is the mark in front of an approximate figure.
func Approx(unicode bool) string {
	if unicode {
		return "≈"
	}
	return "~"
}

// RangeName is a range in words.
func RangeName(r usage.Range) string {
	switch r {
	case usage.Range7d:
		return "last 7 days"
	case usage.Range30d:
		return "last 30 days"
	case usage.RangeAll:
		return "all time"
	}
	return "today"
}
