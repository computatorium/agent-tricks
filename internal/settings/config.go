package settings

import (
	"agenttricks/internal/failure"
	"agenttricks/internal/host"
	"fmt"
	"slices"
	"strings"

	"agenttricks/internal/catalog"
)

const (
	builtInSource  = "built-in"
	defaultProfile = "daily"
	budgetProfile  = "budget"
)

var roleNames = catalog.Roles()

// Default builds the built-in configuration from the registry: every setting
// that has a Config field starts at its registered default.
func Default() Config {
	c := Config{
		Profile:       defaultProfile,
		Abbreviations: map[string]string{"p": "plan", "x": "expand", "r": "run"},
	}
	c.initMaps()
	for _, spec := range Specs() {
		b := bindingFor(spec.Name)
		if b.set == nil || spec.Name == "harness" || spec.Default == "" {
			continue
		}
		_ = b.set(&c, spec.Default, builtInSource) // defaults are checked by TestRegistryHasNoDuplicatesAndDefaultsPass
	}
	for _, spec := range Specs() {
		if bindingFor(spec.Name).set != nil {
			c.Sources[spec.Name] = builtInSource
		}
	}
	for key := range c.Abbreviations {
		c.Sources["abbreviation."+key] = builtInSource
	}
	harness, _ := Lookup("harness")
	c.setHarness(harness.Default, builtInSource)
	return c
}

func (c *Config) UseHarness(name string) error {
	return c.Set("harness", name, builtInSource)
}

func (c *Config) setHarness(name, source string) {
	c.Harness = name
	c.Sources["harness"] = source
	if c.UsesDefault("provider") {
		c.Provider = harnessProvider(name)
		c.Sources["provider"] = c.harnessSource()
	}
	c.refreshRoles()
}

// harnessProvider is the route a harness's sessions use by default; the
// adapter table knows it.
func harnessProvider(name string) string { return host.DefaultProvider(name) }

// UsesDefault reports whether the setting still follows the built-in default.
func (c Config) UsesDefault(key string) bool {
	source := c.Sources[key]
	return source == "" || source == builtInSource || strings.HasPrefix(source, builtInSource+": ")
}

func (c *Config) harnessSource() string {
	return builtInSource + ": " + c.Harness
}

func (c Config) budgetBuilder(role string) bool {
	return c.Profile == budgetProfile && role == "builder" && c.Provider == harnessProvider(c.Harness)
}

func (c *Config) refreshRoles() {
	for _, name := range roleNames {
		key := "role." + name
		role := c.Roles[name]
		if c.UsesDefault(key + ".effort") {
			role.Effort = ""
			c.Sources[key+".effort"] = builtInSource
			if effort := host.BudgetEffort(c.Harness); c.budgetBuilder(name) && effort != "" {
				role.Effort = effort
				c.Sources[key+".effort"] = builtInSource + ": budget"
			}
		}
		if c.UsesDefault(key + ".model") {
			c.refreshModel(name, &role)
		}
		c.Roles[name] = role
	}
}

func (c *Config) refreshModel(name string, role *Role) {
	model, budgetChoice := c.harnessModel(name, role.Effort)
	role.Model = model
	source := builtInSource
	if role.Model != "" {
		source = c.harnessSource()
	}
	if budgetChoice {
		source = builtInSource + ": budget"
	}
	c.Sources["role."+name+".model"] = source
}

// harnessModel asks the adapter table for a role's model in the selected
// harness. It applies only while the provider is the harness's own.
func (c Config) harnessModel(role, effort string) (model string, budgetChoice bool) {
	if c.Provider != harnessProvider(c.Harness) {
		return "", false
	}
	heavy := role == "orchestrator" || role == "reviewer" || role == "integrator"
	return host.DefaultModel(c.Harness, heavy, effort, c.budgetBuilder(role))
}

// Workflow is one entry of the single workflow table: its canonical name, the
// role it gives the delegates a shape asks for, and the other names it answers
// to. Prompts, features, plans and recipes all resolve names through it.
type Workflow struct {
	Name    string
	Role    string
	Aliases []string
}

var workflows = []Workflow{
	{"build", "builder", []string{"builder", "implementation", "coding", "implement"}},
	{"bootstrap", "builder", nil}, {"compiler", "builder", nil}, {"data", "builder", nil}, {"explore", "builder", nil},
	{"extract", "builder", nil}, {"feature", "builder", nil}, {"frontend", "builder", nil}, {"refactor", "builder", []string{"refactoring"}},
	{"rewrite", "builder", nil}, {"script", "builder", nil}, {"systems", "builder", nil}, {"update", "builder", nil}, {"web", "builder", nil},
	{"oneshot", "builder", []string{"one-shot"}},
	{"review", "reviewer", []string{"reviews", "reviewers", "reviewer", "code-review", "adversarial"}},
	{"audit", "reviewer", nil},
	{"security", "reviewer", []string{"security-review", "defensive-security", "defensive-security-review"}},
	{"grade", "reviewer", []string{"grading", "critic", "critique", "expert-grading", "critical-expert-grading"}},
	{"fix", "fixer", []string{"fixer", "fixers", "repairs", "repair"}},
	{"integrate", "integrator", []string{"integration", "integrators", "integrator"}},
	{"coordinate", "coordinator", []string{"coordination", "coordinator"}},
	{"orchestration", "orchestrator", []string{"orchestrate", "orchestrator"}},
}

// WorkflowNames lists the canonical workflow names in table order.
func WorkflowNames() []string {
	names := make([]string, len(workflows))
	for i, w := range workflows {
		names[i] = w.Name
	}
	return names
}

// LookupWorkflow finds a workflow by canonical name or alias.
func LookupWorkflow(name string) (Workflow, bool) {
	name = strings.ToLower(strings.TrimSpace(name))
	for _, w := range workflows {
		if w.Name == name || slices.Contains(w.Aliases, name) {
			return w, true
		}
	}
	return Workflow{}, false
}

// WorkflowName returns the canonical name of a workflow, or the lower-cased
// input when it is not in the table (a custom workflow).
func WorkflowName(name string) string {
	if w, ok := LookupWorkflow(name); ok {
		return w.Name
	}
	return strings.ToLower(strings.TrimSpace(name))
}

func featureName(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	if workflow, ok := strings.CutPrefix(name, "workflow."); ok {
		return "workflow." + WorkflowName(workflow)
	}
	return name
}

func canonicalSetting(key string) string {
	key = strings.ToLower(strings.TrimSpace(key))
	if name, ok := strings.CutPrefix(key, "feature."); ok {
		return "feature." + featureName(name)
	}
	return key
}

func (c Config) Enabled(name string) bool {
	name = featureName(name)
	for {
		if enabled, defined := c.Features[name]; defined && !enabled {
			return false
		}
		parent := strings.LastIndexByte(name, '.')
		if parent < 0 {
			return true
		}
		name = name[:parent]
	}
}

// Set applies one setting from a source such as "repo" or "invocation". Every
// value is checked against its registered Spec before anything changes.
func (c *Config) Set(key, value, source string) error {
	key = canonicalSetting(key)
	value = strings.TrimSpace(value)
	c.initMaps()
	spec, ok := Lookup(key)
	if !ok {
		return unknownSetting(key)
	}
	value, err := normalizeValue(spec, value)
	if err != nil {
		return err
	}
	if err := checkValue(spec, key, value); err != nil {
		return err
	}
	if err := c.apply(key, value, source); err != nil {
		return err
	}
	c.Sources[key] = source
	return nil
}

// unknownSetting is the error for a key the registry does not hold. The
// nearest registered name is offered.
func unknownSetting(key string) error {
	e := failure.New(fmt.Sprintf("unknown setting %q", key), "no setting has that name").Misuse()
	names := make([]string, 0, len(Specs()))
	for _, spec := range Specs() {
		names = append(names, spec.Name)
	}
	if near := failure.Nearest(key, names); near != "" {
		return e.WithHint("%s is the nearest; ax config keys lists them all", near)
	}
	return e.WithHint("ax config keys")
}

// normalizeValue applies the setting's kind rules and then its own, if any.
func normalizeValue(spec Spec, value string) (string, error) {
	value, err := spec.Normalize(value)
	if err != nil {
		return "", err
	}
	if b := bindingFor(spec.Name); b.normalize != nil {
		return b.normalize(value)
	}
	return value, nil
}

// checkValue applies Spec.Check, except that a setting bound as required must
// not be empty and an enum must always name one of its values.
func checkValue(spec Spec, key, value string) error {
	if bindingFor(spec.Name).required {
		if value == "" {
			return fmt.Errorf("%s cannot be empty", key)
		}
		return nil
	}
	if spec.Kind == KindEnum && value == "" {
		return fmt.Errorf("%s: choose %s", key, spec.Accepts())
	}
	return spec.Check(value)
}

func (c *Config) apply(key, value, source string) error {
	if f, name, ok := familyOf(key); ok {
		if !settingName(name) {
			return unknownSetting(key)
		}
		return f.set(c, name, value, source)
	}
	if b := bindingFor(key); b.set != nil {
		if err := b.set(c, value, source); err != nil {
			return err
		}
	}
	if c.Options == nil {
		c.Options = make(map[string]string)
	}
	c.Options[key] = value
	return nil
}

func (c *Config) setRole(name, field, value, source string) error {
	role := c.Roles[name]
	switch field {
	case "model":
		role.Model = value
	case "effort":
		role.Effort = value
		if c.UsesDefault("role." + name + ".model") {
			c.refreshModel(name, &role)
		}
	default:
		return failure.UnknownValue("role setting", field, []string{"model", "effort"})
	}
	c.Roles[name] = role
	c.Sources["role."+name+"."+field] = source
	return nil
}

func (c *Config) initMaps() {
	if c.Roles == nil {
		c.Roles = make(map[string]Role)
	}
	if c.Features == nil {
		c.Features = make(map[string]bool)
	}
	if c.Aliases == nil {
		c.Aliases = make(map[string]string)
	}
	if c.Routes == nil {
		c.Routes = make(map[string]string)
	}
	if c.Abbreviations == nil {
		c.Abbreviations = make(map[string]string)
	}
	if c.Sources == nil {
		c.Sources = make(map[string]string)
	}
}

func settingName(name string) bool {
	for part := range strings.SplitSeq(name, ".") {
		if part == "" {
			return false
		}
		for _, r := range part {
			if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '_' && r != '-' {
				return false
			}
		}
	}
	return true
}

func settingBool(key, value string) (bool, error) {
	switch strings.ToLower(value) {
	case "1", "true", "yes", "on":
		return true, nil
	case "0", "false", "no", "off":
		return false, nil
	default:
		return false, fmt.Errorf("%s must be true or false, got %q", key, value)
	}
}
