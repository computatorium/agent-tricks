package login

import (
	"path/filepath"
	"sync"

	"agenttricks/internal/enum"
	"agenttricks/internal/host"
	"agenttricks/internal/secret"
	"agenttricks/internal/usage/account"
)

// Placement is how an account's login is kept apart from the others.
type Placement string

const (
	// PlacementDir gives each account its own config directory, chosen at
	// launch by the harness's variable, so accounts run side by side.
	PlacementDir Placement = "dir"
	// PlacementSlot swaps the harness's one default login in place, so IDE
	// extensions and desktop apps follow. One account at a time.
	PlacementSlot Placement = "slot"
)

// Placements lists every Placement.
func Placements() []Placement { return []Placement{PlacementDir, PlacementSlot} }

// ParsePlacement parses a Placement name.
func ParsePlacement(text string) (Placement, error) {
	return enum.Parse("account placement", text, Placements())
}

// ShareMode says whether a shared part is linked into a new account.
type ShareMode string

const (
	ShareAlways   ShareMode = "always"   // the harness breaks without it
	ShareDefault  ShareMode = "default"  // linked unless the user leaves it out
	ShareOptional ShareMode = "optional" // linked only when the user asks
)

// ShareModes lists every ShareMode.
func ShareModes() []ShareMode { return []ShareMode{ShareAlways, ShareDefault, ShareOptional} }

// ParseShareMode parses a ShareMode name.
func ParseShareMode(text string) (ShareMode, error) {
	return enum.Parse("share mode", text, ShareModes())
}

// Category groups shared parts for listings and settings.
type Category string

const (
	CategorySettings     Category = "settings"     // preferences, keybindings, themes
	CategoryInstructions Category = "instructions" // memory files and rules
	CategoryExtensions   Category = "extensions"   // agents, commands, prompts, hooks
	CategoryRuntime      Category = "runtime"      // programs the harness installs for itself
)

// Categories lists every Category.
func Categories() []Category {
	return []Category{CategorySettings, CategoryInstructions, CategoryExtensions, CategoryRuntime}
}

// ParseCategory parses a Category name.
func ParseCategory(text string) (Category, error) {
	return enum.Parse("share category", text, Categories())
}

// Share is one part of the default directory that accounts can link to.
type Share struct {
	Path     string    // relative to the config directory, slash-separated
	Dir      bool      // a directory rather than a file
	Category Category  // what kind of data it is
	Mode     ShareMode // whether a new account links it
	Source   string    // where the claim that sharing is safe comes from
}

// Location is where a login lives: an entry in the OS secure store or a
// file. The zero Location is no place.
type Location struct {
	Key  secret.Key `json:"key,omitzero"`
	File string     `json:"file,omitempty"`
}

// Zero reports whether l names no place.
func (l Location) Zero() bool { return l.Key == (secret.Key{}) && l.File == "" }

// String names the place for messages and previews; it holds no secret.
func (l Location) String() string {
	if l.File != "" {
		return l.File
	}
	if l.Key == (secret.Key{}) {
		return "nowhere"
	}
	return "secure store entry " + l.Key.String()
}

// Machine is the facts locations depend on. Tests build one over a
// temporary home so nothing reads the real one.
type Machine struct {
	Home   string
	GOOS   string
	User   string                      // the login name, for keychain accounts
	Lookup func(string) (string, bool) // environment lookup
}

// Adapter is one harness's row: everything ax account knows about it.
type Adapter struct {
	Name       string      // the host adapter name
	Env        string      // variable naming the account directory; "" when there is none
	Placements []Placement // the ways accounts can be kept apart
	Share      []Share     // parts of the default directory accounts can link
	Login      []string    // argv that signs in; nil when the harness has no command
	Logout     []string    // argv that signs out; nil when the harness has no command
	Cannot     []string    // what is impossible for this harness, in plain words

	defaultDir func(home string) string
	accountDir func(home, id string) string
	// live is where the login of the account in dir is; dir "" is the
	// default account, whose launch leaves the variable unset.
	live     func(m Machine, dir string) (Location, error)
	identify func(m Machine, dir string) Identity
}

// Supports reports whether the harness offers p.
func (a Adapter) Supports(p Placement) bool {
	for _, have := range a.Placements {
		if have == p {
			return true
		}
	}
	return false
}

// DefaultDir is the harness's own config directory, or "" when accounts
// have no directory.
func (a Adapter) DefaultDir(home string) string {
	if a.defaultDir == nil {
		return ""
	}
	return a.defaultDir(home)
}

// AccountDir is where a new account's directory goes.
func (a Adapter) AccountDir(home, id string) string {
	if a.accountDir == nil {
		return ""
	}
	return a.accountDir(home, id)
}

// Live is where the login of the account in dir lives; "" is the default.
func (a Adapter) Live(m Machine, dir string) (Location, error) { return a.live(m, dir) }

// DisplayName is what users call the harness.
func (a Adapter) DisplayName() string {
	if info, err := host.Lookup(a.Name); err == nil && info.DisplayName != "" {
		return info.DisplayName
	}
	return a.Name
}

// Binary is the harness's program name.
func (a Adapter) Binary() string { return binaryOf(a.Name) }

func binaryOf(name string) string {
	if info, err := host.Lookup(name); err == nil && info.Binary != "" {
		return info.Binary
	}
	return name
}

// Adapters returns the table, primary harness first.
func Adapters() []Adapter {
	tableOnce.Do(func() { table = []Adapter{claudeRow(), codexRow(), piRow(), agyRow()} })
	return table
}

var (
	tableOnce sync.Once
	table     []Adapter
)

// Names lists the harnesses ax account covers, primary first.
func Names() []string {
	names := make([]string, len(Adapters()))
	for i, a := range Adapters() {
		names[i] = a.Name
	}
	return names
}

// Lookup finds a harness's row, ignoring case and surrounding space; an
// unknown name lists the valid ones and offers the nearest.
func Lookup(name string) (Adapter, error) {
	parsed, err := enum.Parse("account harness", name, Names())
	if err != nil {
		return Adapter{}, err
	}
	for _, a := range Adapters() {
		if a.Name == parsed {
			return a, nil
		}
	}
	return Adapter{}, err
}

// argv is the harness binary followed by args.
func argv(name string, args ...string) []string { return append([]string{binaryOf(name)}, args...) }

func under(parts ...string) func(home string) string {
	return func(home string) string { return filepath.Join(append([]string{home}, parts...)...) }
}

// beside names an account directory next to the default one: ~/.claude-work.
func beside(parts ...string) func(home, id string) string {
	return func(home, id string) string {
		path := filepath.Join(append([]string{home}, parts...)...)
		return path + "-" + id
	}
}

// dirOrDefault is dir, or the default directory for the default account.
func dirOrDefault(a func(home string) string, m Machine, dir string) string {
	if dir == "" {
		return a(m.Home)
	}
	return dir
}

const (
	claudeDocs = "https://code.claude.com/docs/en/claude-directory"
	claudeAuth = "https://code.claude.com/docs/en/authentication"
	codexDocs  = "https://developers.openai.com/codex/config-reference"
	piDocs     = "https://github.com/badlogic/pi-mono/tree/main/packages/coding-agent"
)

func claudeRow() Adapter {
	defaultDir := under(".claude")
	shared := func(path string, dir bool, c Category) Share {
		return Share{Path: path, Dir: dir, Category: c, Mode: ShareDefault, Source: claudeDocs}
	}
	return Adapter{
		Name: "claude", Env: "CLAUDE_CONFIG_DIR",
		Placements: []Placement{PlacementDir, PlacementSlot},
		Share: []Share{
			shared("settings.json", false, CategorySettings),
			shared("CLAUDE.md", false, CategoryInstructions),
			shared("rules", true, CategoryInstructions),
			shared("agents", true, CategoryExtensions),
			shared("commands", true, CategoryExtensions),
			shared("output-styles", true, CategorySettings),
			shared("themes", true, CategorySettings),
			shared("keybindings.json", false, CategorySettings),
			shared("workflows", true, CategoryExtensions),
		},
		Login:  argv("claude", "auth", "login"),
		Logout: argv("claude", "auth", "logout"),
		Cannot: []string{
			"Console sign-ins without an API key are kept in ~/.config/anthropic, which no account directory can keep apart (" + claudeAuth + ").",
			"Claude Desktop keeps a login of its own; switching everywhere does not change it.",
			"Skills and plugins stay per account: claude.ai sync writes into them.",
		},
		defaultDir: defaultDir,
		accountDir: beside(".claude"),
		live: func(m Machine, dir string) (Location, error) {
			if m.GOOS == "darwin" {
				return Location{Key: secret.Key{Service: account.ClaudeKeychainService(dir), Account: account.ClaudeKeychainAccount(m.User)}}, nil
			}
			return Location{File: filepath.Join(dirOrDefault(defaultDir, m, dir), ".credentials.json")}, nil
		},
		identify: claudeIdentity,
	}
}

func codexRow() Adapter {
	defaultDir := under(".codex")
	shared := func(path string, dir bool, c Category, mode ShareMode) Share {
		return Share{Path: path, Dir: dir, Category: c, Mode: mode, Source: codexDocs}
	}
	return Adapter{
		Name: "codex", Env: "CODEX_HOME",
		Placements: []Placement{PlacementDir, PlacementSlot},
		Share: []Share{
			// Whether a linked config.toml survives Codex rewriting it is unknown.
			shared("config.toml", false, CategorySettings, ShareOptional),
			shared("AGENTS.md", false, CategoryInstructions, ShareDefault),
			shared("rules", true, CategoryInstructions, ShareDefault),
			shared("prompts", true, CategoryExtensions, ShareDefault),
			shared("hooks.json", false, CategoryExtensions, ShareDefault),
		},
		Login:  argv("codex", "login"),
		Logout: argv("codex", "logout"),
		Cannot: []string{
			"A login kept in the OS keyring (cli_auth_credentials_store = \"keyring\") is filed under a name ax cannot derive, so it cannot be switched everywhere.",
			"The Codex desktop app and IDE extension share the default ~/.codex login.",
			"Switching away from the default login parks it in the secure store, which takes about 2.5 KB on Windows; a larger auth.json cannot be parked there.",
		},
		defaultDir: defaultDir,
		accountDir: beside(".codex"),
		live: func(m Machine, dir string) (Location, error) {
			return codexLive(dirOrDefault(defaultDir, m, dir))
		},
		identify: func(m Machine, dir string) Identity { return codexIdentity(dirOrDefault(defaultDir, m, dir)) },
	}
}

func piRow() Adapter {
	defaultDir := under(".pi", "agent")
	shared := func(path string, dir bool, c Category, mode ShareMode) Share {
		return Share{Path: path, Dir: dir, Category: c, Mode: mode, Source: piDocs}
	}
	return Adapter{
		Name: "pi", Env: "PI_CODING_AGENT_DIR",
		Placements: []Placement{PlacementDir},
		Share: []Share{
			shared("bin", true, CategoryRuntime, ShareAlways),
			shared("install", true, CategoryRuntime, ShareAlways),
			shared("npm", true, CategoryRuntime, ShareAlways),
			shared("extensions", true, CategoryExtensions, ShareDefault),
			shared("skills", true, CategoryExtensions, ShareDefault),
			shared("settings.json", false, CategorySettings, ShareDefault),
			shared("trust.json", false, CategorySettings, ShareDefault),
			shared("models-store.json", false, CategorySettings, ShareDefault),
		},
		Login:  argv("pi", "auth", "login"),
		Logout: argv("pi", "auth", "logout"),
		Cannot: []string{
			"Pi has no IDE extension or desktop app, so there is no default login to switch everywhere.",
			"One Pi account is the whole auth.json: every provider signed in there moves together.",
		},
		defaultDir: defaultDir,
		accountDir: beside(".pi", "agent"),
		live: func(m Machine, dir string) (Location, error) {
			return Location{File: filepath.Join(dirOrDefault(defaultDir, m, dir), "auth.json")}, nil
		},
		identify: func(m Machine, dir string) Identity { return piIdentity(dirOrDefault(defaultDir, m, dir)) },
	}
}

func agyRow() Adapter {
	return Adapter{
		Name:       "agy",
		Placements: []Placement{PlacementSlot},
		Cannot: []string{
			"Antigravity has one login per computer: the app, the CLI and the IDE share it, so accounts switch in place and never run side by side.",
			"ax cannot tell which Google account is signed in, so each Antigravity account is known by its nickname only.",
			"Antigravity has no sign-in command; sign in from agy or the Antigravity app.",
			"Google may flag switching accounts to get around quotas.",
		},
		live: func(Machine, string) (Location, error) {
			return Location{Key: secret.Key{Service: "gemini", Account: "antigravity"}}, nil
		},
		identify: func(Machine, string) Identity { return Identity{} },
	}
}
