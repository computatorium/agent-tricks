package main

import (
	"errors"
	"os"
	"runtime"

	"agenttricks/internal/failure"
	"agenttricks/internal/login"
	"agenttricks/internal/ui"
)

// useScope reads which of --shell, --project and --everywhere was given.
// Without one the choice is global.
func (c accountCall) useScope() (login.Scope, error) {
	var given []login.Scope
	for _, scope := range login.Scopes() {
		if scope != login.ScopeGlobal && c.o.has(string(scope)) {
			given = append(given, scope)
		}
	}
	switch len(given) {
	case 0:
		return login.ScopeGlobal, nil
	case 1:
		return given[0], nil
	}
	return "", failure.Newf("cannot combine --"+string(given[0])+" and --"+string(given[1]), "each picks the account for a different place").Misuse().
		WithHint("ax account use NAME --%s", given[0])
}

func (c accountCall) use(words []string) error {
	a, args, err := c.target(accountUse, words, 1)
	if err != nil {
		return err
	}
	scope, err := c.useScope()
	if err != nil {
		return err
	}
	used, err := c.m.Use(c.ctx, a.Name, args[0], scope)
	if err != nil {
		return err
	}
	shell, _ := login.DetectShell(os.LookupEnv, runtime.GOOS) // an unknown shell gets POSIX statements
	if scope == login.ScopeShell {
		// Only the statement goes to standard output, so that eval can run it.
		c.out.Print(shell.Assignment(used.Variable, used.Value))
		c.e.errUI.Note(a.DisplayName() + " in this shell now uses " + used.Account.Nickname + " (ax account use " + a.Name + " default --shell undoes it)")
		return c.out.Err()
	}
	if c.json() {
		c.out.JSON(used)
		return c.out.Err()
	}
	c.printUsed(a, used, shell)
	return c.out.Err()
}

// printUsed says what changed and how it takes effect.
func (c accountCall) printUsed(a login.Adapter, used login.Used, shell login.Shell) {
	p, name := c.out, used.Account.Nickname
	switch {
	case used.Scope == login.ScopeEverywhere || !a.Supports(login.PlacementDir):
		p.Status(ui.StateOK, a.DisplayName()+"'s default login is now "+name+"'s, so IDE extensions and apps follow it")
		if used.Scope == login.ScopeEverywhere {
			p.Note("Terminals that start " + a.Binary() + " through ax follow it too.")
		}
	case used.Scope == login.ScopeProject:
		p.Status(ui.StateOK, a.DisplayName()+" uses "+name+" in "+used.Project+" from the next launch")
	default:
		p.Status(ui.StateOK, a.DisplayName()+" uses "+name+" from the next launch")
		if a.Supports(login.PlacementDir) {
			p.Note("This shell only, now: " + shell.Eval("ax account use "+a.Name+" "+name+" --shell"))
		}
	}
	if a.Env != "" && !used.Account.Default() {
		c.pathAdvice(a, used.Account.ID, accountExecutable())
	}
}

// run starts the harness as one account, once, whatever is chosen otherwise.
func (c accountCall) run(words []string) error {
	a, args, err := c.target(accountRun, words, 1)
	if err != nil {
		return err
	}
	account, err := c.m.Find(a.Name, args[0])
	if err != nil {
		return err
	}
	if !a.Supports(login.PlacementDir) {
		return failure.Newf("cannot run "+a.DisplayName()+" as "+account.Nickname, "%s has one login per computer, so no run can pick another", a.DisplayName()).
			WithHint("ax account use %s %s", a.Name, account.Nickname)
	}
	options := accountOptions()
	if options.Project == "" {
		options.Project = c.e.dir
	}
	launch, err := login.PrepareLaunch(options, login.LaunchRequest{
		Invocation: login.Invocation{Harness: a.Name, Account: account.ID},
		Args:       c.o.task, Environ: os.Environ(), Executable: accountExecutable(),
	})
	if err != nil {
		return err
	}
	return accountExec(launch.Binary, launch.Argv, launch.Env)
}

// initShell prints the one line that puts the launchers first on PATH, and
// makes sure the launchers exist. ax never edits the shell's startup files.
func (c accountCall) initShell(words []string) error {
	if len(words) != 1 {
		return c.wrongArguments(accountInit)
	}
	shell, err := login.ParseShell(words[0])
	if err != nil {
		return shellFailure(err)
	}
	exe := accountExecutable()
	if exe == "" {
		return failure.New("cannot make the launchers", "ax cannot tell where its own program is").WithHint("ax account init %s", shell)
	}
	synced, err := c.m.SyncShims(exe)
	if err != nil {
		return err
	}
	for _, warning := range synced.Warnings {
		c.e.errUI.Status(ui.StateWarn, warning)
	}
	line := login.InitSnippet(shell, c.m.ShimDir())
	if c.json() {
		c.out.JSON(struct {
			Shell       login.Shell    `json:"shell"`
			Line        string         `json:"line"`
			StartupFile string         `json:"startup_file"`
			Launchers   login.ShimSync `json:"launchers"`
		}{shell, line, shell.StartupFile(), synced})
		return c.out.Err()
	}
	c.out.Print(line)
	c.e.errUI.Note("Add that line to " + shell.StartupFile() + " and open a new terminal; ax never edits your shell files.")
	return c.out.Err()
}

// shellFailure gives the unknown-shell error a hint that is a command.
func shellFailure(err error) error {
	var bad *failure.Error
	if errors.As(err, &bad) {
		near := bad.Hint
		if near == "" {
			near = string(login.ShellBash)
		}
		bad.Hint = "ax account init " + near
	}
	return err
}
