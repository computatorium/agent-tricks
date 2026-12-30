package settings

import (
	"fmt"
	"slices"
	"strings"
)

type layer uint8

const (
	baseLayer layer = iota
	harnessLayer
	workflowLayer
	overrideLayer
	layerCount
)

type setting struct {
	key, value, source string
}

type configGroup struct {
	layer         layer
	profileScoped bool
	selector      string
}

type configLayers map[configGroup][]setting

func (layers configLayers) ordered(group layer, selector string) []setting {
	var ordered []setting
	for _, scoped := range []bool{false, true} {
		items := layers[configGroup{group, scoped, selector}]
		for _, roleSpecific := range []bool{false, true} {
			for _, item := range items {
				if strings.HasPrefix(item.key, "role.") == roleSpecific {
					ordered = append(ordered, item)
				}
			}
		}
	}
	return ordered
}

func resolveLayers(docs []document, profile, workflow, harness string) (Config, error) {
	workflow = WorkflowName(workflow)
	if profile == "" {
		profile = defaultProfile
	}
	cfg := Default()
	cfg.Profile = profile
	cfg.refreshRoles()
	if profile != defaultProfile {
		cfg.Sources["profile"] = "invocation --profile"
	}
	var files []configLayers
	for _, doc := range docs {
		layers, err := doc.layers(profile, workflow)
		if err != nil {
			return Config{}, err
		}
		files = append(files, layers)
	}
	selectors := [layerCount]string{workflowLayer: workflow}
	if err := selectHarness(&cfg, files, selectors, harness); err != nil {
		return Config{}, err
	}
	selectors[harnessLayer] = cfg.Harness
	consent := consentCheck{docs: docs, profile: profile, workflow: workflow, harness: harness}
	if err := applyLayers(&cfg, files, selectors, &consent); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// selectHarness sets the harness from the last file that names one, or from
// the invocation, before the harness's own layer is read.
func selectHarness(cfg *Config, files []configLayers, selectors [layerCount]string, harness string) error {
	var selected setting
	for _, group := range []layer{baseLayer, workflowLayer, overrideLayer} {
		for _, layers := range files {
			for _, item := range layers.ordered(group, selectors[group]) {
				if item.key == "harness" {
					selected = item
				}
			}
		}
	}
	if harness != "" {
		selected.value, selected.source = harness, "invocation harness"
	}
	if selected.source == "" {
		return nil
	}
	if err := cfg.Set("harness", selected.value, selected.source); err != nil {
		return fmt.Errorf("%s: %w", selected.source, err)
	}
	return nil
}

// applyLayers sets every setting, layer by layer, skipping those a project
// file may not switch on without the user's consent.
func applyLayers(cfg *Config, files []configLayers, selectors [layerCount]string, consent *consentCheck) error {
	for group := range layerCount {
		for file, layers := range files {
			for _, item := range layers.ordered(group, selectors[group]) {
				if item.key == "harness" {
					continue
				}
				if file > 0 {
					refused, err := consent.refuses(item)
					if err != nil {
						return err
					}
					if refused {
						cfg.Sources[canonicalSetting(item.key)] += "; " + item.source + " ignored: only your user settings can switch this on (add --user)"
						continue
					}
				}
				if err := cfg.Set(item.key, item.value, item.source); err != nil {
					return fmt.Errorf("%s: %w", item.source, err)
				}
			}
		}
	}
	return nil
}

func (d document) layers(profile, workflow string) (configLayers, error) {
	groups := make(configLayers)
	keys := make(map[configGroup]map[string]bool)
	for _, item := range d.keys {
		source := fmt.Sprintf("%s:%d (%s)", d.path, item.line, formatPath(item.path))
		group, path, err := classify(item.path, profile)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", source, err)
		}
		if path == nil || group.layer == workflowLayer && group.selector != workflow {
			continue
		}
		key, err := settingKey(path)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", source, err)
		}
		if retiredKey(key) {
			continue
		}
		if !kindAllowed(key, item.kind) {
			return nil, fmt.Errorf("%s: %s requires a %s", source, key, kindName(key))
		}
		if key == "harness" && group.layer == harnessLayer {
			return nil, fmt.Errorf("%s: a harness section cannot select the harness", source)
		}
		if keys[group] == nil {
			keys[group] = make(map[string]bool)
		}
		if keys[group][key] {
			return nil, fmt.Errorf("%s: %s is already set in this layer", source, key)
		}
		keys[group][key] = true
		groups[group] = append(groups[group], setting{key, item.value, source})
	}
	return groups, nil
}

// Ignore retired keys only when loading an existing file. New writes still
// go through the current registry.
func retiredKey(key string) bool {
	return key == "research.scrape" || strings.HasPrefix(key, "role.researcher.") ||
		key == "feature.research" || strings.HasPrefix(key, "feature.research.") ||
		key == "feature.workflow.research" || key == "feature.role.researcher"
}

func classify(path []string, profile string) (configGroup, []string, error) {
	group := configGroup{layer: baseLayer}
	if path[0] == "profile" {
		if len(path) < 3 || path[1] == "" {
			return group, nil, fmt.Errorf("expected profile name and setting")
		}
		if path[1] != profile {
			return group, nil, nil
		}
		group.profileScoped = true
		path = path[2:]
	}
	switch path[0] {
	case "harness", "workflow":
		if path[0] == "harness" && len(path) == 1 {
			break
		}
		if len(path) < 3 || path[1] == "" {
			return group, nil, fmt.Errorf("expected %s name and setting", path[0])
		}
		group.layer = harnessLayer
		if path[0] == "workflow" {
			group.layer = workflowLayer
		}
		group.selector = path[1]
		if group.layer == harnessLayer {
			group.selector = strings.ToLower(group.selector)
		} else {
			group.selector = WorkflowName(group.selector)
		}
		path = path[2:]
	case "override":
		group.layer = overrideLayer
		path = path[1:]
	}
	return group, path, nil
}

func settingKey(path []string) (string, error) {
	key := strings.Join(path, ".")
	if strings.TrimSpace(key) != key || !slices.Equal(path, settingPath(key)) {
		return "", fmt.Errorf("invalid setting path %s", formatPath(path))
	}
	key = canonicalSetting(key)
	if key == "default_harness" {
		key = "harness"
	}
	return key, nil
}

func settingPath(key string) []string {
	if group, name, ok := strings.Cut(key, "."); ok {
		switch strings.ToLower(group) {
		case "alias", "route", "feature", "abbreviation":
			return []string{group, name}
		}
	}
	return strings.Split(key, ".")
}

// kindAllowed reports whether a TOML value of the given kind may hold the
// setting. Lists accept an array or a comma-separated string.
func kindAllowed(key string, got valueKind) bool {
	spec, ok := Lookup(key)
	if !ok {
		return got == stringValue
	}
	switch spec.Kind {
	case KindInt:
		return got == integerValue
	case KindBool:
		return got == booleanValue
	case KindList:
		return got == arrayValue || got == stringValue
	}
	return got == stringValue
}

func kindName(key string) string {
	spec, _ := Lookup(key)
	switch spec.Kind {
	case KindInt:
		return "decimal integer"
	case KindBool:
		return "boolean"
	case KindList:
		return "string array"
	}
	return "quoted string"
}
