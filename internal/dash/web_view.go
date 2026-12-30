package dash

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"agenttricks/internal/failure"
	"agenttricks/internal/tips"
	"agenttricks/internal/usage"
	"agenttricks/internal/usage/report"
)

const webViewLimit = 16

type webEpoch struct {
	bucket                 int64
	gen, work, logins, cfg uint64
	progress               int
	loaded                 bool
	note                   string
}

type webResponse struct {
	etag string
	json []byte
}

func (h *webHandler) serveView(w http.ResponseWriter, r *http.Request) {
	if len(r.URL.RawQuery) > 8<<10 {
		webStatus(w, http.StatusRequestURITooLong, "ax: load web dashboard: the filter or row selection is too long")
		return
	}
	wait := webWait(r)
	var timeout <-chan time.Time
	if wait > 0 {
		timer := time.NewTimer(wait)
		defer timer.Stop()
		timeout = timer.C
		w.Header().Set("Preference-Applied", "wait="+strconv.Itoa(int(wait.Seconds())))
	}
	for {
		if r.Context().Err() != nil {
			return
		}
		var changed <-chan struct{}
		if timeout != nil {
			changed = h.nextChange()
		}
		response, err := h.cachedView(r.URL)
		if err != nil {
			webStatus(w, http.StatusBadRequest, strings.Join(failure.Lines(err), "\n"))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("ETag", response.etag)
		if !webMatches(r.Header.Get("If-None-Match"), response.etag) {
			// A disconnected browser will request a fresh view when it reconnects.
			_, _ = w.Write(response.json)
			return
		}
		if timeout == nil {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-changed:
		case <-timeout:
			timeout = nil // check time-dependent values once before returning 304
		}
	}
}

func webWait(r *http.Request) time.Duration {
	if r.Header.Get("If-None-Match") == "" {
		return 0
	}
	for pref := range strings.SplitSeq(r.Header.Get("Prefer"), ",") {
		key, value, ok := strings.Cut(strings.TrimSpace(pref), "=")
		if ok && strings.EqualFold(key, "wait") {
			seconds, err := strconv.Atoi(value)
			if err == nil && seconds > 0 {
				return time.Duration(min(seconds, 20)) * time.Second
			}
		}
	}
	return 0
}

func webMatches(header, etag string) bool {
	for value := range strings.SplitSeq(header, ",") {
		tag := strings.TrimPrefix(strings.TrimSpace(value), "W/")
		if tag == etag || tag == "*" {
			return true
		}
	}
	return false
}

// cachedView reuses a computed response for a short window or until data
// advances. It also shares a single aggregation across screen and detail views
// that use the same usage filter.
func (h *webHandler) cachedView(address *url.URL) (webResponse, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	m := h.m
	m.applyPosted()
	epoch := webEpoch{
		bucket: m.o.Now().Unix() / 60,
		gen:    m.dataGen.Load(), work: m.workSeq, logins: m.loginSeq, cfg: m.cfgSeq,
		loaded: m.loaded.Load(), progress: 100, note: m.lastNote(),
	}
	if !epoch.loaded {
		epoch.progress = int(m.fraction() * 100)
	}
	if h.epoch.gen != epoch.gen || h.epoch.bucket != epoch.bucket || h.epoch.loaded != epoch.loaded || h.snaps == nil {
		h.snaps = make(map[string]usage.Snapshot)
	}
	if h.epoch != epoch || h.views == nil {
		h.epoch = epoch
		h.views = make(map[string]webResponse)
	}
	if response, ok := h.views[address.RawQuery]; ok {
		return response, nil
	}
	query, err := url.ParseQuery(address.RawQuery)
	if err != nil {
		return webResponse{}, failure.New("load web dashboard", "the query is malformed").Misuse()
	}
	view, err := h.buildView(query)
	if err != nil {
		return webResponse{}, err
	}
	body, err := json.Marshal(view)
	if err != nil {
		return webResponse{}, fmt.Errorf("encode the dashboard: %w", err)
	}
	response := webResponse{etag: fmt.Sprintf("\"%x\"", sha256.Sum256(body)), json: body}
	if len(h.views) >= webViewLimit {
		clear(h.views)
	}
	h.views[address.RawQuery] = response
	return response, nil
}

func (h *webHandler) buildView(query url.Values) (webView, error) {
	m := h.m
	screen, filter, err := m.webSelection(query)
	if err != nil {
		return webView{}, err
	}
	session := m.o.Session.Config()
	v := webView{
		Screen: screen, Filter: filter.String(), Description: filter.Describe(),
		Range: filter.EffectiveRange(), Ranges: usage.Ranges(), Offline: session.Offline || !session.Accounts,
		Ready: h.epoch.loaded, Progress: h.epoch.progress, Status: h.epoch.note,
	}
	for _, spec := range screenList() {
		v.Screens = append(v.Screens, webScreen{spec.id, spec.title, spec.question})
	}
	if screen == screenTeam {
		v.Team = m.teamOptions()
		return v, nil
	}
	if screen == screenSettings {
		v.Settings = m.webSettings()
		return v, nil
	}
	if !v.Ready && screen != screenAgents {
		return v, nil
	}

	m.snap = usage.Snapshot{Now: m.o.Now()}
	if v.Ready {
		if screen != screenAgents {
			v.Scope = h.webScope(filter, query)
		}
		m.snap = h.snapshot(filter)
	}
	switch screen {
	case screenOverview:
		v.LayoutRevision = m.cfg.Option(LayoutSetting)
		v.Layout = webLayout(v.LayoutRevision, m.snap, m.work, m.logins)
		v.Adaptive = v.LayoutRevision == ""
		v.Catalog, v.Sizes = WidgetCatalog(), WidgetSizes()
		v.Widgets = WidgetsWithLogins(m.snap, m.work, m.logins, v.Layout)
		v.Tips = m.webTips()
	case screenAgents:
		v.Groups = webAgents(m.snap, m.work)
		if pulse := pulseWidget(m.snap.Stats); len(pulse.Series) != 0 {
			v.Pulse = &pulse
		}
	case screenAccounts:
		if query.Get("compare") == "true" {
			v.Table = m.webGrid(screen, query)
		} else {
			v.Groups = webAccounts(m.snap, m.logins)
		}
	case screenPlans:
		v.Groups = webPlans(m.snap, query.Get("sources") == "true")
	default:
		v.Table = m.webGrid(screen, query)
	}
	v.Detail, err = m.queryDetail(filter, query)
	return v, err
}

func (h *webHandler) snapshot(filter usage.Filter) usage.Snapshot {
	key := filter.String()
	if saved, ok := h.snaps[key]; ok {
		return saved
	}
	snap := h.m.o.Session.Snapshot(filter)
	if len(h.snaps) >= webViewLimit {
		clear(h.snaps)
	}
	h.snaps[key] = snap
	return snap
}

func (m *model) webSelection(query url.Values) (screenID, usage.Filter, error) {
	screen, f := m.screen, m.activeFilter()
	if input := query.Get("screen"); input != "" {
		screen = screenID(input)
		if screen != screenProjects && screen != screenTeam {
			parsed, err := parseScreen(input)
			if err != nil {
				return "", f, err
			}
			screen = parsed
		}
	}
	if screen == screenTeam || screen == screenSettings {
		return screen, f, nil
	}
	if screen == screenAgents {
		// Live work spans projects; include recent requests even across midnight.
		return screen, usage.Filter{Range: usage.Range7d}, nil
	}
	if input := query.Get("range"); input != "" {
		rng, err := usage.ParseRange(input)
		if err != nil {
			return "", f, err
		}
		f.Range = rng
	}
	if query.Has("filter") {
		parsed, err := usage.ParseFilter(query.Get("filter"))
		if err != nil {
			return "", f, err
		}
		if parsed.Range == "" {
			parsed.Range = f.Range
		}
		f = parsed
	}
	for _, dim := range []usage.Dimension{usage.DimProvider, usage.DimAccount} {
		if input := query.Get(string(dim)); input != "" {
			if err := f.SetExact(string(dim), input); err != nil {
				return "", f, err
			}
		}
	}
	return screen, f, nil
}

func (m *model) webGrid(screen screenID, query url.Values) *webTable {
	g, ok := buildGrid(screen, m.snap, m.logins, true)
	if !ok {
		return nil
	}
	state := naturalOrder
	if column, err := strconv.Atoi(query.Get("sort")); err == nil && column >= 0 && column < len(g.columns) {
		state.column = column
	}
	state.reverse = query.Get("reverse") == "true"
	out := &webTable{Rows: make([]webRow, 0, len(g.rows))}
	for _, column := range g.columns {
		title := column.Title
		if title == "cost" {
			title = "API value"
		}
		out.Columns = append(out.Columns, webColumn{title, column.Right})
	}
	for _, row := range g.sorted(state) {
		converted := webRow{webDrill: webDrill{row.drill.dimension, row.drill.value}}
		for i, cell := range row.cells {
			converted.Cells = append(converted.Cells, cell.Plain())
			converted.number(i, row.sort[i])
		}
		out.Rows = append(out.Rows, converted)
	}
	return out
}

func (m *model) queryDetail(filter usage.Filter, query url.Values) (*webDetail, error) {
	target := drill{usage.Dimension(query.Get("dimension")), query.Get("value")}
	if target.dimension == "" || target.value == "" {
		return nil, nil
	}
	if parent := query.Get("model_provider"); target.dimension == usage.DimModel && parent != "" {
		if err := filter.SetExact(string(usage.DimProvider), parent); err != nil {
			return nil, err
		}
	}
	return m.webDetail(filter, target), nil
}

func (m *model) webDetail(filter usage.Filter, target drill) *webDetail {
	snap := m.snap
	// Provider detail already has the split rows. Keep its scope local to
	// the dialog so closing it restores the unfiltered table.
	if id := filter.Exact(usage.DimProvider); target.dimension == usage.DimModel && id != "" {
		snap.Stats = usage.Stats{Models: snap.Stats.ModelsFor(id)}
	}
	detail := &webDetail{
		Title:  detailTitle(snap, m.logins, target),
		Groups: webDetailGroups(snap, m.work, m.logins, target),
	}
	if target.dimension == usage.DimAccount {
		if _, listed, err := launchAccountFor(m.snap, m.logins, target.value); err == nil && !listed.Selected {
			detail.AccountAction, detail.AccountID = listed.Nickname, listed.ID
		}
	}
	d, why := m.filterTarget(target)
	if why != "" {
		return detail
	}
	// SetExact and Clear replace slices on the local copy. Keep literal
	// selections in the two selectors so the search box stays editable.
	if d.apply(&filter) == nil {
		detail.Provider = filter.Exact(usage.DimProvider)
		detail.Account = filter.Exact(usage.DimAccount)
		if detail.Provider != "" {
			filter.Clear(usage.DimProvider)
		}
		if detail.Account != "" {
			filter.Clear(usage.DimAccount)
			if detail.Provider == "" && len(filter.Providers) == 0 {
				if a, ok := accountRecord(m.snap, m.logins, detail.Account); ok {
					detail.Provider = a.Provider
				}
			}
		}
		detail.Range = filter.EffectiveRange()
		filter.Range = ""
		detail.Filter = filter.String()
	}
	return detail
}

func (m *model) webTips() []webTip {
	count := m.tipsShown()
	if count == 0 {
		return nil
	}
	list := m.o.tipsFor(tips.Facts{Snapshot: m.snap, Work: m.work, Option: m.cfg.Option}, count)
	out := make([]webTip, 0, len(list))
	for _, tip := range list {
		text := tip.Summary
		if text == "" {
			text = tip.Text
		}
		out = append(out, webTip{ID: string(tip.ID), Text: report.Clean(text), Detail: report.Clean(tip.Detail), Command: tip.Do, Screen: tip.Screen})
	}
	return out
}
