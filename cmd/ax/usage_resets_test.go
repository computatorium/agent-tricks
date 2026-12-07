package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agenttricks/internal/failure"
	"agenttricks/internal/usage"
)

func TestUsageGiftedResetCLIUpdatesForecast(t *testing.T) {
	call := testCLI(t)
	home := os.Getenv("CODEX_HOME")
	sessions := filepath.Join(home, "sessions")
	if err := os.MkdirAll(sessions, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "auth.json"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	var log strings.Builder
	for i, percent := range []int{20, 40} {
		fmt.Fprintf(&log, `{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","rate_limits":{"plan_type":"plus","primary":{"window_minutes":300,"used_percent":%d,"resets_at":%d}}}}`+"\n",
			now.Add(time.Duration(i-2)*15*time.Minute).Format(time.RFC3339), percent, now.Add(3*time.Hour).Unix())
	}
	if err := os.WriteFile(filepath.Join(sessions, "rollout-a.jsonl"), []byte(log.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	window, key := func() (usageWindowJSON, string) {
		t.Helper()
		out := commandOutput(t, call, "usage", "plans", "--offline", "--no-cache", "--json")
		var doc struct {
			Plans []struct {
				Account string
				Windows []usageWindowJSON
			}
		}
		if err := json.Unmarshal([]byte(out), &doc); err != nil || len(doc.Plans) != 1 || len(doc.Plans[0].Windows) != 1 {
			t.Fatalf("usage plans document: %s, %v", out, err)
		}
		return doc.Plans[0].Windows[0], doc.Plans[0].Account
	}()
	if window.Exhaustion == nil || window.Exhaustion.Samples != 1 || window.Exhaustion.ExhaustsAt == nil {
		t.Fatalf("missing learned exhaustion: %+v", window)
	}
	args := []string{"usage", "resets", "record", "--account", key, "--window", "5-hour", "--at", now.Format(time.RFC3339), "--json"}
	commandOutput(t, call, args...)
	commandOutput(t, call, args...) // retry should not duplicate the record
	commandOutput(t, call, "usage", "clean", "--json")
	list := commandOutput(t, call, "usage", "resets", "--account", key, "--json")
	var doc struct {
		Resets []usage.GiftedReset
	}
	if err := json.Unmarshal([]byte(list), &doc); err != nil || len(doc.Resets) != 1 || doc.Resets[0].Account != key {
		t.Fatalf("gifted reset document: %s, %v", list, err)
	}
	after := commandOutput(t, call, "usage", "plans", "--offline", "--no-cache", "--json")
	if !strings.Contains(after, `"gifted_reset_at"`) || strings.Contains(after, `"exhaustion"`) {
		t.Fatalf("forecast did not reflect the gifted reset: %s", after)
	}
}

type usageWindowJSON struct {
	Exhaustion *usage.ExhaustionForecast `json:"exhaustion"`
}

func TestUsageRejectsInvalidGiftedReset(t *testing.T) {
	call := testCLI(t)
	_, err := call("usage", "resets", "record", "--account", "openai/codex", "--window", "5-hour", "--at", "tomorrow")
	if failure.Status(err) != failure.StatusMisused {
		t.Fatalf("invalid timestamp: %v", err)
	}
}
