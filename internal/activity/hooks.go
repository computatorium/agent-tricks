package activity

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"agenttricks/internal/dirs"
)

// Install leaves one receipt per harness, hooks-HOST.json in ax's integration
// state, listing the events it hooked in each file it edited; uninstall and
// ax hook off remove it. This package reads only the part it needs, because
// internal/host imports it; a host test pins the format to what host writes.
const (
	receiptPrefix = "hooks-"
	receiptSuffix = ".json"
)

type hookReceipt struct {
	Host string `json:"host"`
	receiptFile
	Files []receiptFile `json:"files"`
}

// receiptFile is one edited file; the receipt itself is one in the
// single-file layout of earlier versions.
type receiptFile struct {
	Events []string `json:"events"`
}

func (r hookReceipt) hooked() bool {
	return len(r.Events) > 0 || slices.ContainsFunc(r.Files, func(f receiptFile) bool { return len(f.Events) > 0 })
}

type cachedReceipt struct {
	info os.FileInfo
	host string // "" when the receipt records no hooked event
}

func (s *readerState) receiptDir() (string, error) {
	if s.options.ReceiptDir != "" {
		return s.options.ReceiptDir, nil
	}
	dir, err := dirs.StateOf(dirs.Integrations)
	if err != nil {
		return "", fmt.Errorf("find the integration state directory: %w", err)
	}
	return dir, nil
}

// readHooks lists the harnesses whose ax hooks are installed, from the
// receipts alone: it never reads a harness's own files or starts a program.
func (s *readerState) readHooks(o *Overview) error {
	dir, err := s.receiptDir()
	if err != nil {
		return err
	}
	entries, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("list %s: %w", dir, err)
	}
	seen := map[string]bool{}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasPrefix(name, receiptPrefix) || !strings.HasSuffix(name, receiptSuffix) {
			continue
		}
		path := filepath.Join(dir, name)
		seen[path] = true
		if host := s.receipt(path); host != "" {
			o.Hooks = append(o.Hooks, host)
		}
	}
	for path := range s.receipts {
		if !seen[path] {
			delete(s.receipts, path)
		}
	}
	slices.Sort(o.Hooks)
	return nil
}

// receipt is the harness a receipt shows hooked, or "". A receipt that does
// not decode shows nothing: host reports it when hooks are next changed.
func (s *readerState) receipt(path string) string {
	info, err := os.Stat(path)
	if err != nil {
		return ""
	}
	if c, ok := s.receipts[path]; ok && unchanged(c.info, info) {
		return c.host
	}
	var r hookReceipt
	host := ""
	if data, err := os.ReadFile(path); err == nil && json.Unmarshal(data, &r) == nil && r.hooked() {
		host = r.Host
	}
	s.receipts[path] = cachedReceipt{info: info, host: host}
	return host
}
