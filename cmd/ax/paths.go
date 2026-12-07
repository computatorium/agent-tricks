package main

import (
	"os"
	"path/filepath"

	"agenttricks/internal/dirs"
	"agenttricks/internal/host"
	"agenttricks/internal/settings"
)

// location is one place ax reads or writes.
type location struct {
	Feature string `json:"feature"`
	Path    string `json:"path"`
	Use     string `json:"use"`
}

// paths lists every place ax keeps files. The per-user directories come from
// internal/dirs, which the packages that write them ask too.
func (a app) paths() error {
	list, err := a.projectAndUserLocations()
	if err != nil {
		return err
	}
	areas, err := areaLocations()
	if err != nil {
		return err
	}
	list = append(list, areas...)
	for _, h := range host.List() {
		status, err := host.Probe(h.Name)
		if err != nil {
			return err
		}
		list = append(list, location{"host." + h.Name, status.SkillPath, "The ax skill and its install receipt"})
	}
	if a.o.has("json") {
		return a.writeJSON(list)
	}
	rows := make([][]string, len(list))
	for i, l := range list {
		rows[i] = []string{l.Feature, l.Path, l.Use}
	}
	a.printer().Table(nil, rows)
	return a.printer().Err()
}

func (a app) projectAndUserLocations() ([]location, error) {
	user, err := settings.Path(a.dir, true)
	if err != nil {
		return nil, err
	}
	project, err := settings.Path(a.dir, false)
	if err != nil {
		return nil, err
	}
	store, err := a.store()
	if err != nil {
		return nil, err
	}
	binary, err := os.Executable()
	if err != nil {
		return nil, err
	}
	return []location{
		{"binary", binary, "Installed executable"},
		{"settings.user", user, "Your settings, profiles and overrides"},
		{"commands.user", filepath.Join(filepath.Dir(user), "commands"), "Programs registered with ax command add"},
		{"prompts.user", filepath.Join(filepath.Dir(user), "prompts"), "Your prompt overrides"},
		{"settings.project", project, "Project settings and abbreviations"},
		{"languages.project", filepath.Join(filepath.Dir(project), "languages.json"), "Project language definitions"},
		{"prompts.project", filepath.Join(filepath.Dir(project), "prompts"), "Project prompt overrides"},
		{"state.project", store.Dir, "Runs, checkpoints, context archives, goals and patches of this project"},
	}, nil
}

// areaLocations lists the per-user state and cache areas.
func areaLocations() ([]location, error) {
	var list []location
	for _, area := range []struct {
		feature, name, use string
		under              func(string) (string, error)
	}{
		{"state.awake", dirs.Awake, "Keep-awake owners and pending undo steps", dirs.StateOf},
		{"state.hook", dirs.Hook, "One small file per hooked session", dirs.StateOf},
		{"state.reset", dirs.Reset, "Reset backups", dirs.StateOf},
		{"state.usage", dirs.UsageHistory, "Manually recorded subscription quota resets", dirs.StateOf},
		{"state.install", dirs.Integrations, "Install locks and receipts of interrupted installs", dirs.StateOf},
		{"cache.research", dirs.Research, "Search and page cache, pacing locks", dirs.CacheOf},
		{"cache.evidence", dirs.Evidence, "Refreshed model prices and scores", dirs.CacheOf},
		{"cache.usage", dirs.Usage, "Parsed usage logs, limit samples, alerts sent", dirs.CacheOf},
	} {
		dir, err := area.under(area.name)
		if err != nil {
			return nil, err
		}
		list = append(list, location{area.feature, dir, area.use})
	}
	cache, err := dirs.Cache()
	if err != nil {
		return nil, err
	}
	return append(list, location{"cache.inventory", cache, "Model inventories fetched from an endpoint"}), nil
}
