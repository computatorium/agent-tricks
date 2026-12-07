package host

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"agenttricks/internal/hook"
)

// object is a JSON object that keeps its keys in file order and its values verbatim.
type object struct {
	keys []string
	vals map[string]json.RawMessage
}

func newObject() *object { return &object{vals: map[string]json.RawMessage{}} }

// parseObject reads a JSON object; null counts as an empty one.
func parseObject(data []byte) (*object, error) {
	obj := newObject()
	if string(bytes.TrimSpace(data)) == "null" {
		return obj, nil
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	if tok, err := dec.Token(); err != nil {
		return nil, err
	} else if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return nil, errors.New("expected a JSON object")
	}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		key, _ := tok.(string)
		if _, exists := obj.get(key); exists {
			return nil, fmt.Errorf("duplicate JSON member %q", key)
		}
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return nil, err
		}
		obj.set(key, raw)
	}
	if _, err := dec.Token(); err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("unexpected data after the JSON object")
	}
	return obj, nil
}

func (o *object) get(key string) (json.RawMessage, bool) {
	raw, ok := o.vals[key]
	return raw, ok
}

func (o *object) set(key string, raw json.RawMessage) {
	if _, ok := o.vals[key]; !ok {
		o.keys = append(o.keys, key)
	}
	o.vals[key] = raw
}

func (o *object) delete(key string) {
	if _, ok := o.vals[key]; ok {
		delete(o.vals, key)
		o.keys = slices.DeleteFunc(o.keys, func(k string) bool { return k == key })
	}
}

func (o *object) compact() ([]byte, error) {
	var out bytes.Buffer
	out.WriteByte('{')
	for i, key := range o.keys {
		if i > 0 {
			out.WriteByte(',')
		}
		name, err := marshalPlain(key)
		if err != nil {
			return nil, err
		}
		out.Write(name)
		out.WriteByte(':')
		if err := json.Compact(&out, o.vals[key]); err != nil {
			return nil, err
		}
	}
	out.WriteByte('}')
	return out.Bytes(), nil
}

// marshalPlain encodes v without HTML escaping, so && stays &&.
func marshalPlain(v any) ([]byte, error) {
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(out.Bytes(), "\n"), nil
}

// docStyle is how the user's file was laid out, so the rewrite matches it.
type docStyle struct {
	indent  string
	compact bool
	newline bool
}

func detectStyle(data []byte) docStyle {
	style := docStyle{indent: "  ", newline: true}
	text := string(data)
	if strings.TrimSpace(text) == "" {
		return style
	}
	style.newline = strings.HasSuffix(text, "\n")
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	if len(lines) == 1 {
		style.compact = true
		return style
	}
	for _, line := range lines[1:] {
		trimmed := strings.TrimLeft(line, " \t")
		if trimmed != "" && len(trimmed) < len(line) {
			style.indent = line[:len(line)-len(trimmed)]
			break
		}
	}
	return style
}

// hookDocument is a harness hook file with unrelated content kept verbatim and in order.
type hookDocument struct {
	top   *object
	hooks *object
	style docStyle
}

func parseHookDocument(data []byte, path string) (*hookDocument, error) {
	doc := &hookDocument{top: newObject(), hooks: newObject(), style: detectStyle(data)}
	if len(bytes.TrimSpace(data)) == 0 {
		return doc, nil
	}
	var err error
	if doc.top, err = parseObject(data); err != nil {
		return nil, fmt.Errorf("read %s: %w; ax leaves a file it cannot parse alone", path, err)
	}
	if raw, ok := doc.top.get("hooks"); ok {
		if doc.hooks, err = parseObject(raw); err != nil {
			return nil, fmt.Errorf("read hooks in %s: %w; ax leaves a file it cannot parse alone", path, err)
		}
	}
	return doc, nil
}

func (d *hookDocument) encode() ([]byte, error) {
	if len(d.hooks.keys) == 0 {
		d.top.delete("hooks")
	} else {
		raw, err := d.hooks.compact()
		if err != nil {
			return nil, err
		}
		d.top.set("hooks", raw)
	}
	data, err := d.top.compact()
	if err != nil {
		return nil, err
	}
	if !d.style.compact {
		var out bytes.Buffer
		if err := json.Indent(&out, data, "", d.style.indent); err != nil {
			return nil, err
		}
		data = out.Bytes()
	}
	if d.style.newline {
		data = append(data, '\n')
	}
	return data, nil
}

type hookEntry struct {
	Managed    bool   `json:"axManaged,omitempty"`
	Type       string `json:"type,omitempty"`
	Command    string `json:"command,omitempty"`
	PowerShell string `json:"powershell,omitempty"`
	Timeout    int    `json:"timeout,omitempty"`
	TimeoutSec int    `json:"timeoutSec,omitempty"`
}

// groups returns the matcher groups (or flat entries) stored under a native event name, verbatim.
func (d *hookDocument) groups(native string) ([]json.RawMessage, error) {
	var groups []json.RawMessage
	if raw, ok := d.hooks.get(native); ok {
		if err := json.Unmarshal(raw, &groups); err != nil {
			return nil, fmt.Errorf("read %s hooks: %w", native, err)
		}
	}
	return groups, nil
}

func (d *hookDocument) setGroups(native string, groups []json.RawMessage) error {
	if len(groups) == 0 {
		d.hooks.delete(native)
		return nil
	}
	raw, err := json.Marshal(groups)
	d.hooks.set(native, raw)
	return err
}

// commandsOf lists the commands in one group in either layout.
func commandsOf(layout hookLayout, group json.RawMessage) ([]hookEntry, error) {
	if layout == flatEntries {
		var entry hookEntry
		err := json.Unmarshal(group, &entry)
		return []hookEntry{entry}, err
	}
	var inner struct {
		Hooks []hookEntry `json:"hooks"`
	}
	err := json.Unmarshal(group, &inner)
	return inner.Hooks, err
}

func newGroup(spec hookSpec, command string) (json.RawMessage, error) {
	hook := hookEntry{Managed: spec.extension, Type: "command", Command: command, Timeout: hookTimeoutSeconds}
	if spec.powershell {
		hook = hookEntry{Type: "command", PowerShell: command, TimeoutSec: hookTimeoutSeconds}
	}
	entry, err := marshalPlain(hook)
	if err != nil {
		return nil, err
	}
	if spec.layout == flatEntries {
		return entry, nil
	}
	return json.RawMessage(`{"hooks":[` + string(entry) + `]}`), nil
}

func (d *hookDocument) installed(spec hookSpec) ([]hook.Event, error) {
	var found []hook.Event
	for _, native := range d.hooks.keys {
		event, ok := spec.event(native)
		if !ok {
			continue
		}
		groups, err := d.groups(native)
		if err != nil {
			return nil, err
		}
		if ownedHookGroup(groups, spec, event) >= 0 {
			found = append(found, event)
		}
	}
	return inOrder(found), nil
}

func (d *hookDocument) add(spec hookSpec, event hook.Event, command string) error {
	native := spec.native[event]
	groups, err := d.groups(native)
	if err != nil {
		return err
	}
	group, err := newGroup(spec, command)
	if err != nil {
		return err
	}
	return d.setGroups(native, append(groups, group))
}

// remove deletes ax's entries for host and returns the events it removed.
func (d *hookDocument) remove(spec hookSpec) ([]hook.Event, error) {
	var removed []hook.Event
	for _, native := range slices.Clone(d.hooks.keys) {
		event, ok := spec.event(native)
		if !ok {
			continue
		}
		groups, err := d.groups(native)
		if err != nil {
			return nil, err
		}
		index := ownedHookGroup(groups, spec, event)
		if index < 0 {
			continue
		}
		removed = append(removed, event)
		if err := d.setGroups(native, slices.Delete(groups, index, index+1)); err != nil {
			return nil, err
		}
	}
	return inOrder(removed), nil
}

// inOrder sorts events into the canonical order of hook.Events and drops repeats.
func inOrder(events []hook.Event) []hook.Event {
	all := hook.Events()
	slices.SortFunc(events, func(a, b hook.Event) int { return slices.Index(all, a) - slices.Index(all, b) })
	return slices.Compact(events)
}

func digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func readHookFile(path string) ([]byte, os.FileMode, bool, error) {
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, 0600, false, nil
	}
	if err != nil {
		return nil, 0, false, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxHookFile {
		return nil, 0, false, fmt.Errorf("%s is not a regular file under 1 MiB; ax leaves it alone", path)
	}
	data, err := os.ReadFile(path)
	return data, info.Mode().Perm(), true, err
}
