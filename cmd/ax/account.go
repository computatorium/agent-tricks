package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"agenttricks/internal/failure"
	"agenttricks/internal/login"
	"agenttricks/internal/process"
	"agenttricks/internal/ui"
)

// accountAction is the first word after ax account.
type accountAction string

const (
	accountList   accountAction = "list"
	accountAdd    accountAction = "add"
	accountLogin  accountAction = "login"
	accountLogout accountAction = "logout"
	accountUse    accountAction = "use"
	accountRename accountAction = "rename"
	accountRemove accountAction = "remove"
	accountStatus accountAction = "status"
	accountRun    accountAction = "run"
	accountInit   accountAction = "init"
)

func accountActions() []accountAction {
	return []accountAction{accountList, accountAdd, accountLogin, accountLogout, accountUse, accountRename, accountRemove, accountStatus, accountRun, accountInit}
}

// accountSyntaxes is the one list of what each subcommand takes. The usage
// text in help and the hint of a wrongly called subcommand both read it.
var accountSyntaxes = []struct {
	actions []accountAction
	syntax  string
}{
	{[]accountAction{accountList}, "[list] [HARNESS] [--json]"},
	{[]accountAction{accountAdd}, "add [HARNESS] NAME [--adopt DIR] [--no-login]"},
	{[]accountAction{accountLogin, accountLogout}, "login|logout [HARNESS] NAME"},
	{[]accountAction{accountUse}, "use [HARNESS] NAME [--shell|--project|--everywhere]"},
	{[]accountAction{accountRename}, "rename [HARNESS] NAME NEW"},
	{[]accountAction{accountRemove}, "remove [HARNESS] NAME [--apply] [--keep-dir]"},
	{[]accountAction{accountStatus}, "status [HARNESS] [--json]"},
	{[]accountAction{accountRun}, "run [HARNESS] NAME -- ARGS"},
	{[]accountAction{accountInit}, "init bash|zsh|fish|pwsh"},
}

func accountUsage() string {
	lines := make([]string, len(accountSyntaxes))
	for i, row := range accountSyntaxes {
		lines[i] = row.syntax
		if i > 0 {
			lines[i] = "  ax account " + row.syntax
		}
	}
	return strings.Join(lines, "\n")
}

func accountSyntaxOf(action accountAction) string {
	for _, row := range accountSyntaxes {
		if slices.Contains(row.actions, action) {
			return row.syntax
		}
	}
	return ""
}

func accountSubs() []string {
	subs := make([]string, 0, len(accountActions()))
	for _, action := range accountActions() {
		subs = append(subs, string(action))
	}
	return subs
}

var accountCommand = command{
	name:     "account",
	category: categoryHarness,
	summary:  "Add, sign in, switch and remove several logins per harness.",
	usage:    accountUsage(),
	flags: []flagSpec{
		{"adopt", "DIR", "Register an existing directory as the account instead of making one"},
		{"no-login", "", "Add the account without signing in"},
		{"shell", "", "Print the statement that picks the account for this shell, for eval"},
		{"everywhere", "", "Also move the login into the default place, so IDE extensions and apps follow"},
		{"apply", "", "Remove for real; without it remove only previews"},
		{"keep-dir", "", "Keep the account directory with its login and history"},
		{"json", "", "Write JSON"},
	},
	subs:           accountSubs(),
	defaultWord:    string(accountList),
	leadingDefault: true,
	bare:           []string{"project"},
	run:            runAccount,
}

// The pieces that reach outside the process, which tests replace so that no
// account test touches a real home, keychain, harness or terminal.
var (
	accountOptions    = func() login.Options { return login.Options{} }
	accountSignIn     = process.RunForegroundEnv
	accountExec       = process.Exec
	accountInstalling = installAccountSkill
	accountExecutable = ownProgram
)

// ownProgram is the running ax program with links resolved, which is what
// the launchers link to. "" when the system cannot say.
func ownProgram() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		return resolved
	}
	return exe
}

// accountCall is one ax account invocation: its streams, arguments and the
// Manager that answers for the registry.
type accountCall struct {
	ctx context.Context
	e   *env
	o   options
	m   *login.Manager
	out *ui.Printer
}

func runAccount(ctx context.Context, e *env, o options) error {
	words := e.cmd.effectiveWords(o.words)
	action := accountAction(words[0])
	if action == accountList && len(o.words) > 0 && o.words[0] != string(accountList) {
		if err := checkAccountWord(o.words[0]); err != nil {
			return err
		}
	}
	options := accountOptions()
	if options.Project == "" {
		options.Project = e.dir
	}
	m, err := login.New(options)
	if err != nil {
		return failure.During("starting ax account", err)
	}
	if err := m.Recover(ctx); err != nil {
		return err
	}
	call := accountCall{ctx: ctx, e: e, o: o, m: m, out: e.ui}
	rest := words[1:]
	switch action {
	case accountList:
		return call.list(rest)
	case accountAdd:
		return call.add(rest)
	case accountLogin, accountLogout:
		return call.signInOrOut(action, rest)
	case accountUse:
		return call.use(rest)
	case accountRename:
		return call.rename(rest)
	case accountRemove:
		return call.remove(rest)
	case accountStatus:
		return call.status(rest)
	case accountRun:
		return call.run(rest)
	}
	return call.initShell(rest) // the table admits no other word
}

// checkAccountWord explains a first word that is neither a subcommand nor a
// harness, offering whichever of the two it is nearer to.
func checkAccountWord(word string) error {
	if strings.EqualFold(word, accountAll) {
		return nil
	}
	_, err := login.Lookup(word)
	if err == nil {
		return nil
	}
	if near := failure.Nearest(word, accountSubs()); near != "" {
		return failure.UnknownSubcommand("account", word, accountSubs())
	}
	return harnessFailure(err)
}

// accountAll names every harness in a listing.
const accountAll = "all"

// harnessFailure turns the unknown-harness error into one whose hint is a
// command.
func harnessFailure(err error) error {
	var bad *failure.Error
	if errors.As(err, &bad) {
		near := bad.Hint
		bad.Hint = "ax account list"
		if near != "" {
			bad.Hint += " " + near
		}
	}
	return err
}

// defaultAccountHarness is the harness a command without one is about.
const defaultAccountHarness = "claude"

// target splits the words after a subcommand into the harness and the
// words that name accounts: with exactly names words the harness is the
// default, with one more the first is the harness.
func (c accountCall) target(action accountAction, words []string, names int) (login.Adapter, []string, error) {
	switch len(words) {
	case names:
		a, err := login.Lookup(defaultAccountHarness)
		return a, words, err
	case names + 1:
		a, err := login.Lookup(words[0])
		if err != nil {
			return login.Adapter{}, nil, harnessFailure(err)
		}
		return a, words[1:], nil
	}
	return login.Adapter{}, nil, c.wrongArguments(action)
}

func (c accountCall) wrongArguments(action accountAction) error {
	return failure.WrongArguments("account "+string(action), "account "+accountSyntaxOf(action))
}
