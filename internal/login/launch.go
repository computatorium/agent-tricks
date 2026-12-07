package login

import (
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"agenttricks/internal/failure"
)

// DepthVariable counts launches that went through ax one inside another. A
// launcher that finds another launcher where it looks for the harness would
// otherwise start itself for ever.
const DepthVariable = "AX_LAUNCH_DEPTH"

// maxLaunchDepth is how many launches may nest. A harness that starts a
// harness (a subagent, a review) nests one or two; this is far beyond that.
const maxLaunchDepth = 8

// Invocation is a launcher name read as what it starts.
type Invocation struct {
	Harness string // the harness
	Account string // the account a nickname launcher forces; "" lets the usual choice decide
}

// ParseInvocation reads the name ax was started under. ok is false for ax
// itself and any other name, so the caller runs the command line instead.
func ParseInvocation(arg0 string) (Invocation, bool) {
	name := strings.ToLower(filepath.Base(arg0))
	name = strings.TrimSuffix(name, ".exe")
	for _, a := range Adapters() {
		if a.Env == "" {
			continue
		}
		program := a.Binary()
		switch {
		case name == program:
			return Invocation{Harness: a.Name}, true
		case len(name) > len(program)+1 && strings.HasPrefix(name, program+"-"):
			return Invocation{Harness: a.Name, Account: name[len(program)+1:]}, true
		}
	}
	return Invocation{}, false
}

// LaunchRequest is what a launcher was started with.
type LaunchRequest struct {
	Invocation Invocation
	Args       []string // the arguments after the program name
	Environ    []string // the environment, as os.Environ gives it
	Executable string   // the running ax program, so a launcher is never taken for the harness
}

// Launch is what to start in place of the launcher.
type Launch struct {
	Binary string   // the harness program found outside the launcher directory
	Argv   []string // the argument vector, program name first
	Env    []string // the complete environment
}

// PrepareLaunch decides what a launcher starts: the harness program found
// on PATH without the launcher directory, with the environment the chosen
// account needs. It reads the registry and the project directory and nothing
// else, so it stays within the few milliseconds a launch may take. A
// registry that cannot be read starts the harness with the environment as
// it was; ax account status reports the registry.
func PrepareLaunch(o Options, req LaunchRequest) (Launch, error) {
	a, err := Lookup(req.Invocation.Harness)
	if err != nil {
		return Launch{}, err
	}
	env := environment{list: req.Environ, goos: o.GOOS}
	if env.goos == "" {
		env.goos = runtime.GOOS
	}
	depth, _ := strconv.Atoi(env.get(DepthVariable)) // a damaged counter counts as the start
	if depth >= maxLaunchDepth {
		return Launch{}, failure.Newf("cannot start "+a.DisplayName(), "ax launched itself %d times in a row: %s is probably another ax launcher", depth, a.Binary()).
			WithHint("ax account status")
	}
	o.Lookup = func(name string) (string, bool) { value := env.get(name); return value, value != "" }
	m, err := New(o)
	if err != nil {
		return Launch{}, err
	}
	if err := m.refuseInterrupted(a); err != nil {
		return Launch{}, err
	}
	set, unset, err := m.launchEnv(a, req.Invocation.Account)
	if err != nil {
		return Launch{}, err
	}
	binary, err := m.findBinary(a, env.get("PATH"), req.Executable)
	if err != nil {
		return Launch{}, err
	}
	set = withDepth(set, depth+1)
	return Launch{Binary: binary, Argv: append([]string{a.Binary()}, req.Args...), Env: env.change(set, unset)}, nil
}

func withDepth(set map[string]string, depth int) map[string]string {
	if set == nil {
		set = map[string]string{}
	}
	set[DepthVariable] = strconv.Itoa(depth)
	return set
}

// launchEnv is the environment change for a launch. A nickname launcher
// forces its account over anything else, including a directory variable
// inherited from the shell, because naming the account is the explicit act.
func (m *Manager) launchEnv(a Adapter, forced string) (set map[string]string, unset []string, err error) {
	if forced == "" {
		return m.chosenEnv(a)
	}
	r, err := m.load()
	if err != nil {
		return nil, nil, err
	}
	account, ok := r.find(a.Name, forced)
	if !ok {
		return nil, nil, r.unknownAccount(a, forced)
	}
	choice, err := m.chosen(a, r, account, SourceShell, a.launching())
	if err != nil {
		return nil, nil, err
	}
	set, unset = envFor(a, choice.Dir)
	return set, unset, nil
}

// launching words a refused launch: cannot start Claude Code as default.
func (a Adapter) launching() string { return "start " + a.DisplayName() + " as" }

// refuseInterrupted stops a launch while a switch of the default login is
// unfinished: the harness would run from a place whose login is about to be
// replaced, and the copy it refreshes would be lost. One stat keeps it cheap.
func (m *Manager) refuseInterrupted(a Adapter) error {
	if _, err := os.Stat(m.journalFile(a.Name)); err != nil {
		return nil // no journal, or none ax can see: the launch goes on
	}
	return failure.New("cannot start "+a.DisplayName(), "a switch of its default login was interrupted and is not finished").
		WithHint("ax account status")
}

// findBinary is the first program on path named like the harness's that is
// not a launcher: not in the launcher directory and not the ax program.
func (m *Manager) findBinary(a Adapter, path, exe string) (string, error) {
	self, _ := os.Stat(exe) // without it only the launcher directory is skipped; the depth counter still stops a loop
	if found := m.firstIn(filepath.SplitList(path), a.Binary(), self); found != "" {
		return found, nil
	}
	return "", failure.NotInstalled(a.DisplayName(), a.Binary())
}

// firstIn is the first runnable file named program in dirs, skipping the
// launcher directory and anything that is self.
func (m *Manager) firstIn(dirs []string, program string, self os.FileInfo) string {
	for _, dir := range dirs {
		if dir == "" || filepath.Clean(dir) == filepath.Clean(m.shimDir) {
			continue
		}
		for _, name := range m.programNames(program) {
			candidate := filepath.Join(dir, name)
			info, err := os.Stat(candidate)
			if err != nil || !runnable(info) || self != nil && os.SameFile(info, self) {
				continue
			}
			return candidate
		}
	}
	return ""
}

// programNames are the file names a shell would try for program.
func (m *Manager) programNames(program string) []string {
	if m.machine.GOOS != windowsGOOS {
		return []string{program}
	}
	extensions := m.env("PATHEXT")
	if extensions == "" {
		extensions = ".COM;.EXE;.BAT;.CMD"
	}
	var names []string
	for ext := range strings.SplitSeq(extensions, ";") {
		if ext != "" {
			names = append(names, program+strings.ToLower(ext))
		}
	}
	return names
}
