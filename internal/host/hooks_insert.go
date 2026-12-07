package host

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"

	"agenttricks/internal/hook"
)

// hookInsertion records only the span added by ax. Null is the only JSON
// value an insertion can replace. All user values stay in the harness file.
type hookInsertion struct {
	At     int  `json:"at"`
	Length int  `json:"length"`
	Null   bool `json:"null,omitempty"`
}

func (e hookInsertion) undo(data []byte) ([]byte, error) {
	if e.At < 0 || e.Length < 0 || e.At > len(data) || e.Length > len(data)-e.At {
		return nil, fmt.Errorf("invalid hook insertion at byte %d", e.At)
	}
	var original []byte
	if e.Null {
		original = []byte("null")
	}
	return slices.Replace(data, e.At, e.At+e.Length, original...), nil
}

// insertHookJSON descends through the existing object to append a member or array item.
// It inserts immediately after the last item, preserving the closing delimiter and its whitespace.
func insertHookJSON(data []byte, path []string, value []byte, style docStyle) ([]byte, hookInsertion, error) {
	// A hook entry appends to an event array. A single key (version) is a scalar.
	member := value
	if len(path) > 1 {
		member = append(append([]byte{'['}, value...), ']')
	}
	base, raw := 0, data
	for depth := 0; ; depth++ {
		start := len(raw) - len(bytes.TrimLeft(raw, " \r\n\t"))
		content := bytes.TrimSpace(raw)
		if len(content) == 0 || string(content) == "null" {
			add := nestedHookJSON(path, member)
			return spliceHookJSON(data, base+start, len(content), add)
		}
		dec := json.NewDecoder(bytes.NewReader(raw))
		if _, err := dec.Token(); err != nil {
			return nil, hookInsertion{}, err
		}
		end := int(dec.InputOffset())
		count := 0
		found := false
		for dec.More() {
			var key any
			var err error
			if len(path) > 0 {
				key, err = dec.Token()
				if err != nil {
					return nil, hookInsertion{}, err
				}
			}
			var item json.RawMessage
			if err := dec.Decode(&item); err != nil {
				return nil, hookInsertion{}, err
			}
			end = int(dec.InputOffset())
			count++
			if len(path) > 0 && key == path[0] {
				base += end - len(item)
				raw, path, found = item, path[1:], true
				break
			}
		}
		if found {
			continue
		}
		var add []byte
		if count > 0 {
			add = append(add, ',')
		}
		if !style.compact {
			add = append(add, '\n')
			add = append(add, strings.Repeat(style.indent, depth+1)...)
		}
		if len(path) > 0 {
			name, _ := json.Marshal(path[0]) // keys come from the hook spec
			add = append(add, name...)
			add = append(add, ':')
			if !style.compact {
				add = append(add, ' ')
			}
			add = append(add, nestedHookJSON(path[1:], member)...)
		} else {
			add = append(add, value...)
		}
		return spliceHookJSON(data, base+end, 0, add)
	}
}

func nestedHookJSON(path []string, value []byte) []byte {
	if len(path) == 0 {
		return value
	}
	key, _ := json.Marshal(path[0])
	return []byte("{" + string(key) + ":" + string(nestedHookJSON(path[1:], value)) + "}")
}

func spliceHookJSON(data []byte, at, removed int, added []byte) ([]byte, hookInsertion, error) {
	e := hookInsertion{At: at, Length: len(added), Null: removed != 0}
	return slices.Replace(data, at, at+removed, added...), e, nil
}

func buildHookWrite(spec hookSpec, doc *hookDocument, path string, data []byte, mode os.FileMode, existed bool, added []hook.Event) (hookFileWrite, error) {
	after := slices.Clone(data)
	var edits []hookInsertion
	owned := make(map[string]hookGroupRecord)
	for _, event := range added {
		native := spec.native[event]
		groups, err := doc.groups(native)
		if err != nil {
			return hookFileWrite{}, err
		}
		group := groups[len(groups)-1]
		owned[native] = recordHookGroup(groups, group)
		var edit hookInsertion
		after, edit, err = insertHookJSON(after, []string{"hooks", native}, group, doc.style)
		if err != nil {
			return hookFileWrite{}, err
		}
		edits = append(edits, edit)
	}
	_, hasVersion := doc.top.get("version")
	addedVersion := spec.layout == flatEntries && !hasVersion
	if addedVersion {
		var err error
		var edit hookInsertion
		after, edit, err = insertHookJSON(after, []string{"version"}, []byte("1"), doc.style)
		if err != nil {
			return hookFileWrite{}, err
		}
		edits = append(edits, edit)
	}
	return hookFileWrite{path: path, before: data, after: after, edits: edits, groups: owned, mode: mode, existed: existed, addedVersion: addedVersion}, nil
}
