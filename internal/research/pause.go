package research

import (
	"agenttricks/internal/dirs"
	"agenttricks/internal/filelock"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

const (
	firstPause = time.Hour
	longPause  = 24 * time.Hour
)

// EnginePause is the error a page engine returns while it is paused after a
// refusal or challenge. Its text is the reason shown beside the engine's name.
type EnginePause struct {
	Engine string
	Until  time.Time
	Reason string
}

func (e EnginePause) Error() string {
	return fmt.Sprintf("paused until %s after %s; no request sent", e.Until.Local().Format("15:04 Jan 2"), e.Reason)
}

type pauseState struct {
	Until  time.Time `json:"until"`
	Streak int       `json:"streak"`
	Reason string    `json:"reason"`
}

func pauseFile(dir, engine string) string { return filepath.Join(dir, "pause-"+engine+".json") }

// CheckPause returns an EnginePause while the engine is paused, kept across
// processes in the cache directory. A cache directory that is missing means no pause is known.
func CheckPause(engine string, now time.Time) error {
	dir, err := dirs.CacheOf(dirs.Research) // read-only: looking must not create the directory
	if err != nil {
		return nil
	}
	state, _ := readPause(dir, engine)
	if now.Before(state.Until) {
		return EnginePause{engine, state.Until, state.Reason}
	}
	return nil
}

// RecordRefusal pauses the engine for an hour, doubling on each refusal that
// follows a pause to at most a day, and returns the pause.
func RecordRefusal(engine, reason string, now time.Time) (EnginePause, error) {
	dir := publicCache().Dir
	if dir == "" {
		return EnginePause{engine, now.Add(firstPause), reason}, nil
	}
	lock, err := filelock.Acquire(pauseFile(dir, engine) + ".lock")
	if err != nil {
		return EnginePause{}, fmt.Errorf("pause %s: %w", engine, err)
	}
	defer lock.Close()
	state, _ := readPause(dir, engine)
	length := min(firstPause<<state.Streak, longPause)
	state = pauseState{Until: now.Add(length), Streak: min(state.Streak+1, 5), Reason: reason}
	data, err := json.Marshal(state)
	if err == nil {
		err = atomicCacheFile(dir, pauseFile(dir, engine), data)
	}
	return EnginePause{engine, state.Until, reason}, err
}

// ClearPause forgets an engine's refusals after it answered normally.
func ClearPause(engine string) {
	if dir := publicCache().Dir; dir != "" {
		_ = os.Remove(pauseFile(dir, engine)) // nothing to forget when no pause was kept
	}
}

func readPause(dir, engine string) (pauseState, bool) {
	var state pauseState
	if dir == "" {
		return state, false
	}
	data, err := os.ReadFile(pauseFile(dir, engine))
	if err != nil || json.Unmarshal(data, &state) != nil {
		return pauseState{}, false
	}
	return state, true
}
