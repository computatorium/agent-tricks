package dash

import (
	"math"
	"net/url"
	"time"

	"agenttricks/internal/provider"
	"agenttricks/internal/usage"
	"agenttricks/internal/usage/report"
)

// webGroup represents dashboard content independently of its layout.
type webGroup struct {
	webDrill
	Title       string      `json:"title,omitempty"`
	Collapsed   bool        `json:"collapsed,omitempty"`
	Description string      `json:"description,omitempty"`
	Empty       string      `json:"empty,omitempty"`
	Command     string      `json:"command,omitempty"`
	Facts       []webFact   `json:"facts,omitempty"`
	Metrics     []webFact   `json:"metrics,omitempty"`
	Windows     []webWindow `json:"windows,omitempty"`
	Credits     []webCredit `json:"credits,omitempty"`
	Table       *webTable   `json:"table,omitempty"`
	Groups      []webGroup  `json:"groups,omitempty"`
	Notes       []webNote   `json:"notes,omitempty"`
}

type webFact struct {
	Label string `json:"label"`
	Value string `json:"value"`
	Tone  string `json:"tone,omitempty"`
}

type webNote struct {
	Text string `json:"text"`
	Tone string `json:"tone,omitempty"`
	Href string `json:"href,omitempty"`
}

type webWindow struct {
	Label    string    `json:"label"`
	Used     *float64  `json:"used,omitempty"`
	Tone     string    `json:"tone,omitempty"`
	ResetAt  time.Time `json:"reset_at,omitzero"`
	ResetsIn string    `json:"resets_in,omitempty"`
	Span     string    `json:"span,omitempty"`
	Facts    []webFact `json:"facts,omitempty"`
}

type webCredit struct {
	Label  string           `json:"label"`
	Value  string           `json:"value"`
	Expiry string           `json:"expiry,omitempty"`
	Kind   usage.CreditKind `json:"kind,omitempty"`
}

func (g *webGroup) fact(label, value string) {
	if value != "" {
		g.Facts = append(g.Facts, webFact{Label: label, Value: report.Clean(value)})
	}
}

func (g *webGroup) metric(label, value, tone string) {
	g.Metrics = append(g.Metrics, webFact{Label: label, Value: value, Tone: tone})
}

func (g *webGroup) note(text, tone string) {
	if text != "" {
		g.Notes = append(g.Notes, webNote{Text: report.Clean(text), Tone: tone})
	}
}

func (g *webGroup) limits(now time.Time, windows []usage.Window, credits []usage.Credit) {
	for _, window := range windows {
		g.Windows = append(g.Windows, webLimit(now, window))
	}
	for _, credit := range credits {
		expiry := ""
		if !credit.Expires.IsZero() {
			expiry = "Expired"
			if credit.Expires.After(now) {
				expiry = "Expires in " + report.Span(credit.Expires.Sub(now))
			}
		}
		base := credit
		base.Expires = time.Time{}
		g.Credits = append(g.Credits, webCredit{"Credit", report.CreditText(base, now, true), expiry, credit.Kind})
	}
}

func webLimit(now time.Time, w usage.Window) webWindow {
	v := webWindow{Label: w.Label, Used: &w.Used, Tone: webTone(report.LimitTone(w.Used)), ResetAt: w.Resets}
	if w.Minutes > 0 {
		v.Span = report.Span(time.Duration(w.Minutes) * time.Minute)
	}
	switch {
	case w.GiftedReset != nil:
		v.Used, v.Tone, v.ResetAt = nil, "", time.Time{}
		v.ResetsIn = "Gifted reset awaiting a new quota reading"
	case w.Resets.IsZero():
	case !w.Resets.After(now):
		v.ResetsIn = "Window has reset"
	default:
		v.ResetsIn = "Resets in " + report.Span(w.Resets.Sub(now))
		v.Facts = webLimitForecast(now, w)
	}
	return v
}

func webLimitForecast(now time.Time, w usage.Window) []webFact {
	if f := w.Exhaustion; f != nil {
		value := report.Percent(f.ProjectedUsed) + " at reset"
		if f.ExhaustsAt != nil && f.ExhaustsAt.After(now) {
			value = "Runs out in " + report.Span(f.ExhaustsAt.Sub(now))
		}
		return []webFact{{Label: "Estimate", Value: value},
			{Label: "Confidence", Value: string(f.Confidence)},
			{Label: "Observation intervals", Value: report.Count(f.Samples)}}
	}
	var facts []webFact
	switch {
	case !w.RunsOut.IsZero():
		value := "About to run out"
		if left := w.RunsOut.Sub(now); left > time.Minute {
			value = "In " + report.Span(left)
		}
		facts = append(facts, webFact{"Exhaustion", value, "warn"})
	case w.HasPace:
		facts = append(facts, webFact{Label: "On pace for", Value: report.Percent(w.Pace)})
	}
	if w.HasForecast {
		facts = append(facts, webFact{Label: "Recent-use estimate", Value: report.Percent(w.Forecast)})
	}
	return facts
}

func webTone(tone report.Tone) string {
	switch tone {
	case report.ToneGood:
		return "good"
	case report.ToneWarn:
		return "warn"
	case report.ToneBad:
		return "bad"
	case report.ToneDim, report.ToneFaint:
		return "dim"
	}
	return ""
}

func webDataTable(columns ...webColumn) *webTable {
	return &webTable{Columns: columns, Rows: []webRow{}}
}

func (t *webTable) addRow(target drill, cells ...string) *webRow {
	for i := range cells {
		cells[i] = report.Clean(cells[i])
	}
	t.Rows = append(t.Rows, webRow{webDrill: webDrill{target.dimension, target.value}, Cells: cells})
	return &t.Rows[len(t.Rows)-1]
}

// Store the unrounded measurement. Missing readings remain absent even when
// their internal placeholders are zero.
func (r *webRow) number(index int, value float64) {
	switch r.Cells[index] {
	case "", "—", "–", "-", "Unknown", "Unpublished":
		return
	}
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return
	}
	if r.Numbers == nil {
		r.Numbers = make(map[int]float64)
	}
	r.Numbers[index] = value
}

func (g *webGroup) cite(c usage.Citation) {
	text := c.URL
	if c.Checked != "" {
		text += " (checked " + c.Checked + ")"
	}
	note := webNote{Text: text}
	if address, err := url.Parse(c.URL); err == nil && (address.Scheme == "http" || address.Scheme == "https") && address.Host != "" && address.User == nil {
		note.Href = c.URL
	}
	g.Notes = append(g.Notes, note)
}

func webProviderSources(info provider.Info) webGroup {
	g := webGroup{Title: info.Name}
	if len(info.Funding) == 0 {
		g.note("Funding unverified", "dim")
	}
	for _, note := range info.Notes {
		g.note(note, "")
	}
	for _, item := range info.Unverified {
		g.note("Unverified: "+item, "dim")
	}
	for _, c := range info.Sources {
		g.cite(c)
	}
	if info.Catalog != nil {
		for _, note := range info.Catalog.Notes {
			g.note(note, "")
		}
		for _, c := range info.Catalog.Sources {
			g.cite(c)
		}
	}
	g.fact("Registry checked", provider.AsOf())
	return g
}
