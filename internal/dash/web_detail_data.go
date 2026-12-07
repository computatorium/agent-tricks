package dash

import (
	"cmp"
	"strings"
	"time"

	"agenttricks/internal/activity"
	"agenttricks/internal/dash/view"
	"agenttricks/internal/usage"
	"agenttricks/internal/usage/provider"
	"agenttricks/internal/usage/report"
)

func webDetailGroups(s usage.Snapshot, w activity.Overview, logins loginView, target drill) []webGroup {
	var groups []webGroup
	switch target.dimension {
	case usage.DimProvider:
		groups = webProviderDetail(s, target.value)
	case usage.DimAccount:
		groups = webAccountDetail(s, logins, target.value)
	case usage.DimModel:
		groups = webModelDetail(s, target.value)
	case usage.DimSession:
		groups = webSessionDetail(s, target.value)
	case usage.DimProject:
		groups = webProjectDetail(s, target.value)
	case dimWork:
		groups = webWorkDetail(s, w, target)
	case dimRun:
		groups = webRunDetail(s, w.Runs, target.value)
	}
	if len(groups) == 0 {
		return []webGroup{{Empty: "This row is no longer in the data."}}
	}
	return groups
}

func webUsage(now time.Time, row usage.Row) webGroup {
	g := webGroup{Title: "Usage"}
	g.metric("Tokens", report.Tokens(row.Tokens()), "")
	g.metric("Requests", report.Count(row.Requests), "")
	g.metric("Cost", report.CostCell(row.Priced, row.Cost, true), "")
	if row.Metered > 0 || row.Subscription > 0 {
		g.fact("Metered cost", report.Money(row.Metered))
		g.fact("Subscription API value", report.Money(row.Subscription))
	}
	if row.Requests > 0 {
		g.fact("Cost per request", report.CostCell(row.Priced, row.CostPerRequest(), true))
		g.fact("Cache hit rate", report.Percent(row.CacheHit()))
		g.fact("Largest context", report.Tokens(row.MaxContext))
		g.fact("Mean context", report.Tokens(row.MeanContext()))
	}
	if row.Output > 0 && row.Reasoning > 0 {
		g.fact("Reasoning", report.Percent(float64(row.Reasoning)/float64(row.Output))+" of output")
	}
	if row.SubagentCost > 0 {
		g.fact("Subagent cost share", report.Percent(row.SubagentShare()))
		g.fact("Subagent requests", report.Count(row.SubagentRequests))
	}
	g.fact("Last active", webAge(now, row.Last))
	return g
}

func webProviderDetail(s usage.Snapshot, id string) []webGroup {
	row, observed := s.Stats.Providers[id]
	accounts := trackedAccounts(s)[id]
	meta := webGroup{Title: "Provider"}
	meta.fact("Harnesses", strings.Join(providerHarnesses(s, id, accounts), ", "))
	if whole := s.Stats.Total.Cost; observed && whole > 0 {
		meta.fact("Spend share", report.Percent(row.Cost/whole))
	}
	var out []webGroup
	if len(meta.Facts) > 0 {
		out = append(out, meta)
	}
	if observed {
		out = append(out, webUsage(s.Now, row))
	}
	if len(accounts) > 0 {
		accountGroup := webGroup{Title: "Accounts"}
		for _, account := range accounts {
			g := webReading(s.Now, account.Reading)
			g.Title = report.Clean(account.Display())
			g.webDrill = webDrill{usage.DimAccount, account.Key}
			g.fact("Kind", string(account.Kind))
			g.fact("Plan", account.Plan)
			g.fact("Reading", string(account.Reading.State))
			accountGroup.Groups = append(accountGroup.Groups, g)
		}
		out = append(out, accountGroup)
	}
	if models := webProviderModels(s, id); len(models.Table.Rows) > 0 {
		out = append(out, models)
	}
	if info, ok := provider.Lookup(id); ok {
		out = append(out, webGroup{Title: "Sources", Groups: []webGroup{webProviderSources(info)}})
	}
	return out
}

func webProviderModels(s usage.Snapshot, id string) webGroup {
	g := webGroup{Title: "Models", Table: webDataTable(webColumn{Title: "Model"},
		webColumn{Title: "Tokens", Right: true}, webColumn{Title: "Cost", Right: true})}
	for _, name := range report.SortedModels(s.Stats) {
		row := s.Stats.Models[name]
		if row.Provider == id {
			entry := g.Table.addRow(drill{usage.DimModel, name}, name, report.Tokens(row.Tokens()), report.CostCell(row.Priced, row.Cost, true))
			entry.number(1, float64(row.Tokens()))
			entry.number(2, row.Cost)
		}
	}
	return g
}

func webReading(now time.Time, r usage.Reading) webGroup {
	g := webGroup{Title: "Provider reading"}
	g.note(r.Error, "warn")
	g.limits(now, r.Windows, r.Credits)
	g.fact("Billed", reportedText(r.Costs))
	return g
}

func webAccountDetail(s usage.Snapshot, logins loginView, key string) []webGroup {
	a, ok := accountRecord(s, logins, key)
	if !ok {
		return nil
	}
	g := webGroup{Title: "Account"}
	if a.Provider != "" {
		g.fact("Provider", report.ProviderName(a.Provider))
	}
	g.fact("Kind", string(a.Kind))
	g.fact("Plan", a.Plan)
	g.fact("Harness", cmp.Or(a.Status.DisplayName, report.HarnessName(s, a.Harness)))
	g.fact("Reading", string(a.Reading.State))
	g.fact("Read", webAge(s.Now, a.Reading.Seen))
	out := []webGroup{g}
	if row, observed := s.Stats.Accounts[key]; observed {
		out = append(out, webUsage(s.Now, row))
	} else {
		out = append(out, webGroup{Title: "Usage", Empty: "No attributed usage in this period."})
	}
	if a.Managed {
		out = append(out, webManagedAccount(a))
	}
	if a.RegistryOnly {
		return out
	}
	if reading := webReading(s.Now, a.Reading); len(reading.Facts)+len(reading.Notes)+len(reading.Windows)+len(reading.Credits) > 0 {
		out = append(out, reading)
	}
	source := webGroup{Title: "Sources"}
	source.fact("Credential location", a.Source)
	for _, note := range a.Reading.Notes {
		source.note(note, "")
	}
	if len(source.Facts)+len(source.Notes) > 0 {
		out = append(out, source)
	}
	return out
}

func webManagedAccount(a view.Account) webGroup {
	g := webGroup{Title: "ax account"}
	g.fact("Nickname", a.Listed.Nickname)
	g.fact("Directory", directoryOf(a.Listed))
	g.fact("Login", string(a.Listed.Login))
	if current := a.Status.Current; current != nil {
		choice := "Another account"
		if current.Account.ID == a.Listed.ID {
			choice = "This account"
		}
		g.fact("New launches", choice)
		g.fact("Selection source", sourceText[current.Source])
	}
	if a.Listed.Everywhere {
		g.fact("Default login", "Used by IDE extensions and desktop apps")
	}
	return g
}

func webModelDetail(s usage.Snapshot, name string) []webGroup {
	row, ok := s.Stats.Models[name]
	if !ok {
		return nil
	}
	g := webGroup{Title: "Model"}
	g.fact("Provider", report.ProviderName(row.Provider))
	if s.Prices.Stale {
		g.note("The price table is out of date. See models.stale_after.", "warn")
	}
	source := webGroup{Title: "Sources"}
	source.fact("Price basis", string(row.Priced))
	if s.Prices.Rows > 0 {
		source.fact("Prices as of", s.Prices.AsOf)
		source.fact("Price source", s.Prices.Source)
	}
	return []webGroup{g, webUsage(s.Now, row), source}
}

func webSessionDetail(s usage.Snapshot, id string) []webGroup {
	for _, session := range s.Stats.Sessions {
		if session.ID != id {
			continue
		}
		g := webGroup{Title: "Session"}
		g.fact("Harness", report.HarnessName(s, session.Harness))
		g.fact("Surface", string(session.Surface))
		g.fact("Project", session.Project)
		g.fact("Model", session.Model)
		if session.Account != "" {
			g.fact("Account", report.AccountLabel(s, session.Account))
		}
		g.fact("Started", webAge(s.Now, session.First))
		source := webGroup{Title: "Sources"}
		source.fact("Session log", session.ID)
		return []webGroup{g, webUsage(s.Now, session.Row), source}
	}
	return nil
}

func webProjectDetail(s usage.Snapshot, path string) []webGroup {
	row, ok := s.Stats.Projects[path]
	if !ok {
		return nil
	}
	g := webGroup{Title: "Project"}
	g.fact("Path", path)
	out := []webGroup{g, webUsage(s.Now, row)}
	sessions := webGroup{Title: "Sessions", Table: webDataTable(webColumn{Title: "Session"},
		webColumn{Title: "Model"}, webColumn{Title: "Cost", Right: true})}
	for _, session := range s.Stats.Sessions {
		if session.Project == path {
			entry := sessions.Table.addRow(drill{usage.DimSession, session.ID}, report.ShortID(report.SessionID(session.ID)),
				session.Model, report.CostCell(session.Priced, session.Cost, true))
			entry.number(2, session.Cost)
		}
	}
	if len(sessions.Table.Rows) > 0 {
		out = append(out, sessions)
	}
	return out
}
