package host

import (
	"agenttricks/internal/failure"
	"context"
	_ "embed"
	"io"
	"os"
	"os/exec"
)

type Info struct {
	Name         string `json:"name"`
	Binary       string `json:"binary"`
	DisplayName  string `json:"display_name"`
	Description  string `json:"description"`
	SkillCommand string `json:"skill_command"`
	// Provider is the model route a session in this harness uses by default.
	Provider string `json:"provider,omitempty"`
	// SessionEnv lists environment variables that mark a process as running inside the harness.
	SessionEnv []string `json:"session_env,omitempty"`
	// NativeModelIDs means the harness takes model IDs ax does not catalogue, so unknown IDs pass through.
	NativeModelIDs bool `json:"native_model_ids,omitempty"`
	// RunNote says why ax cannot start fresh sessions in the harness; empty when it can.
	RunNote string `json:"run_note,omitempty"`
	// Continue says a later ax run can continue a worker session by the identifier the
	// harness reported; ContinueNote is the source of that claim, or why it cannot.
	Continue       bool   `json:"continue"`
	ContinueNote   string `json:"continue_note"`
	Model          bool   `json:"model"`
	Effort         bool   `json:"effort"`
	ReadOnly       bool   `json:"read_only"`
	WorkspaceWrite bool   `json:"workspace_write"`
}

type Status struct {
	Info
	Path           string `json:"path"`
	Available      bool   `json:"available"`
	Present        bool   `json:"present"`
	DesktopPath    string `json:"desktop_path,omitempty"`
	SkillPath      string `json:"skill_path"`
	SkillInstalled bool   `json:"skill_installed"`
	SkillIssue     string `json:"skill_issue,omitempty"`
}

type Request struct {
	Host, Prompt, Dir, Model, Provider, Effort string
	ReadOnly                                   bool
	// Resume is the session identifier to continue; Prompt is then the short continuation text.
	Resume string
	// Persist keeps the session on disk so a later run can continue it. It has no effect in a
	// harness that cannot continue sessions.
	Persist bool
	OnStart func()      `json:"-"`
	OnUsage func(Usage) `json:"-"`
	// OnSession receives the session identifier as soon as the harness reports it.
	OnSession func(string) `json:"-"`
}

type Usage struct {
	ModelID      string `json:"model_id,omitempty"`
	Effort       string `json:"effort,omitempty"`
	ModelCalls   *int   `json:"model_calls,omitempty"`
	InputTokens  *int   `json:"input_tokens,omitempty"`
	OutputTokens *int   `json:"output_tokens,omitempty"`
}

type Invocation struct {
	Args          []string                                          `json:"args"`
	Stdin         string                                            `json:"stdin"`
	Env           []string                                          `json:"-"`
	Cleanup       func()                                            `json:"-"`
	Decode        func(io.Reader, io.Writer) error                  `json:"-"`
	DecodeContext func(context.Context, io.Reader, io.Writer) error `json:"-"`
}

type adapter struct {
	Info
	build       func(Request) (Invocation, error)
	locate      func() (string, error)
	desktop     func() string
	preflight   func(context.Context, string, Request) error
	restrict    func(context.Context, string, Request, Invocation) (Invocation, error)
	skillDir    func(string) string
	envSkillDir func() string
	extraFiles  func(string) map[string]string
	skillNotes  string
	// legacySkill maps the skills directory to an older skill location ax must still recognise.
	legacySkill func(skillDir string) string
	commandArgs func(binary string, args []string) []string
	hooks       *hookSpec
	hookNote    string
	models      roleModels
}

// roleModels are the models a harness's roles use when the settings name
// none. Every field may be empty: the catalog then chooses.
type roleModels struct {
	heavy, light string // for the roles that judge (orchestrator, reviewer, integrator) and for the rest
	// byEffort is completed by low, medium or high when the harness selects
	// the effort through the model name.
	byEffort string
	// budget is the builder's model under the budget profile.
	budget string
	// fixedEffort says the budget profile must leave the builder's effort alone.
	fixedEffort bool
}

// fallbackProvider is the route of a harness whose adapter names none.
const fallbackProvider = "openai"

// DefaultProvider is the model route sessions in a harness use by default.
func DefaultProvider(name string) string {
	if a, err := lookup(name); err == nil && a.Provider != "" {
		return a.Provider
	}
	return fallbackProvider
}

// BudgetEffort is the effort the budget profile gives a builder in a harness,
// or "" where it must not set one.
func BudgetEffort(name string) string {
	if a, err := lookup(name); err == nil && a.models.fixedEffort {
		return ""
	}
	return "low"
}

// DefaultModel is the model a role uses in a harness when the settings name
// none, or "" to let the catalog choose. heavy marks a role that judges work;
// budget marks the builder under the budget profile. budgetChoice reports that
// the answer is what it is because of the budget profile.
func DefaultModel(name string, heavy bool, effort string, budget bool) (model string, budgetChoice bool) {
	a, err := lookup(name)
	if err != nil {
		return "", false
	}
	m := a.models
	switch {
	case m.budget != "":
		if budget {
			return m.budget, true
		}
		return "", false
	case m.byEffort != "":
		switch {
		case effort == "low" || effort == "medium" || effort == "high":
			return m.byEffort + effort, budget && effort == "low"
		case heavy:
			return m.byEffort + "high", false
		}
		return m.byEffort + "medium", false
	case heavy && m.heavy != "":
		return m.heavy, false
	}
	return m.light, false
}

var adapters = [...]adapter{codexAdapter(), piAdapter(), claudeAdapter(), agyAdapter(), opencodeAdapter(), cursorAdapter(), zedAdapter(), vscodeAdapter(), hermesAdapter()}

func List() []Info {
	infos := make([]Info, len(adapters))
	for i, a := range adapters {
		infos[i] = a.Info
	}
	return infos
}

func lookup(name string) (adapter, error) {
	for _, a := range adapters {
		if a.Name == name {
			return a, nil
		}
	}
	names := make([]string, len(adapters))
	for i, a := range adapters {
		names[i] = a.Name
	}
	return adapter{}, failure.UnknownValue("harness", name, names)
}

func Executable(name string) (string, error) {
	a, err := lookup(name)
	if err != nil {
		return "", err
	}
	return executable(a)
}

// Lookup returns a harness's capabilities without probing the machine.
func Lookup(name string) (Info, error) {
	a, err := lookup(name)
	return a.Info, err
}

func CommandArgs(name, binary string, args []string) []string {
	if a, err := lookup(name); err == nil && a.commandArgs != nil {
		return a.commandArgs(binary, args)
	}
	return args
}

func executable(a adapter) (string, error) {
	if a.locate != nil {
		return a.locate()
	}
	return exec.LookPath(a.Binary)
}

func Probe(name string) (Status, error) {
	a, err := lookup(name)
	if err != nil {
		return Status{}, err
	}
	status := Status{Info: a.Info}
	if binary, err := executable(a); err == nil {
		status.Path, status.Available = binary, true
	}
	if a.desktop != nil {
		status.DesktopPath = a.desktop()
	}
	status.Present = status.Available || status.DesktopPath != ""
	if err := probeIntegration(a, &status); err != nil {
		status.SkillIssue = err.Error()
	}
	return status, nil
}

//go:embed ax/SKILL.md
var skill string

func Skill() string { return skill }

func Current() string {
	if s := os.Getenv("AX_HOST"); s != "" {
		return s
	}
	for _, a := range adapters {
		for _, variable := range a.SessionEnv {
			if os.Getenv(variable) != "" {
				return a.Name
			}
		}
	}
	return ""
}
