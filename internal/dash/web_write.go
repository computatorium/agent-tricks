package dash

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"slices"
	"strings"

	"agenttricks/internal/failure"
	"agenttricks/internal/settings"
	"agenttricks/internal/tips"
	"agenttricks/internal/usage"
)

type webSetting struct {
	settings.Spec
	Group string `json:"group"`
	Value string `json:"value"`
}

type webSettingEdit struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type webLayoutEdit struct {
	Layout   *Layout `json:"layout"`
	Revision *string `json:"revision"`
}

func webEditable(name string) bool {
	switch name {
	case LayoutSetting, "usage.dirs", "usage.keys":
		return false
	default:
		return strings.HasPrefix(name, "dash.") || strings.HasPrefix(name, "usage.")
	}
}

func (m *model) webSettings() []webSetting {
	var out []webSetting
	for _, row := range settingRows() {
		if spec := row.spec; webEditable(spec.Name) {
			value := m.cfg.Option(spec.Name)
			if spec.Name == "dash.screen" {
				spec.Default = string(screenAgents)
				if m.cfg.UsesDefault(spec.Name) {
					value = spec.Default
				}
			}
			out = append(out, webSetting{spec, spec.Category, value})
		}
	}
	return out
}

func (h *webHandler) serveWrite(w http.ResponseWriter, r *http.Request) {
	kind, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if r.Header.Get("Origin") != h.origin {
		webStatus(w, http.StatusForbidden, "ax: save dashboard change: the request did not come from its page")
		return
	}
	if kind != "application/json" {
		webStatus(w, http.StatusUnsupportedMediaType, "ax: save dashboard change: the request must use JSON")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if r.URL.Path == "/api/team" {
		h.serveTeam(w, r)
		return
	}
	status, err := h.applyWrite(r)
	if err != nil {
		code := http.StatusInternalServerError
		if errors.Is(err, settings.ErrLayoutChanged) || errors.Is(err, settings.ErrLayoutOverridden) {
			code = http.StatusConflict
		} else if failure.Status(err) == failure.StatusMisused {
			code = http.StatusBadRequest
		}
		webStatus(w, code, strings.Join(failure.Lines(err), "\n"))
		return
	}
	h.signalChange()
	webStatus(w, http.StatusOK, status)
}

func (h *webHandler) applyWrite(r *http.Request) (string, error) {
	ctx := r.Context()
	h.writes.Lock()
	defer h.writes.Unlock()
	if err := ctx.Err(); err != nil {
		return "", failure.During("save the dashboard change", err)
	}

	switch r.URL.Path {
	case "/api/settings":
		var edit webSettingEdit
		if err := readWebJSON(r.Body, &edit); err != nil {
			return "", err
		}
		return h.saveWebSetting(ctx, edit)
	case "/api/layout":
		var edit webLayoutEdit
		if err := readWebJSON(r.Body, &edit); err != nil {
			return "", err
		}
		return h.saveWebLayout(ctx, edit)
	case "/api/refresh":
		var empty struct{}
		if err := readWebJSON(r.Body, &empty); err != nil {
			return "", err
		}
		h.m.requestRefresh()
		return "refresh requested", nil
	case "/api/tips":
		var tip struct{ ID string }
		if err := readWebJSON(r.Body, &tip); err != nil {
			return "", err
		}
		return h.hideWebTip(ctx, tip.ID)
	case "/api/accounts":
		var account struct{ Value, ID string }
		if err := readWebJSON(r.Body, &account); err != nil {
			return "", err
		}
		return h.switchWebAccount(ctx, account.Value, account.ID)
	default:
		return "", failure.New("send dashboard change", "the request is unavailable").Misuse()
	}
}

func readWebJSON(input io.Reader, target any) error {
	decode := json.NewDecoder(input)
	decode.DisallowUnknownFields()
	if decode.Decode(target) != nil || decode.Decode(new(any)) != io.EOF {
		return failure.New("read dashboard change", "the JSON is invalid or too large").Misuse()
	}
	return nil
}

func (h *webHandler) saveWebSetting(ctx context.Context, edit webSettingEdit) (string, error) {
	spec, ok := settings.Lookup(edit.Name)
	if !ok || !webEditable(edit.Name) || edit.Name != spec.Name || isPattern(edit.Name) {
		return "", failure.New("save dashboard setting", "the setting is unavailable in the web editor").
			WithHint("ax config").Misuse()
	}
	if err := validate(spec, edit.Value); err != nil {
		return "", failure.New("save "+spec.Name, refusal(err)).Misuse()
	}
	value, _ := spec.Normalize(edit.Value) // validate normalised it already
	return h.commitWebSetting(spec.Name, value, func() error {
		return h.m.o.Write(ctx, spec.Name, value)
	})
}

func (h *webHandler) saveWebLayout(ctx context.Context, edit webLayoutEdit) (string, error) {
	if edit.Layout == nil || edit.Revision == nil {
		return "", failure.New("save dashboard layout", "the layout and its original revision are required").Misuse()
	}
	var value string
	if len(*edit.Layout) != 0 {
		canonical, err := CanonicalLayout(*edit.Layout)
		if err != nil {
			return "", failure.New("save dashboard layout", failure.Explain(err)).Misuse()
		}
		value = canonical.String()
	}
	return h.commitWebSetting(LayoutSetting, value, func() error {
		return h.m.o.WriteLayout(ctx, *edit.Revision, value)
	})
}

func (h *webHandler) commitWebSetting(name, value string, write func() error) (string, error) {
	m := h.m
	h.mu.Lock()
	m.saving = true
	m.settingsSequence++
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		m.saving = false
		h.mu.Unlock()
	}()
	if err := write(); err != nil {
		if errors.Is(err, settings.ErrLayoutChanged) {
			// The open draft stays in the browser. Subsequent views can
			// start a new draft from the saved revision.
			if cfg, reloadErr := m.o.Reload(); reloadErr == nil {
				h.applyWebSettings(cfg, name)
			}
		}
		return "", failure.During("save "+name, err)
	}
	cfg, err := m.o.Reload()
	if err != nil {
		return "", failure.During("reload settings after saving "+name, err)
	}
	h.applyWebSettings(cfg, name)
	if effective := cfg.Option(name); effective != value {
		return fmt.Sprintf("saved %s to the user config; the project or profile keeps it at %s", name, effective), nil
	}
	return "saved " + name, nil
}

func (h *webHandler) applyWebSettings(cfg settings.Config, name string) {
	m := h.m
	h.mu.Lock()
	defer h.mu.Unlock()
	m.cfg = cfg
	m.cfgSeq++
	h.signalChange()
	m.apply(name)
	if name == "dash.screen" {
		// The registry validated this value before saving.
		m.screen, _ = parseScreen(cfg.Option(name))
	}
}

func (h *webHandler) hideWebTip(ctx context.Context, id string) (string, error) {
	if !slices.ContainsFunc(tips.Catalog(), func(e tips.Entry) bool { return string(e.ID) == id }) {
		return "", failure.New("hide dashboard tip", "the tip is unknown").Misuse()
	}
	h.mu.Lock()
	hidden := h.m.cfg.OptionList("usage.tips.hidden")
	h.mu.Unlock()
	if !slices.Contains(hidden, id) {
		hidden = append(hidden, id)
	}
	return h.saveWebSetting(ctx, webSettingEdit{"usage.tips.hidden", strings.Join(hidden, ",")})
}

func (h *webHandler) switchWebAccount(ctx context.Context, value, id string) (string, error) {
	m := h.m
	accounts := m.o.accounts()
	current, err := accounts.Status("")
	if err != nil {
		return "", failure.During("read managed accounts", err)
	}
	// The request can come from any tab. The last rendered view may
	// contain a different filter, even when this account still exists.
	snapshot := m.o.Session.Snapshot(usage.Filter{Range: usage.RangeAll})
	a, listed, err := launchAccountFor(snapshot, current, value)
	if err != nil {
		return "", err
	}
	if id != listed.ID {
		return "", failure.New("switch account", "the selected login has changed").Misuse().WithHint("reopen Accounts and choose the login again")
	}
	if err := accounts.UseForLaunch(ctx, listed.Account); err != nil {
		return "", failure.During("switch account for new launches", err)
	}
	m.requestRefresh()
	current, err = accounts.Status("")
	if err != nil {
		return switched(nil, nil, a, listed), nil // the switch succeeded; a refresh will read the status again
	}
	h.mu.Lock()
	m.applyPosted()
	m.logins, m.loginSeq = current, m.loginSeq+1
	h.mu.Unlock()
	return switched(nil, current, a, listed), nil
}

func webStatus(w http.ResponseWriter, code int, status string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	// The browser may already have disconnected when the operation completes.
	_ = json.NewEncoder(w).Encode(struct {
		Status string `json:"status"`
	}{status})
}
