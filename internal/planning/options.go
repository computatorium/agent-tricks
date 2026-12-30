package planning

import (
	"fmt"
	"runtime"
	"slices"
	"strings"

	"agenttricks/internal/settings"
)

// Overrides is the subset of plan flags which changes the effective settings.
// Restrict the browser to these choices, even when the registry grows.
type Overrides map[string][]string

var overrideNames = []string{"provider", "max-parallel", "repairs", "counts", "phases", "agents", "model", "effort"}

func FromFlags(values map[string][]string) Overrides {
	overrides := Overrides{}
	for _, key := range overrideNames {
		if v := values[key]; len(v) > 0 {
			overrides[key] = v
		}
	}
	return overrides
}

func (o Overrides) Apply(cfg *settings.Config) error {
	for name, values := range o {
		if !slices.Contains(overrideNames, name) || len(values) == 0 {
			return fmt.Errorf("unknown or empty plan option %q", name)
		}
	}
	for _, key := range overrideNames {
		values := o[key]
		if len(values) == 0 {
			continue
		}
		if key == "model" || key == "effort" {
			if err := applyRoles(cfg, key, values); err != nil {
				return err
			}
			continue
		}
		if err := cfg.Set(strings.ReplaceAll(key, "-", "_"), values[len(values)-1], "invocation"); err != nil {
			return err
		}
	}
	return nil
}

// Flags prints validated options for a command that can be copied. It is
// never invoked by the dashboard.
func (o Overrides) Flags() string {
	var b strings.Builder
	for _, name := range overrideNames {
		for _, value := range o[name] {
			fmt.Fprintf(&b, " --%s %s", name, Quote(value))
		}
	}
	return b.String()
}

// Quote protects a single argument in the local shell (PowerShell on Windows).
func Quote(text string) string {
	if runtime.GOOS == "windows" {
		return "'" + strings.ReplaceAll(text, "'", "''") + "'"
	}
	return "'" + strings.ReplaceAll(text, "'", "'\\''") + "'"
}
