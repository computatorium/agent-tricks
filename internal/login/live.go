package login

import (
	"bufio"
	"bytes"
	"os"
	"path/filepath"
	"strings"

	"agenttricks/internal/enum"
	"agenttricks/internal/failure"
)

// codexStore is Codex's cli_auth_credentials_store setting.
type codexStore string

const (
	codexFile      codexStore = "file"
	codexKeyring   codexStore = "keyring"
	codexAuto      codexStore = "auto"
	codexEphemeral codexStore = "ephemeral"
)

func codexStores() []codexStore {
	return []codexStore{codexFile, codexKeyring, codexAuto, codexEphemeral}
}

// codexLive is auth.json in dir unless config.toml keeps the login elsewhere.
// "auto" uses the keyring when there is one, so only an auth.json that is
// actually there says where the login is.
func codexLive(dir string) (Location, error) {
	file := filepath.Join(dir, "auth.json")
	config := filepath.Join(dir, "config.toml")
	store, err := codexStoreSetting(config)
	if err != nil {
		return Location{}, err
	}
	_, statErr := os.Stat(file)
	switch {
	case store == codexFile, store == codexAuto && statErr == nil:
		return Location{File: file}, nil
	case store == codexEphemeral:
		return Location{}, failure.New("cannot move the Codex login in "+dir, "Codex keeps it only in memory (cli_auth_credentials_store = \"ephemeral\")").
			WithHint(`set cli_auth_credentials_store = "file" in %s, then sign in again`, config)
	}
	return Location{}, failure.New("cannot move the Codex login in "+dir, "Codex keeps it in the OS keyring under a name ax cannot derive").
		WithHint(`set cli_auth_credentials_store = "file" in %s, then sign in again`, config)
}

// codexStoreSetting reads the top-level cli_auth_credentials_store key. The
// default is file.
func codexStoreSetting(path string) (codexStore, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return codexFile, nil // no config.toml: Codex uses its default
	}
	scanner := bufio.NewScanner(bytes.NewReader(data))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if strings.HasPrefix(line, "[") {
			break // the key is top-level; tables start after it
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok || strings.TrimSpace(key) != "cli_auth_credentials_store" {
			continue
		}
		value, _, _ = strings.Cut(value, "#")
		value = strings.Trim(strings.TrimSpace(value), `"'`)
		store, err := enum.Parse("cli_auth_credentials_store value in "+path, value, codexStores())
		if err != nil {
			return "", err
		}
		return store, nil
	}
	return codexFile, nil
}
