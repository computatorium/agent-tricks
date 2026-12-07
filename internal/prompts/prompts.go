package prompts

import (
	"agenttricks/internal/failure"
	_ "embed"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"

	"agenttricks/internal/settings"
)

//go:embed defaults.json
var data []byte

type Entry struct {
	Text   string `json:"text"`
	Source string `json:"source"`
}

type Set map[string]Entry

// loadDefaults decodes the embedded prompts on first use, so commands that never
// build a prompt (help, hook) pay nothing at startup. TestEmbeddedDefaultsDecode
// proves the data is valid, so a failure here means a corrupt binary.
var loadDefaults = sync.OnceValues(func() (Set, error) {
	var texts map[string]string
	if err := json.Unmarshal(data, &texts); err != nil {
		return nil, fmt.Errorf("decode built-in prompts: %w", err)
	}
	set := make(Set, len(texts))
	for key, text := range texts {
		set[key] = Entry{text, "built-in"}
	}
	return set, nil
})

// Defaults returns a copy of the built-in prompts.
func Defaults() Set {
	set, _ := loadDefaults() // an error leaves the set empty; Load reports it
	return maps.Clone(set)
}

func (s Set) Keys() []string { return slices.Sorted(maps.Keys(s)) }

func (s Set) Get(key string) Entry {
	if s == nil {
		set, _ := loadDefaults() // see Defaults
		return set[key]
	}
	return s[key]
}

func WorkflowKey(name string) string { return "workflow." + settings.WorkflowName(name) }

func LanguageKey(name string) string {
	return "language." + strings.ToLower(strings.TrimSpace(name))
}

func Validate(key string) error {
	if set, _ := loadDefaults(); set != nil { // see Defaults
		if _, ok := set[key]; ok {
			return nil
		}
	}
	group, name, ok := strings.Cut(key, ".")
	if ok && (group == "workflow" || group == "language") && validName(name) {
		if group == "workflow" && key != WorkflowKey(name) {
			return fmt.Errorf("use canonical prompt key %s", WorkflowKey(name))
		}
		return nil
	}
	return failure.New(fmt.Sprintf("unknown prompt %q", key), "no prompt has that key, and it is not workflow.NAME or language.NAME").Misuse().WithHint("ax prompt list")
}

func validName(name string) bool {
	if name == "" || len(name) > 100 || strings.TrimSpace(name) != name {
		return false
	}
	for _, r := range name {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || strings.ContainsRune("-_+#. ", r)) {
			return false
		}
	}
	return name[0] >= 'a' && name[0] <= 'z' || name[0] >= '0' && name[0] <= '9'
}
