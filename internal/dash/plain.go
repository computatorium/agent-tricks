package dash

import (
	"context"
	"slices"
	"strings"

	"agenttricks/internal/activity"
	"agenttricks/internal/dash/layout"
	"agenttricks/internal/login"
	"agenttricks/internal/tips"
	"agenttricks/internal/tui"
	"agenttricks/internal/ui"
	"agenttricks/internal/usage"
	"agenttricks/internal/usage/app"
	"agenttricks/internal/usage/report"
)

// RunPlain renders one overview when the caller cannot open a terminal UI.
func RunPlain(ctx context.Context, request app.Request, reader app.ActivitySource) error {
	return app.RunCard(ctx, request, func(snapshot usage.Snapshot, cfg app.Config) error {
		return showPlainOverview(ctx, request, reader, func() ([]login.HarnessStatus, error) {
			return realAccounts(cfg, request.Project).Status("")
		}, snapshot)
	})
}

func showPlainOverview(ctx context.Context, request app.Request, reader app.ActivitySource, readLogins func() ([]login.HarnessStatus, error), snapshot usage.Snapshot) error {
	raw := request.Settings.Option(LayoutSetting)
	var entries Layout
	if strings.TrimSpace(raw) != "" {
		entries, _ = ParseLayout(raw) // invalid values use the same adaptive fallback as the live views
	}
	tipCount := request.Settings.OptionInt("dash.tips")
	enabled := func(id WidgetID) bool {
		return entries == nil || slices.ContainsFunc(entries, func(entry WidgetPlacement) bool {
			return entry.ID == id && !entry.Hidden
		})
	}
	var work activity.Overview
	if reader != nil && (tipCount > 0 || enabled(layout.Activity)) {
		var err error
		work, err = reader.Read(ctx)
		if err != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			request.Progress.Note("note: reading activity: " + err.Error())
		} else {
			work.Loaded = true
		}
	}
	var list []tips.Tip
	if tipCount > 0 {
		list = tips.For(tips.Facts{Snapshot: snapshot, Work: work, Option: request.Settings.Option}, tipCount)
	}
	var logins []login.HarnessStatus
	if enabled(layout.Accounts) {
		var err error
		logins, err = readLogins()
		if err != nil {
			request.Progress.Note("note: reading managed accounts: " + err.Error())
		}
	}
	printOverview(request.Out, snapshot, WidgetsWithLogins(snapshot, work, logins, entries), list)
	return request.Out.Err()
}

func printOverview(p *ui.Printer, snapshot usage.Snapshot, widgets []Widget, list []tips.Tip) {
	unicode := p.Caps().Unicode
	p.Heading("ax dash" + report.Dot(unicode) + report.RangeName(snapshot.Stats.Range))
	if len(widgets) == 0 {
		p.Note("No widgets shown. Run ax config set " + LayoutSetting + " '' --user to restore the defaults.")
	}
	for _, widget := range widgets {
		p.Line("")
		p.Heading(widget.Spec.Title)
		printWidget(p, widget.Data)
	}
	if len(list) > 0 {
		p.Line("")
		for _, tip := range list {
			p.Line("%s", app.TipLine(tip, tip.Do, 0, unicode).Paint(p))
		}
	}
}

func printWidget(p *ui.Printer, data WidgetData) {
	unicode := p.Caps().Unicode
	var pairs [][2]string
	for _, metric := range data.Metrics {
		pairs = append(pairs, [2]string{metric.Label, widgetNumber(metric.Value, metric.Unit)})
	}
	if len(data.Series) > 0 {
		theme := tui.DefaultTheme()
		theme.Unicode = unicode
		pairs = append(pairs, [2]string{data.SeriesLabel, tui.SparkString(data.Series, 0, theme)})
	}
	for _, row := range data.Rows {
		label, value := widgetRowText(row, unicode)
		pairs = append(pairs, [2]string{label, value})
	}
	p.Pairs(pairs)
	if data.Empty != "" {
		p.Note(data.Empty)
	}
}
