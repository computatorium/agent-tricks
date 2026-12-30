package refresh

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"agenttricks/internal/filelock"
	"agenttricks/internal/ratings"
)

// Usage is the command line for the evidence refresh.
const Usage = "usage: ax models refresh --evidence prices|scores [flags]   (from a checkout: go run ./tools/refresh prices|scores [flags])"

// Run refreshes one evidence dataset. args[0] is "prices" or "scores"; the
// rest are that dataset's flags (--cache writes to the ax cache directory,
// which ax prefers if it is at least as recent and complete; the
// built-in copy needs no source checkout). Output goes to standard output and
// errors are returned. It is the whole refresh: fetch, validate, write.
func Run(args []string) error {
	if len(args) > 0 {
		switch args[0] {
		case "prices":
			return prices(args[1:])
		case "scores":
			return scores(args[1:])
		case "-h", "--help", "help":
			fmt.Println(Usage)
			return nil
		}
	}
	return errors.New(Usage)
}

func today() string { return time.Now().UTC().Format(time.DateOnly) }

func validateDate(date string) error {
	_, err := time.Parse(time.DateOnly, date)
	return err
}

const maxSourceBytes = 64 << 20

func readSource(r io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("feed exceeds %d bytes", limit)
	}
	return data, nil
}

func readLocal(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return readSource(f, maxSourceBytes)
}

func load(local, url string) ([]byte, error) {
	if local != "" {
		return readLocal(local)
	}
	client := http.Client{Timeout: 60 * time.Second}
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "ax-evidence-refresh")
	response, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: %s", url, response.Status)
	}
	return readSource(response.Body, maxSourceBytes)
}

func writeRows[T, R any](path string, rows []T, validate func(string) ([]R, error), beforePublish func() error) error {
	var data bytes.Buffer
	encoder := json.NewEncoder(&data)
	encoder.SetEscapeHTML(false)
	data.WriteString("[\n")
	for i, row := range rows {
		data.WriteString("  ")
		if err := encoder.Encode(row); err != nil {
			return err
		}
		if i+1 < len(rows) {
			data.Truncate(data.Len() - 1)
			data.WriteString(",\n")
		}
	}
	data.WriteString("]\n")
	temp, err := os.CreateTemp(filepath.Dir(path), ".refresh-*")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	defer temp.Close()
	if _, err = data.WriteTo(temp); err != nil {
		return err
	}
	if err = temp.Chmod(0644); err != nil {
		return err
	}
	if err = temp.Close(); err != nil {
		return err
	}
	if _, err := validate(temp.Name()); err != nil {
		return fmt.Errorf("validate snapshot: %w", err)
	}
	if cache := cacheDestination(path, temp.Name()); cache != "" {
		lock, err := filelock.Acquire(cache + ".lock")
		if err != nil {
			return err
		}
		defer lock.Close()
		if err := ratings.ValidateRefresh(filepath.Base(cache), cache, temp.Name()); err != nil {
			return err
		}
	}
	if beforePublish != nil {
		if err := beforePublish(); err != nil {
			return err
		}
	}
	return os.Rename(temp.Name(), path)
}

func cacheDestination(path, temporary string) string {
	name := strings.ToLower(filepath.Base(path))
	dir := ratings.Dir()
	if dir == "" || (name != "prices.json" && name != "scores.json") {
		return ""
	}
	dest, err := os.Stat(filepath.Dir(path))
	if err != nil {
		return ""
	}
	cacheDir, err := os.Stat(dir)
	if err != nil || !os.SameFile(dest, cacheDir) {
		return ""
	}
	if filepath.Base(path) != name {
		// The temporary file also lets us detect case folding before the first cache exists.
		original, err := os.Stat(temporary)
		if err != nil {
			return ""
		}
		folded, err := os.Stat(filepath.Join(filepath.Dir(temporary), strings.ToUpper(filepath.Base(temporary))))
		if err != nil || !os.SameFile(original, folded) {
			return ""
		}
	}
	return filepath.Join(dir, name)
}

// seedCacheFile returns the cache path for an evidence file, first copying the
// built-in snapshot there when the cache has none, so a cache refresh builds on
// the curated rows rather than starting empty. It needs no source checkout.
func seedCacheFile(name string, builtin []byte) (string, error) {
	dir := ratings.Dir()
	if dir == "" {
		return "", errors.New("no cache directory found; set AX_CACHE_DIR")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	path := filepath.Join(dir, name)
	lock, err := filelock.Acquire(path + ".lock")
	if err != nil {
		return "", err
	}
	defer lock.Close()
	if _, err := os.Stat(path); err == nil {
		return path, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	return path, writeFileAtomic(path, builtin)
}

// writeFileAtomic writes data beside path and renames it into place, so a
// reader never sees a partial file and a failure leaves the old one intact.
func writeFileAtomic(path string, data []byte) error {
	temp, err := os.CreateTemp(filepath.Dir(path), ".refresh-*")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	defer temp.Close()
	if _, err := temp.Write(data); err != nil {
		return err
	}
	if err := temp.Chmod(0o644); err != nil {
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	return os.Rename(temp.Name(), path)
}
