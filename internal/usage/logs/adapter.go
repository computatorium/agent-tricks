// Package logs reads harness session logs into usage events (CLAUDE.md R13).
// One adapter table describes every harness: where it keeps its logs on each
// operating system, how they are read, and what is not readable. Adding a
// harness means adding one adapter.
package logs

import (
	"agenttricks/internal/usage"
)

// Layout lists a harness's data directories on each operating system, with ~
// for the home directory. Other systems use Linux.
type Layout struct {
	Darwin, Linux, Windows []string
}

// For returns the directories for an operating system as runtime.GOOS names it.
func (l Layout) For(goos string) []string {
	switch goos {
	case "darwin":
		return l.Darwin
	case "windows":
		return l.Windows
	}
	return l.Linux
}

func everywhere(dirs ...string) Layout { return Layout{Darwin: dirs, Linux: dirs, Windows: dirs} }

// Adapter describes one harness. Its exported fields are the static
// description shown by docs and `ax usage setup`.
type Adapter struct {
	ID       string
	Name     string
	Host     string   // the ax harness adapter whose hooks report these sessions; "" when it is ID
	Provider string   // the provider whose limits its logs report; "" when it logs none
	Binary   string   // the command that starts it; "" when it has none
	Login    []string // argv that signs in; nil when unverified
	Dirs     Layout   // data directories, the first replaced by Env when that is set
	Env      string   // environment variable that moves the first data directory
	Subdirs  []string // searched below each data directory; "." is the directory itself
	Opaque   bool     // files are counted but hold no readable token counts
	Note     string   // what is and is not readable, in one line
	Sources  []usage.Citation

	ext         string   // file name suffix
	prefix      string   // required file name prefix
	parents     []string // when set, the file's directory must have one of these names
	shallow     bool     // do not descend into subdirectories
	maxDepth    int      // when set, directory levels below a search directory that are listed
	oncePerName bool     // the same file name in two folders is one file
	line        lineParser
	whole       wholeParser
	subagent    func(path string) bool // whether a log file holds a subagent run
}

// Adapters returns the adapter table in display order. The IDs are the values
// of the usage.harnesses setting.
func Adapters() []Adapter {
	local := usage.Citation{URL: "local files", Checked: checked}
	return []Adapter{
		{ID: "claude", Name: "Claude Code", Provider: "anthropic", Binary: "claude", Login: []string{"claude", "auth", "login"},
			Dirs: everywhere("~/.claude", "~/.config/claude"), Env: "CLAUDE_CONFIG_DIR", Subdirs: []string{"projects"},
			Note:    "per-request token counts, cache writes, service tier, sidechains and limit rejections; Linux and Windows paths unverified (checked on macOS only)",
			Sources: []usage.Citation{local}, ext: ".jsonl", line: parseClaude},
		{ID: "codex", Name: "Codex", Provider: "openai", Binary: "codex", Login: []string{"codex", "login"},
			Dirs: everywhere("~/.codex"), Env: "CODEX_HOME", Subdirs: []string{"sessions", "archived_sessions"},
			Note:    "per-request token counts, reasoning tokens, subagent sessions and plan limit windows; Linux and Windows paths unverified (checked on macOS only)",
			Sources: []usage.Citation{local}, ext: ".jsonl", line: parseCodex, oncePerName: true},
		{ID: "pi", Name: "Pi", Binary: "pi", Login: []string{"pi"},
			Dirs: everywhere("~/.pi/agent"), Env: "PI_CODING_AGENT_DIR", Subdirs: []string{"sessions"},
			Note:    "per-request token counts, recorded cost and subagent runs; Linux and Windows paths unverified (checked on macOS only)",
			Sources: []usage.Citation{local}, ext: ".jsonl", line: parsePi, subagent: isPiSubagentRun},
		{ID: "opencode", Name: "OpenCode", Binary: "opencode", Opaque: true,
			Dirs: everywhere("~/.local/share/opencode"), Subdirs: []string{"."},
			Note:    "sessions live in opencode.db, a SQLite database that the standard library cannot read; its docs give only the Linux path, macOS and Windows are unverified",
			Sources: []usage.Citation{{URL: "https://opencode.ai/docs/troubleshooting/", Checked: checked}, local},
			ext:     ".db", prefix: "opencode", shallow: true},
		{ID: "cursor", Name: "Cursor", Binary: "cursor", Opaque: true,
			Dirs: Layout{
				Darwin:  []string{"~/Library/Application Support/Cursor"},
				Linux:   []string{"~/.config/Cursor"},
				Windows: []string{"~/AppData/Roaming/Cursor"},
			},
			Subdirs: []string{"User/globalStorage"},
			Note:    "chats live in state.vscdb, a SQLite database that the standard library cannot read; Linux and Windows paths come from user reports on forum.cursor.com, not official docs",
			Sources: []usage.Citation{local, {URL: "https://forum.cursor.com/t/how-to-recover-chat-history-from-cursor-files/90272", Checked: checked}}, ext: ".vscdb", shallow: true},
		{ID: "gemini", Name: "Gemini CLI", Binary: "gemini", Login: []string{"gemini"},
			Dirs: everywhere("~/.gemini"), Subdirs: []string{"tmp"},
			Note:    "per-message token counts including thoughts and cached tokens; format and paths unverified here (no Gemini files on the checked machine)",
			Sources: []usage.Citation{local}, ext: ".json", prefix: "session-", whole: parseGemini},
		{ID: "antigravity", Name: "Antigravity", Host: "agy", Binary: "agy", Login: []string{"agy"}, Opaque: true,
			Dirs: everywhere("~/.gemini"), Subdirs: []string{"antigravity-cli/conversations", "antigravity/conversations"},
			Note:    "conversations are protobuf files with no readable token counts; Linux and Windows paths unverified (checked on macOS only)",
			Sources: []usage.Citation{local}, ext: ".pb"},
		{ID: "zed", Name: "Zed", Binary: "zed", Opaque: true,
			Dirs: Layout{
				Darwin:  []string{"~/Library/Application Support/Zed"},
				Linux:   []string{"~/.local/share/zed"},
				Windows: []string{"~/AppData/Local/Zed"},
			},
			Subdirs: []string{"threads"},
			Note:    "threads live in threads.db, a SQLite database that the standard library cannot read; the data directories are documented, the threads folder is verified on macOS only",
			Sources: []usage.Citation{local, {URL: "https://zed.dev/docs/uninstall", Checked: checked}, {URL: "https://zed.dev/docs/reference/cli", Checked: checked}}, ext: ".db", shallow: true},
		{ID: "copilot", Name: "VS Code Copilot", Host: "vscode", Binary: "code",
			Dirs: Layout{
				Darwin:  []string{"~/Library/Application Support/Code"},
				Linux:   []string{"~/.config/Code"},
				Windows: []string{"~/AppData/Roaming/Code"},
			},
			Subdirs: []string{"User/workspaceStorage", "User/globalStorage/emptyWindowChatSessions"},
			Note:    "chat sessions log prompt and completion tokens per request, no cache or reasoning split; the User folder is documented for each OS, the chatSessions folders are verified on macOS only",
			Sources: []usage.Citation{local, {URL: "https://code.visualstudio.com/docs/editor/settings", Checked: checked}}, ext: ".jsonl", parents: []string{"chatSessions", "emptyWindowChatSessions"}, maxDepth: 2,
			line: parseCopilot},
		{ID: "hermes", Name: "Hermes", Binary: "hermes", Opaque: true,
			Dirs: everywhere("~/.hermes"), Subdirs: []string{"."},
			Note:    "sessions live in state.db, a SQLite database that the standard library cannot read; its docs give ~/.hermes only, Windows is unverified",
			Sources: []usage.Citation{{URL: "https://hermes-agent.nousresearch.com/docs/user-guide/sessions", Checked: checked}},
			ext:     ".db", prefix: "state", shallow: true},
	}
}

// HostOf is the ax harness adapter whose hooks report a harness's sessions.
func HostOf(harness string) string {
	for _, a := range Adapters() {
		if a.ID == harness && a.Host != "" {
			return a.Host
		}
	}
	return harness
}

// HarnessOf is the harness whose logs hold the sessions an ax harness
// adapter's hooks report, so hooks and logs name a session's harness alike.
func HarnessOf(host string) string {
	for _, a := range Adapters() {
		if a.Host == host {
			return a.ID
		}
	}
	return host
}

// checked is the date the adapters' facts were last verified.
const checked = "2026-11-18"
