package activity

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"agenttricks/internal/filelock"
	"agenttricks/internal/record"
)

func TestNextCommand(t *testing.T) {
	here, there, gone := place{here: true}, place{}, place{gone: true}
	cases := []struct {
		name string
		run  Run
		at   place
		goos string
		want string
	}{
		{"interrupted here", Run{ID: "a", Project: "/p", State: RunInterrupted}, here, "linux", "ax resume a"},
		{"stopped here", Run{ID: "s", Project: "/p", State: RunStopped}, here, "linux", "ax resume s"},
		{"stopped elsewhere", Run{ID: "a", Project: "/p", State: RunStopped}, there, "linux", "ax resume a --project /p"},
		{"running and live", Run{ID: "a", Project: "/p", State: RunRunning, Active: true}, here, "linux", ""},
		{"running but its ax died", Run{ID: "a", Project: "/p", State: RunRunning}, here, "linux", "ax resume a"},
		{"exported with steps left", Run{ID: "a", Project: "/p", State: RunExported, Steps: Steps{Total: 3, Done: 1}}, there, "linux", "ax progress a --project /p"},
		{"exported and done", Run{ID: "a", Project: "/p", State: RunExported, Steps: Steps{Total: 3, Done: 3}}, here, "linux", ""},
		{"completed", Run{ID: "a", Project: "/p", State: RunCompleted}, here, "linux", ""},
		{"project unknown and here", Run{ID: "a", State: RunStopped}, here, "linux", "ax resume a"},
		{"project unknown and elsewhere", Run{ID: "a", State: RunStopped}, there, "linux", ""},
		{"project deleted", Run{ID: "a", Project: "/p", State: RunStopped}, gone, "linux", ""},
		{"a path with a space is single-quoted", Run{ID: "a", Project: "/my p", State: RunStopped}, there, "darwin", "ax resume a --project '/my p'"},
		{"a quote inside is escaped", Run{ID: "a", Project: "/it's", State: RunStopped}, there, "linux", `ax resume a --project '/it'\''s'`},
		{"a dollar sign is quoted", Run{ID: "a", Project: "/$HOME/x", State: RunStopped}, there, "linux", "ax resume a --project '/$HOME/x'"},
		{"windows uses double quotes", Run{ID: "a", Project: `C:\my p`, State: RunStopped}, there, "windows", `ax resume a --project "C:\my p"`},
		{"a plain path stays bare", Run{ID: "a", Project: "/src/ax-2_x.y", State: RunStopped}, there, "windows", "ax resume a --project /src/ax-2_x.y"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := nextCommand(tc.run, tc.at, tc.goos); got != tc.want {
				t.Errorf("next = %q, want %q", got, tc.want)
			}
		})
	}
}

// A run that is resumed long after
// it started looks old by its record, yet its process holds the lock.
func TestRunLivenessComesFromItsLock(t *testing.T) {
	f := newFixture(t)
	dir := f.dir()
	f.project("a", dir, []record.Run{{ID: "r1", Status: "running", Started: hoursAgo(30)}})
	lockPath := RunLock(f.folder("a", dir), "r1")
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o700); err != nil {
		t.Fatal(err)
	}
	lock, err := filelock.TryAcquire(lockPath)
	if errors.Is(err, errors.ErrUnsupported) {
		t.Skip("advisory locking unavailable on this platform")
	}
	if err != nil {
		t.Fatal(err)
	}
	r := f.reader(dir)
	if run := read(t, r).Runs[0]; !run.Active || run.Next != "" {
		t.Errorf("a run whose lock is held: %+v, want active with no Next", run)
	}
	lock.Close()
	if run := read(t, r).Runs[0]; run.Active || run.Next != "ax resume r1" {
		t.Errorf("a run whose lock is free: %+v, want ax resume", run)
	}
}

func TestRunsArePlacedByProject(t *testing.T) {
	f := newFixture(t)
	here, deleted := f.dir(), filepath.Join(t.TempDir(), "deleted")
	f.project("h", here, []record.Run{{ID: "mine", Status: "stopped", Started: epoch}})
	f.project("d", deleted, []record.Run{{ID: "lost", Status: "stopped", Started: epoch}})
	f.project("c", "", []record.Run{{ID: "nameless", Status: "stopped", Started: epoch}})
	f.write(f.folder("v", here+"-elsewhere"), []byte(`{"Runs":[{"ID":"other","Status":"stopped","Started":"2026-06-10T12:00:00Z"}]}`))
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(here, link); err != nil {
		t.Fatal(err)
	}
	next := map[string]string{}
	for _, run := range read(t, f.reader(link)).Runs {
		next[run.ID] = run.Next
	}
	want := map[string]string{"mine": "ax resume mine", "lost": "", "nameless": "", "other": ""}
	for id, command := range want {
		if got, ok := next[id]; !ok || got != command {
			t.Errorf("%s: next = %q (listed %v), want %q", id, got, ok, command)
		}
	}
}

func TestOldUnfinishedRunsStayListedButUncounted(t *testing.T) {
	f := newFixture(t)
	dir := f.dir()
	f.project("a", dir, []record.Run{
		{ID: "ancient", Status: "stopped", Started: epoch.Add(-10 * 24 * time.Hour)},
		{ID: "recent", Status: "stopped", Started: hoursAgo(3)},
		{ID: "led", Status: "exported", Started: hoursAgo(1), Plan: planJSON("lead", "w1"),
			Progress: map[string]record.Step{"lead": {State: record.StepRunning, Updated: hoursAgo(1)}}},
		{ID: "abandoned", Status: "exported", Started: hoursAgo(5), Plan: planJSON("lead", "w1"),
			Progress: map[string]record.Step{"lead": {State: record.StepRunning, Updated: hoursAgo(4)}}},
	})
	o := read(t, f.reader(dir))
	runs := map[string]Run{}
	for _, run := range o.Runs {
		runs[run.ID] = run
	}
	if len(runs) != 4 || !runs["ancient"].Old || runs["recent"].Old || runs["ancient"].Next == "" {
		t.Errorf("an old run stays listed with its command: %+v", o.Runs)
	}
	if !runs["led"].Active || runs["abandoned"].Active {
		t.Errorf("an exported plan is active only while its lead reports: led %+v, abandoned %+v", runs["led"], runs["abandoned"])
	}
	if got := len(o.Unfinished()); got != 3 {
		t.Errorf("unfinished = %d, want 3 without the old run", got)
	}
}
