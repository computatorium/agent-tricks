package dash

import (
	"errors"
	"maps"
	"slices"
	"time"

	"agenttricks/internal/settings"
	"agenttricks/internal/tui"
)

type layoutEditor struct {
	initial string
	layout  Layout
	pick    tui.PickList
}

func (m *model) openLayoutEditor() {
	raw := m.cfg.Option(LayoutSetting)
	if raw == "" && !m.ready() {
		m.status = "The layout is available after the first usage refresh. Press w to try again."
		return
	}
	layout := ResolveLayout(raw, m.snap, m.work, m.logins)
	m.layoutEdit = &layoutEditor{initial: raw, layout: layout, pick: tui.PickList{Items: make([]string, len(layout))}}
	m.mode = modeLayout
}

func (m *model) layoutKey(key tui.Key) {
	e := m.layoutEdit
	if m.saving {
		return
	}
	m.status = ""
	switch key.Code {
	case tui.KeyEscape:
		m.mode, m.layoutEdit = modeNone, nil
	case tui.KeyEnter, tui.KeyRune:
		if key.Code != tui.KeyEnter && !key.Is('R') {
			e.adjust(key)
			return
		}
		if e.initial != m.cfg.Option(LayoutSetting) {
			m.status = layoutChangedHint
			return
		}
		value := e.layout.String()
		if key.Is('R') {
			value = "" // clearing the preference restores data-adaptive defaults
		}
		m.saveLayout(e.initial, value)
	default:
		e.adjust(key)
	}
}

const layoutChangedHint = "layout changed elsewhere; Esc then w reloads it"

func (m *model) saveLayout(expected, value string) {
	m.settingsSequence++
	m.saving, m.status = true, "saving dashboard layout"
	ctx, write, reload := m.ctx, m.o.WriteLayout, m.o.Reload
	m.run(func() func(*model) {
		if err := write(ctx, expected, value); err != nil {
			return func(m *model) {
				m.saving, m.status = false, err.Error()
				switch {
				case errors.Is(err, settings.ErrLayoutChanged):
					m.status, m.layoutPollAt = layoutChangedHint, time.Time{}
				case errors.Is(err, settings.ErrLayoutOverridden):
					m.status = "layout is overridden; ax config get dash.layout shows its source"
				}
			}
		}
		cfg, err := reload()
		return func(m *model) {
			m.saving = false
			if err != nil {
				m.status = "saved, but the settings could not be read again: " + err.Error()
				return
			}
			m.cfg = cfg
			m.cfgSeq++
			m.mode, m.layoutEdit = modeNone, nil
			m.scroll[screenOverview] = 0
			m.status = "saved dashboard layout"
			if cfg.Option(LayoutSetting) != value {
				m.status = "a project or profile setting overrides the saved dashboard layout"
			}
		}
	})
}

func (e *layoutEditor) adjust(key tui.Key) {
	item := e.layout[e.pick.Selected]
	sizes := WidgetSizes()
	switch {
	case key.Is(' '):
		e.setSizeOrVisibility(item.ID, item.Size, !item.Hidden)
	case key.Code == tui.KeyLeft:
		e.setSizeOrVisibility(item.ID, sizes[max(slices.Index(sizes, item.Size)-1, 0)], item.Hidden)
	case key.Code == tui.KeyRight:
		e.setSizeOrVisibility(item.ID, sizes[min(slices.Index(sizes, item.Size)+1, len(sizes)-1)], item.Hidden)
	case key.Is('-'):
		e.move(-1)
	case key.Is('+'), key.Is('='):
		e.move(1)
	default:
		e.pick.Handle(key)
	}
}

func (e *layoutEditor) setSizeOrVisibility(id WidgetID, size WidgetSize, hidden bool) {
	if next, err := e.layout.Set(id, size, hidden); err == nil {
		e.layout = next
	}
}

func (e *layoutEditor) move(step int) {
	selected := e.pick.Selected
	id := e.layout[selected].ID
	if next, err := e.layout.Move(id, step); err == nil {
		e.layout = next
		e.pick.Selected = min(max(selected+step, 0), len(e.layout)-1)
	}
}

func (m *model) drawLayoutEditor(b *tui.Buffer, body tui.Rect, theme tui.Theme) {
	e := m.layoutEdit
	b.Fill(body, ' ', tui.Style{})
	tui.DrawText(b, body.Row(0), "Overview widgets", theme.Header, tui.AlignLeft, theme)
	controls := "Up/Down select   Left/Right size   -/+ move   Space hide/show  R reset"
	if tui.TextWidth(controls) <= body.W {
		tui.DrawText(b, body.Row(1), controls, theme.Dim, tui.AlignLeft, theme)
	} else if body.H >= 5 {
		tui.DrawText(b, body.Row(1), "Arrows select/size   -/+ move", theme.Dim, tui.AlignLeft, theme)
		tui.DrawText(b, body.Row(2), "Space hide/show   R reset", theme.Dim, tui.AlignLeft, theme)
		_, body = body.Rows(1)
	}
	_, list := body.Rows(2)
	catalog := WidgetCatalog()
	for i, item := range e.layout {
		index := slices.IndexFunc(catalog, func(spec WidgetSpec) bool { return spec.ID == item.ID })
		state := string(item.Size)
		if item.Hidden {
			state = "hidden " + state
		}
		e.pick.Items[i] = state + "  " + catalog[index].Title
	}
	e.pick.Draw(b, list, theme)
}

// Layout changes from another dashboard take effect independently of usage
// polling. Only the layout is adopted, keeping the terminal's session state.
func (m *model) pollLayout(now time.Time) {
	if m.saving || now.Before(m.layoutPollAt) || m.layoutPoll.Swap(true) {
		return
	}
	m.layoutPollAt = now.Add(time.Second)
	sequence, reload := m.settingsSequence, m.o.Reload
	raw := m.cfg.Option(LayoutSetting)
	m.run(func() func(*model) {
		defer m.layoutPoll.Store(false)
		cfg, err := reload()
		if err != nil || raw == cfg.Option(LayoutSetting) {
			return nil
		}
		return func(m *model) {
			if sequence != m.settingsSequence || raw != m.cfg.Option(LayoutSetting) {
				return
			}
			m.cfg.Options = maps.Clone(m.cfg.Options)
			if m.cfg.Options == nil {
				m.cfg.Options = make(map[string]string)
			}
			m.cfg.Options[LayoutSetting] = cfg.Option(LayoutSetting)
			m.cfgSeq++
			m.scroll[screenOverview] = 0
		}
	})
}
