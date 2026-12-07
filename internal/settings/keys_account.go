package settings

// Settings for ax account (CLAUDE.md R17). The list of shared parts mirrors
// the Share rows of the harness table in internal/login, and a test there
// checks that it does. Lists are stored lower-cased, so the names are too.
var accountKeys = []Spec{
	{"account.share", "Accounts", KindList, []string{
		"settings.json", "claude.md", "rules", "agents", "commands", "output-styles", "themes", "keybindings.json", "workflows",
		"config.toml", "agents.md", "prompts", "hooks.json",
		"extensions", "skills", "trust.json", "models-store.json",
	}, "", "Parts of the default config directory that a new account links instead of keeping its own copy. Empty links each harness's defaults; a part a harness lacks is ignored, and the parts a harness needs are always linked."},
}
