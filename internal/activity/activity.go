// Package activity is the agentic overview: which harness sessions are working or
// waiting for the user, which ax runs are unfinished and where, and what keeps the
// computer awake. It reads only ax's own state, never usage logs or the network,
// and reads a file again only when it was replaced or its size or modification
// time changed. It also probes run locks, checks that recorded projects still
// exist, and periodically queries keep-awake status.
package activity

import (
	"context"
	"time"

	"agenttricks/internal/awake"
	"agenttricks/internal/enum"
)

// RunState is where an ax run stands.
type RunState string

const (
	RunRunning     RunState = "running"
	RunExported    RunState = "exported"
	RunInterrupted RunState = "interrupted"
	RunStopped     RunState = "stopped" // ended early with an error; ax resume continues it
	RunCompleted   RunState = "completed"
)

func RunStates() []RunState {
	return []RunState{RunRunning, RunExported, RunInterrupted, RunStopped, RunCompleted}
}

func ParseRunState(text string) (RunState, error) { return enum.Parse("run state", text, RunStates()) }

// LiveState is what a harness session is doing now, as its hooks last reported.
type LiveState string

const (
	LiveWorking LiveState = "working"
	LiveWaiting LiveState = "waiting"
	LiveIdle    LiveState = "idle"
)

func LiveStates() []LiveState { return []LiveState{LiveWorking, LiveWaiting, LiveIdle} }

func ParseLiveState(text string) (LiveState, error) {
	return enum.Parse("session state", text, LiveStates())
}

// Steps counts a run's assignments by progress.
type Steps struct {
	Total   int `json:"total"`
	Done    int `json:"done"`
	Running int `json:"running"`
	Failed  int `json:"failed"`
}

// Run is one ax plan or run recorded in a project's state.
type Run struct {
	ID      string    `json:"id"`
	Project string    `json:"project,omitempty"`
	Task    string    `json:"task"`
	Host    string    `json:"host"`
	State   RunState  `json:"state"`
	Started time.Time `json:"started"`
	Updated time.Time `json:"updated"`
	Steps   Steps     `json:"steps"`
	Next    string    `json:"next,omitempty"` // the exact command that continues it
	Error   string    `json:"error,omitempty"`
	// Active means someone works on it now: its ax process holds the run lock,
	// or a lead moved an exported plan's progress within the last two hours.
	Active bool `json:"active,omitempty"`
	// Old means it is unfinished and untouched for longer than Options.Since:
	// screens list it dimmed, and Unfinished and the tips leave it out.
	Old bool `json:"old,omitempty"`
}

// Live is one harness session that reported through ax's hooks.
type Live struct {
	Harness   string    `json:"harness"`
	Session   string    `json:"session"`
	Project   string    `json:"project,omitempty"`
	Model     string    `json:"model,omitempty"`
	State     LiveState `json:"state"`
	Since     time.Time `json:"since"`
	Seen      time.Time `json:"seen"`
	Subagents int       `json:"subagents,omitempty"`
}

// Brief is the newest research brief of a project.
type Brief struct {
	Project  string `json:"project,omitempty"`
	ID       string `json:"id"`
	Question string `json:"question"`
}

// Overview is everything ax knows about the work in progress. Live is ordered
// waiting, working, idle and newest first within each; Runs unfinished first,
// then newest; Briefs at most one per project.
type Overview struct {
	At     time.Time   `json:"at"`
	Live   []Live      `json:"live"`
	Runs   []Run       `json:"runs"`
	Awake  awake.State `json:"awake"`
	Briefs []Brief     `json:"briefs"`
	Hooks  []string    `json:"hooks,omitempty"` // harnesses whose ax hooks are installed and on, so an empty Live means no open session, not missing hooks
	Loaded bool        `json:"-"`               // false until the first read finished, so screens can show a reading state instead of empty hints
	Notes  []string    `json:"notes,omitempty"`
}

// Unfinished returns the runs that are not completed, without the Old ones.
func (o Overview) Unfinished() []Run {
	var out []Run
	for _, r := range o.Runs {
		if r.State != RunCompleted && !r.Old {
			out = append(out, r)
		}
	}
	return out
}

func (o Overview) Waiting() []Live { return o.live(LiveWaiting) }
func (o Overview) Working() []Live { return o.live(LiveWorking) }

func (o Overview) live(s LiveState) []Live {
	var out []Live
	for _, l := range o.Live {
		if l.State == s {
			out = append(out, l)
		}
	}
	return out
}

// Options configure a Reader. Zero values pick ax's own directories and clock.
type Options struct {
	StateDir string // "" means dirs.State()
	HookDir  string // "" means dirs.StateOf(dirs.Hook)
	// ReceiptDir holds the hook receipts install writes; "" means dirs.StateOf(dirs.Integrations).
	ReceiptDir string
	Current    string                                     // the project ax runs in; Next commands for other projects add --project DIR
	Now        func() time.Time                           // nil means time.Now
	Awake      func(context.Context) (awake.State, error) // nil means awake.Status
	// Since is the age past which completed runs are left out and unfinished
	// ones are Old; 0 means 7 days.
	Since time.Duration
	GOOS  string // the shell Next commands are quoted for; "" means runtime.GOOS
}

// Reader reads the overview, caching what has not changed between reads.
type Reader struct{ state *readerState }

func NewReader(o Options) *Reader { return &Reader{state: newReaderState(o)} }

// Read returns the current overview, and removes the presence files of
// sessions that outlived awake.SessionTTL. Calls must not overlap.
func (r *Reader) Read(ctx context.Context) (Overview, error) { return r.state.read(ctx) }
