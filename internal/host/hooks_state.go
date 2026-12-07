package host

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"agenttricks/internal/filelock"
)

// hookFileRecord is what one InstallHooks left in one hook file.
type hookFileRecord struct {
	Path     string                     `json:"path,omitempty"`
	Existed  bool                       `json:"existed,omitempty"`
	Groups   map[string]hookGroupRecord `json:"groups"`
	Edits    []hookInsertion            `json:"insertions,omitempty"`
	Original []byte                     `json:"original,omitempty"`
	Mode     uint32                     `json:"mode,omitempty"`
	After    string                     `json:"after_sha256,omitempty"`
	Events   []string                   `json:"events,omitempty"`
	// Dirs are the directories InstallHooks created, parents first.
	Dirs []string `json:"created_directories,omitempty"`
	// Edited is true when the user changed the file between installs: the recorded original is
	// stale, so uninstall removes ax's entries and never restores it.
	Edited bool `json:"edited,omitempty"`
	// AddedVersion is true when InstallHooks added the "version" key itself.
	AddedVersion bool `json:"added_version,omitempty"`
}

// hookReceipt records what InstallHooks did so RemoveHooks can undo it, one record per file it
// wrote: the config directory can change between install and uninstall. The embedded record
// is the single-file layout of earlier versions; it is folded into Files when read.
type hookReceipt struct {
	Host string `json:"host"`
	hookFileRecord
	Files []hookFileRecord `json:"files,omitempty"`
}

func (r *hookReceipt) record(path string) *hookFileRecord {
	for i := range r.Files {
		if r.Files[i].Path == path {
			return &r.Files[i]
		}
	}
	return nil
}

func (r *hookReceipt) forget(path string) {
	r.Files = slices.DeleteFunc(r.Files, func(f hookFileRecord) bool { return f.Path == path })
}

func (r hookReceipt) clone() hookReceipt {
	r.hookFileRecord = hookFileRecord{}
	r.Files = slices.Clone(r.Files)
	return r
}

const maxHookFile = 1 << 20

func hookReceiptPath(host string) (string, error) {
	dir, err := IntegrationStateDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "hooks-"+host+".json"), nil
}

func readHookReceipt(host string) (*hookReceipt, error) {
	path, err := hookReceiptPath(host)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var receipt hookReceipt
	if err := json.Unmarshal(data, &receipt); err != nil || receipt.Host != host {
		return nil, fmt.Errorf("invalid hook record at %s; remove it by hand if the hooks are gone", path)
	}
	if receipt.Path != "" {
		receipt.Files = append(receipt.Files, receipt.hookFileRecord)
		receipt.hookFileRecord = hookFileRecord{}
	}
	for _, file := range receipt.Files {
		if !filepath.IsAbs(file.Path) {
			return nil, fmt.Errorf("invalid hook record at %s; remove it by hand if the hooks are gone", path)
		}
	}
	return &receipt, nil
}

func writeHookReceipt(receipt hookReceipt) error {
	path, err := hookReceiptPath(receipt.Host)
	if err != nil {
		return err
	}
	data, err := json.Marshal(receipt)
	if err != nil {
		return err
	}
	return writeFileAtomic(path, append(data, '\n'), 0600)
}

// resolveLink follows a symbolic link at path, including one whose target does not exist yet,
// so a write lands in the target and the link stays in place.
func resolveLink(path string) string {
	for range 40 {
		info, err := os.Lstat(path)
		if err != nil || info.Mode()&os.ModeSymlink == 0 {
			return path
		}
		target, err := os.Readlink(path)
		if err != nil {
			return path
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(path), target)
		}
		path = target
	}
	return path
}

func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	path = resolveLink(path)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	temp, err := os.CreateTemp(filepath.Dir(path), ".ax-stage-*")
	if err != nil {
		return err
	}
	_, writeErr := temp.Write(data)
	err = errors.Join(writeErr, temp.Chmod(mode), temp.Sync(), temp.Close())
	if err == nil {
		err = os.Rename(temp.Name(), path)
	}
	if err != nil {
		return errors.Join(err, os.Remove(temp.Name()))
	}
	return nil
}

func lockHooks(host string) (func(), error) {
	_ = migrateLegacyState()
	dir, err := IntegrationStateDir()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	lock, err := filelock.Acquire(filepath.Join(dir, "hooks-"+host+".lock"))
	if err != nil {
		return nil, err
	}
	return func() { lock.Close() }, nil
}
