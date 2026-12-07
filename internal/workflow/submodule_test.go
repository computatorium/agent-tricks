package workflow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"agenttricks/internal/core"
	"agenttricks/internal/host"
	"agenttricks/internal/record"
)

func TestGitIsolatesLocalSubmoduleAtPinnedRevision(t *testing.T) {
	if library := os.Getenv("AX_TEST_SUBMODULE_CHECK"); library != "" {
		for path, want := range map[string]string{
			"deps/lib/library.txt":            library,
			"deps/lib/deps/nested/nested.txt": "pinned nested\n",
		} {
			if got, err := os.ReadFile(filepath.FromSlash(path)); err != nil || string(got) != want {
				t.Fatalf("%s = %s, %v", path, strconv.Quote(string(got)), err)
			}
		}
		return
	}

	store, opts := workflowFixture(t)
	library, nested := t.TempDir(), t.TempDir()
	for path, files := range map[string]map[string]string{
		nested:  {"nested.txt": "pinned nested\n"},
		library: {"library.txt": "pinned library\n"},
	} {
		workflowGit(t, path, "init", "-q")
		for name, value := range files {
			if err := os.WriteFile(filepath.Join(path, name), []byte(value), 0600); err != nil {
				t.Fatal(err)
			}
		}
		workflowGit(t, path, "add", ".")
		workflowGit(t, path, "commit", "-qm", "pinned content")
	}
	workflowGit(t, library, "submodule", "add", "--quiet", "--", nested, "deps/nested")
	workflowGit(t, library, "commit", "-qam", "pin nested dependency")
	workflowGit(t, opts.Dir, "submodule", "add", "--quiet", "--", library, "deps/lib")
	workflowGit(t, opts.Dir, "submodule", "update", "--init", "--recursive")
	workflowGit(t, opts.Dir, "config", "-f", ".gitmodules", "submodule.deps/lib.url", "https://unavailable.invalid/library.git")
	workflowGit(t, opts.Dir, "add", ".gitmodules")
	workflowGit(t, opts.Dir, "commit", "-qam", "pin library with inaccessible upstream")

	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	check, err := json.Marshal([]string{binary, "-test.run=^TestGitIsolatesLocalSubmoduleAtPinnedRevision$"})
	if err != nil {
		t.Fatal(err)
	}
	run := func(t *testing.T, workflow string, readOnly bool, library string) {
		t.Helper()
		t.Setenv("AX_TEST_SUBMODULE_CHECK", library)
		options := opts
		options.ReadOnly = readOnly
		plan := workflowPlan(t, core.Request{Shape: "_", Workflow: workflow, Task: "verify pinned submodule files", Checks: []string{string(check)}})
		r := record.Run{ID: "submodule-" + t.Name(), Host: opts.Host}
		r.ID = filepath.Base(r.ID)
		calls := 0
		call := func(_ context.Context, req host.Request, out, _ io.Writer) error {
			calls++
			for file, expected := range map[string]string{
				"library.txt":            library,
				"deps/nested/nested.txt": "pinned nested\n",
			} {
				content, err := os.ReadFile(filepath.Join(req.Dir, "deps", "lib", filepath.FromSlash(file)))
				if err != nil || string(content) != expected {
					return fmt.Errorf("assignment saw %s content %q: %v", file, content, err)
				}
			}
			if req.ReadOnly {
				_, err := io.WriteString(out, `{"findings":[]}`)
				return err
			}
			return os.WriteFile(filepath.Join(req.Dir, "builder-output"), []byte("ok\n"), 0600)
		}
		if err := execute(t.Context(), plan, store, &r, options, call); err != nil {
			t.Fatal(err)
		}
		if calls != 1 || len(r.Checks) != 1 || r.Checks[0] != string(check) {
			t.Fatalf("assignment calls = %d, checks = %q", calls, r.Checks)
		}
		if !readOnly && r.Patch == "" {
			t.Fatal("write workflow did not produce a patch")
		}
	}
	t.Run("build", func(t *testing.T) { run(t, "build", false, "pinned library\n") })
	t.Run("review", func(t *testing.T) { run(t, "review", true, "pinned library\n") })
	t.Run("worker changes inside a submodule are retained", func(t *testing.T) {
		plan := workflowPlan(t, core.Request{Shape: "_", Workflow: "build", Task: "edit library"})
		run := record.Run{ID: "retained-submodule", Host: opts.Host}
		var edited string
		err := execute(t.Context(), plan, store, &run, opts, func(_ context.Context, req host.Request, _, _ io.Writer) error {
			edited = filepath.Join(req.Dir, "deps", "lib", "library.txt")
			return os.WriteFile(edited, []byte("retain me"), 0600)
		})
		if !errors.Is(err, errSubmoduleEdits) || run.Patch != "" {
			t.Fatal(run.Patch, err)
		}
		got, err := os.ReadFile(edited)
		if err != nil || string(got) != "retain me" {
			t.Fatalf("%q, %v", got, err)
		}
	})
	for _, staged := range []bool{false, true} {
		t.Run(fmt.Sprintf("local submodule commit staged=%t", staged), func(t *testing.T) {
			plan := workflowPlan(t, core.Request{Shape: "_", Workflow: "build", Task: "update library"})
			r := record.Run{ID: fmt.Sprintf("keep-local-commit-%t", staged), Host: opts.Host}
			var module string
			err := execute(t.Context(), plan, store, &r, opts, func(_ context.Context, req host.Request, _, _ io.Writer) error {
				module = filepath.Join(req.Dir, "deps", "lib")
				if err := os.WriteFile(filepath.Join(module, "library.txt"), []byte("local commit"), 0600); err != nil {
					return err
				}
				workflowGit(t, module, "commit", "-qam", "library change")
				if staged {
					workflowGit(t, req.Dir, "add", "deps/lib")
				}
				return nil
			})
			if !errors.Is(err, errSubmoduleEdits) || r.Patch != "" {
				t.Fatal(r.Patch, err)
			}
			got, err := git(t.Context(), module, nil, "show", "HEAD:library.txt")
			if err != nil || string(got) != "local commit" {
				t.Fatal(string(got), err)
			}
		})
	}
	t.Run("staged pin differs from worktree", func(t *testing.T) {
		module := filepath.Join(opts.Dir, "deps", "lib")
		original, err := revision(t.Context(), module)
		if err != nil {
			t.Fatal(err)
		}
		const staged = "staged library\n"
		if err := os.WriteFile(filepath.Join(module, "library.txt"), []byte(staged), 0600); err != nil {
			t.Fatal(err)
		}
		workflowGit(t, module, "commit", "-qam", "library update")
		pin, err := revision(t.Context(), module)
		if err != nil {
			t.Fatal(err)
		}
		workflowGit(t, opts.Dir, "add", "deps/lib")
		workflowGit(t, module, "checkout", "--quiet", "--detach", original)
		run(t, "review", true, staged)
		if got, err := revision(t.Context(), module); err != nil || got != original {
			t.Fatalf("source submodule moved away from %s to %s: %v", original, got, err)
		}
		if link, err := stagedGitlinks(t.Context(), opts.Dir); err != nil || link["deps/lib"] != pin {
			t.Fatalf("source staged links = %v, wanted %s: %v", link, pin, err)
		}
	})
}
