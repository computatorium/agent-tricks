package dash

import (
	"context"
	"math"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"agenttricks/internal/activity"
	"agenttricks/internal/settings"
	"agenttricks/internal/tui"
	"agenttricks/internal/tui/logo"
	"agenttricks/internal/usage"
	"agenttricks/internal/usage/app"
)

const (
	// snapshotEvery is how long a snapshot is reused when nothing changed:
	// the clock moves every second, the aggregation only this often.
	snapshotEvery = 5 * time.Second
	// sweepDuration is how long the logo transition takes.
	sweepDuration = 500 * time.Millisecond
)

// mode is which overlay, if any, has the keyboard.
type mode int

const (
	modeNone mode = iota
	modeHelp
	modeFilter
	modePickDimension
	modePickValue
	modeEdit
	modeDetail
	modePalette
	modeLayout
)

// model is everything the dashboard shows or reacts to. The UI goroutine owns
// every field except the atomics and the guarded notes, which the refresh
// goroutine writes.
type model struct {
	ctx context.Context
	o   Options
	cfg settings.Config

	screen   screenID
	rng      usage.Range
	filter   usage.Filter // without its range, which is rng
	sorts    map[screenID]sortState
	tables   map[screenID]*tui.Table
	scroll   map[screenID]int
	projects bool // the sessions screen shows projects
	choice   string
	selected int // the selected setting, as an index into the settings rows

	mode    mode
	input   *tui.Input
	pick    *tui.PickList
	pickDim usage.Dimension
	edit    *editor
	help    int
	status  string

	layoutEdit       *layoutEditor
	layoutPollAt     time.Time
	layoutPoll       atomic.Bool
	overviewMemo     overviewCache
	settingsSequence uint64 // invalidates a poll if a local settings write starts

	detail       drill // the row the detail pane shows
	detailScroll int
	palette      *palette
	sources      bool // the plans screen shows notes and where the rules come from

	agentSel     int   // the selected row of the agents screen: the sessions, then the runs
	agentFollow  bool  // the next frame scrolls the agents screen to the selection
	agentAnchors []int // the line of each selectable row, as the lines were last built

	logins   loginView // what ax account says about the accounts, as the refresh goroutine last read it
	loginSeq uint64    // changes when the logins read differ from the ones before
	using    bool      // an account switch is in flight

	saving      bool     // a settings write is in flight
	pickLoading bool     // the picker's values are being worked out
	undo        []string // filter texts before each change, newest last

	asked struct { // the newest snapshot request, so it is not repeated
		key string
		gen uint64
		at  time.Time
		ok  bool
	}

	snap    usage.Snapshot
	snapSeq uint64 // changes when a snapshot adopted differs from the one before: the identity the caches key on
	snapAt  time.Time
	snapKey string
	snapGen uint64
	haveAny bool

	work    activity.Overview // what the refresh goroutine last read
	workSeq uint64
	cfgSeq  uint64 // changes when the settings are read again

	// Caches of what a frame would rebuild every second. Each entry is
	// valid while its key is unchanged; the UI goroutine owns them.
	grids      map[screenID]gridEntry
	gridBuilds int // grids built so far, for the tests
	linesMemo  map[screenID]linesEntry
	tipsMemo   tipsEntry

	workSeen   activity.Overview // the refresh goroutine's copy, to post only changes
	loginsSeen loginView         // likewise for the logins

	logoShown, logoPrevious string
	sweepStart              time.Time

	version  uint64 // changes with every key and resize
	drawnKey frameKey
	drawn    bool
	buf      *tui.Buffer

	onChange     func() // optional wakeup for a browser waiting on a conditional response
	dataGen      atomic.Uint64
	loaded       atomic.Bool
	progress     atomic.Uint64 // the fraction of the first read, as float bits
	interval     atomic.Int64  // nanoseconds
	kick         chan struct{}
	providerKick chan struct{}

	noteMu sync.Mutex
	note   string // the last notification failure

	// Background work. Aggregation, settings writes and reconfiguration run
	// off the input loop; their results come back through post and are
	// applied by the loop.
	cancel  context.CancelFunc
	wg      sync.WaitGroup
	snapReq chan snapRequest // newest wins
	reconf  chan app.Config  // newest wins
	postMu  sync.Mutex
	posted  []func(*model)
	postSeq atomic.Uint64
	failMu  sync.Mutex
	failure error
}

type snapRequest struct {
	filter usage.Filter
	key    string
	gen    uint64
	at     time.Time
}

// post hands the result of background work to the loop.
func (m *model) post(apply func(*model)) {
	m.postMu.Lock()
	m.posted = append(m.posted, apply)
	m.postMu.Unlock()
	m.postSeq.Add(1)
	m.changed()
}

func (m *model) changed() {
	if m.onChange != nil {
		m.onChange()
	}
}

// applyPosted runs what background work handed over, on the loop's goroutine.
func (m *model) applyPosted() {
	m.postMu.Lock()
	batch := m.posted
	m.posted = nil
	m.postMu.Unlock()
	for _, apply := range batch {
		apply(m)
	}
	if len(batch) > 0 {
		m.version++
	}
}

// run does slow work on its own goroutine and applies its result on the loop.
func (m *model) run(job func() func(*model)) {
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		m.guard(func() {
			if apply := job(); apply != nil {
				m.post(apply)
			}
		})
	}()
}

// ready is whether there is data to show: the first read has finished and a
// snapshot of it was taken.
func (m *model) ready() bool { return m.loaded.Load() && m.haveAny }

func newModel(ctx context.Context, o Options) (*model, error) {
	screen, err := parseScreen(o.Settings.Option("dash.screen"))
	if err != nil {
		return nil, err
	}
	m := &model{
		ctx: ctx, o: o, cfg: o.Settings, screen: screen, rng: o.Filter.EffectiveRange(), filter: o.Filter,
		sorts: map[screenID]sortState{}, grids: map[screenID]gridEntry{}, linesMemo: map[screenID]linesEntry{}, tables: map[screenID]*tui.Table{}, scroll: map[screenID]int{},
		choice: o.Settings.Option("dash.logo"), buf: tui.NewBuffer(1, 1), kick: make(chan struct{}, 1), providerKick: make(chan struct{}, 1),
		snapReq: make(chan snapRequest, 1), reconf: make(chan app.Config, 1),
	}
	if o.Logo != "" {
		m.choice = o.Logo
	}
	m.filter.Range = ""
	m.work.Loaded = o.Activity == nil // with no reader there is nothing to wait for
	m.applyInterval()
	return m, nil
}

func (m *model) applyInterval() {
	m.interval.Store(int64(max(m.cfg.OptionDuration("dash.interval"), minInterval)))
}

// activeFilter is the filter the snapshot is taken with.
func (m *model) activeFilter() usage.Filter {
	f := m.filter
	f.Range = m.rng
	return f
}

// ensureSnapshot asks for a new aggregation when the filter, the range or
// the data changed, or when the snapshot is old. The work runs on the
// snapshot goroutine; until it answers, the frame is drawn from the snapshot
// already held, so the keyboard never waits for an aggregation.
func (m *model) ensureSnapshot(now time.Time) {
	f := m.activeFilter()
	key := f.String()
	gen := m.dataGen.Load()
	if m.haveAny && key == m.snapKey && gen == m.snapGen && now.Sub(m.snapAt) < snapshotEvery {
		return
	}
	if a := m.asked; a.ok && a.key == key && a.gen == gen && now.Sub(a.at) < snapshotEvery {
		return
	}
	m.asked.key, m.asked.gen, m.asked.at, m.asked.ok = key, gen, now, true
	select { // the newest request replaces one nobody has taken yet
	case <-m.snapReq:
	default:
	}
	select {
	case m.snapReq <- snapRequest{filter: f, key: key, gen: gen, at: now}:
	default:
	}
}

// snapshotLoop aggregates on request and hands each snapshot to the loop. It
// compares each with the one before on this goroutine, so the loop is told
// whether anything on screen can differ.
func (m *model) snapshotLoop(ctx context.Context) {
	var last usage.Snapshot
	var haveLast bool
	for {
		select {
		case <-ctx.Done():
			return
		case req := <-m.snapReq:
			snap := m.o.Session.Snapshot(req.filter)
			changed := !haveLast || !sameSnapshot(last, snap)
			last, haveLast = snap, true
			m.post(func(m *model) {
				m.snapAt, m.snapKey, m.snapGen, m.haveAny = req.at, req.key, req.gen, true
				if changed {
					m.snap = snap
					m.snapSeq++
				}
			})
		}
	}
}

// sameSnapshot reports whether two snapshots differ at most in the seconds of
// their time: what the caches hold is then still right. The minute is kept,
// because the ages shown are in minutes.
func sameSnapshot(a, b usage.Snapshot) bool {
	if !a.Now.Truncate(time.Minute).Equal(b.Now.Truncate(time.Minute)) {
		return false
	}
	a.Now, b.Now = time.Time{}, time.Time{}
	return reflect.DeepEqual(a, b)
}

// tipsShown is how many tips the overview may show.
func (m *model) tipsShown() int { return max(m.cfg.OptionInt("dash.tips"), 0) }

func (m *model) fraction() float64 { return math.Float64frombits(m.progress.Load()) }

func (m *model) lastNote() string {
	m.noteMu.Lock()
	defer m.noteMu.Unlock()
	return m.note
}

func (m *model) setNote(text string) {
	m.noteMu.Lock()
	changed := m.note != text
	m.note = text
	m.noteMu.Unlock()
	if changed {
		m.changed()
	}
}

// logoName is the logo to draw: the choice, or the top provider's for auto.
func (m *model) logoName() string {
	return logo.Resolve(m.choice, m.snap.Stats.TopProvider())
}

// splitTerms splits filter text on spaces outside quotes, keeping the quotes.
func splitTerms(text string) []string {
	var terms []string
	var current strings.Builder
	quoted := false
	for _, r := range text {
		switch {
		case r == '"':
			quoted = !quoted
			current.WriteRune(r)
		case r == ' ' && !quoted:
			if current.Len() > 0 {
				terms = append(terms, current.String())
				current.Reset()
			}
		default:
			current.WriteRune(r)
		}
	}
	if current.Len() > 0 {
		terms = append(terms, current.String())
	}
	return terms
}
