package catalog

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"agenttricks/internal/failure"
	"agenttricks/internal/filelock"
)

type InventorySource struct {
	Endpoint string `json:"endpoint"`
	Account  string `json:"account"`
	Provider string `json:"provider"`
	Route    string `json:"route"`
	Format   string `json:"format"`
}

type Inventory struct {
	Source  InventorySource `json:"source"`
	Fetched time.Time       `json:"fetched"`
	Models  []Model         `json:"models"`
}

func Refresh(ctx context.Context, cacheDir string, source InventorySource, token string) (Inventory, error) {
	source, err := normalizeSource(source)
	if err != nil {
		return Inventory{}, err
	}
	path, err := cachePath(cacheDir, source)
	if err != nil {
		return Inventory{}, err
	}
	endpoint, err := url.Parse(source.Endpoint)
	if err != nil {
		return Inventory{}, failure.New(fmt.Sprintf("cannot read the inventory endpoint of route %q", source.Route), err.Error()).Misuse().WithHint("--endpoint URL").Wrapping(err)
	}
	ip := net.ParseIP(endpoint.Hostname())
	loopback := endpoint.Hostname() == "localhost" || ip != nil && ip.IsLoopback()
	if token != "" && endpoint.Scheme != "https" && !loopback {
		return Inventory{}, failure.New("cannot send the inventory token", "the endpoint is neither HTTPS nor a loopback address").Misuse().WithHint("--endpoint https://HOST/v1/models")
	}

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, source.Endpoint, nil)
	if err != nil {
		return Inventory{}, fmt.Errorf("prepare inventory request: %w", err)
	}
	request.Header.Set("Accept", "application/json")
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	client := http.Client{
		Timeout: 10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	response, err := client.Do(request)
	if err != nil {
		return Inventory{}, failure.Network(fmt.Sprintf("fetch the inventory of route %q", source.Route), endpoint.Host, err, "")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return Inventory{}, failure.New(fmt.Sprintf("cannot fetch the inventory of route %q", source.Route), fmt.Sprintf("the endpoint returned HTTP %d", response.StatusCode)).WithHint("check --endpoint and the token, then ax models refresh")
	}
	const maxBytes = 4 << 20
	body, err := io.ReadAll(io.LimitReader(response.Body, maxBytes+1))
	if err != nil {
		return Inventory{}, fmt.Errorf("read inventory for route %q: %w", source.Route, err)
	}
	if len(body) > maxBytes {
		return Inventory{}, failure.New(fmt.Sprintf("cannot read the inventory of route %q", source.Route), fmt.Sprintf("it exceeds %d bytes", maxBytes)).WithHint("--endpoint URL of a model list endpoint")
	}
	models, err := decodeInventory(source, body)
	if err != nil {
		return Inventory{}, fmt.Errorf("decode inventory for route %q: %w", source.Route, err)
	}
	inventory := Inventory{Source: source, Fetched: now().UTC(), Models: models}
	if err := saveInventory(ctx, path, inventory); err != nil {
		return Inventory{}, fmt.Errorf("save inventory for route %q: %w", source.Route, err)
	}
	return inventory, nil
}

func Load(cacheDir string, source InventorySource) (Inventory, error) {
	source, err := normalizeSource(source)
	if err != nil {
		return Inventory{}, err
	}
	path, err := cachePath(cacheDir, source)
	if err != nil {
		return Inventory{}, err
	}
	file, err := os.Open(path)
	if err != nil {
		return Inventory{}, failure.File(fmt.Sprintf("read the model cache of route %q", source.Route), path, err).WithHint("ax models refresh")
	}
	defer file.Close()
	var inventory Inventory
	if err := json.NewDecoder(file).Decode(&inventory); err != nil {
		return Inventory{}, fmt.Errorf("read model cache: %w", err)
	}
	if inventory.Source != source || inventory.Fetched.IsZero() {
		return Inventory{}, failure.New("cannot use the model cache", "it was fetched from another endpoint or account").WithHint("ax models refresh")
	}
	return inventory, nil
}

func normalizeSource(source InventorySource) (InventorySource, error) {
	source.Provider = providerID(source.Provider)
	source.Route = providerID(source.Route)
	source.Account = strings.TrimSpace(source.Account)
	source.Format = strings.ToLower(strings.TrimSpace(source.Format))
	if source.Route == "" {
		source.Route = source.Provider
	}
	if source.Provider == "" {
		source.Provider = source.Route
	}
	if source.Format == "" {
		source.Format = "openai"
		if source.Provider == "ollama" {
			source.Format = "ollama"
		}
	}
	if source.Account == "" || source.Route == "" {
		return InventorySource{}, failure.New("cannot read a model inventory", "no account and provider or route are set").Misuse().WithHint("--account SCOPE --provider NAME")
	}
	endpoint, err := url.Parse(source.Endpoint)
	if err != nil || endpoint.Hostname() == "" || (endpoint.Scheme != "https" && endpoint.Scheme != "http") ||
		endpoint.User != nil || endpoint.RawQuery != "" || endpoint.ForceQuery || endpoint.Fragment != "" {
		return InventorySource{}, failure.New("cannot use the inventory endpoint", "it must be an HTTP(S) URL without credentials, query parameters or a fragment").Misuse().WithHint("--endpoint https://HOST/v1/models")
	}
	endpoint.Host = strings.ToLower(endpoint.Host)
	path := strings.TrimRight(endpoint.Path, "/")
	switch source.Format {
	case "openai":
		switch {
		case path == "":
			endpoint = endpoint.JoinPath("v1", "models")
		case !strings.HasSuffix(path, "/models"):
			endpoint = endpoint.JoinPath("models")
		}
	case "ollama":
		switch {
		case strings.HasSuffix(path, "/api/tags"):
		case strings.HasSuffix(path, "/api"):
			endpoint = endpoint.JoinPath("tags")
		default:
			endpoint = endpoint.JoinPath("api", "tags")
		}
	default:
		return InventorySource{}, failure.UnknownValue("inventory format", source.Format, []string{"openai", "ollama"})
	}
	source.Endpoint = strings.TrimRight(endpoint.String(), "/")
	return source, nil
}

func cachePath(dir string, source InventorySource) (string, error) {
	if dir == "" {
		return "", failure.New("cannot cache the model inventory", "the cache directory is not set").WithHint("set AX_CACHE_DIR to a directory")
	}
	data, err := json.Marshal(source)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, fmt.Sprintf("%x.json", sha256.Sum256(data))), nil
}

// now is the clock; tests replace it.
var now = time.Now

func saveInventory(ctx context.Context, path string, inventory Inventory) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	lock, err := filelock.AcquireContext(ctx, path+".lock")
	if err != nil {
		return fmt.Errorf("lock model cache: %w", err)
	}
	defer lock.Close()
	file, err := os.CreateTemp(dir, ".inventory-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	writeErr := json.NewEncoder(file).Encode(inventory)
	closeErr := file.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(file.Name(), path)
}

// inventoryResponse covers both shapes an endpoint answers with: data for
// OpenAI-style lists, models for Ollama.
type inventoryResponse struct {
	Data []struct {
		ID          string `json:"id"`
		Name        string `json:"name"`
		Created     int64  `json:"created"`
		Family      string `json:"family"`
		Snapshot    string `json:"snapshot"`
		Digest      string `json:"digest"`
		Immutable   bool   `json:"immutable"`
		Preview     bool   `json:"preview"`
		Unavailable bool   `json:"unavailable"`
		Effort      struct {
			Supported []string `json:"supported_levels"`
		} `json:"effort"`
	} `json:"data"`
	Models []struct {
		Name   string `json:"name"`
		Model  string `json:"model"`
		Digest string `json:"digest"`
	} `json:"models"`
}

func decodeInventory(source InventorySource, body []byte) ([]Model, error) {
	var response inventoryResponse
	if err := json.Unmarshal(body, &response); err != nil {
		return nil, err
	}
	if source.Format == "ollama" {
		return response.ollamaModels(source)
	}
	return response.openAIModels(source)
}

func (r inventoryResponse) ollamaModels(source InventorySource) ([]Model, error) {
	if r.Models == nil {
		return nil, fmt.Errorf("missing models array")
	}
	models := make([]Model, 0, len(r.Models))
	for _, item := range r.Models {
		id := item.Name
		if id == "" {
			id = item.Model
		}
		if validModelID(id) {
			models = append(models, Model{ID: id, Route: source.Route, Provider: source.Provider, Digest: item.Digest})
		}
	}
	return models, nil
}

func (r inventoryResponse) openAIModels(source InventorySource) ([]Model, error) {
	if r.Data == nil {
		return nil, fmt.Errorf("missing data array")
	}
	models := make([]Model, 0, len(r.Data))
	for _, item := range r.Data {
		if !validModelID(item.ID) {
			continue
		}
		provider := source.Provider
		if provider == "openrouter" {
			if prefix, _, ok := strings.Cut(item.ID, "/"); ok {
				provider = providerID(prefix)
			}
		}
		m := Model{
			ID: item.ID, Name: item.Name, Provider: provider, Route: source.Route,
			Family: item.Family, Snapshot: item.Snapshot, Digest: item.Digest,
			Preview: item.Preview || previewID(item.ID), Immutable: item.Immutable,
			Unavailable: item.Unavailable,
		}
		m.normalizeFamily()
		if item.Created > 0 {
			m.Released = time.Unix(item.Created, 0).UTC()
		}
		m.Efforts = inventoryEfforts(item.Effort.Supported)
		if m.Efforts != nil {
			m.EffortParameter = paramReasoningEffort
		}
		models = append(models, m)
	}
	return models, nil
}

func validModelID(id string) bool {
	return strings.TrimSpace(id) != "" && strings.IndexFunc(id, unicode.IsControl) < 0
}

// inventoryEfforts maps an endpoint's supported levels to portable efforts. It
// returns nil, never an empty map, when none map, so merging cannot erase
// efforts the seed already knows. The lowest native levels "minimal"
// and "none" stand in for low when low itself is not offered.
func inventoryEfforts(supported []string) map[string]string {
	efforts := make(map[string]string)
	for _, native := range supported {
		if Effort(native).Rank() >= 0 {
			efforts[native] = native
		}
	}
	for _, floor := range []string{"minimal", "none"} {
		if efforts[string(EffortLow)] == "" && slices.Contains(supported, floor) {
			efforts[string(EffortLow)] = floor
		}
	}
	if efforts[string(EffortXHigh)] == "" && slices.Contains(supported, "max") {
		efforts[string(EffortXHigh)] = "max"
	}
	if len(efforts) == 0 {
		return nil
	}
	return efforts
}
