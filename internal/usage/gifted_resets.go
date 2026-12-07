package usage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"agenttricks/internal/dirs"
	"agenttricks/internal/filelock"
)

const resetLockWait = 2 * time.Second

// GiftedResetPath is the durable reset record, separate from the usage cache.
func GiftedResetPath() (string, error) {
	dir, err := dirs.StateOf(dirs.UsageHistory)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "gifted-resets.json"), nil
}

// ReadGiftedResets returns the locally recorded resets in chronological order.
func ReadGiftedResets(path string) ([]GiftedReset, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return []GiftedReset{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read gifted resets: %w", err)
	}
	var resets []GiftedReset
	if err := json.Unmarshal(data, &resets); err != nil {
		return nil, fmt.Errorf("decode gifted resets: %w", err)
	}
	for _, reset := range resets {
		if err := reset.Validate(); err != nil {
			return nil, fmt.Errorf("decode gifted resets: %w", err)
		}
	}
	if resets == nil {
		resets = []GiftedReset{}
	}
	slices.SortStableFunc(resets, func(a, b GiftedReset) int { return a.At.Compare(b.At) })
	return resets, nil
}

func (r GiftedReset) Validate() error {
	provider, id, ok := strings.Cut(r.Account, "/")
	if !ok || provider == "" || strings.TrimSpace(id) == "" || strings.ContainsRune(id, '/') || strings.IndexFunc(provider, unicode.IsSpace) >= 0 {
		return errors.New("use the exact account key from ax usage accounts --offline --json")
	}
	if strings.TrimSpace(r.Window) == "" || strings.IndexFunc(r.Window+r.Account, unicode.IsControl) >= 0 {
		return errors.New("use the exact window label from ax usage plans --offline --json")
	}
	if r.At.IsZero() {
		return errors.New("the reset needs its observed time")
	}
	return nil
}

// RecordGiftedReset merges one observation atomically. Retrying the same
// account, label and timestamp has no effect.
func RecordGiftedReset(ctx context.Context, path string, reset GiftedReset) error {
	if err := reset.Validate(); err != nil {
		return err
	}
	reset.At = reset.At.UTC()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create gifted reset directory: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, resetLockWait)
	defer cancel()
	lock, err := filelock.AcquireContext(ctx, path+".lock")
	if err != nil {
		return fmt.Errorf("lock gifted resets: %w", err)
	}
	defer lock.Close() // the lock file holds no data
	resets, err := ReadGiftedResets(path)
	if err != nil {
		return err
	}
	for _, previous := range resets {
		if previous.Account == reset.Account && strings.EqualFold(previous.Window, reset.Window) && previous.At.Equal(reset.At) {
			return nil
		}
	}
	resets = append(resets, reset)
	slices.SortStableFunc(resets, func(a, b GiftedReset) int { return a.At.Compare(b.At) })
	data, err := json.Marshal(resets)
	if err != nil {
		return fmt.Errorf("encode gifted resets: %w", err)
	}
	return WriteCache(path, data)
}
