package account

import (
	"context"
	"math"
	"net/http"
	"path/filepath"

	"agenttricks/internal/usage"
)

// google queries Gemini CLI's Code Assist account: first the project the
// login belongs to, then that project's model quotas.
func (t *Tracker) google(ctx context.Context, home string) (fetched, error) {
	token := text(readJSON(filepath.Join(home, "oauth_creds.json"))["access_token"])
	project := t.opts.Env("GOOGLE_CLOUD_PROJECT")
	if project == "" {
		project = t.opts.Env("GOOGLE_CLOUD_PROJECT_ID")
	}
	load := map[string]any{"metadata": map[string]any{"ideType": "IDE_UNSPECIFIED", "pluginType": "GEMINI"}}
	if project != "" {
		load["cloudaicompanionProject"] = project
	}
	account, err := t.call(ctx, request{provider: "google", login: true, method: http.MethodPost,
		path: "/v1internal:loadCodeAssist", token: token, body: load})
	if err != nil {
		return fetched{}, err
	}
	switch found := account["cloudaicompanionProject"].(type) {
	case string:
		project = found
	case map[string]any:
		project = text(found["id"])
	}
	if project == "" {
		return fetched{}, unavailable("Google account has no Code Assist project")
	}
	quotas, err := t.call(ctx, request{provider: "google", login: true, method: http.MethodPost,
		path: "/v1internal:retrieveUserQuota", token: token, body: map[string]any{"project": project}})
	if err != nil {
		return fetched{}, err
	}
	buckets, _ := quotas["buckets"].([]any)
	if len(buckets) == 0 {
		return fetched{}, unavailable("Google account did not report model quotas")
	}
	tier := object(account["currentTier"])
	plan := text(tier["name"])
	if plan == "" {
		plan = text(tier["id"])
	}
	if plan == "" {
		plan = "account"
	}
	reading := usage.Reading{Windows: googleWindows(buckets),
		Notes: []string{"Google Code Assist model quotas; not API billing or Antigravity quotas."}}
	return fetched{plan: plan, reading: reading}, nil
}

// googleWindows turns quota buckets into windows of unknown length.
func googleWindows(buckets []any) []usage.Window {
	var out []usage.Window
	for _, entry := range buckets {
		bucket := object(entry)
		remaining, ok := number(bucket["remainingFraction"])
		if bucket == nil || !ok {
			continue
		}
		label := text(bucket["modelId"])
		if label == "" {
			label = "quota"
		}
		if kind := text(bucket["tokenType"]); kind != "" {
			label += " · " + kind
		}
		out = append(out, usage.Window{Label: label, Used: 1 - math.Min(math.Max(remaining, 0), 1),
			Resets: timestamp(bucket["resetTime"])})
	}
	return out
}
