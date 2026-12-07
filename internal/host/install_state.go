package host

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"agenttricks/internal/filelock"
)

func existingDirectory(path string) (string, string, error) {
	for {
		info, err := os.Lstat(path)
		if err == nil {
			if !info.IsDir() {
				return "", "", fmt.Errorf("expected an integration directory at %s", path)
			}
			canonical, err := filepath.EvalSymlinks(path)
			return path, canonical, err
		}
		if !errors.Is(err, os.ErrNotExist) || filepath.Dir(path) == path {
			return "", "", err
		}
		path = filepath.Dir(path)
	}
}

func refreshIntegrationPaths(resolve func() (integration, error), before integration) (integration, error) {
	p, err := resolve()
	if err != nil {
		return integration{}, err
	}
	if filepath.Join(before.canonical, before.skill) != filepath.Join(p.canonical, p.skill) {
		return integration{}, errors.New("native integration location changed while acquiring its lock")
	}
	return p, nil
}

func integrationKey(p integration, host string) string {
	skill := p.skill
	if p.legacySkill != "" {
		skill = p.legacySkill
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(host+"\x00"+filepath.Join(p.canonical, skill))))
}

func integrationPresent(p integration, host string) (bool, error) {
	root, err := os.OpenRoot(p.base)
	if err == nil {
		defer root.Close()
		if _, err := integrationFile(root, p.manifest); !errors.Is(err, os.ErrNotExist) {
			return err == nil, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	dir, err := IntegrationStateDir()
	if err != nil {
		return false, err
	}
	for _, name := range []string{integrationKey(p, host) + ".json", locationName(p, host)} {
		_, err := os.Lstat(filepath.Join(dir, name))
		if !errors.Is(err, os.ErrNotExist) {
			return err == nil, err
		}
	}
	legacy, err := legacyJournal(p, host)
	return legacy != nil, err
}

func lockIntegration(p integration, host string) (*os.Root, string, func(), error) {
	_ = migrateLegacyState() // best effort: old state is still found through each integration's own receipt
	dir, err := IntegrationStateDir()
	if err != nil {
		return nil, "", nil, err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, "", nil, err
	}
	state, err := os.OpenRoot(dir)
	if err != nil {
		return nil, "", nil, err
	}
	key := integrationKey(p, host)
	lock, err := filelock.AcquireRoot(state, key+".lock")
	if err != nil {
		state.Close()
		return nil, "", nil, err
	}
	return state, key + ".json", func() {
		lock.Close()
		state.Close()
	}, nil
}

func integrationReceipt(nativeRoot, state *os.Root, pending string, p integration, host string) (*installation, bool, error) {
	native, err := readInstallation(nativeRoot, p, host)
	if err != nil {
		return nil, false, err
	}
	journal, err := pendingIntegration(state, pending, p, host)
	if err != nil {
		return nil, native != nil, err
	}
	if journal != nil {
		if native != nil && (native.Stage != journal.Stage || !maps.Equal(native.SHA256, journal.SHA256)) {
			return nil, true, fmt.Errorf("integration ownership records disagree at %s", filepath.Join(p.base, p.manifest))
		}
		return journal, native != nil, nil
	}
	if native == nil {
		journal, err := legacyJournal(p, host)
		return journal, false, err
	}
	return native, true, nil
}

func pendingIntegration(state *os.Root, pending string, p integration, host string) (*installation, error) {
	if state != nil {
		return readReceipt(state, pending, p, host)
	}
	dir, err := IntegrationStateDir()
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return readReceipt(root, integrationKey(p, host)+".json", p, host)
}

func legacyJournal(p integration, host string) (*installation, error) {
	root, path, err := openLegacyJournal(p, host)
	if root == nil {
		return nil, err
	}
	defer root.Close()
	return readReceipt(root, path, p, host)
}

func openLegacyJournal(p integration, host string) (*os.Root, string, error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return nil, "", nil
	}
	root, err := os.OpenRoot(filepath.Join(cache, "ax", "harness-integrations"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, "", nil
	}
	return root, integrationKey(p, host) + ".json", err
}

func clearIntegrationJournal(state *os.Root, pending string, p integration, host string) error {
	if err := removeIfPresent(state, pending); err != nil {
		return err
	}
	root, path, err := openLegacyJournal(p, host)
	if root == nil {
		return err
	}
	defer root.Close()
	legacy, err := readReceipt(root, path, p, host)
	if err != nil || legacy == nil {
		return nil
	}
	return removeIfPresent(root, path)
}

func writeReceipt(root *os.Root, path string, receipt installation, stage string) error {
	data, err := json.Marshal(receipt)
	if err != nil {
		return err
	}
	return writeIntegrationState(root, path, string(data)+"\n", stage)
}

func writeIntegrationState(root *os.Root, path, data, stage string) error {
	temp, err := stageFile(root, path, data, stage)
	if err != nil {
		return err
	}
	defer root.Remove(temp)
	return root.Rename(temp, path)
}

func validReceipt(p integration, m *installation) bool {
	if _, ok := m.SHA256[p.receiptKeys[p.skill]]; !ok {
		return false
	}
	remaining := len(m.SHA256)
	var paths []string
	for path, key := range p.receiptKeys {
		if digest, ok := m.SHA256[key]; ok {
			data, err := hex.DecodeString(digest)
			if err != nil || len(data) != sha256.Size {
				return false
			}
			remaining--
			paths = append(paths, filepath.Join(p.canonical, path))
		}
	}
	if remaining != 0 {
		return false
	}
	if m.Stage == "" {
		return len(m.Dirs) == 0
	}
	if data, err := hex.DecodeString(m.Stage); err != nil || len(data) != 8 {
		return false
	}
	for _, dir := range m.Dirs {
		if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir || filepath.Dir(dir) == dir {
			return false
		}
		if !slices.ContainsFunc(paths, func(path string) bool { return below(path, dir) }) {
			return false
		}
	}
	return true
}

func below(path, dir string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != "." && filepath.IsLocal(rel)
}

func absentParents(root *os.Root, p integration, files []string) ([]string, error) {
	missing := make(map[string]bool)
	for _, path := range files {
		for dir := filepath.Dir(path); dir != "."; dir = filepath.Dir(dir) {
			info, err := root.Lstat(dir)
			if errors.Is(err, os.ErrNotExist) {
				missing[filepath.Join(p.canonical, dir)] = true
				continue
			}
			if err != nil {
				return nil, err
			}
			if !info.IsDir() {
				return nil, fmt.Errorf("expected an integration directory at %s", filepath.Join(root.Name(), dir))
			}
			break
		}
	}
	return slices.Sorted(maps.Keys(missing)), nil
}

func removeCreatedDirectories(dirs []string) error {
	if len(dirs) == 0 {
		return nil
	}
	anchor := filepath.Dir(dirs[0])
	for _, dir := range dirs[1:] {
		for !below(dir, anchor) {
			parent := filepath.Dir(anchor)
			if parent == anchor {
				return fmt.Errorf("created directories %s and %s share no parent", dirs[0], dir)
			}
			anchor = parent
		}
	}
	base, canonical, err := existingDirectory(anchor)
	if err != nil {
		return err
	}
	if base != canonical {
		return fmt.Errorf("integration directory moved through a symbolic link at %s", base)
	}
	root, err := os.OpenRoot(base)
	if err != nil {
		return err
	}
	defer root.Close()
	dirs = slices.Clone(dirs)
	slices.Sort(dirs)
	for _, dir := range slices.Backward(dirs) {
		rel, err := filepath.Rel(base, dir)
		if err != nil {
			return err
		}
		if err := removeEmptyDirectory(root, rel); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

func removeEmptyDirectory(root *os.Root, path string) error {
	if err := ensureDir(root, path, false); err != nil {
		return err
	}
	f, err := root.Open(path)
	if err != nil {
		return err
	}
	entries, err := f.Readdirnames(1)
	if closeErr := f.Close(); closeErr != nil {
		return closeErr
	}
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	if len(entries) == 0 {
		return root.Remove(path)
	}
	return nil
}

func removeIfPresent(root *os.Root, path string) error {
	err := root.Remove(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func stageID() (string, error) {
	var random [8]byte
	_, err := rand.Read(random[:])
	return hex.EncodeToString(random[:]), err
}

func stagePath(target, id string) string {
	parent, file := filepath.Split(target)
	return filepath.Join(parent, strings.Join([]string{".ax-stage", id, file}, "-"))
}

func removeStage(root *os.Root, path string) error {
	info, err := integrationFile(root, path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("kept unexpected integration staging file at %s", filepath.Join(root.Name(), path))
	}
	return removeIfPresent(root, path)
}

func clearStages(root *os.Root, p integration, id string) error {
	if id == "" {
		return nil
	}
	var failures []error
	for path := range p.receiptKeys {
		if err := removeStage(root, stagePath(path, id)); err != nil {
			failures = append(failures, err)
		}
	}
	if err := removeStage(root, stagePath(p.manifest, id)); err != nil {
		failures = append(failures, err)
	}
	return errors.Join(failures...)
}
