package login

import (
	"encoding/base64"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"agenttricks/internal/usage/account"
)

// Identity is what an account's own files say about who it is. It never
// holds a token: labels only.
type Identity struct {
	Email     string   `json:"email,omitempty"`
	Plan      string   `json:"plan,omitempty"`
	Providers []string `json:"providers,omitempty"` // Pi: the providers signed in
}

// Label is the best name for the account: its email, else its providers.
func (id Identity) Label() string {
	if id.Email != "" {
		return id.Email
	}
	return strings.Join(id.Providers, ", ")
}

// Known reports whether the files named anyone.
func (id Identity) Known() bool { return id.Email != "" || len(id.Providers) > 0 || id.Plan != "" }

// Identify reads the labels of the account in dir; "" is the default
// account. A missing or unreadable file gives an empty Identity.
func (a Adapter) Identify(m Machine, dir string) Identity { return a.identify(m, dir) }

// readObject decodes a JSON object file, or nil.
func readObject(path string) map[string]any {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	defer clear(data)
	var doc map[string]any
	if json.Unmarshal(data, &doc) != nil {
		return nil
	}
	return doc
}

func object(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

func text(v any) string {
	s, _ := v.(string)
	return s
}

// claudeIdentity reads oauthAccount from .claude.json, which sits beside the
// home directory for the default account and inside an account directory.
func claudeIdentity(m Machine, dir string) Identity {
	path := filepath.Join(m.Home, ".claude.json")
	if dir != "" {
		path = filepath.Join(dir, ".claude.json")
	}
	oauth := object(readObject(path)["oauthAccount"])
	if oauth == nil {
		return Identity{}
	}
	key, name := account.ClaudeTier(oauth)
	if key == "" {
		key = name
	}
	return Identity{Email: text(oauth["emailAddress"]), Plan: key}
}

// codexIdentity decodes the claims of the id_token in auth.json in memory.
// The token's signature is not checked: the claims only label the account.
func codexIdentity(dir string) Identity {
	doc := readObject(filepath.Join(dir, "auth.json"))
	if doc == nil {
		return Identity{}
	}
	if key := text(doc["OPENAI_API_KEY"]); key != "" {
		return Identity{Plan: "api key"}
	}
	claims := jwtClaims(text(object(doc["tokens"])["id_token"]))
	id := Identity{Email: text(claims["email"])}
	if id.Email == "" {
		id.Email = text(object(claims["https://api.openai.com/profile"])["email"])
	}
	id.Plan = text(object(claims["https://api.openai.com/auth"])["chatgpt_plan_type"])
	return id
}

// jwtClaims decodes a JWT's payload; anything malformed gives nil.
func jwtClaims(token string) map[string]any {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil
	}
	payload, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return nil
	}
	defer clear(payload)
	var claims map[string]any
	if json.Unmarshal(payload, &claims) != nil {
		return nil
	}
	return claims
}

// piIdentity lists the providers in auth.json, which is keyed by provider.
func piIdentity(dir string) Identity {
	doc := readObject(filepath.Join(dir, "auth.json"))
	return Identity{Providers: slices.Sorted(maps.Keys(doc))}
}

// DefaultNickname is the local part of an email, the name an account gets
// when the user gives none.
func DefaultNickname(id Identity) string {
	local, _, _ := strings.Cut(id.Email, "@")
	return local
}
