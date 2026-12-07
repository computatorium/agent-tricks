package project

import (
	"agenttricks/internal/failure"
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

//go:embed languages.json
var languageData []byte

const languagePath = ".ax/languages.json"

type Language struct{ Name, Marker, Test, Format string }

type LanguageSpec struct {
	Name       string   `json:"name"`
	Markers    []string `json:"markers,omitempty"`
	Extensions []string `json:"extensions,omitempty"`
	Aliases    []string `json:"aliases,omitempty"`
	Build      string   `json:"build,omitempty"`
	Format     string   `json:"format,omitempty"`
	Test       string   `json:"test,omitempty"`
	Lint       string   `json:"lint,omitempty"`
	Bench      string   `json:"bench,omitempty"`
}

// builtinLanguages decodes the embedded table on first use, so commands that
// never look at languages (help, hook) pay nothing at start.
var builtinLanguages = sync.OnceValues(func() ([]LanguageSpec, error) {
	list, err := decodeLanguages(languageData)
	if err != nil {
		return nil, fmt.Errorf("decode embedded languages: %w", err)
	}
	return list, nil
})

func (l LanguageSpec) summary() Language {
	var marker string
	if len(l.Markers) > 0 {
		marker = l.Markers[0]
	}
	return Language{l.Name, marker, l.Test, l.Format}
}

// Languages lists the built-in languages. The embedded table is checked by a
// test, so a decode failure yields an empty list rather than an error here.
func Languages() []Language {
	builtin, _ := builtinLanguages() // the error reaches callers that can return it, such as registry
	out := make([]Language, 0, len(builtin))
	for _, l := range builtin {
		out = append(out, l.summary())
	}
	return out
}

func LanguageRegistry(dir string) ([]LanguageSpec, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	return registry(dir, findWorktree(dir))
}

func registry(dir, worktree string) ([]LanguageSpec, error) {
	builtin, err := builtinLanguages()
	if err != nil {
		return nil, err
	}
	out := make([]LanguageSpec, 0, len(builtin))
	for _, l := range builtin {
		l.Markers, l.Extensions, l.Aliases = slices.Clone(l.Markers), slices.Clone(l.Extensions), slices.Clone(l.Aliases)
		out = append(out, l)
	}
	paths := []string{dir}
	if worktree != dir {
		paths = []string{worktree, dir}
	}
	for _, path := range paths {
		root, err := os.OpenRoot(path)
		if err != nil {
			return nil, err
		}
		local, _, err := readLanguages(root)
		root.Close()
		if err != nil {
			return nil, err
		}
		out = mergeLanguages(out, local)
	}
	if err := validateLanguages(out); err != nil {
		return nil, err
	}
	return out, nil
}

func LanguageByName(dir, name string) (LanguageSpec, error) {
	list, err := LanguageRegistry(dir)
	if err != nil {
		return LanguageSpec{}, err
	}
	for _, l := range list {
		if matchesLanguage(l, name) {
			return l, nil
		}
	}
	return LanguageSpec{}, fmt.Errorf("unknown language %q", name)
}

func matchesLanguage(l LanguageSpec, name string) bool {
	return strings.EqualFold(l.Name, name) || slices.ContainsFunc(l.Aliases, func(alias string) bool {
		return strings.EqualFold(alias, name)
	})
}

func RegisterLanguage(dir string, spec LanguageSpec) error {
	return RegisterLanguageContext(context.Background(), dir, spec)
}

func RegisterLanguageContext(ctx context.Context, dir string, spec LanguageSpec) error {
	if err := validateLanguages([]LanguageSpec{spec}); err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	lock, err := lockProject(ctx, root, "languages")
	if err != nil {
		return err
	}
	defer lock.Close()
	local, previous, err := readLanguages(root)
	if err != nil {
		return err
	}
	resolved, err := LanguageRegistry(dir)
	if err != nil {
		return err
	}
	if err := validateLanguages(mergeLanguages(resolved, []LanguageSpec{spec})); err != nil {
		return err
	}
	data, err := json.MarshalIndent(mergeLanguages(local, []LanguageSpec{spec}), "", "  ")
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := ensureProjectMetadata(root); err != nil {
		return err
	}
	return replaceProjectFile(root, languagePath, previous, append(data, '\n'))
}

func readLanguages(root *os.Root) ([]LanguageSpec, fileSnapshot, error) {
	prev, err := readProjectFile(root, languagePath)
	if err != nil || prev.info == nil {
		return nil, prev, err
	}
	list, err := decodeLanguages(prev.data)
	if err != nil {
		err = fmt.Errorf("%s: %w", filepath.Join(root.Name(), languagePath), err)
	}
	return list, prev, err
}

func decodeLanguages(data []byte) ([]LanguageSpec, error) {
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	var list []LanguageSpec
	if err := d.Decode(&list); err != nil {
		return nil, err
	}
	if d.Decode(new(json.RawMessage)) != io.EOF {
		return nil, errors.New("expected one language array")
	}
	return list, validateLanguages(list)
}

func validateLanguages(list []LanguageSpec) error {
	names := make(map[string]string)
	for _, l := range list {
		for _, name := range append([]string{l.Name}, l.Aliases...) {
			if name == "" || strings.TrimSpace(name) != name || !safeLine(name) || strings.ContainsRune(name, ',') {
				return fmt.Errorf("invalid language name or alias %q", name)
			}
			key := strings.ToLower(name)
			if owner, exists := names[key]; exists {
				return fmt.Errorf("language name or alias %q is already used by %s", name, owner)
			}
			names[key] = l.Name
		}
		for _, marker := range l.Markers {
			if _, err := filepath.Match(marker, ""); err != nil || marker == "" || marker == "." || marker == ".." ||
				strings.ContainsAny(marker, `/\:`) || !safeLine(marker) {
				return failure.Newf(fmt.Sprintf("invalid %s marker %q", l.Name, marker), "a marker is a file name or a glob, without a path").WithHint("a name such as go.mod or *.csproj")
			}
		}
		for _, ext := range l.Extensions {
			if len(ext) < 2 || ext[0] != '.' || strings.ContainsAny(ext, `/\:`) || !safeLine(ext) {
				return fmt.Errorf("invalid %s extension %q", l.Name, ext)
			}
		}
		for _, command := range []string{l.Build, l.Format, l.Test, l.Lint, l.Bench} {
			if !safeLine(command) {
				return fmt.Errorf("%s commands must fit on one line without a marker", l.Name)
			}
		}
	}
	return nil
}

func mergeLanguages(base, override []LanguageSpec) []LanguageSpec {
	out := slices.Clone(base)
	for _, spec := range override {
		i := slices.IndexFunc(out, func(l LanguageSpec) bool { return strings.EqualFold(l.Name, spec.Name) })
		if i >= 0 {
			out[i] = spec
		} else {
			out = append(out, spec)
		}
	}
	return out
}

func safeLine(s string) bool {
	return utf8.ValidString(s) && !strings.Contains(s, "<!--") && !strings.ContainsFunc(s, func(r rune) bool {
		return !unicode.IsPrint(r)
	})
}
