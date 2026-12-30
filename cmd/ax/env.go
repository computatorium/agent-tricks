package main

import (
	"io"
	"os"

	"agenttricks/internal/core"
	"agenttricks/internal/host"
	"agenttricks/internal/settings"
	"agenttricks/internal/ui"
)

// env is what a table command receives. Settings load on first use so that
// fast paths such as ax hook pay only for what they read.
type env struct {
	out, log       io.Writer
	ui             *ui.Printer // standard output
	errUI          *ui.Printer // standard error; progress and notes that are not results
	table          []*command
	cmd            *command // the command being run
	prefix         []string // shared flags that preceded the command
	dir            string   // project directory
	host           string   // --host, else the harness ax is running inside, else ""
	profile        string
	cwd            string
	cfg            *settings.Config
	workflow       string
	userOnly       bool
	job            *core.Request
	recommendation *core.Recommendation
}

func newEnv(prefix []string, out, log io.Writer) (*env, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	e := &env{out: out, log: log, cwd: cwd, dir: cwd, host: host.Current(), table: allCommands(), prefix: prefix}
	e.setOutput(ui.Settings{})
	shared, _, err := sharedOptions(prefix)
	if err != nil {
		return nil, err
	}
	return e, e.applyShared(shared)
}

func (e *env) setOutput(s ui.Settings) {
	s.HarnessCaller = host.Current() != ""
	e.ui = ui.New(e.out, ui.DetectWith(e.out, os.Getenv, s))
	e.errUI = ui.New(e.log, ui.DetectWith(e.log, os.Getenv, s))
}

// applyOutput applies the output.* settings. A settings file that cannot be
// read leaves detection on auto; the command reports that error itself.
func (e *env) applyOutput() {
	cfg, err := e.config()
	if err != nil {
		return
	}
	var s ui.Settings
	// A value that fails to parse is ignored: the registry rejects it on write.
	s.Mode, _ = ui.ParseMode(cfg.Option("output.mode"))
	s.Color, _ = ui.ParseToggle("output.color", cfg.Option("output.color"))
	s.Unicode, _ = ui.ParseToggle("output.unicode", cfg.Option("output.unicode"))
	s.Motion, _ = ui.ParseToggle("output.motion", cfg.Option("output.motion"))
	e.setOutput(s)
}

// applyShared takes --project, --host and --profile from o.
func (e *env) applyShared(o options) error {
	if o.has("project") && o.get("project", "") != "" {
		dir, err := projectDirectory(o, e.cwd)
		if err != nil {
			return err
		}
		e.dir, e.cfg = dir, nil
	}
	if o.has("host") {
		e.host, e.cfg = o.get("host", ""), nil
	}
	if o.has("profile") {
		e.profile, e.cfg = o.get("profile", ""), nil
	}
	return nil
}

// config returns the settings for the selected project, profile and harness.
func (e *env) config() (settings.Config, error) {
	if e.cfg == nil {
		var cfg settings.Config
		var err error
		if e.userOnly {
			cfg, err = settings.LoadUser(e.profile, e.workflow, e.host)
		} else {
			cfg, err = settings.LoadFor(e.dir, e.profile, e.workflow, e.host)
		}
		if err != nil {
			return settings.Config{}, err
		}
		e.cfg = &cfg
	}
	return *e.cfg, nil
}
