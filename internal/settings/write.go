package settings

import (
	"agenttricks/internal/failure"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"agenttricks/internal/filelock"
)

func Write(project, profile, key, value string, user bool) error {
	return WriteContext(context.Background(), project, profile, key, value, user)
}

func Unset(project, profile, key string, user bool) error {
	return UnsetContext(context.Background(), project, profile, key, user)
}

func WriteContext(ctx context.Context, project, profile, key, value string, user bool) error {
	return changeSetting(ctx, project, profile, key, &value, user)
}

func UnsetContext(ctx context.Context, project, profile, key string, user bool) error {
	return changeSetting(ctx, project, profile, key, nil, user)
}

// settingChange is one write or unset of a setting, checked and ready to be
// applied to a settings file. value is nil for an unset.
type settingChange struct {
	profile, key, canonical, literal string
	target                           []string
	value                            *string
}

// settingCheck runs with the writer lock held and decides whether the
// candidate document should replace the current file.
type settingCheck func(document) (bool, error)

func changeSetting(ctx context.Context, project, profile, key string, value *string, user bool) error {
	return changeSettingChecked(ctx, project, profile, key, value, user, nil)
}

func changeSettingChecked(ctx context.Context, project, profile, key string, value *string, user bool, check settingCheck) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if profile == "" {
		profile = defaultProfile
	}
	change, err := newSettingChange(profile, key, value)
	if err != nil {
		return err
	}
	path, err := settingsFileFor(project, user, change)
	if err != nil {
		return err
	}
	lock, err := filelock.AcquireContext(ctx, filepath.Join(filepath.Dir(path), "."+filepath.Base(path)+".lock"))
	if err != nil {
		return err
	}
	defer lock.Close()
	return change.apply(ctx, path, check)
}

func newSettingChange(profile, key string, value *string) (settingChange, error) {
	target, canonical, err := writeTarget(profile, key)
	if err != nil {
		return settingChange{}, err
	}
	change := settingChange{profile: profile, key: key, canonical: canonical, target: target, value: value}
	if value == nil {
		return change, nil
	}
	cfg := Default()
	if err := cfg.Set(canonical, *value, "config set"); err != nil {
		return change, err
	}
	change.literal, err = writeLiteral(canonical, *value)
	return change, err
}

// settingsFileFor finds the file the change goes to, refusing a project file
// for a consent key, and follows a symlink so the edit lands in the real file.
func settingsFileFor(project string, user bool, change settingChange) (string, error) {
	path, err := Path(project, user)
	if err != nil {
		return "", err
	}
	if change.value != nil && !user && switchesOnConsentKey(change.canonical, *change.value) {
		if userPath, err := Path(project, true); err != nil || userPath != path {
			return "", failure.New("cannot switch on "+change.canonical+" in the project settings", "it makes ax act on this computer, so only your own settings can").Misuse().WithHint("add --user")
		}
	}
	if change.value != nil {
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return "", err
		}
	} else if _, err := os.Stat(path); err != nil {
		return "", err
	}
	if _, err := os.Lstat(path); err == nil {
		return filepath.EvalSymlinks(path)
	} else if !os.IsNotExist(err) {
		return "", err
	}
	return path, nil
}

// apply edits the settings file at path, which the caller has locked.
func (c settingChange) apply(ctx context.Context, path string, check settingCheck) error {
	doc, err := readDocument(path)
	if err != nil {
		return err
	}
	original := doc.text
	if c.value != nil && c.target[2] == "harness" {
		if doc, err = renameHarnessKey(path, doc, c.target[:3]); err != nil {
			return err
		}
	}
	target := c.target
	targetGroup, _, _ := classify(target, c.profile)
	for _, item := range doc.keys {
		group, parts, err := classify(item.path, c.profile)
		if err != nil || parts == nil || group != targetGroup {
			continue
		}
		if existing, err := settingKey(parts); err == nil && existing == c.canonical {
			if c.value == nil {
				if err := ctx.Err(); err != nil {
					return err
				}
				return replaceFile(path, doc.without(item))
			}
			target = item.path
			break
		}
	}
	if c.value == nil {
		return fmt.Errorf("%s: no override for %s in profile %s", path, c.key, c.profile)
	}
	updated, err := doc.rewrite(target, c.literal)
	if err != nil {
		return err
	}
	if updated != original || check != nil {
		next, err := parseDocument(path, updated)
		if err != nil {
			return err
		}
		if check != nil {
			if write, err := check(next); err != nil || !write {
				return err
			}
		}
	}
	if updated == original {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return replaceFile(path, updated)
}

// renameHarnessKey rewrites an old "harness" key at path to default_harness.
func renameHarnessKey(path string, doc document, keyPath []string) (document, error) {
	for _, item := range doc.keys {
		if slices.Equal(item.path, keyPath) {
			return parseDocument(path, doc.text[:item.keyStart]+"default_harness"+doc.text[item.keyEnd:])
		}
	}
	return doc, nil
}

func writeTarget(profile, key string) ([]string, string, error) {
	target := []string{"profile", profile}
	group, rest, dotted := strings.Cut(key, ".")
	if dotted {
		switch group = strings.ToLower(group); group {
		case "harness", "workflow":
			name, field, ok := strings.Cut(rest, ".")
			if !ok || name == "" || field == "" {
				return nil, "", fmt.Errorf("expected %s name and setting", group)
			}
			if group == "harness" {
				if strings.EqualFold(field, "harness") || strings.EqualFold(field, "default_harness") {
					return nil, "", fmt.Errorf("a harness section cannot select the harness")
				}
				cfg := Default()
				if err := cfg.Set("harness", name, "config set"); err != nil {
					return nil, "", err
				}
				name = cfg.Harness
			}
			target = append(target, group, name)
			key = field
		case "override":
			target = append(target, group)
			key = rest
		}
	}
	key = strings.ToLower(key)
	if key == "harness" {
		key = "default_harness"
	}
	parts := settingPath(key)
	target = append(target, parts...)
	for _, part := range target {
		if part == "" || !utf8.ValidString(part) || strings.ContainsFunc(part, unicode.IsControl) {
			return nil, "", fmt.Errorf("invalid key component %q", part)
		}
	}
	canonical, err := settingKey(parts)
	return target, canonical, err
}

func writeLiteral(key, value string) (string, error) {
	spec, _ := Lookup(key)
	value, err := normalizeValue(spec, value)
	if err != nil {
		return "", err
	}
	switch spec.Kind {
	case KindInt, KindBool:
		return value, nil
	case KindList:
		members := splitList(value)
		if members == nil {
			members = []string{}
		}
		data, err := json.Marshal(members)
		return string(data), err
	}
	if !utf8.ValidString(value) {
		return "", fmt.Errorf("config strings must be UTF-8")
	}
	return quote(value), nil
}

func (d document) without(item assignment) string {
	start := strings.LastIndexByte(d.text[:item.keyStart], '\n') + 1
	tail := d.text[item.valueEnd:]
	if comment := strings.TrimLeft(tail, " \t"); strings.HasPrefix(comment, "#") {
		line := d.text[start:item.keyStart]
		indent := line[:len(line)-len(strings.TrimLeft(line, " \t"))]
		return d.text[:start] + indent + comment
	}
	before, after := d.text[:start], ""
	if next := strings.IndexByte(tail, '\n'); next >= 0 {
		after = tail[next+1:]
	}
	return dropEmptyTable(before, after)
}

// dropEmptyTable joins the text around a removed key. When the removed key was
// the last one under a [table] header, the header goes too, so unsetting does
// not leave empty sections behind. Headers the user left empty
// elsewhere are untouched.
func dropEmptyTable(before, after string) string {
	lines := strings.SplitAfter(before, "\n")
	last := len(lines) - 1 // lines[last] is the text after the final newline
	i := last - 1
	for i >= 0 && strings.TrimSpace(lines[i]) == "" {
		i--
	}
	if i < 0 {
		return before + after
	}
	header := strings.TrimSpace(lines[i])
	if !strings.HasPrefix(header, "[") || strings.HasPrefix(header, "[[") {
		return before + after
	}
	next := strings.TrimSpace(after)
	if next != "" && !strings.HasPrefix(next, "[") {
		return before + after
	}
	return strings.Join(lines[:i], "") + after
}

func (d document) rewrite(target []string, literal string) (string, error) {
	for _, item := range d.keys {
		if slices.Equal(item.path, target) {
			return d.text[:item.valueStart] + literal + d.text[item.valueEnd:], nil
		}
	}
	newline := "\n"
	if first := strings.IndexByte(d.text, '\n'); first > 0 && d.text[first-1] == '\r' {
		newline = "\r\n"
	}
	parent := target[:len(target)-1]
	if _, ok := d.sections[pathID(parent)]; !ok && d.nodes[pathID(parent)] != dottedTable {
		separator := ""
		if d.text != "" {
			if !strings.HasSuffix(d.text, newline) {
				separator += newline
			}
			if !strings.HasSuffix(d.text, newline+newline) {
				separator += newline
			}
		}
		return d.text + separator + "[" + formatPath(parent) + "]" + newline +
			formatPath(target[len(parent):]) + " = " + literal + newline, nil
	}
	for size := len(parent); size >= 0; size-- {
		if table, ok := d.sections[pathID(parent[:size])]; ok {
			before := d.text[:table.insert]
			if before != "" && !strings.HasSuffix(before, "\n") {
				before += newline
			}
			return before + formatPath(target[size:]) + " = " + literal + newline + d.text[table.insert:], nil
		}
	}
	return "", fmt.Errorf("%s: config document has no root section", d.path)
}

func replaceFile(path, value string) error {
	mode := os.FileMode(0600)
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	} else if !os.IsNotExist(err) {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".config-*.toml")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	if _, err := file.WriteString(value); err != nil {
		return err
	}
	if err := file.Chmod(mode); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}
