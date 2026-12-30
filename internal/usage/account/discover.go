package account

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"agenttricks/internal/provider"
	"agenttricks/internal/usage"
)

// Harness names whose logins this package finds.
const (
	harnessClaude = "claude"
	harnessCodex  = "codex"
	harnessGemini = "gemini"
)

// loginKind describes where one harness keeps its login.
type loginKind struct {
	harness  string
	provider string
	dirName  string // under the home directory
	envDir   string // variable that moves the directory; "" when none
	marker   string // a file whose presence means a login exists
	// alsoDirs are further default directories under the home that the
	// harness's logs are read from.
	alsoDirs []string
	// plan is true when a login of this harness always means a flat-fee plan;
	// false when it may be a free tier or a paid licence.
	plan bool
	// state says what the login in a directory is, from the harness login metadata.
	state func(t *Tracker, dir, marker string) loginState
}

// loginState is what a harness's data directory says about who pays.
type loginState int

const (
	loginNone      loginState = iota // no login
	loginPlan                        // signed in to an account
	loginUncertain                   // a marker exists but does not identify the billing mode
	loginKey                         // the harness is set up with an API key
)

var loginKinds = []loginKind{
	{harnessClaude, "anthropic", ".claude", "CLAUDE_CONFIG_DIR", ".credentials.json", []string{".config/claude"}, true, (*Tracker).claudeState},
	{harnessCodex, "openai", ".codex", "CODEX_HOME", "auth.json", nil, true, (*Tracker).codexState},
	{harnessGemini, "google", ".gemini", "", "oauth_creds.json", nil, false, (*Tracker).markerState},
}

// source is one account and how to learn about it.
type source struct {
	account usage.Account
	// query asks the provider; nil when nothing can be asked.
	query func(ctx context.Context, now time.Time) (fetched, error)
	// local reads what the harness keeps on disk; nil when it keeps nothing.
	local func() (cachedClaude, bool)
	// idle is the reading of an account that is never queried.
	idle usage.Reading
}

// fingerprint is a short hash of a hash, safe to show and useless for
// recovering what was hashed.
func fingerprint(text string) string {
	once := sha256.Sum256([]byte(text))
	twice := sha256.Sum256(once[:])
	return hex.EncodeToString(twice[:])[:6]
}

// dirKey names the account of a login directory from its path alone, so the
// same key comes out without reading anything inside it.
func (t *Tracker) dirKey(kind loginKind, dir string) string {
	base := strings.TrimPrefix(filepath.Base(dir), ".")
	if filepath.Clean(dir) != filepath.Join(t.opts.Home, kind.dirName) {
		base += "-" + fingerprint(filepath.Clean(dir))[:4]
	}
	return kind.provider + "/" + base
}

func (t *Tracker) expand(path string) string {
	if rest, ok := strings.CutPrefix(path, "~"); ok {
		path = filepath.Join(t.opts.Home, rest)
	}
	return filepath.Clean(path)
}

func (t *Tracker) tilde(path string) string {
	if rest, ok := strings.CutPrefix(path, t.opts.Home+string(filepath.Separator)); ok && t.opts.Home != "" {
		return "~/" + filepath.ToSlash(rest)
	}
	return path
}

// loginDirs lists the data directories of a harness: the default, the one the
// environment names, and the configured extras, without repeats.
func (t *Tracker) loginDirs(kind loginKind) []string {
	// As in the logs, a directory named by the environment replaces the default.
	candidates := []string{filepath.Join(t.opts.Home, kind.dirName)}
	if kind.envDir != "" && t.opts.Env(kind.envDir) != "" {
		candidates = []string{t.expand(t.opts.Env(kind.envDir))}
	}
	for _, also := range kind.alsoDirs {
		candidates = append(candidates, filepath.Join(t.opts.Home, filepath.FromSlash(also)))
	}
	for _, extra := range t.opts.ExtraDirs[kind.harness] {
		candidates = append(candidates, t.expand(extra))
	}
	// A directory reached by a link is the same account as its target, so
	// repeats are judged by where each really is.
	var dirs, real []string
	for _, dir := range candidates {
		if info, err := os.Stat(dir); err == nil && info.IsDir() && !slices.Contains(real, resolved(dir)) {
			dirs, real = append(dirs, dir), append(real, resolved(dir))
		}
	}
	return dirs
}

// resolved is dir with its links followed, or dir itself when they cannot be.
func resolved(dir string) string {
	if target, err := filepath.EvalSymlinks(dir); err == nil {
		return target
	}
	return dir
}

// claudeConfigFile is where Claude Code keeps the account and cached usage of
// a config directory: inside it, or for the default login in the home directory.
func (t *Tracker) claudeConfigFile(dir string) string {
	inside := filepath.Join(dir, ".claude.json")
	if resolved(dir) != resolved(filepath.Join(t.opts.Home, ".claude")) {
		return inside
	}
	if info, err := os.Stat(inside); err == nil && info.Mode().IsRegular() {
		return inside
	}
	return filepath.Join(t.opts.Home, ".claude.json")
}

// discover finds logins in configured directories and keys in provider
// or user-configured environment variables.
func (t *Tracker) discover() []source {
	var out []source
	for _, kind := range loginKinds {
		for _, dir := range t.loginDirs(kind) {
			if src, ok := t.loginSource(kind, dir); ok {
				out = append(out, src)
			}
		}
	}
	return append(out, t.keySources()...)
}

func (t *Tracker) loginSource(kind loginKind, dir string) (source, bool) {
	login := t.opts.Logins[Directory{kind.harness, filepath.Clean(dir)}]
	account := usage.Account{Key: t.dirKey(kind, dir), Provider: kind.provider, Kind: usage.AccountSubscription,
		LoginID: login.ID, Nickname: login.Nickname, Label: strings.TrimPrefix(filepath.Base(dir), "."), Source: t.tilde(filepath.Join(dir, kind.marker)), Harness: kind.harness}
	_, markerErr := os.Stat(filepath.Join(dir, kind.marker))
	src := source{account: account}
	switch kind.harness {
	case harnessClaude:
		config := readClaudeConfig(t.claudeConfigFile(dir))
		oauth := object(config["oauthAccount"])
		if markerErr != nil && oauth == nil {
			return source{}, false // an API-key setup: no subscription to read
		}
		t.nameClaude(&src.account, oauth)
		service := t.claudeService(kind, dir)
		if service != "" {
			src.account.Source += " or macOS keychain entry " + service
		}
		src.query = func(ctx context.Context, _ time.Time) (fetched, error) { return t.claude(ctx, dir, service) }
		src.local = t.claudeLocal(t.claudeConfigFile(dir))
	case harnessCodex:
		if markerErr != nil {
			return source{}, false
		}
		src.query = func(ctx context.Context, _ time.Time) (fetched, error) { return t.codex(ctx, dir) }
	default:
		if markerErr != nil {
			return source{}, false
		}
		src.query = func(ctx context.Context, _ time.Time) (fetched, error) { return t.google(ctx, dir) }
	}
	return src, true
}

// claudeService is the macOS keychain service of the Claude login in dir, or
// "" when it has none. Claude Code hashes the raw CLAUDE_CONFIG_DIR value, so
// a directory the environment names is hashed as written there, and any
// other directory as ax's launcher sets it: an absolute, clean path.
func (t *Tracker) claudeService(kind loginKind, dir string) string {
	if t.opts.GOOS != "darwin" {
		return ""
	}
	if raw := t.opts.Env(kind.envDir); raw != "" && t.expand(raw) == dir {
		return ClaudeKeychainService(raw)
	}
	if dir == filepath.Join(t.opts.Home, kind.dirName) {
		return ClaudeKeychainService("")
	}
	for _, also := range kind.alsoDirs {
		if dir == filepath.Join(t.opts.Home, filepath.FromSlash(also)) {
			return "" // a legacy location Claude Code reads files from, never the keychain
		}
	}
	return ClaudeKeychainService(dir)
}

// nameClaude takes the label and plan from the non-secret account entry.
func (t *Tracker) nameClaude(account *usage.Account, oauth map[string]any) {
	if email := text(oauth["emailAddress"]); email != "" {
		account.Label = email
	} else if org := text(oauth["organizationName"]); org != "" {
		account.Label = org
	}
	if key, name := ClaudeTier(oauth); key != "" {
		account.Plan = key
	} else {
		account.Plan = name
	}
}

// keySources makes one account for each distinct API key or organization
// found in the environment variables the provider's tools read. When nothing
// is queried it asks only whether each variable is set, never for its value,
// so each variable is its own account.
func (t *Tracker) keySources() []source {
	var out []source
	for _, info := range provider.All() {
		seen := map[string]int{} // key fingerprint → index in out
		for _, name := range t.keyVariables(info) {
			if !t.querying() {
				if t.has(name) {
					out = append(out, t.keySource(info, name, fingerprint("name:"+name), ""))
				}
				continue
			}
			value := t.opts.Env(name)
			if value == "" {
				continue
			}
			digest := fingerprint(value)
			if index, dup := seen[digest]; dup {
				out[index].account.Source += ", " + name
				continue
			}
			seen[digest] = len(out)
			out = append(out, t.keySource(info, name, digest, value))
		}
	}
	return out
}

// keyVariables lists the names to look for: the provider's own, and the ones
// the user-level configuration named for it. Sorted so labels are stable.
func (t *Tracker) keyVariables(info provider.Info) []string {
	names := slices.Clone(info.KeyEnv)
	for _, endpoint := range info.Endpoints {
		names = append(names, endpoint.Env...)
	}
	names = append(names, t.extraKeys[info.ID]...)
	slices.Sort(names)
	return slices.Compact(names)
}

// claimedByOther says whether another provider's own variable list claims the name.
func claimedByOther(id, name string) bool {
	for _, info := range provider.All() {
		if info.ID == id {
			continue
		}
		if slices.Contains(info.KeyEnv, name) {
			return true
		}
		for _, endpoint := range info.Endpoints {
			if slices.Contains(endpoint.Env, name) {
				return true
			}
		}
	}
	return false
}

// RefusedKeys lists the usage.keys entries (provider=VARIABLE) that were not
// used because another provider's own variable list claims the variable.
func (t *Tracker) RefusedKeys() []string { return slices.Clone(t.refused) }

func (t *Tracker) keySource(info provider.Info, name, digest, value string) source {
	src := source{account: usage.Account{Key: info.ID + "/key-" + digest, Provider: info.ID, Kind: usage.AccountAPI,
		Label: name, Source: "env " + name}}
	query, ok := keyQueries[info.ID]
	if !ok {
		src.idle = usage.Reading{State: usage.ReadingLogsOnly, Notes: info.Notes}
		return src
	}
	if !t.querying() {
		src.idle = usage.Reading{State: usage.ReadingOffline}
		return src
	}
	if !t.mayQuery(info, name, value) {
		src.idle = usage.Reading{State: usage.ReadingLogsOnly, Notes: []string{
			info.Name + " billing needs an organization admin key; set " + strings.Join(adminVariables(info), " or ") +
				", or list the variable in usage.keys. Ordinary keys cannot read it."}}
		return src
	}
	src.query = func(ctx context.Context, now time.Time) (fetched, error) {
		reading, err := query(ctx, t, t.opts.Env(name), now)
		return fetched{reading: reading}, err
	}
	return src
}

// adminVariables lists the variables that carry an admin key for the provider.
func adminVariables(info provider.Info) []string {
	var names []string
	for _, endpoint := range info.Endpoints {
		if endpoint.Key == provider.KeyAdmin {
			names = append(names, endpoint.Env...)
		}
	}
	return names
}

// mayQuery says whether a key may be sent to the provider's endpoints. When
// every endpoint needs an admin key, only keys the user or the provider's
// docs name as admin keys qualify, so an ordinary key is never sent to
// an endpoint that would refuse it.
func (t *Tracker) mayQuery(info provider.Info, name, value string) bool {
	admin := false
	for _, endpoint := range info.Endpoints {
		if endpoint.Key != provider.KeyAdmin {
			return true
		}
		admin = admin || slices.Contains(endpoint.Env, name) || endpoint.Prefix != "" && strings.HasPrefix(value, endpoint.Prefix)
	}
	return admin || slices.Contains(t.extraKeys[info.ID], name)
}

// claudeState checks the account entry in Claude Code's config.
func (t *Tracker) claudeState(dir, _ string) loginState {
	if object(readClaudeConfig(t.claudeConfigFile(dir))["oauthAccount"]) != nil {
		return loginPlan
	}
	return loginNone
}

// markerState is a login by the presence of its credential file alone.
func (t *Tracker) markerState(dir, marker string) loginState {
	if _, err := os.Stat(filepath.Join(dir, marker)); err == nil {
		return loginPlan
	}
	return loginNone
}

// codexState tells a ChatGPT login from an API-key login. Only when accounts
// are queried does it open auth.json, and then it decodes the mode and whether
// the token and API-key fields are present.
func (t *Tracker) codexState(dir, marker string) loginState {
	state := t.markerState(dir, marker)
	if state == loginNone {
		return state
	}
	state = loginUncertain
	if !t.querying() {
		return state
	}
	data, err := os.ReadFile(filepath.Join(dir, marker))
	if err != nil {
		return state
	}
	var auth struct {
		Mode   string          `json:"auth_mode"`
		Tokens json.RawMessage `json:"tokens"`
		Key    json.RawMessage `json:"OPENAI_API_KEY"`
	}
	if json.Unmarshal(data, &auth) != nil {
		return state
	}
	present := func(raw json.RawMessage) bool { return len(raw) > 0 && string(raw) != "null" }
	switch mode := strings.ToLower(auth.Mode); {
	case mode == "apikey" || mode == "api_key":
		return loginKey
	case present(auth.Tokens):
		return loginPlan
	case present(auth.Key):
		return loginKey
	}
	return state
}
