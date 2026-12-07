package host

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"agenttricks/internal/hook"
	"agenttricks/internal/process"
)

//go:embed assets/opencode/chat.md
var opencodeChat string

//go:embed assets/opencode/plugin.ts
var opencodeSlash string

const opencodeContentEnv = "OPENCODE_CONFIG_CONTENT"

func opencodeAdapter() adapter {
	return adapter{
		Info: Info{
			Name:         "opencode",
			DisplayName:  "OpenCode",
			Provider:     "openai",
			SessionEnv:   []string{"OPENCODE_SESSION_ID"},
			Binary:       "opencode",
			Description:  "OpenCode 2 private sessions with read-only file tools",
			SkillCommand: "/ax",
			Model:        true,
			Effort:       true,
			ReadOnly:     true,
		},
		build:    buildOpenCode,
		restrict: restrictOpenCode,
		skillDir: func(home string) string {
			return filepath.Join(home, ".config", "opencode", "skills")
		},
		envSkillDir: func() string {
			if dir := os.Getenv("OPENCODE_CONFIG_DIR"); dir != "" {
				return filepath.Join(dir, "skills")
			}
			if dir := os.Getenv("XDG_CONFIG_HOME"); filepath.IsAbs(dir) {
				return filepath.Join(dir, "opencode", "skills")
			}
			return ""
		},
		extraFiles: func(skillDir string) map[string]string {
			return map[string]string{
				filepath.Join(filepath.Dir(skillDir), "plugins", "ax.ts"): opencodeSlash,
			}
		},
		skillNotes: opencodeChat,
		hooks: &hookSpec{
			file:      hookFile(opencodeConfigDir, "ax-hooks.json"),
			layout:    flatEntries,
			extension: true,
			native: map[hook.Event]string{
				hook.EventSessionStart: "session.created", hook.EventPrompt: "session.inbox.enqueued",
				hook.EventStop: "session.idle", hook.EventInputNeeded: "permission.asked",
			},
			note: "OpenCode has no hook file: ax's plugin (installed by ax install; run it again after upgrading ax) reads ax-hooks.json in the OpenCode config directory and runs ax hook run on the server events session.created, session.inbox.enqueued, session.idle and permission.asked (opencode.ai/docs/build/plugins/server and the event list in opencode.ai/docs/openapi.json, checked 2026-11-19). This is the OpenCode 2 plugin API. OpenCode documents no session end event, only session.deleted, so session-end, tool and compact stay off.",
		},
	}
}

type opencodeModel struct {
	Provider string `json:"providerID"`
	ID       string `json:"id"`
	Variant  string `json:"variant"`
}

func opencodeSelection(req Request) (opencodeModel, error) {
	model, variant, hasVariant := strings.Cut(req.Model, "#")
	ref := opencodeModel{Provider: req.Provider, ID: model, Variant: req.Effort}
	if hasVariant {
		if variant == "" || strings.Contains(variant, "#") || req.Effort != "" && req.Effort != variant {
			return ref, fmt.Errorf("OpenCode model %q conflicts with requested variant %q", req.Model, req.Effort)
		}
		ref.Variant = variant
	}
	if ref.Provider == "" {
		ref.Provider, ref.ID, _ = strings.Cut(model, "/")
		if model != "" && ref.ID == "" {
			return ref, errors.New("OpenCode requires an exact provider/model ID")
		}
	}
	if strings.ContainsAny(ref.Provider, "/# \t") || strings.ContainsAny(ref.ID, " \t") ||
		strings.ContainsAny(ref.Variant, "/# \t") || ref.ID == "" && (ref.Provider != "" || ref.Variant != "") {
		return ref, errors.New("OpenCode requires an exact provider/model ID when selecting a provider or variant")
	}
	return ref, nil
}

func buildOpenCode(req Request) (Invocation, error) {
	ref, err := opencodeSelection(req)
	if err != nil {
		return Invocation{}, err
	}
	args := []string{"run", "--standalone", "--archived", "--title", "ax", "--agent", "build", "--format", "json"}
	if ref.ID != "" {
		model := ref.Provider + "/" + ref.ID
		if ref.Variant != "" {
			model += "#" + ref.Variant
		}
		args = append(args, "--model", model)
	}
	return Invocation{Args: args, Stdin: req.Prompt}, nil
}

type opencodeRule struct {
	Action   string `json:"action"`
	Resource string `json:"resource"`
	Effect   string `json:"effect"`
}

var opencodeReadActions = []string{"read", "glob", "grep"}

var opencodeDisabledIntegrations = []string{"mcp.use", "plugin.use", "skill.use", "websearch.use"}

func opencodeConfig() (map[string]json.RawMessage, error) {
	cfg := make(map[string]json.RawMessage)
	if raw := os.Getenv(opencodeContentEnv); raw != "" {
		if err := json.Unmarshal([]byte(raw), &cfg); err != nil || cfg == nil {
			return nil, errors.New("OpenCode inline config must be a JSON object for ax; move JSONC settings into an opencode.jsonc file")
		}
	}
	var policies []opencodeRule
	if raw := cfg["policies"]; raw != nil {
		if err := json.Unmarshal(raw, &policies); err != nil {
			return nil, fmt.Errorf("decode OpenCode inline policies: %w", err)
		}
	}
	for _, action := range opencodeDisabledIntegrations {
		policies = append(policies, opencodeRule{action, "*", "deny"})
	}
	cfg["policies"], _ = json.Marshal(policies)
	cfg["snapshots"] = json.RawMessage("false")
	cfg["formatter"] = json.RawMessage("false")
	return cfg, nil
}

func opencodeEnv(cfg map[string]json.RawMessage) ([]string, error) {
	data, err := json.Marshal(cfg)
	if err != nil {
		return nil, err
	}
	return []string{opencodeContentEnv + "=" + string(data), "OPENCODE_FILEWATCHER_DISABLE=1", "OPENCODE_SIMULATE=0"}, nil
}

func runOpenCodeControl(ctx context.Context, binary, dir string, env []string, args ...string) ([]byte, error) {
	cmd := process.Command(ctx, binary, append(args, "--standalone")...)
	cmd.Dir = dir
	cmd.Env = append(cmd.Environ(), env...)
	data, err := process.Output(ctx, cmd)
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			if diagnostic := strings.TrimSpace(string(exit.Stderr)); diagnostic != "" {
				return nil, fmt.Errorf("OpenCode 2 standalone %s: %w: %s", strings.Join(args, " "), err, diagnostic)
			}
		}
		return nil, fmt.Errorf("OpenCode 2 standalone %s: %w", strings.Join(args, " "), err)
	}
	return data, nil
}

func inspectOpenCodeRules(ctx context.Context, binary, dir string, env []string) ([]opencodeRule, error) {
	data, err := runOpenCodeControl(ctx, binary, dir, env, "debug", "agents")
	if err != nil {
		return nil, err
	}
	var agents []struct {
		ID          string         `json:"id"`
		Mode        string         `json:"mode"`
		Permissions []opencodeRule `json:"permissions"`
	}
	if err := json.Unmarshal(data, &agents); err != nil {
		return nil, fmt.Errorf("decode OpenCode agents: %w", err)
	}
	for _, agent := range agents {
		if agent.ID == "build" && agent.Mode == "primary" && len(agent.Permissions) != 0 {
			return agent.Permissions, nil
		}
	}
	return nil, errors.New("OpenCode did not report permissions for its build agent")
}

func opencodeReadRules(existing []opencodeRule) []opencodeRule {
	rules := []opencodeRule{{"*", "*", "deny"}}
	for _, rule := range existing {
		pattern := strings.NewReplacer("[", `\[`, "]", `\]`, `\`, "/").Replace(rule.Action)
		for _, action := range opencodeReadActions {
			if matched, _ := path.Match(pattern, action); matched {
				rules = append(rules, opencodeRule{action, rule.Resource, rule.Effect})
			}
		}
	}
	return rules
}

func enforceOpenCodeReadRules(cfg map[string]json.RawMessage, rules []opencodeRule) error {
	agents := map[string]map[string]json.RawMessage{}
	if raw := cfg["agents"]; raw != nil {
		if err := json.Unmarshal(raw, &agents); err != nil || agents == nil {
			return errors.New("OpenCode inline agents must be a JSON object")
		}
	}
	if agents["build"] == nil {
		agents["build"] = make(map[string]json.RawMessage)
	}
	var err error
	agents["build"]["permissions"], err = json.Marshal(rules)
	if err != nil {
		return err
	}
	cfg["agents"], err = json.Marshal(agents)
	return err
}

func checkOpenCodePolicies(data []byte) error {
	var config []struct {
		Info struct {
			Policies []opencodeRule `json:"policies"`
		} `json:"info"`
	}
	if err := json.Unmarshal(data, &config); err != nil {
		return fmt.Errorf("decode OpenCode config: %w", err)
	}
	denied := map[string]bool{}
	for _, document := range config {
		for _, rule := range document.Info.Policies {
			if !slices.Contains(opencodeDisabledIntegrations, rule.Action) {
				continue
			}
			if rule.Effect == "allow" {
				return fmt.Errorf("OpenCode policy %s permits %q; ax could not verify disabled integrations", rule.Action, rule.Resource)
			}
			if rule.Resource == "*" && rule.Effect == "deny" {
				denied[rule.Action] = true
			}
		}
	}
	if len(denied) != len(opencodeDisabledIntegrations) {
		return errors.New("OpenCode did not confirm ax integration restrictions")
	}
	return nil
}

// opencodeProbes runs the three independent startup checks at once: each starts a whole
// OpenCode process, and run one after another they would share one 20 second budget.
func opencodeProbes(ctx context.Context, binary, dir string, env []string) (version, config []byte, rules []opencodeRule, err error) {
	var wg sync.WaitGroup
	var versionErr, configErr, rulesErr error
	wg.Add(3)
	go func() {
		defer wg.Done()
		version, versionErr = process.Output(ctx, process.Command(ctx, binary, "--version"))
	}()
	go func() {
		defer wg.Done()
		config, configErr = runOpenCodeControl(ctx, binary, dir, env, "debug", "config")
	}()
	go func() {
		defer wg.Done()
		rules, rulesErr = inspectOpenCodeRules(ctx, binary, dir, env)
	}()
	wg.Wait()
	if versionErr != nil {
		versionErr = fmt.Errorf("read OpenCode CLI version: %w", versionErr)
	}
	return version, config, rules, errors.Join(versionErr, configErr, rulesErr)
}

func restrictOpenCode(ctx context.Context, binary string, req Request, inv Invocation) (Invocation, error) {
	cfg, err := opencodeConfig()
	if err != nil {
		return Invocation{}, err
	}
	env, err := opencodeEnv(cfg)
	if err != nil {
		return Invocation{}, err
	}
	version, data, rules, err := opencodeProbes(ctx, binary, req.Dir, env)
	number := strings.TrimPrefix(strings.TrimSpace(string(version)), "opencode v")
	if len(version) != 0 && !strings.HasPrefix(number, "2.") {
		return Invocation{}, fmt.Errorf("OpenCode 2 is required; found %q. Install @opencode/cli to use the v2 CLI", strings.TrimSpace(string(version)))
	}
	if err != nil {
		return Invocation{}, err
	}
	if err := checkOpenCodePolicies(data); err != nil {
		return Invocation{}, err
	}
	restricted := opencodeReadRules(rules)
	if err := enforceOpenCodeReadRules(cfg, restricted); err != nil {
		return Invocation{}, err
	}
	inv.Env, err = opencodeEnv(cfg)
	if err != nil {
		return Invocation{}, err
	}
	actual, err := inspectOpenCodeRules(ctx, binary, req.Dir, inv.Env)
	if err != nil {
		return Invocation{}, err
	}
	start := -1
	for i := range actual {
		if i+len(restricted) <= len(actual) && slices.Equal(actual[i:i+len(restricted)], restricted) {
			start = i
		}
	}
	if start == -1 {
		return Invocation{}, errors.New("OpenCode did not apply the ax read-only permission profile")
	}
	for _, rule := range actual[start+len(restricted):] {
		if rule.Effect == "allow" {
			return Invocation{}, fmt.Errorf("OpenCode config overrides the ax read-only profile with allow %s(%s)", rule.Action, rule.Resource)
		}
	}
	inv.DecodeContext = func(ctx context.Context, input io.Reader, output io.Writer) error {
		return decodeOpenCode(input, output, req, func(id string) ([]byte, error) {
			verifyCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
			defer cancel()
			return runOpenCodeControl(verifyCtx, binary, req.Dir, inv.Env, "session", "export", "--sanitize", id)
		})
	}
	return inv, nil
}
