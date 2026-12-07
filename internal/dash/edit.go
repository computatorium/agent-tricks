package dash

import (
	"agenttricks/internal/failure"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"agenttricks/internal/settings"
	"agenttricks/internal/tui"
	"agenttricks/internal/usage"
	"agenttricks/internal/usage/app"
)

// editor is the control for changing one setting: a pick list for an enum, a
// checklist for a list, or a text field for a number, a duration or text.
type editor struct {
	spec    settings.Spec
	pick    *tui.PickList // enum choices, or the cursor of the checklist
	checked map[string]bool
	extra   []string // list members the registry does not name; kept on save
	input   *tui.Input
	err     string // why the last save was refused
}

func (e *editor) isList() bool  { return e.spec.Kind == settings.KindList }
func (e *editor) isInput() bool { return e.input != nil }

// openEditor starts editing the selected setting. A boolean flips at once.
func (m *model) openEditor() {
	rows := settingRows()
	m.selected = clampSetting(rows, m.selected)
	spec := rows[m.selected].spec
	if spec.Name == "" {
		return
	}
	if spec.Name == LayoutSetting {
		m.openLayoutEditor()
		return
	}
	current := m.cfg.Option(spec.Name)
	e := &editor{spec: spec}
	switch spec.Kind {
	case settings.KindBool:
		m.save(spec, strconv.FormatBool(current != "true")) // a refusal shows in the status line
		return
	case settings.KindEnum:
		items := spec.Values
		if current != "" && !slices.Contains(items, current) {
			// Keep the unknown current value as the first choice, so Enter
			// does not silently save the first valid one; the registry then
			// says what it accepts.
			items = slices.Concat([]string{current}, items)
		}
		e.pick = &tui.PickList{Items: items}
		e.pick.Select(current)
	case settings.KindList:
		e.pick, e.checked = &tui.PickList{Items: spec.Values}, map[string]bool{}
		for _, member := range m.cfg.OptionList(spec.Name) {
			e.checked[member] = true
			if !slices.Contains(spec.Values, member) {
				e.extra = append(e.extra, member)
			}
		}
	default:
		e.input = tui.NewInput(current)
	}
	m.edit, m.mode = e, modeEdit
}

// editKey drives the open editor. Enter saves; the write may be refused, and
// then the editor stays open with the reason.
func (m *model) editKey(key tui.Key) {
	e := m.edit
	switch {
	case key.Code == tui.KeyEscape:
		m.mode, m.edit = modeNone, nil
	case m.saving:
		// a write is in flight; its result closes the editor or shows why not
	case key.Code == tui.KeyEnter:
		if value, ok := e.value(); ok {
			if err := m.save(e.spec, value); err != nil {
				e.err = refusal(err)
			}
		}
	case e.isInput():
		e.input.Handle(key)
		e.err = ""
	case e.isList() && key.Is(' '):
		item := e.pick.Value()
		e.checked[item] = !e.checked[item]
	default:
		e.pick.Handle(key)
	}
}

// value is what the control holds, as text to save; ok is false while the
// text field holds something the registry would refuse.
func (e *editor) value() (string, bool) {
	switch {
	case e.isInput():
		return e.input.Value(), e.problem() == ""
	case e.isList():
		var members []string
		for _, item := range e.spec.Values {
			if e.checked[item] {
				members = append(members, item)
			}
		}
		members = append(members, e.extra...)
		return strings.Join(members, ","), true
	}
	return e.pick.Value(), true
}

// problem is why the text field's value cannot be saved, or "".
func (e *editor) problem() string {
	if err := validate(e.spec, e.input.Value()); err != nil {
		return refusal(err)
	}
	return ""
}

// validate normalises and checks a value the way the registry will, and
// applies the checks the registry cannot express for settings that hold
// structured text.
func validate(spec settings.Spec, raw string) error {
	value, err := spec.Normalize(raw)
	if err != nil {
		return err
	}
	if err := spec.Check(value); err != nil {
		return err
	}
	switch spec.Name {
	case "usage.dirs":
		_, err = app.ParseDirs(value)
	case "usage.keys":
		_, err = app.ParseKeys(value)
	case "usage.filter":
		_, err = usage.ParseFilter(value)
	}
	return err
}

// save checks a value, then writes it to the user config, reloads the
// settings and applies what changed, all on a background goroutine so the
// keyboard never waits for the file lock. It returns only the validation
// error; the result of the write arrives later: the editor closes on
// success and shows the refusal otherwise.
func (m *model) save(spec settings.Spec, raw string) error {
	if m.saving {
		return nil
	}
	if err := validate(spec, raw); err != nil {
		m.status = err.Error()
		return err
	}
	value, _ := spec.Normalize(raw) // validate normalised it already
	m.settingsSequence++
	m.saving, m.status = true, "saving "+spec.Name
	write, reload, ctx := m.o.Write, m.o.Reload, m.ctx
	m.run(func() func(*model) {
		if err := write(ctx, spec.Name, value); err != nil {
			return func(m *model) {
				m.saving, m.status = false, err.Error()
				if m.edit != nil {
					m.edit.err = refusal(err)
				}
			}
		}
		cfg, err := reload()
		return func(m *model) {
			m.saving = false
			if m.edit != nil && m.edit.spec.Name == spec.Name {
				m.mode, m.edit = modeNone, nil
			}
			if err != nil {
				m.status = "saved, but the settings could not be read again: " + err.Error()
				return
			}
			m.cfg = cfg
			m.cfgSeq++
			m.apply(spec.Name)
			if got := cfg.Option(spec.Name); got != value {
				m.status = fmt.Sprintf("saved %s = %s to the user config; a project or profile setting keeps it at %s", spec.Name, value, got)
				return
			}
			m.status = fmt.Sprintf("saved %s = %s", spec.Name, value)
		}
	})
	return nil
}

// apply puts a changed setting into effect without a restart.
func (m *model) apply(name string) {
	switch name {
	case "dash.interval":
		m.applyInterval()
		m.requestRefresh()
	case "dash.logo":
		m.choice = m.cfg.Option(name)
	case "usage.tips.hidden", "dash.tips":
		// the tips are worked out again from the new settings; the engine is untouched
	case "usage.range":
		if r, err := usage.ParseRange(m.cfg.Option(name)); err == nil {
			m.rng = r
		}
	case "usage.filter":
		if f, err := usage.ParseFilter(m.cfg.Option(name)); err == nil {
			f.Range = ""
			m.filter = f
		}
	default:
		if strings.HasPrefix(name, "usage.") || name == "models.stale_after" {
			m.reconfigure()
		}
	}
}

// reconfigure asks the reader goroutine to rebuild the session for changed
// usage settings and read again; the newest request wins.
func (m *model) reconfigure() {
	next := m.o.Session.Config().WithSettings(m.cfg)
	select {
	case <-m.reconf:
	default:
	}
	select {
	case m.reconf <- next:
	default:
	}
}

func (m *model) requestRefresh() {
	select {
	case m.kick <- struct{}{}:
	default: // a refresh is already waiting
	}
	select {
	case m.providerKick <- struct{}{}:
	default: // one provider check is pending
	}
}

// refusal is why a value was refused. The box already names the setting, so
// only the cause of a shaped failure is shown; that keeps it within the box.
func refusal(err error) string {
	var shaped *failure.Error
	if errors.As(err, &shaped) && shaped.Why != "" {
		return shaped.Why
	}
	return failure.Explain(err)
}
