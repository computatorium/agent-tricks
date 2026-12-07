package settings

import (
	"agenttricks/internal/dirs"
	"fmt"
	"os"
	"path/filepath"
	"sort"
)

func ProjectDir(project string) (string, error) {
	base, err := filepath.Abs(project)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(base)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("expected a project directory at %s", base)
	}
	var nearestAX string
	for dir := base; ; dir = filepath.Dir(dir) {
		for _, marker := range []string{filepath.Join(".ax", "config.toml"), ".git", ".ax"} {
			info, err := os.Lstat(filepath.Join(dir, marker))
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				return "", err
			}
			if marker != ".ax" {
				return dir, nil
			}
			if nearestAX == "" && info.IsDir() {
				nearestAX = dir
			}
		}
		if dir == filepath.Dir(dir) {
			if nearestAX != "" {
				return nearestAX, nil
			}
			return base, nil
		}
	}
}

func Path(project string, user bool) (string, error) {
	if !user {
		dir, err := ProjectDir(project)
		if err != nil {
			return "", err
		}
		return filepath.Join(dir, ".ax", dirs.SettingsFile), nil
	}
	return dirs.UserSettings()
}

func readDocument(path string) (document, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		data, err = nil, nil
	}
	if err != nil {
		return document{}, err
	}
	return parseDocument(path, string(data))
}

func readDocuments(project string) ([]document, error) {
	docs := make([]document, 0, 2)
	for _, user := range []bool{true, false} {
		path, err := Path(project, user)
		if err != nil {
			return nil, err
		}
		if len(docs) > 0 && path == docs[0].path {
			continue
		}
		doc, err := readDocument(path)
		if err != nil {
			return nil, err
		}
		docs = append(docs, doc)
	}
	return docs, nil
}

func Profiles(project string) ([]string, error) {
	docs, err := readDocuments(project)
	if err != nil {
		return nil, err
	}
	names := map[string]bool{defaultProfile: true, budgetProfile: true}
	for _, doc := range docs {
		for _, section := range doc.sections {
			addProfile(names, section.path)
		}
		for _, item := range doc.keys {
			addProfile(names, item.path)
		}
	}
	result := make([]string, 0, len(names))
	for name := range names {
		result = append(result, name)
	}
	sort.Strings(result)
	return result, nil
}

func addProfile(names map[string]bool, path []string) {
	if len(path) >= 2 && path[0] == "profile" && path[1] != "" {
		names[path[1]] = true
	}
}

func Load(project, profile, workflow string) (Config, error) {
	return LoadFor(project, profile, workflow, "")
}

func LoadFor(project, profile, workflow, harness string) (Config, error) {
	docs, e := readDocuments(project)
	if e != nil {
		return Config{}, e
	}
	return resolveLayers(docs, profile, workflow, harness)
}

func LoadUser(profile, workflow, harness string) (Config, error) {
	p, e := Path("", true)
	if e != nil {
		return Config{}, e
	}
	doc, e := readDocument(p)
	if e != nil {
		return Config{}, e
	}
	return resolveLayers([]document{doc}, profile, workflow, harness)
}
