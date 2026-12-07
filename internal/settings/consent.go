package settings

import (
	"slices"
	"strings"
)

// consentKeys are the settings that make ax act on the machine by itself, and
// consentFeatures the feature switches that guard such acts. Only the user's
// own settings file may switch them on (CLAUDE.md R11): a project file arrives
// with a clone, so it may keep them off but never start them.
var (
	consentKeys     = []string{"awake.auto", "notify.channel", "hook.context"}
	consentFeatures = []string{"awake", "notify", "hook", "reset"}
)

// consentCheck decides whether a project file's setting needs the user's
// consent and lacks it. The user's own settings are resolved once, on the
// first setting that asks.
type consentCheck struct {
	docs                       []document
	profile, workflow, harness string
	user                       *Config
}

// switchesOnConsentKey reports whether value turns a consent key on.
func switchesOnConsentKey(key, value string) bool {
	if !slices.Contains(consentKeys, key) {
		return false
	}
	spec, _ := Lookup(key)
	return strings.ToLower(strings.TrimSpace(value)) != spec.Default
}

func (c *consentCheck) userConfig() (Config, error) {
	if c.user == nil {
		cfg, err := resolveLayers(c.docs[:1], c.profile, c.workflow, c.harness)
		if err != nil {
			return Config{}, err
		}
		c.user = &cfg
	}
	return *c.user, nil
}

func (c *consentCheck) refuses(item setting) (bool, error) {
	key := canonicalSetting(item.key)
	value := strings.ToLower(strings.TrimSpace(item.value))
	if switchesOnConsentKey(key, value) {
		spec, _ := Lookup(key)
		user, err := c.userConfig()
		if err != nil {
			return false, err
		}
		selected := user.Option(key)
		if key == "notify.channel" {
			return selected != "both" && selected != value, nil
		}
		return selected == spec.Default, nil
	}
	feature, isFeature := strings.CutPrefix(key, "feature.")
	root, _, _ := strings.Cut(feature, ".")
	if !isFeature || !slices.Contains(consentFeatures, root) || value != "true" {
		return false, nil
	}
	user, err := c.userConfig()
	return !user.Enabled(feature), err
}
