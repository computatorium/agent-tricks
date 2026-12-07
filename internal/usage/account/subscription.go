package account

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/text/unicode/norm"

	"agenttricks/internal/process"
	"agenttricks/internal/usage"
)

const keychainDeadline = 3 * time.Second

// fetched is what a successful query says, before the tracker stamps it.
type fetched struct {
	plan    string
	reading usage.Reading
}

// readJSON decodes a JSON object file; an absent or unreadable file is an
// empty object because the caller reports "not signed in".
func readJSON(path string) map[string]any {
	data, err := os.ReadFile(path)
	if err != nil {
		return map[string]any{}
	}
	var doc map[string]any
	if json.Unmarshal(data, &doc) != nil || doc == nil {
		return map[string]any{}
	}
	return doc
}

// defaultRun runs a command through internal/process.
func defaultRun(ctx context.Context, argv []string) ([]byte, error) {
	if len(argv) == 0 {
		return nil, fmt.Errorf("run command: no arguments")
	}
	return process.Output(ctx, process.Command(ctx, argv[0], argv[1:]...))
}

// minutesLabel names a window of unknown purpose by its length.
func minutesLabel(minutes int) string {
	switch {
	case minutes == usage.SessionMinutes:
		return usage.LabelFiveHour
	case minutes == usage.WeekMinutes:
		return usage.LabelWeekly
	case minutes >= 1440:
		return fmt.Sprintf("%d-day", minutes/1440)
	case minutes >= 60:
		return fmt.Sprintf("%d-hour", minutes/60)
	}
	return fmt.Sprintf("%d-minute", minutes)
}

// codex queries ChatGPT's own Codex usage endpoint with the login in home.
func (t *Tracker) codex(ctx context.Context, home string) (fetched, error) {
	tokens := object(readJSON(filepath.Join(home, "auth.json"))["tokens"])
	req := request{provider: "openai", login: true, method: http.MethodGet, path: "/backend-api/wham/usage",
		token: text(tokens["access_token"])}
	if id := text(tokens["account_id"]); id != "" {
		req.headers = map[string]string{"ChatGPT-Account-Id": id}
	}
	doc, err := t.call(ctx, req)
	if err != nil {
		return fetched{}, err
	}
	rate := object(doc["rate_limit"])
	if rate == nil {
		return fetched{}, unavailable("account did not report Codex limits")
	}
	var reading usage.Reading
	for _, key := range []string{"primary_window", "secondary_window"} {
		if window, ok := codexWindow(object(rate[key])); ok {
			reading.Windows = append(reading.Windows, window)
		}
	}
	if len(reading.Windows) == 0 {
		return fetched{}, unavailable("account did not report Codex limit windows")
	}
	if credit, ok := codexCredit(object(doc["credits"])); ok {
		reading.Credits = append(reading.Credits, credit)
	}
	reading.Notes = append(reading.Notes, "Codex limits come from ChatGPT's private usage endpoint.")
	return fetched{plan: text(doc["plan_type"]), reading: reading}, nil
}

func codexWindow(w map[string]any) (usage.Window, bool) {
	seconds, ok := number(w["limit_window_seconds"])
	minutes := int(seconds / 60)
	if !ok || minutes <= 0 {
		return usage.Window{}, false
	}
	percent, _ := number(w["used_percent"])
	return usage.Window{Label: minutesLabel(minutes), Minutes: minutes,
		Used: math.Min(math.Max(percent/100, 0), 1), Resets: timestamp(w["reset_at"])}, true
}

// codexCredit reads the credit balance, which is a number or a numeric string.
func codexCredit(c map[string]any) (usage.Credit, bool) {
	if c == nil {
		return usage.Credit{}, false
	}
	credit := usage.Credit{Kind: usage.CreditUsage, Unit: "credits", Enabled: c["has_credits"] == true, HasEnabled: true}
	switch balance := c["balance"].(type) {
	case float64:
		credit.Balance, credit.HasBalance = balance, !math.IsNaN(balance) && !math.IsInf(balance, 0)
	case string:
		parsed, err := strconv.ParseFloat(strings.TrimSpace(balance), 64)
		credit.Balance, credit.HasBalance = parsed, err == nil && !math.IsNaN(parsed) && !math.IsInf(parsed, 0)
	}
	if c["unlimited"] == true {
		credit.Note = "unlimited"
	}
	return credit, true
}

// claudeCredentials is the keychain service of Claude Code's default login.
const claudeCredentials = "Claude Code-credentials"

// ClaudeKeychainService is the macOS keychain service of the Claude Code
// login for a CLAUDE_CONFIG_DIR value. Unset or empty means the default
// login; any other value, ~/.claude included, appends the first 8 hex digits
// of the SHA-256 of the raw value in NFC, so ~/.x and ~/.x/ differ. Read from
// Claude Code 2.1.329's own code.
func ClaudeKeychainService(configDir string) string {
	if configDir == "" {
		return claudeCredentials
	}
	sum := sha256.Sum256([]byte(norm.NFC.String(configDir)))
	return claudeCredentials + "-" + hex.EncodeToString(sum[:4])
}

// ClaudeKeychainAccount is the keychain account Claude Code files its login
// under for a user name: the name when it is plain, else a fixed one.
func ClaudeKeychainAccount(user string) string {
	plain := user != ""
	for _, r := range user {
		plain = plain && (r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '_' || r == '-')
	}
	if !plain {
		return "claude-code-user"
	}
	return user
}

// claudeLogin reads the OAuth access token and subscription type from the
// login's credential file or, on macOS, the keychain entry Claude Code keeps
// under service; service is "" for a login with no keychain entry.
func (t *Tracker) claudeLogin(ctx context.Context, dir, service string) (token, plan string) {
	doc := readJSON(filepath.Join(dir, ".credentials.json"))
	if len(doc) == 0 && service != "" && t.opts.GOOS == "darwin" {
		runCtx, cancel := context.WithTimeout(ctx, keychainDeadline)
		defer cancel()
		out, err := t.run(runCtx, []string{"security", "find-generic-password", "-s", service, "-w"})
		if err != nil || json.Unmarshal(out, &doc) != nil {
			doc = nil
		}
	}
	oauth := object(doc["claudeAiOauth"])
	return text(oauth["accessToken"]), text(oauth["subscriptionType"])
}

// claude queries Claude's own OAuth usage endpoint for the login in dir.
func (t *Tracker) claude(ctx context.Context, dir, service string) (fetched, error) {
	token, plan := t.claudeLogin(ctx, dir, service)
	doc, err := t.call(ctx, request{provider: "anthropic", login: true, method: http.MethodGet, path: "/api/oauth/usage",
		token: token, headers: map[string]string{"anthropic-beta": "oauth-2025-04-20"}})
	if err != nil {
		return fetched{}, err
	}
	_, limits := doc["limits"]
	_, fiveHour := doc["five_hour"]
	_, sevenDay := doc["seven_day"]
	if !limits && !fiveHour && !sevenDay {
		return fetched{}, unavailable("account did not report Claude limits")
	}
	// Only a tier the catalog knows is kept; a missing or coarse type must not
	// replace what the account entry says.
	switch plan = strings.ToLower(plan); plan {
	case "pro", "max", "ultra":
	default:
		plan = ""
	}
	return fetched{plan: plan, reading: usage.Reading{Windows: claudeWindows(doc), Credits: claudeCredits(doc)}}, nil
}
