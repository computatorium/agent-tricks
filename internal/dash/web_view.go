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

type webView struct {
	Screen         screenID      `json:"screen"`
	Screens        []webScreen   `json:"screens"`
	Filter         string        `json:"filter"`
	Description    string        `json:"description"`
	Range          usage.Range   `json:"range"`
	Ranges         []usage.Range `json:"ranges"`
	Offline        bool          `json:"offline"`
	Ready          bool          `json:"ready"`
	Progress       int           `json:"progress"`
	Status         string        `json:"status"`
	Table          *webTable     `json:"table,omitempty"`
	Groups         []webGroup    `json:"groups,omitempty"`
	Detail         *webDetail    `json:"detail,omitempty"`
	Settings       []webSetting  `json:"settings,omitempty"`
	Tips           []webTip      `json:"tips,omitempty"`
	Widgets        []Widget      `json:"widgets,omitempty"`
	Adaptive       bool          `json:"adaptive"`
	Layout         Layout        `json:"layout"`
	LayoutRevision string        `json:"layout_revision"`
	Sizes          []WidgetSize  `json:"sizes"`
	Catalog        []WidgetSpec  `json:"catalog"`
}

type webScreen struct {
	ID       screenID `json:"id"`
	Title    string   `json:"title"`
	Question string   `json:"question"`
}

type webTable struct {
	Columns []webColumn `json:"columns"`
	Rows    []webRow    `json:"rows"`
}

type webColumn struct {
	Title string `json:"title"`
	Right bool   `json:"right"`
}

type webDrill struct {
	Dimension usage.Dimension `json:"dimension,omitempty"`
	Value     string          `json:"value,omitempty"`
}

type webRow struct {
	webDrill
	Cells   []string        `json:"cells"`
	Numbers map[int]float64 `json:"numbers,omitempty"`
}

type webDetail struct {
	AccountAction string     `json:"account_action,omitempty"`
	Title         string     `json:"title"`
	Groups        []webGroup `json:"groups"`
	Filter        string     `json:"filter,omitempty"`
}

type webTip struct {
	Command string `json:"command"`
	Screen  string `json:"screen,omitempty"`
	ID      string `json:"id"`
	Text    string `json:"text"`
	Detail  string `json:"detail,omitempty"`
}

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
	rawLayout := m.cfg.Option(LayoutSetting)
	snapshot := usage.Snapshot{Now: m.o.Now()}
	if h.epoch.loaded {
		snapshot = h.snapshot(filter)
	}
	session := m.o.Session.Config()
	v := webView{
		Screen: screen, Filter: filter.String(), Description: filter.Describe(),
		Range: filter.EffectiveRange(), Ranges: usage.Ranges(), Offline: session.Offline || !session.Accounts,
		Ready: h.epoch.loaded, Progress: h.epoch.progress, Status: h.epoch.note,
		Layout: ResolveLayout(rawLayout, snapshot, m.work, m.logins), Adaptive: rawLayout == "", LayoutRevision: rawLayout, Catalog: WidgetCatalog(), Sizes: WidgetSizes(),
	}
	for _, spec := range screenList() {
		v.Screens = append(v.Screens, webScreen{spec.id, spec.title, spec.question})
	}
	if screen == screenSettings {
		v.Settings = m.webSettings()
		return v, nil
	}
	if !v.Ready && screen != screenAgents {
		return v, nil
	}

	m.snap = snapshot
	switch screen {
	case screenOverview:
		v.Widgets = WidgetsWithLogins(m.snap, m.work, m.logins, v.Layout)
		v.Tips = m.webTips()
	case screenAgents:
		v.Groups = webAgents(m.snap, m.work)
	case screenPlans:
		v.Groups = webPlans(m.snap, query.Get("sources") == "true")
	default:
		v.Table = m.webGrid(screen, query)
	}
	if dimension, value := query.Get("dimension"), query.Get("value"); dimension != "" && value != "" {
		v.Detail = m.webDetail(filter, drill{usage.Dimension(dimension), value})
	}
	return v, nil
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
		screen = screenProjects
		if input != string(screenProjects) {
			parsed, err := parseScreen(input)
			if err != nil {
				return "", f, err
			}
			screen = parsed
		}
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
		out.Columns = append(out.Columns, webColumn{column.Title, column.Right})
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

func (m *model) webDetail(filter usage.Filter, target drill) *webDetail {
	detail := &webDetail{
		Title:  detailTitle(m.snap, m.logins, target),
		Groups: webDetailGroups(m.snap, m.work, m.logins, target),
	}
	if target.dimension == usage.DimAccount {
		if _, listed, err := launchAccountFor(m.snap, m.logins, target.value); err == nil {
			detail.AccountAction = listed.Nickname
		}
	}
	d, why := m.filterTarget(target)
	if why != "" {
		return detail
	}
	// A fresh filter protects the cached/default filter's slices from SetExact.
	f, err := usage.ParseFilter(filter.String())
	if err == nil && f.SetExact(string(d.dimension), d.value) == nil {
		detail.Filter = f.String()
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
