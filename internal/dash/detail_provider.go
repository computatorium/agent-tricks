package dash

import (
	"strings"

	"agenttricks/internal/usage"
	"agenttricks/internal/usage/provider"
	"agenttricks/internal/usage/report"
)

func (p *pane) provider(id string) {
	row, observed := p.snap.Stats.Providers[id]
	accounts := trackedAccounts(p.snap)[id]
	if observed {
		p.rowFields(row)
	}
	p.text("harnesses", strings.Join(providerHarnesses(p.snap, id, accounts), ", "))
	if whole := p.snap.Stats.Total.Cost; observed && whole > 0 {
		p.text("share", report.Percent(row.Cost/whole))
	}
	if len(accounts) > 0 {
		p.section("Accounts")
		for _, a := range accounts {
			p.accountBlock(a)
		}
	}
	p.models(id)
	if _, known := provider.Lookup(id); known {
		p.section("Sources")
		p.dim("Billing rules and sources: ax help usage")
	}
}

// models lists the provider's models by spend.
func (p *pane) models(id string) {
	names := report.SortedModels(p.snap.Stats)
	var shown bool
	for _, name := range names {
		row := p.snap.Stats.Models[name]
		if row.Provider != id {
			continue
		}
		if !shown {
			p.section("Models")
			shown = true
		}
		dot := report.Dot(p.unicode())
		p.prose(append(report.P(report.ToneStrong, name), report.P(report.ToneDim, dot+report.Tokens(row.Tokens())+" tokens"+dot+report.CostCell(row.Priced, row.Cost, p.unicode()))...))
	}
}

func (p *pane) windows(windows []usage.Window) {
	for _, w := range windows {
		bar := report.Bar(w.Used, detailBarWidth, report.LimitTone(w.Used), p.unicode())
		p.field(w.Label, append(bar, report.WindowLine(w, p.snap.Now, p.unicode())...))
	}
}

// accountBlock is an account inside the provider detail: its name, how it was
// read, and what it reported.
func (p *pane) accountBlock(a usage.Account) {
	dot := report.Dot(p.unicode())
	head := append(report.P(report.ToneStrong, a.Display()), report.P(report.ToneDim, dot+string(a.Kind)+dot+string(a.Reading.State))...)
	if a.Plan != "" {
		head = append(head, report.P(report.ToneDim, dot+a.Plan)...)
	}
	p.prose(head)
	p.reported(a)
}

// reported is what an account's endpoints returned.
func (p *pane) reported(a usage.Account) {
	if a.Reading.Error != "" {
		p.warn(a.Reading.Error)
	}
	p.windows(a.Reading.Windows)
	for _, c := range a.Reading.Credits {
		p.field("credit", report.P(report.ToneNormal, report.CreditText(c, p.snap.Now, p.unicode())))
	}
	if reported := reportedText(a.Reading.Costs); reported != "" {
		p.text("billed", reported)
	}
}

func (p *pane) account(key string) {
	a, ok := accountRecord(p.snap, p.logins, key)
	if !ok {
		p.gone()
		return
	}
	p.text("provider", report.ProviderName(a.Provider))
	p.text("kind", string(a.Kind))
	p.text("plan", a.Plan)
	harness := a.Status.DisplayName
	if harness == "" {
		harness = report.HarnessName(p.snap, a.Harness)
	}
	p.text("harness", harness)
	p.text("reading", string(a.Reading.State))
	if !a.Reading.Seen.IsZero() {
		p.text("read", report.Span(p.snap.Now.Sub(a.Reading.Seen))+" ago")
	}
	if row, observed := p.snap.Stats.Accounts[key]; observed {
		p.rowFields(row)
	} else {
		p.dim("No attributed usage in this period.")
	}
	p.managed(a)
	if a.RegistryOnly {
		return
	}
	p.reported(a.Account)
	p.section("Sources")
	p.text("credential", a.Source)
	for _, note := range a.Reading.Notes {
		p.dim(note)
	}
}
