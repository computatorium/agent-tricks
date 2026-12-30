package activity

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agenttricks/internal/awake"
	"agenttricks/internal/dirs"
	"agenttricks/internal/record"
)

var epoch = time.Date(2026, 6, 10, 12, 0, 0, 0, time.UTC)

type fixture struct {
	t        *testing.T
	state    string
	hook     string
	receipts string
	now      time.Time
	calls    int
}

func newFixture(t *testing.T) *fixture {
	f := &fixture{t: t, state: t.TempDir(), hook: t.TempDir(), receipts: t.TempDir(), now: epoch}
	t.Setenv(dirs.StateVariable, f.state) // so dirs.Project names the fixture's project folders
	return f
}

func (f *fixture) reader(current string) *Reader {
	return NewReader(Options{
		StateDir: f.state, HookDir: f.hook, ReceiptDir: f.receipts, Current: current, GOOS: "linux",
		Now: func() time.Time { return f.now },
		Awake: func(context.Context) (awake.State, error) {
			f.calls++
			return awake.State{Held: true}, nil
		},
	})
}

// dir is a real project directory, resolved the way ax records projects.
func (f *fixture) dir() string {
	f.t.Helper()
	dir, err := filepath.EvalSymlinks(f.t.TempDir())
	if err != nil {
		f.t.Fatal(err)
	}
	return dir
}

// folder is the state directory of a project; dir "" stands for a project an
// older ax did not record, kept under a folder named after name.
func (f *fixture) folder(name, dir string) string {
	f.t.Helper()
	if dir == "" {
		return filepath.Join(f.state, strings.Repeat(name, 32)[:32])
	}
	folder, err := dirs.Project(dir)
	if err != nil {
		f.t.Fatal(err)
	}
	return folder
}

// project writes a state.json for the project and returns its path.
func (f *fixture) project(name, dir string, runs []record.Run) string {
	f.t.Helper()
	st := record.State{Project: dir, Runs: runs}
	data, err := json.Marshal(st)
	if err != nil {
		f.t.Fatal(err)
	}
	return f.write(f.folder(name, dir), data)
}

func (f *fixture) write(folder string, data []byte) string {
	f.t.Helper()
	if err := os.MkdirAll(folder, 0o700); err != nil {
		f.t.Fatal(err)
	}
	path := filepath.Join(folder, "state.json")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		f.t.Fatal(err)
	}
	return path
}

func planJSON(ids ...string) json.RawMessage {
	nodes := []map[string]string{}
	for _, id := range ids[1:] {
		nodes = append(nodes, map[string]string{"id": id})
	}
	data, _ := json.Marshal(map[string]any{"root": map[string]string{"id": ids[0]}, "nodes": nodes})
	return data
}

func read(t *testing.T, r *Reader) Overview {
	t.Helper()
	o, err := r.Read(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return o
}

func hoursAgo(h int) time.Time { return epoch.Add(-time.Duration(h) * time.Hour) }

func TestRunsAcrossProjectsAreReadAndSorted(t *testing.T) {
	f := newFixture(t)
	a, b := f.dir(), f.dir()
	f.project("a", a, []record.Run{
		{ID: "old-done", Status: "completed", Started: hoursAgo(10), Host: "claude", Task: "t1"},
		{ID: "gone", Status: "completed", Started: epoch.Add(-30 * 24 * time.Hour)},
		{ID: "new-done", Status: "completed", Started: hoursAgo(1)},
	})
	f.project("b", b, []record.Run{
		{ID: "stopped", Status: "stopped", Started: hoursAgo(5), Error: "boom", Plan: planJSON("lead", "w1", "w2"),
			Progress: map[string]record.Step{"lead": {State: record.StepDone, Updated: hoursAgo(4)}, "w1": {State: record.StepFailed, Updated: hoursAgo(3)}}},
		{ID: "odd", Status: "failed", Started: hoursAgo(1)},
		{ID: "dead", Status: "running", Started: hoursAgo(1), Plan: planJSON("lead", "w1"),
			Progress: map[string]record.Step{"lead": {State: record.StepRunning, Updated: hoursAgo(0)}}},
	})
	o := read(t, f.reader(a))
	var ids []string
	for _, r := range o.Runs {
		ids = append(ids, r.ID)
	}
	if got, want := strings.Join(ids, ","), "dead,stopped,new-done,old-done"; got != want {
		t.Fatalf("runs = %s, want %s", got, want)
	}
	stopped := o.Runs[1]
	if stopped.Steps != (Steps{Total: 3, Done: 1, Failed: 1}) || stopped.Project != b || stopped.Error != "boom" || !stopped.Updated.Equal(hoursAgo(3)) {
		t.Errorf("stopped run = %+v", stopped)
	}
	// No process holds the run's lock, so its ax died however fresh the record.
	if dead := o.Runs[0]; dead.Steps != (Steps{Total: 2, Running: 1}) || dead.Active || dead.Next != "ax resume dead --project "+b {
		t.Errorf("dead run = %+v", dead)
	}
	if len(o.Notes) != 1 || !strings.Contains(o.Notes[0], `"failed"`) {
		t.Errorf("notes = %q", o.Notes)
	}
	if len(o.Unfinished()) != 2 || !o.Awake.Held || !o.Loaded {
		t.Errorf("unfinished = %d, awake = %+v, loaded = %v", len(o.Unfinished()), o.Awake, o.Loaded)
	}
}

func TestAnUnchangedStateFileIsNotDecodedAgain(t *testing.T) {
	f := newFixture(t)
	dir := f.dir()
	path := f.project("a", dir, []record.Run{{ID: "r1", Status: "interrupted", Started: epoch}})
	r := f.reader(dir)
	for range 3 {
		read(t, r)
	}
	if r.state.decodes != 1 {
		t.Fatalf("decoded %d times for 3 reads of an unchanged file", r.state.decodes)
	}
	f.project("a", dir, []record.Run{{ID: "r1", Status: "interrupted", Started: epoch}, {ID: "r2", Status: "stopped", Started: epoch}})
	if err := os.Chtimes(path, epoch, epoch.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if o := read(t, r); r.state.decodes != 2 || len(o.Runs) != 2 {
		t.Fatalf("decodes = %d, runs = %d after the file changed", r.state.decodes, len(o.Runs))
	}
}

func TestABrokenStateFileKeepsItsNoteWithoutDecodingAgain(t *testing.T) {
	f := newFixture(t)
	dir := f.dir()
	path := f.write(f.folder("a", dir), []byte("{not json"))
	r := f.reader(dir)
	for range 3 {
		if o := read(t, r); len(o.Notes) != 1 || !strings.Contains(o.Notes[0], path) {
			t.Fatalf("notes = %q, want one naming %s", o.Notes, path)
		}
	}
	if r.state.decodes != 1 {
		t.Fatalf("a broken file was decoded %d times in 3 reads", r.state.decodes)
	}
	f.project("a", dir, []record.Run{{ID: "r1", Status: "stopped", Started: epoch}})
	if err := os.Chtimes(path, epoch, epoch.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if o := read(t, r); len(o.Notes) != 0 || len(o.Runs) != 1 {
		t.Fatalf("after the fix: notes %q, runs %d", o.Notes, len(o.Runs))
	}
}

func TestAwakeIsReadAtMostEveryFiveSeconds(t *testing.T) {
	f := newFixture(t)
	r := f.reader("")
	read(t, r)
	f.now = f.now.Add(4 * time.Second)
	read(t, r)
	if f.calls != 1 {
		t.Fatalf("awake read %d times within 4s", f.calls)
	}
	f.now = f.now.Add(2 * time.Second)
	read(t, r)
	if f.calls != 2 {
		t.Fatalf("awake read %d times after 6s", f.calls)
	}
}

func TestRunWordsMatchTheRecord(t *testing.T) {
	pairs := map[string]record.StepState{stepDone: record.StepDone, stepSkipped: record.StepSkipped, stepRunning: record.StepRunning, stepFailed: record.StepFailed}
	for word, step := range pairs {
		if word != string(step) {
			t.Errorf("%q differs from record's %q", word, step)
		}
	}
	if string(RunExported) != record.StatusExported {
		t.Errorf("exported = %q, record says %q", RunExported, record.StatusExported)
	}
}

func TestRunAssignmentsFollowWavesWithoutPromptsOrRetiredPlans(t *testing.T) {
	f := newFixture(t)
	project := f.dir()
	f.project("demo", project, []record.Run{
		{ID: "old", Status: "interrupted", Plan: json.RawMessage(`{"workflow":"research"}`)},
		{ID: "live", Status: "running", Started: epoch, Plan: json.RawMessage(`{
		"root":{"id":"root","does":"never-share-this-prompt"},
		"nodes":[{"id":"reviewer","owner":"root","wave":2,"model":{"id":"example","effort":"high"}},{"id":"builder","wave":1}]
		}`), Progress: map[string]record.Step{"builder": {State: record.StepDone}, "reviewer": {State: record.StepRunning}}},
	})
	o := read(t, f.reader(project))
	if len(o.Runs) != 1 || o.Runs[0].ID != "live" {
		t.Fatalf("runs = %+v", o.Runs)
	}
	a := o.Runs[0].Assignments
	if len(a) != 3 || a[0].ID != "root" || a[1].State != stepDone || a[2].ID != "reviewer" || a[2].Model.Effort != "high" || a[2].State != stepRunning {
		t.Fatalf("assignment order = %+v", a)
	}
	data, err := json.Marshal(o)
	if err != nil || strings.Contains(string(data), "never-share-this-prompt") || strings.Contains(string(data), "reviewer") {
		t.Fatal("assignment details leaked into summary", err)
	}
}
