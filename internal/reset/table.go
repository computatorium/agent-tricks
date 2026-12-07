package reset

import (
	"path/filepath"
	"sync"
)

// Harnesses returns the table, one row group per harness in CLAUDE.md R1. The
// names match internal/host adapter names (agy is Antigravity).
//
// Every row was either read from the vendor's documentation or seen on a real
// install on 2026-11-18 (see Source). Where neither was possible the harness
// offers no paths and says so: a wrong guess here deletes user data.
func Harnesses() []Harness {
	tableOnce.Do(func() { table = buildTable() })
	return table
}

var (
	tableOnce sync.Once
	table     []Harness
)

func buildTable() []Harness {
	return []Harness{claude(), codex(), pi(), opencode(), cursor(), zed(), vscode(), hermes(), agy()}
}

func dir(root, path string, category Category, source Source) Entry {
	return Entry{Root: root, Path: path, Category: category, Role: RoleDisposable, Source: source}
}

func contents(root, path string, category Category, source Source) Entry {
	e := dir(root, path, category, source)
	e.Children = true
	return e
}

func sensitive(e Entry) Entry {
	e.Sensitive = true
	return e
}

func keep(root, path string, role Role, source Source, note string) Entry {
	return Entry{Root: root, Path: path, Category: CategorySettings, Role: role, Source: source, Note: note}
}

// envDir returns the value of name when set, else home joined with parts.
func envDir(env Env, name string, parts ...string) string {
	if v := env.Getenv(name); v != "" {
		return v
	}
	return filepath.Join(append([]string{env.Home}, parts...)...)
}

// appRoots locate an Electron or native app's per-user data directories.
func appRoots(env Env, macName, linuxConfigName, windowsName string) map[string]string {
	switch env.GOOS {
	case OSDarwin:
		return map[string]string{"app": filepath.Join(env.Home, "Library", "Application Support", macName)}
	case OSWindows:
		return map[string]string{"app": filepath.Join(envDir(env, "APPDATA", "AppData", "Roaming"), windowsName)}
	}
	return map[string]string{"app": filepath.Join(envDir(env, "XDG_CONFIG_HOME", ".config"), linuxConfigName)}
}

const claudeDocs = "https://code.claude.com/docs/en/claude-directory"

func claude() Harness {
	const d, o = SourceDocs, SourceObserved
	e := func(path string, c Category) Entry { return dir("config", path, c, d) }
	cc := func(path string, c Category) Entry { return contents("config", path, c, d) }
	return Harness{
		Name:      "claude",
		Processes: []string{"claude"}, CommandLines: []string{"@anthropic-ai/claude-code"},
		Docs: []string{claudeDocs},
		Roots: func(env Env) map[string]string {
			config := envDir(env, "CLAUDE_CONFIG_DIR", ".claude")
			state := filepath.Join(env.Home, ".claude.json")
			if env.Getenv("CLAUDE_CONFIG_DIR") != "" {
				state = filepath.Join(config, ".claude.json")
			}
			return map[string]string{"config": config, "state": filepath.Dir(state)}
		},
		Entries: []Entry{
			e("CLAUDE.md", CategoryMemory), cc("rules", CategoryMemory), cc("agent-memory", CategoryMemory),
			e("projects/*/memory", CategoryMemory),
			sensitive(e("settings.json", CategorySettings)), e("keybindings.json", CategorySettings),
			cc("themes", CategorySettings), cc("output-styles", CategorySettings),
			cc("plugins", CategoryPlugins), cc("skills", CategoryPlugins), cc("commands", CategoryPlugins),
			cc("agents", CategoryPlugins), cc("workflows", CategoryPlugins),
			cc("cache", CategoryCache), e("paste-cache", CategoryCache), e("shell-snapshots", CategoryCache),
			e("session-env", CategoryCache), e("debug", CategoryCache), e("image-cache", CategoryCache),
			e("stats-cache.json", CategoryCache), e("usage-data", CategoryCache), e("remote-settings.json", CategoryCache),
			e("policy-limits.json*", CategoryCache), cc("backups", CategoryCache),
			e("history.jsonl", CategoryHistory), e("file-history", CategoryHistory), e("plans", CategoryHistory),
			e("tasks", CategoryHistory), e("uploads", CategoryHistory), e("todos", CategoryHistory),
			{Root: "config", Path: "projects/*/*", Category: CategoryHistory, Role: RoleDisposable, Except: []string{"memory"}, Source: d},
			keep("config", ".credentials.json", RoleCredential, d, "login credentials (macOS keeps them in the Keychain)"),
			keep("config", "jobs", RoleRequired, d, "background session state the docs say to keep"),
			keep("config", "daemon", RoleRequired, d, "background session state the docs say to keep"),
			keep("config", "sessions", RoleRequired, d, "one file per running session, used to detect concurrent sessions"),
			keep("state", ".claude.json", RoleRequired, d, "account details, project trust and personal MCP servers; the docs say not to delete it"),
			keep("config", "daemon-auth-status.json", RoleCredential, o, "authentication state of the background daemon"),
		},
	}
}

func codex() Harness {
	const o = SourceObserved
	return Harness{
		Name:      "codex",
		Processes: []string{"codex"}, CommandLines: []string{"@openai/codex"},
		Docs: []string{"https://learn.chatgpt.com/docs/config-file/config-basic"},
		Roots: func(env Env) map[string]string {
			return map[string]string{"config": envDir(env, "CODEX_HOME", ".codex")}
		},
		Entries: []Entry{
			contents("config", "memories", CategoryMemory, o),
			sensitive(dir("config", "config.toml", CategorySettings, SourceDocs)),
			contents("config", "plugins", CategoryPlugins, o), contents("config", "skills", CategoryPlugins, o),
			contents("config", "cache", CategoryCache, o), dir("config", "models_cache.json", CategoryCache, o),
			dir("config", "shell_snapshots", CategoryCache, o), contents("config", "tmp", CategoryCache, o),
			contents("config", "log", CategoryCache, o),
			contents("config", "sessions", CategoryHistory, o), contents("config", "archived_sessions", CategoryHistory, o),
			dir("config", "history.jsonl", CategoryHistory, o), dir("config", "session_index.jsonl", CategoryHistory, o),
			keep("config", "auth.json", RoleCredential, o, "login credentials"),
			keep("config", "*.sqlite*", RoleRequired, o, "internal databases; ax could not verify that clearing them is safe"),
			keep("config", "installation_id", RoleRequired, o, "identifies this install"),
		},
	}
}

func pi() Harness {
	const o = SourceObserved
	return Harness{
		Name:      "pi",
		Processes: []string{"pi"}, CommandLines: []string{"pi-coding-agent"},
		Roots: func(env Env) map[string]string {
			return map[string]string{"config": envDir(env, "PI_CODING_AGENT_DIR", ".pi", "agent")}
		},
		Entries: []Entry{
			dir("config", "settings.json", CategorySettings, o),
			contents("config", "extensions", CategoryPlugins, o), contents("config", "skills", CategoryPlugins, o),
			contents("config", "sessions", CategoryHistory, o),
			keep("config", "auth.json", RoleCredential, o, "login credentials"),
			keep("config", "trust.json", RoleRequired, o, "trust decisions; clearing them re-prompts for every project"),
		},
	}
}

func opencode() Harness {
	const o = SourceObserved
	return Harness{
		Name:      "opencode",
		Processes: []string{"opencode"},
		Roots: func(env Env) map[string]string {
			cache := envDir(env, "XDG_CACHE_HOME", ".cache")
			data := envDir(env, "XDG_DATA_HOME", ".local", "share")
			return map[string]string{"cache": filepath.Join(cache, "opencode"), "data": filepath.Join(data, "opencode")}
		},
		Entries: []Entry{
			contents("cache", ".", CategoryCache, o), contents("data", "log", CategoryCache, o),
			keep("data", "auth.json", RoleCredential, o, "login credentials"),
		},
	}
}

func cursor() Harness {
	const o = SourceObserved
	return Harness{
		Name:      "cursor",
		Processes: []string{"cursor", "cursor-agent"}, CommandLines: []string{"Cursor.app/Contents/MacOS"},
		Roots: func(env Env) map[string]string {
			roots := appRoots(env, "Cursor", "Cursor", "Cursor")
			roots["config"] = envDir(env, "CURSOR_CONFIG_DIR", ".cursor")
			return roots
		},
		Entries: append(electronEntries(o),
			dir("config", "cli-config.json", CategorySettings, o), dir("config", "argv.json", CategorySettings, o),
			contents("config", "extensions", CategoryPlugins, o), contents("config", "plugins", CategoryPlugins, o),
			contents("config", "skills", CategoryPlugins, o), contents("config", "agents", CategoryPlugins, o)),
	}
}

func vscode() Harness {
	const o = SourceObserved
	return Harness{
		Name:      "vscode",
		Processes: []string{"code"}, CommandLines: []string{"Visual Studio Code.app/Contents/MacOS"},
		Roots: func(env Env) map[string]string {
			roots := appRoots(env, "Code", "Code", "Code")
			roots["config"] = filepath.Join(env.Home, ".vscode")
			return roots
		},
		Entries: append(electronEntries(o),
			dir("config", "argv.json", CategorySettings, o), contents("config", "extensions", CategoryPlugins, o),
			contents("config", "agent-plugins", CategoryPlugins, o)),
	}
}

// electronEntries are the Chromium cache, user settings and per-workspace
// state directories VS Code and its forks share.
func electronEntries(o Source) []Entry {
	var entries []Entry
	for _, cache := range []string{"Cache", "CachedData", "CachedExtensionVSIXs", "Code Cache", "GPUCache", "DawnGraphiteCache", "DawnWebGPUCache", "logs"} {
		entries = append(entries, contents("app", cache, CategoryCache, o))
	}
	return append(entries,
		dir("app", "User/settings.json", CategorySettings, o), contents("app", "User/snippets", CategorySettings, o),
		contents("app", "User/workspaceStorage", CategoryHistory, o), contents("app", "User/History", CategoryHistory, o),
		keep("app", "User/globalStorage", RoleRequired, o, "extension state and sign-in; ax cannot tell the pieces apart"),
		keep("app", "Cookies", RoleCredential, o, "sign-in cookies"),
		keep("app", "Local Storage", RoleRequired, o, "app state"))
}

func zed() Harness {
	const o = SourceObserved
	return Harness{
		Name:      "zed",
		Processes: []string{"zed"},
		Roots: func(env Env) map[string]string {
			roots := map[string]string{}
			switch env.GOOS {
			case OSDarwin:
				roots["config"] = filepath.Join(env.Home, ".config", "zed")
				roots["data"] = filepath.Join(env.Home, "Library", "Application Support", "Zed")
			case OSWindows:
				roots["config"] = filepath.Join(envDir(env, "APPDATA", "AppData", "Roaming"), "Zed")
				roots["data"] = filepath.Join(envDir(env, "LOCALAPPDATA", "AppData", "Local"), "Zed")
			default:
				roots["config"] = filepath.Join(envDir(env, "XDG_CONFIG_HOME", ".config"), "zed")
				roots["data"] = filepath.Join(envDir(env, "XDG_DATA_HOME", ".local", "share"), "zed")
			}
			return roots
		},
		Entries: []Entry{
			contents("config", "prompts", CategoryMemory, o),
			dir("config", "settings.json", CategorySettings, o), contents("config", "themes", CategorySettings, o),
			contents("data", "extensions", CategoryPlugins, o),
			contents("data", "node", CategoryCache, o), contents("data", "prettier", CategoryCache, o),
			contents("data", "languages", CategoryCache, o), contents("data", "hang_traces", CategoryCache, o),
			contents("config", "conversations", CategoryHistory, o), contents("data", "threads", CategoryHistory, o),
			keep("data", "db", RoleRequired, o, "Zed's own database; ax cannot tell which parts are disposable"),
		},
	}
}

const hermesDocs = "https://hermes-agent.nousresearch.com/docs/user-guide/skills/bundled/autonomous-ai-agents/autonomous-ai-agents-hermes-agent"

// hermes lists only what the vendor page names. It does not say where memory,
// caches or checkpoints live, so none of those are offered.
func hermes() Harness {
	const d = SourceDocs
	return Harness{
		Name:      "hermes",
		Processes: []string{"hermes"},
		Docs:      []string{hermesDocs},
		Roots: func(env Env) map[string]string {
			return map[string]string{"config": envDir(env, "HERMES_HOME", ".hermes")}
		},
		Entries: []Entry{
			contents("config", "skins", CategorySettings, d),
			contents("config", "desktop-plugins", CategoryPlugins, d),
			contents("config", "logs", CategoryCache, d),
			keep("config", ".env", RoleCredential, d, "API keys and secrets"),
			keep("config", "auth.json", RoleCredential, d, "OAuth tokens and credential pools"),
			keep("config", "config.yaml", RoleRequired, d, "main configuration; the docs do not say it is rebuilt when missing"),
			keep("config", "state.db", RoleRequired, d, "the canonical session store; the docs give no way to clear part of it"),
			keep("config", "sessions", RoleRequired, d, "gateway routing index, request dumps and transcripts in one directory; ax cannot tell them apart"),
			keep("config", "skills", RoleRequired, d, "bundled and installed skills share one directory; ax cannot tell them apart"),
			keep("config", "profiles", RoleRequired, d, "each profile has its own home with this same layout; ax does not walk into them"),
			keep("config", "hermes-agent", RoleRequired, d, "the program's source when installed through git"),
		},
	}
}

func agy() Harness {
	const o = SourceObserved
	return Harness{
		Name:      "agy",
		Processes: []string{"agy"},
		Roots: func(env Env) map[string]string {
			gemini := filepath.Join(env.Home, ".gemini")
			return map[string]string{"cli": filepath.Join(gemini, "antigravity-cli"), "config": filepath.Join(gemini, "config")}
		},
		Entries: []Entry{
			dir("cli", "settings.json", CategorySettings, o), dir("config", "config.json", CategorySettings, o),
			contents("config", "skills", CategoryPlugins, o), contents("config", "agents", CategoryPlugins, o),
			contents("cli", "cache", CategoryCache, o), contents("cli", "log", CategoryCache, o), contents("cli", "crashes", CategoryCache, o),
			dir("cli", "history.jsonl", CategoryHistory, o), contents("cli", "conversations", CategoryHistory, o),
			keep("cli", "bin", RoleRequired, o, "the installed program"),
			keep("cli", "installation_id", RoleRequired, o, "identifies this install"),
			keep("config", "mcp_config.json", RoleRequired, o, "tool servers the user configured; not a category ax clears"),
		},
	}
}
