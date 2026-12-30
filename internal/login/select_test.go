package login

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestSelectionPrecedence(t *testing.T) {
	const variable = "CLAUDE_CONFIG_DIR"
	tests := []struct {
		name    string
		env     map[string]string
		project string // relative to home
		source  Source
		id      string
		set     map[string]string // relative values are under home
		unset   []string
	}{
		{"a variable the user set passes through", map[string]string{variable: "/custom", ShellVariable("claude"): "home"}, "project", SourcePassthrough, "", nil, nil},
		{"the shell beats the project", map[string]string{ShellVariable("claude"): "Home"}, "project", SourceShell, "home", map[string]string{variable: ".claude-home"}, nil},
		{"the project beats the global choice", nil, "project/sub/dir", SourceProject, "work", map[string]string{variable: ".claude-work"}, nil},
		{"the global choice", nil, "elsewhere", SourceGlobal, "home", map[string]string{variable: ".claude-home"}, nil},
		{"an empty variable counts as unset", map[string]string{variable: ""}, "elsewhere", SourceGlobal, "home", map[string]string{variable: ".claude-home"}, nil},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			b := newBed(t, "linux")
			b.add("claude", "work")
			b.add("claude", "home")
			ctx := context.Background()
			if _, err := b.m.Use(ctx, "claude", "work", ScopeProject); err != nil {
				t.Fatal(err)
			}
			if _, err := b.m.Use(ctx, "claude", "home", ScopeGlobal); err != nil {
				t.Fatal(err)
			}
			for k, v := range test.env {
				b.env[k] = v
			}
			b.m.project = b.path(test.project)
			if err := os.MkdirAll(b.m.project, 0o700); err != nil {
				t.Fatal(err)
			}
			choice, err := b.m.Current("claude")
			if err != nil || choice.Source != test.source || choice.Account.ID != test.id {
				t.Errorf("Current = %+v, %v; want %s %q", choice, err, test.source, test.id)
			}
			set, unset := b.m.Env("claude")
			want := map[string]string(nil)
			for k, v := range test.set {
				if want == nil {
					want = map[string]string{}
				}
				want[k] = b.path(v)
			}
			if !reflect.DeepEqual(set, want) || !reflect.DeepEqual(unset, test.unset) {
				t.Errorf("Env = %v, %v; want %v, %v", set, unset, want, test.unset)
			}
		})
	}
}

func TestDefaultAccountUnsetsTheVariable(t *testing.T) {
	b := newBed(t, "linux")
	b.add("claude", "work")
	set, unset := b.m.Env("claude")
	if set != nil || !reflect.DeepEqual(unset, []string{"CLAUDE_CONFIG_DIR"}) {
		t.Errorf("Env = %v, %v; the default account must remove the variable", set, unset)
	}
	if _, err := b.m.Use(context.Background(), "claude", "default", ScopeGlobal); err != nil {
		t.Fatal(err)
	}
	if set, unset := b.m.Env("claude"); set != nil || len(unset) != 1 {
		t.Errorf("Env after choosing default = %v, %v", set, unset)
	}
	if set, unset := b.m.Env("agy"); set != nil || unset != nil {
		t.Errorf("agy has no variable, Env = %v, %v", set, unset)
	}
	if set, unset := b.m.Env("nothing"); set != nil || unset != nil {
		t.Errorf("an unknown harness changed the environment: %v, %v", set, unset)
	}
}

func TestBrokenChoicesNeverStopALaunch(t *testing.T) {
	b := newBed(t, "linux")
	b.env[ShellVariable("claude")] = "nobody"
	_, err := b.m.Current("claude")
	shaped(t, err, "AX_ACCOUNT_CLAUDE=nobody names no account", "ax account list claude")
	if set, unset := b.m.Env("claude"); set != nil || unset != nil {
		t.Errorf("Env = %v, %v; want no change", set, unset)
	}
	if err := os.MkdirAll(filepath.Dir(b.m.registryFile()), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(b.m.registryFile(), []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if set, unset := b.m.Env("claude"); set != nil || unset != nil {
		t.Errorf("Env with a broken registry = %v, %v; want no change", set, unset)
	}
}

func TestUseScopes(t *testing.T) {
	b := newBed(t, "linux")
	b.add("claude", "work")
	ctx := context.Background()
	used, err := b.m.Use(ctx, "claude", "work", ScopeShell)
	if err != nil || used.Variable != "AX_ACCOUNT_CLAUDE" || used.Value != "work" {
		t.Errorf("shell use = %+v, %v", used, err)
	}
	if r := b.registry(); len(r.Current) != 0 || len(r.Projects) != 0 {
		t.Errorf("a shell choice was saved: %+v", r)
	}
	used, err = b.m.Use(ctx, "claude", "work", ScopeProject)
	if err != nil || used.Project != b.path("project") || b.registry().Projects[b.path("project")]["claude"] != "work" {
		t.Errorf("project use = %+v, %v, %+v", used, err, b.registry().Projects)
	}
	_, err = b.m.Use(ctx, "claude", "wrok", ScopeGlobal)
	shaped(t, err, `unknown Claude Code account "wrok"`, "ax account use claude work")
	_, err = b.m.Use(ctx, "pi", "default", ScopeEverywhere)
	shaped(t, err, "cannot switch the default pi login", "ax account use pi default")
	_, err = b.m.Use(ctx, "agy", "default", ScopeShell)
	shaped(t, err, "one login per computer", "ax account use agy default")
}

// The launcher calls Env on every start of a harness, so it must stay far
// under the 5 ms launch budget.
func BenchmarkEnv(b *testing.B) {
	bed := newBed(b, "linux")
	bed.add("claude", "work")
	if _, err := bed.m.Use(context.Background(), "claude", "work", ScopeGlobal); err != nil {
		b.Fatal(err)
	}
	for b.Loop() {
		if set, _ := bed.m.Env("claude"); set == nil {
			b.Fatal("no account chosen")
		}
	}
}

func TestUseForLaunchRejectsRemovedOrReplacedLogin(t *testing.T) {
	b := newBed(t, "linux")
	listed := b.add("claude", "work").Account
	other := b.add("claude", "other").Account
	ctx := t.Context()
	if err := b.m.UseForLaunch(ctx, listed); err != nil {
		t.Fatal(err)
	}
	if err := b.m.update(func(r *Registry) error {
		r.drop(listed.Harness, listed.ID)
		other.Nickname = listed.ID
		r.put(other)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := b.m.UseForLaunch(ctx, listed); err == nil {
		t.Fatal("used a recycled nickname")
	}
	if err := b.m.update(func(r *Registry) error {
		replaced := listed
		replaced.Dir += "-replacement"
		r.put(replaced)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := b.m.UseForLaunch(ctx, listed); err == nil {
		t.Fatal("used a replaced account")
	}
	r, err := b.m.load()
	if err != nil || r.Current[listed.Harness] != "" {
		t.Fatalf("stale choice was saved: %+v, %v", r, err)
	}
}
