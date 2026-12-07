package host

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"agenttricks/internal/hook"
)

// A native event may already have identical user entries. Only the one
// additional occurrence recorded at install belongs to ax.
type hookGroupRecord struct {
	Digest string `json:"sha256"`
	Count  int    `json:"count"`
}

func groupDigest(raw json.RawMessage) string {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var data any
	if dec.Decode(&data) != nil {
		return ""
	}
	normal, err := json.Marshal(data)
	if err != nil {
		return ""
	}
	return digest(normal)
}

func recordHookGroup(groups []json.RawMessage, group json.RawMessage) hookGroupRecord {
	rec := hookGroupRecord{Digest: groupDigest(group)}
	for _, raw := range groups {
		if groupDigest(raw) == rec.Digest {
			rec.Count++
		}
	}
	return rec
}

func ownedHookGroup(groups []json.RawMessage, spec hookSpec, event hook.Event) int {
	if spec.managed == nil {
		return -1
	}
	expected, ok := spec.managed.Groups[spec.native[event]]
	if !ok {
		return -1
	}
	last, count := -1, 0
	for i, group := range groups {
		if groupDigest(group) == expected.Digest {
			last, count = i, count+1
		}
	}
	if count != expected.Count {
		return -1
	}
	return last
}

// Check the condition the extension itself uses. A changed or duplicated active
// entry must be resolved before reporting that forwarding has stopped.
func (d *hookDocument) checkExtensionOwnership(spec hookSpec, host, path string) error {
	if !spec.extension {
		return nil
	}
	for event, native := range spec.native {
		groups, err := d.groups(native)
		if err != nil {
			return err
		}
		owned := ownedHookGroup(groups, spec, event)
		for i, group := range groups {
			var entry hookEntry
			if err := json.Unmarshal(group, &entry); err != nil {
				return err
			}
			if i != owned && entry.Managed && strings.HasSuffix(entry.Command, " hook run "+string(event)+" --host "+host) {
				return fmt.Errorf("cannot identify the managed %s hook in %s: remove the edited or duplicate marked entry, then run ax hook off %s", event, path, host)
			}
		}
	}
	return nil
}
