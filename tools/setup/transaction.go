package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"agenttricks/internal/host"
)

type setupChange struct {
	Target          host.IntegrationLocation `json:"target"`
	Backup          *host.IntegrationBackup  `json:"backup,omitempty"`
	RemovalPrepared bool                     `json:"removal_prepared,omitempty"`
}

type setupTransaction struct {
	Stage         string        `json:"stage"`
	Binary        string        `json:"binary"`
	Candidate     string        `json:"candidate"`
	Digest        string        `json:"candidate_sha256"`
	Changes       []setupChange `json:"changes"`
	Installations int           `json:"installations_started"`
	Ready         bool          `json:"ready"`
}

func applySetup(report *reporter, journal, binary, candidate string, changes []setupChange, install func(host.IntegrationLocation, string) ([]string, error)) error {
	var id [8]byte
	if _, err := rand.Read(id[:]); err != nil {
		return err
	}
	digest, err := binaryDigest(candidate)
	if err != nil {
		return err
	}
	tx := setupTransaction{Stage: hex.EncodeToString(id[:]), Binary: binary, Candidate: candidate, Digest: digest, Changes: changes}
	if err := tx.save(journal); err != nil {
		return err
	}
	fail := func(cause error) error {
		return errors.Join(cause, recoverSetup(journal))
	}
	for i := range tx.Changes {
		change := &tx.Changes[i]
		if change.Backup != nil {
			if err := change.Backup.Remove(func() error {
				change.RemovalPrepared = true
				return tx.save(journal)
			}); err != nil {
				return fail(err)
			}
		}
		tx.Installations = i + 1
		if err := tx.save(journal); err != nil {
			return fail(err)
		}
		var paths []string
		if err := report.step("Installing the "+change.Target.Host+" integration", "", func() (err error) {
			paths, err = install(change.Target, tx.Stage)
			return err
		}); err != nil {
			return fail(err)
		}
		if len(paths) != 0 {
			report.ok(change.Target.Host + "  " + strings.Join(paths, "\n       "))
		}
	}
	tx.Ready = true
	if err := tx.save(journal); err != nil {
		return fail(err)
	}
	if err := replaceBinary(candidate, binary); err != nil {
		return fail(err)
	}
	return os.Remove(journal)
}

func (tx *setupTransaction) save(path string) error {
	temp, err := os.CreateTemp(filepath.Dir(path), ".setup-transaction-*")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	writeErr := json.NewEncoder(temp).Encode(tx)
	if err := errors.Join(writeErr, temp.Sync(), temp.Close()); err != nil {
		return err
	}
	return os.Rename(temp.Name(), path)
}

func recoverSetup(journal string) error {
	data, err := os.ReadFile(journal)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var tx setupTransaction
	if err := json.Unmarshal(data, &tx); err != nil {
		return fmt.Errorf("invalid setup transaction: %w", err)
	}
	stage, stageErr := hex.DecodeString(tx.Stage)
	digest, digestErr := hex.DecodeString(tx.Digest)
	if stageErr != nil || len(stage) != 8 || digestErr != nil || len(digest) != sha256.Size ||
		!tx.validBinaryPaths() || tx.Installations < 0 || tx.Installations > len(tx.Changes) ||
		tx.Ready && tx.Installations != len(tx.Changes) {
		return errors.New("invalid setup transaction state")
	}
	if tx.Ready {
		// A matching executable commits the installed integrations, even if
		// the previous binary already contained the same bytes.
		published, err := binaryDigest(tx.Binary)
		if err != nil && !errors.Is(err, os.ErrNotExist) && !errors.Is(err, errNonregularExecutable) {
			return err
		}
		if published == tx.Digest {
			return tx.finishRecovery(journal)
		}
	}
	var problems []error
	for _, change := range slices.Backward(tx.Changes[:tx.Installations]) {
		problems = append(problems, change.Target.RemoveForSetup(tx.Stage))
	}
	for _, change := range slices.Backward(tx.Changes) {
		if change.RemovalPrepared {
			if change.Backup == nil {
				problems = append(problems, errors.New("missing setup backup"))
				continue
			}
			problems = append(problems, change.Backup.Restore())
		}
	}
	if err := errors.Join(problems...); err != nil {
		return err
	}
	return tx.finishRecovery(journal)
}

func (tx setupTransaction) validBinaryPaths() bool {
	stage := filepath.Dir(tx.Candidate)
	return filepath.IsAbs(tx.Binary) && filepath.Clean(tx.Binary) == tx.Binary &&
		filepath.IsAbs(tx.Candidate) && filepath.Clean(tx.Candidate) == tx.Candidate &&
		filepath.Base(tx.Binary) == filepath.Base(tx.Candidate) &&
		filepath.Dir(stage) == filepath.Dir(tx.Binary) && strings.HasPrefix(filepath.Base(stage), ".ax-install-")
}

func (tx setupTransaction) finishRecovery(journal string) error {
	dir := filepath.Dir(tx.Candidate)
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return os.Remove(journal)
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("kept changed setup staging directory %s", dir)
	}
	digest, err := binaryDigest(tx.Candidate)
	if err == nil {
		if digest != tx.Digest {
			return fmt.Errorf("kept changed setup executable %s", tx.Candidate)
		}
		if err := os.Remove(tx.Candidate); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.Remove(dir); err != nil {
		return err
	}
	return os.Remove(journal)
}

var errNonregularExecutable = errors.New("expected a regular executable")

func binaryDigest(path string) (string, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("%w at %s", errNonregularExecutable, path)
	}
	binary, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer binary.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, binary); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

// replaceBinary renames the candidate over the installed binary. Windows refuses to replace a
// running executable but allows renaming it, so a failed rename moves the old file aside first.
func replaceBinary(candidate, binary string) error {
	err := os.Rename(candidate, binary)
	if err == nil {
		return nil
	}
	if info, statErr := os.Lstat(binary); statErr != nil || !info.Mode().IsRegular() {
		return err
	}
	aside := binary + ".old"
	if moveErr := os.Rename(binary, aside); moveErr != nil {
		return fmt.Errorf("replace %s: %w; quit every running ax process and run setup again", binary, err)
	}
	if err := os.Rename(candidate, binary); err != nil {
		return errors.Join(err, os.Rename(aside, binary))
	}
	// The old copy may still be running on Windows; uninstall removes it if it is left behind.
	_ = os.Remove(aside)
	return nil
}
