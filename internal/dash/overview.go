package dash

import (
	"strings"

	"agenttricks/internal/settings"
	"agenttricks/internal/tips"
)

// tipsKey is what the tips depend on: the data, the work and the settings
// (which hide tips and say how many to show).
type tipsKey struct{ snap, work, cfg uint64 }

type tipsEntry struct {
	key  tipsKey
	list []tips.Tip
	ok   bool
}

// currentTips are the tips for the data on screen, evaluated again only when
// the snapshot, the activity or the settings changed.
func (m *model) currentTips() []tips.Tip {
	key := tipsKey{m.snapSeq, m.workSeq, m.cfgSeq}
	if m.tipsMemo.ok && m.tipsMemo.key == key {
		return m.tipsMemo.list
	}
	var list []tips.Tip
	if n := m.tipsShown(); n > 0 && m.ready() {
		list = m.o.tipsFor(tips.Facts{Snapshot: m.snap, Work: m.work, Option: m.cfg.Option}, n)
	}
	m.tipsMemo = tipsEntry{key: key, list: list, ok: true}
	return list
}

// dismissTip hides the first tip by adding its ID to usage.tips.hidden,
// through the same background write the settings editor uses.
func (m *model) dismissTip() {
	list := m.currentTips()
	if len(list) == 0 {
		m.status = "no tip to hide"
		return
	}
	spec, _ := settings.Lookup("usage.tips.hidden") // registered; TestSettingsRegistryAgreesWithTheDashboard covers the registry
	hidden := append(m.cfg.OptionList(spec.Name), string(list[0].ID))
	m.save(spec, strings.Join(hidden, ","))
}
