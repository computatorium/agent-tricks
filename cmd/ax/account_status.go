package main

import (
	"fmt"
	"os"
	"runtime"
	"strings"

	"agenttricks/internal/login"
	"agenttricks/internal/ui"
)

// accountProblem is something wrong that ax account status found.
type accountProblem struct {
	Harness string `json:"harness,omitempty"`
	Why     string `json:"why"`
	Hint    string `json:"hint,omitempty"`
}

// accountReport is everything ax account status knows.
type accountReport struct {
	Harnesses []login.HarnessStatus `json:"harnesses"`
	Launchers login.ShimStatus      `json:"launchers"`
	Problems  []accountProblem      `json:"problems,omitempty"`
}

// needsLaunchers reports whether any reported harness has an account besides
// its own, which is when launchers matter.
func (r accountReport) needsLaunchers() bool {
	for _, status := range r.Harnesses {
		if a, err := login.Lookup(status.Harness); err == nil && a.Env != "" && len(status.Accounts) > 1 {
			return true
		}
	}
	return false
}

func (c accountCall) status(words []string) error {
	harness, err := c.optionalHarness(accountStatus, words)
	if err != nil {
		return err
	}
	statuses, err := c.m.Status(harness)
	if err != nil {
		return err
	}
	launchers, err := c.m.CheckShims(accountExecutable(), os.Getenv("PATH"))
	if err != nil {
		return err
	}
	report := accountReport{Harnesses: statuses, Launchers: launchers}
	for _, status := range statuses {
		report.Problems = append(report.Problems, harnessProblems(status)...)
	}
	report.Problems = append(report.Problems, launcherProblems(launchers, statuses)...)
	if c.o.has("json") {
		c.out.JSON(report)
		return c.out.Err()
	}
	for _, status := range statuses {
		c.printHarness(status)
	}
	c.printProblems(report)
	return c.out.Err()
}

func (c accountCall) printHarness(status login.HarnessStatus) {
	p := c.out
	p.Heading(status.DisplayName)
	if status.Current != nil {
		p.Line("current  %s (%s)", status.Current.Account.Nickname, sourceText(status))
	}
	printAccounts(p, status.Accounts)
	for _, note := range status.Cannot {
		p.Note("cannot: " + note)
	}
}

// sourceText says why the harness's current account is the one a launch uses.
func sourceText(status login.HarnessStatus) string {
	choice := status.Current
	variable := ""
	if a, err := login.Lookup(status.Harness); err == nil {
		variable = a.Env
	}
	switch choice.Source {
	case login.SourcePassthrough:
		return variable + " is set in this shell, so ax leaves it alone"
	case login.SourceShell:
		return login.ShellVariable(status.Harness) + " is set in this shell"
	case login.SourceProject:
		return "chosen for this project with ax account use --project"
	case login.SourceGlobal:
		return "chosen with ax account use"
	}
	return "nothing chosen, so the harness's own login"
}

// harnessProblems are the broken links, the unreadable choice and the
// unfinished switch of one harness, each with the command that helps.
func harnessProblems(status login.HarnessStatus) []accountProblem {
	var problems []accountProblem
	for _, problem := range status.Problems {
		problems = append(problems, accountProblem{Harness: status.Harness, Why: problem.Path + ": " + problem.Why, Hint: problem.Hint})
	}
	if status.CurrentErr != "" {
		problems = append(problems, accountProblem{Harness: status.Harness, Why: status.CurrentErr, Hint: "ax account list " + status.Harness})
	}
	if status.Pending {
		problems = append(problems, accountProblem{Harness: status.Harness, Why: "a switch of the default login was interrupted",
			Hint: "quit " + status.Harness + ", then ax account status " + status.Harness})
	}
	return problems
}

// launcherProblems are the launchers that are missing, stale, off PATH or
// behind the real program, limited to the harnesses being reported.
func launcherProblems(launchers login.ShimStatus, statuses []login.HarnessStatus) []accountProblem {
	fix := "ax account init " + shellForHint()
	programs := map[string]bool{}
	for _, status := range statuses {
		if a, err := login.Lookup(status.Harness); err == nil && a.Env != "" && len(status.Accounts) > 1 {
			programs[a.Binary()] = true // a harness with only its own account needs no launcher
		}
	}
	var problems []accountProblem
	for name, state := range launchers.Shims {
		if programs[programOf(name)] && state != login.ShimCurrent {
			problems = append(problems, accountProblem{Why: fmt.Sprintf("the launcher %s is %s", name, state), Hint: fix})
		}
	}
	if len(programs) > 0 && !launchers.OnPath {
		problems = append(problems, accountProblem{Why: "the launcher directory is not on PATH, so " + joinPrograms(programs) + " will not pick an account", Hint: fix})
	}
	for _, program := range launchers.Shadowed {
		if programs[program] {
			problems = append(problems, accountProblem{Why: program + " is found on PATH before the launcher directory, so it will not pick an account",
				Hint: fix + ", then move its line after your other PATH changes in " + startupFileForHint()})
		}
	}
	return problems
}

// programOf is the harness program a launcher name starts: claude for
// claude-work.exe.
func programOf(launcher string) string {
	launcher = strings.TrimSuffix(launcher, ".exe")
	program, _, _ := strings.Cut(launcher, "-")
	return program
}

func joinPrograms(programs map[string]bool) string {
	var names []string
	for _, a := range login.Adapters() {
		if programs[a.Binary()] {
			names = append(names, a.Binary())
		}
	}
	return strings.Join(names, ", ")
}

// shellForHint names the user's shell for a command in a hint, or lists
// the choices when it cannot tell.
func shellForHint() string {
	if shell, ok := login.DetectShell(os.LookupEnv, runtime.GOOS); ok {
		return string(shell)
	}
	return "bash|zsh|fish|pwsh"
}

func startupFileForHint() string {
	if shell, ok := login.DetectShell(os.LookupEnv, runtime.GOOS); ok {
		return shell.StartupFile()
	}
	return "your shell's startup file"
}

func (c accountCall) printProblems(report accountReport) {
	p := c.out
	if len(report.Problems) == 0 {
		if len(report.Launchers.Shims) > 0 && report.needsLaunchers() {
			p.Status(ui.StateOK, "launchers are current and first on PATH")
		}
		return
	}
	for _, problem := range report.Problems {
		p.Status(ui.StateWarn, problem.Why)
		if problem.Hint != "" {
			p.Note("hint: " + problem.Hint)
		}
	}
}
