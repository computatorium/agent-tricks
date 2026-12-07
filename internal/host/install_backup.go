package host

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
)

// IntegrationBackup records a bundle's owned bytes before setup changes it.
// A valid receipt can describe a partially installed bundle.
type IntegrationBackup struct {
	Location   IntegrationLocation `json:"location"`
	Receipt    installation        `json:"receipt"`
	RawReceipt []byte              `json:"receipt_bytes"`
	Files      map[string][]byte   `json:"files"`
}

func (l IntegrationLocation) Backup() (*IntegrationBackup, error) {
	a, p, err := l.resolve()
	if err != nil {
		return nil, err
	}
	if present, err := integrationPresent(p, a.Name); !present || err != nil {
		return nil, err
	}
	state, pending, unlock, err := lockIntegration(p, a.Name)
	if err != nil {
		return nil, err
	}
	defer unlock()
	p, err = refreshIntegrationPaths(l.paths, p)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(p.base)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	receipt, native, err := integrationReceipt(root, state, pending, p, a.Name)
	if err != nil || !native {
		return nil, err
	}
	rawReceipt, err := readIntegrationFile(root, p.manifest)
	if err != nil {
		return nil, err
	}
	backup := &IntegrationBackup{Location: l, Receipt: *receipt, RawReceipt: rawReceipt, Files: make(map[string][]byte, len(p.files))}
	for path, key := range p.receiptKeys {
		content, err := readIntegrationFile(root, path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if integrationDigest(content) != receipt.SHA256[key] {
			return nil, fmt.Errorf("integration file has been modified or is unmanaged at %s", filepath.Join(p.base, path))
		}
		backup.Files[key] = content
	}
	return backup, backup.validate(p)
}

func readIntegrationFile(root *os.Root, path string) ([]byte, error) {
	info, err := integrationFile(root, path)
	if err != nil {
		return nil, err
	}
	f, err := openRegular(root, path, info)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(f)
}

func integrationDigest(content []byte) string {
	return fmt.Sprintf("%x", sha256.Sum256(content))
}

func sameInstallation(a, b *installation) bool {
	return a != nil && b != nil && a.Stage == b.Stage && maps.Equal(a.SHA256, b.SHA256)
}

func (b *IntegrationBackup) validate(p integration) error {
	var receipt installation
	if b.Receipt.Host != b.Location.Host || !validReceipt(p, &b.Receipt) ||
		json.Unmarshal(b.RawReceipt, &receipt) != nil || receipt.Host != b.Location.Host ||
		p.legacySkill != "" && !normalizeAGYReceipt(p, &receipt) ||
		!validReceipt(p, &receipt) || !sameInstallation(&b.Receipt, &receipt) {
		return fmt.Errorf("invalid backup receipt for %s", b.Location.Dir)
	}
	for key, content := range b.Files {
		if integrationDigest(content) != b.Receipt.SHA256[key] {
			return fmt.Errorf("invalid backup asset %q for %s", key, b.Location.Dir)
		}
	}
	return nil
}

func (b *IntegrationBackup) checkCurrent(root *os.Root, p integration, current *installation) error {
	if err := b.validate(p); err != nil {
		return err
	}
	if !sameInstallation(&b.Receipt, current) || !slices.Equal(b.Receipt.Dirs, current.Dirs) {
		return fmt.Errorf("integration changed before update at %s", b.Location.Dir)
	}
	receipt, err := readIntegrationFile(root, p.manifest)
	if err != nil {
		return err
	}
	if !bytes.Equal(receipt, b.RawReceipt) {
		return fmt.Errorf("integration receipt changed before update at %s", b.Location.Dir)
	}
	for path, key := range p.receiptKeys {
		before, present := b.Files[key]
		content, err := readIntegrationFile(root, path)
		if !present && errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if !present || !bytes.Equal(content, before) {
			return fmt.Errorf("integration file changed before update at %s", filepath.Join(p.base, path))
		}
	}
	return nil
}

func (b *IntegrationBackup) Replacement() (IntegrationLocation, error) {
	p, err := b.Location.paths()
	if err != nil {
		return IntegrationLocation{}, err
	}
	if p.skill == p.legacySkill {
		gemini := filepath.Dir(filepath.Dir(b.Location.Dir))
		return IntegrationLocation{Host: b.Location.Host, Dir: filepath.Join(gemini, "config", "skills")}, nil
	}
	return b.Location, nil
}

// Remove checks that the original bundle still matches the backup. It calls prepare
// with the native lock held, immediately before removing any owned files.
func (b *IntegrationBackup) Remove(prepare func() error) error {
	a, p, err := b.Location.resolve()
	if err != nil {
		return err
	}
	_, err = removeIntegration(a, p, b.Location.paths, integrationRemoval{backup: b, prepare: prepare})
	return err
}

func (b *IntegrationBackup) Restore() error {
	a, p, err := b.Location.resolve()
	if err != nil {
		return err
	}
	if err = b.validate(p); err != nil {
		return err
	}
	state, pending, unlock, err := lockIntegration(p, a.Name)
	if err != nil {
		return err
	}
	defer unlock()
	p, err = refreshIntegrationPaths(b.Location.paths, p)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(p.base)
	if err != nil {
		return err
	}
	defer root.Close()
	installed, _, err := integrationReceipt(root, state, pending, p, a.Name)
	if err != nil {
		return err
	}
	if installed != nil && !sameInstallation(installed, &b.Receipt) {
		return nil
	}

	files := map[string]string{p.manifest: string(b.RawReceipt)}
	for path, key := range p.receiptKeys {
		if contents, ok := b.Files[key]; ok {
			files[path] = string(contents)
		}
	}
	missing, err := missingBackupFiles(root, p, files)
	if err != nil {
		return err
	}
	p.files = files
	if a.envSkillDir != nil {
		if err := rememberIntegration(state, p, a.Name); err != nil {
			return err
		}
	}
	if b.Receipt.Stage != "" {
		if err := writeReceipt(state, pending, b.Receipt, ""); err != nil {
			return err
		}
	}
	if _, err := publish(root, p, missing, b.Receipt.Stage); err != nil {
		return err
	}
	if err := clearStages(root, p, b.Receipt.Stage); err != nil {
		return err
	}
	return clearIntegrationJournal(state, pending, p, a.Name)
}

// missingBackupFiles lists the backed-up files that are gone and fails if any that remain
// differ from the backup, because restoring must not overwrite the user's changes.
func missingBackupFiles(root *os.Root, p integration, files map[string]string) ([]string, error) {
	var missing []string
	for _, path := range slices.Sorted(maps.Keys(files)) {
		current, err := readIntegrationFile(root, path)
		if errors.Is(err, os.ErrNotExist) {
			missing = append(missing, path)
			continue
		}
		if err != nil {
			return nil, err
		}
		if !bytes.Equal(current, []byte(files[path])) {
			return nil, fmt.Errorf("kept changed integration file at %s", filepath.Join(p.base, path))
		}
	}
	return missing, nil
}
