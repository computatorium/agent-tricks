package dash

import (
	"agenttricks/internal/usage/provider"
	"agenttricks/internal/usage/report"
)

func (p *pane) model(name string) {
	row, ok := p.snap.Stats.Models[name]
	if !ok {
		p.gone()
		return
	}
	p.text("provider", report.ProviderName(row.Provider))
	p.rowFields(row)
	if p.snap.Prices.Stale {
		p.warn("the price table is out of date; models.stale_after sets when that is reported")
	}
	p.section("Sources")
	if row.Priced != "" {
		p.dim("price basis: " + string(row.Priced))
	}
	if prices := p.snap.Prices; prices.Rows > 0 {
		p.dim("prices as of " + prices.AsOf + " from " + prices.Source)
	}
}

func (p *pane) session(id string) {
	for _, session := range p.snap.Stats.Sessions {
		if session.ID != id {
			continue
		}
		p.text("harness", report.HarnessName(p.snap, session.Harness)+"/"+string(session.Surface))
		p.text("project", session.Project)
		p.text("model", session.Model)
		if session.Account != "" {
			p.text("account", report.AccountLabel(p.snap, session.Account))
		}
		if !session.First.IsZero() {
			p.text("started", report.Span(p.snap.Now.Sub(session.First))+" ago")
		}
		p.rowFields(session.Row)
		p.section("Sources")
		p.dim("session log " + session.ID)
		return
	}
	p.gone()
}

func (p *pane) project(path string) {
	row, ok := p.snap.Stats.Projects[path]
	if !ok {
		p.gone()
		return
	}
	p.text("path", path)
	p.rowFields(row)
	var shown bool
	for _, session := range p.snap.Stats.Sessions {
		if session.Project != path {
			continue
		}
		if !shown {
			p.section("Sessions")
			shown = true
		}
		dot := report.Dot(p.unicode())
		p.prose(append(report.P(report.ToneStrong, report.ShortID(report.SessionID(session.ID))),
			report.P(report.ToneDim, dot+session.Model+dot+report.CostCell(session.Priced, session.Cost, p.unicode()))...))
	}
}

// sources is what a provider's rules rest on: notes, the pages they were read
// from with the date checked, and what no official page confirmed.
func (p *pane) sources(info provider.Info) {
	dot := report.Dot(p.unicode())
	if len(info.Funding) == 0 {
		p.dim("funding unverified")
	}
	for _, note := range info.Notes {
		p.dim(note)
	}
	for _, c := range info.Sources {
		p.dim(c.URL + dot + "checked " + c.Checked)
	}
	for _, item := range info.Unverified {
		p.dim("unverified: " + item)
	}
	if info.Catalog != nil {
		for _, note := range info.Catalog.Notes {
			p.dim(note)
		}
		for _, c := range info.Catalog.Sources {
			p.dim(c.URL + dot + "checked " + c.Checked)
		}
	}
	p.dim("registry checked " + provider.AsOf)
}
