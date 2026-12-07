package catalog

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"agenttricks/internal/failure"
)

func TestInventoryRefreshAndOfflineLoad(t *testing.T) {
	var requests atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.URL.Path != "/v1/models" || r.Header.Get("Authorization") != "Bearer fixture-key" {
			t.Errorf("unexpected refresh request %s", r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		fmt.Fprint(w, `{"data":[{"id":"gpt-6.3-astra","created":1800000000,"immutable":true,"effort":{"supported_levels":["low","high","max"]}},{"id":"Team/Exact.ID:7b"}]}`)
	}))
	defer server.Close()
	source := InventorySource{Endpoint: server.URL + "/v1", Route: "lab", Provider: "openai", Account: "alice"}
	dir := t.TempDir()
	fetched, err := Refresh(context.Background(), dir, source, "fixture-key")
	if err != nil || len(fetched.Models) != 2 || fetched.Fetched.IsZero() {
		t.Fatalf("refresh = %+v, %v", fetched, err)
	}
	server.Close()
	loaded, err := Load(dir, source)
	if err != nil || len(loaded.Models) != 2 || !loaded.Fetched.Equal(fetched.Fetched) || requests.Load() != 1 {
		t.Fatalf("cache load = %+v, %v; %d requests", loaded, err, requests.Load())
	}
	selected, err := Resolve("builder", Options{Provider: "lab", Routes: map[string]string{"lab": "bound"}, Model: "astra@latest", Effort: "xhigh", Models: loaded.Models})
	if err != nil || selected.ID != "gpt-6.3-astra" || selected.NativeEffort != "max" || selected.Route != "lab" {
		t.Fatalf("loaded assignment = %+v, %v", selected, err)
	}
	paths, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil || len(paths) != 1 {
		t.Fatalf("cache files = %v, %v", paths, err)
	}
	data, err := os.ReadFile(paths[0])
	if err != nil || strings.Contains(string(data), "fixture-key") {
		t.Fatalf("cached credentials or unreadable cache: %v", err)
	}
	other := source
	other.Account = "bob"
	if _, err := Load(dir, other); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("cross-account read = %v", err)
	}
	other = source
	other.Endpoint += "/proxy"
	if _, err := Load(dir, other); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("cross-endpoint read = %v", err)
	}
}

func TestOllamaAndFailedRefreshPreservesCache(t *testing.T) {
	var redirected, redirect atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/unexpected" {
			redirected.Store(true)
			return
		}
		if r.URL.Path != "/api/tags" {
			t.Errorf("refresh path = %s", r.URL.Path)
		}
		if redirect.Load() {
			http.Redirect(w, r, "/unexpected", http.StatusFound)
			return
		}
		fmt.Fprint(w, `{"models":[{"model":"Team/Coder:latest","digest":"sha256:cafe"}]}`)
	}))
	defer server.Close()
	source := InventorySource{Endpoint: server.URL, Provider: "ollama", Account: "local"}
	dir := t.TempDir()
	fetched, err := Refresh(context.Background(), dir, source, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(fetched.Models) != 1 || fetched.Models[0].ID != "Team/Coder:latest" || fetched.Models[0].Digest != "sha256:cafe" {
		t.Fatalf("invalid Ollama inventory %+v", fetched)
	}
	redirect.Store(true)
	if _, err := Refresh(context.Background(), dir, source, "token"); err == nil || redirected.Load() {
		t.Fatalf("refresh followed redirect or didn't surface an error: %v", err)
	}
	loaded, err := Load(dir, source)
	if err != nil || !loaded.Fetched.Equal(fetched.Fetched) {
		t.Fatalf("failed refresh modified cache: %+v, %v", loaded, err)
	}
}

func TestInventoryKeepsMythosAccessNotice(t *testing.T) {
	const model = "claude-mythos-5-2"
	baseline, err := Resolve("builder", Options{Provider: "anthropic", Model: model})
	if err != nil || !strings.Contains(baseline.Notice, "requires account access") {
		t.Fatalf("packaged selection = %+v, %v", baseline, err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, `{"data":[{"id":%q}]}`, model)
	}))
	defer server.Close()
	source := InventorySource{Endpoint: server.URL, Provider: "anthropic", Account: "fixture"}
	cache := t.TempDir()
	if _, err := Refresh(context.Background(), cache, source, ""); err != nil {
		t.Fatal(err)
	}
	loaded, err := Load(cache, source)
	if err != nil || len(loaded.Models) != 1 {
		t.Fatalf("cached ID-only inventory = %+v, %v", loaded, err)
	}
	selection, err := Resolve("builder", Options{Provider: "anthropic", Model: model, Models: loaded.Models})
	if err != nil || selection.Notice != baseline.Notice {
		t.Fatalf("cached selection = %+v, %v; want notice %q", selection, err, baseline.Notice)
	}
}

func TestInventoryEffortsNeverEraseKnownEfforts(t *testing.T) {
	if got := inventoryEfforts([]string{"minimal"}); got["low"] != "minimal" || len(got) != 1 {
		t.Fatalf("minimal maps to %v", got)
	}
	if got := inventoryEfforts([]string{"bogus"}); got != nil {
		t.Fatalf("unknown levels produced %v, want nil", got)
	}
	base := Model{ID: "m", Route: "r", Efforts: map[string]string{"high": "high"}, EffortParameter: "reasoning.effort"}
	merged := mergeMetadata(base, Model{Efforts: inventoryEfforts([]string{"none"}), EffortParameter: "reasoning_effort"})
	if merged.Efforts["low"] != "none" || merged.EffortParameter != "reasoning.effort" {
		t.Fatalf("merged = %+v", merged)
	}
	kept := mergeMetadata(base, Model{Efforts: inventoryEfforts([]string{"bogus"})})
	if kept.Efforts["high"] != "high" {
		t.Fatalf("seed efforts erased: %+v", kept)
	}
}

func TestLoadMissingCacheExplainsItself(t *testing.T) {
	source := InventorySource{Endpoint: "https://example.com/v1", Account: "a", Provider: "openai"}
	_, err := Load(t.TempDir(), source)
	if err == nil || !errors.Is(err, fs.ErrNotExist) || !strings.Contains(strings.Join(failure.Lines(err), "\n"), "hint: ax models refresh") {
		t.Fatalf("err = %v", err)
	}
}

func TestAccountInventoryKeepsFlashXOutOfFlash(t *testing.T) {
	source := InventorySource{Format: "openai", Provider: "zai", Route: "zai"}
	rows, err := decodeInventory(source, []byte(`{"data":[{"id":"glm-5.3-flashx","family":"glm-flash","created":2147380000}]}`))
	if err != nil || len(rows) != 1 || rows[0].Family != "" {
		t.Fatalf("decoded: %+v, %v", rows, err)
	}
	rows[0].Family = "glm-flash"
	got, err := Resolve("builder", Options{Provider: "zai", Model: "glm-flash@latest", Effort: "high", Models: rows})
	if err != nil || got.ID != "glm-5.3-flash" {
		t.Fatalf("cached selection: %+v, %v", got, err)
	}
}
