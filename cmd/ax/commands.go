package main

import (
	"agenttricks/internal/failure"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"agenttricks/internal/process"
	"agenttricks/internal/settings"
)

type extensionInput struct {
	Project   string   `json:"project"`
	Host      string   `json:"host"`
	Task      string   `json:"task"`
	Arguments []string `json:"arguments"`
}

func (a app) command(ctx context.Context) error {
	user, e := settings.Path(a.dir, true)
	if e != nil {
		return e
	}
	dir := filepath.Join(filepath.Dir(user), "commands")
	w := a.o.words
	if len(w) == 1 && w[0] == "list" {
		return a.listCommands(dir)
	}
	if len(w) < 2 || !validCommandName(w[1]) {
		return a.showUsage("command")
	}
	path := filepath.Join(dir, w[1]+".json")
	switch w[0] {
	case "add":
		if len(w) != 2 || len(a.o.task) == 0 {
			return a.showUsage("command")
		}
		return storeCommand(dir, path, a.o.task)
	case "remove":
		if len(w) != 2 {
			return a.showUsage("command")
		}
		return removeCommand(path, w[1])
	case "show", "run":
		return a.showOrRunCommand(ctx, path, w)
	}
	return a.showUsage("command")
}

func (a app) listCommands(dir string) error {
	entries, e := os.ReadDir(dir)
	if e != nil && !errors.Is(e, fs.ErrNotExist) {
		return e
	}
	names := []string{}
	for _, entry := range entries {
		if entry.Type().IsRegular() && strings.HasSuffix(entry.Name(), ".json") {
			names = append(names, strings.TrimSuffix(entry.Name(), ".json"))
		}
	}
	if a.o.has("json") {
		return a.writeJSON(names)
	}
	for _, name := range names {
		a.printer().Print(name)
	}
	return nil
}

// storeCommand writes the program and its arguments to path, with the
// program as an absolute path so a later run does not depend on PATH.
func storeCommand(dir, path string, task []string) error {
	argv := append([]string(nil), task...)
	p, e := exec.LookPath(argv[0])
	if e != nil {
		return e
	}
	argv[0], e = filepath.Abs(p)
	if e != nil {
		return e
	}
	if e = os.MkdirAll(dir, 0700); e != nil {
		return e
	}
	file, e := os.CreateTemp(dir, ".command-*")
	if e != nil {
		return e
	}
	defer os.Remove(file.Name())
	e = json.NewEncoder(file).Encode(argv)
	c := file.Close()
	if e != nil {
		return e
	}
	if c != nil {
		return c
	}
	return os.Rename(file.Name(), path)
}

func removeCommand(path, name string) error {
	if e := os.Remove(path); errors.Is(e, fs.ErrNotExist) {
		return failure.New(fmt.Sprintf("cannot remove the command %q", name), "no command is registered under that name").WithHint("ax command list")
	} else if e != nil {
		return fmt.Errorf("remove command %s: %w", name, e)
	}
	return nil
}

func (a app) showOrRunCommand(ctx context.Context, path string, w []string) error {
	data, e := os.ReadFile(path)
	if errors.Is(e, fs.ErrNotExist) {
		return failure.New(fmt.Sprintf("cannot find the command %q", w[1]), "no command is registered under that name").WithHint("ax command list")
	}
	if e != nil {
		return fmt.Errorf("read command %s: %w", w[1], e)
	}
	var argv []string
	if e = json.Unmarshal(data, &argv); e != nil {
		return e
	}
	if len(argv) == 0 || !filepath.IsAbs(argv[0]) {
		return failure.New("cannot register the command", "the program must be given as an absolute path").Misuse().WithHint("ax command add NAME -- /absolute/path/to/program [ARG ...]")
	}
	if w[0] == "show" {
		return a.writeJSON(argv)
	}
	payload, e := json.Marshal(extensionInput{a.dir, a.cfg.Harness, a.o.text(), w[2:]})
	if e != nil {
		return e
	}
	c := process.Command(ctx, argv[0], argv[1:]...)
	c.Dir = a.dir
	c.Stdin = bytes.NewReader(payload)
	c.Stderr = a.log
	c.Stdout = a.out
	if e = process.Start(c); e != nil {
		return e
	}
	return process.Wait(ctx, c)
}

func validCommandName(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}
