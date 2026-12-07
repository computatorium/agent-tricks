package app

import (
	"context"
	"fmt"
	"strings"
	"time"

	"agenttricks/internal/failure"
	"agenttricks/internal/usage"
	"agenttricks/internal/usage/report"
)

const ResetUsage = "resets [record --account KEY --window LABEL [--at RFC3339]] [--json]"

func runResets(ctx context.Context, r Request) error {
	path := r.Base.ResetPath
	if path == "" {
		var err error
		path, err = usage.GiftedResetPath()
		if err != nil {
			return err
		}
	}
	switch {
	case len(r.Words) == 1:
		for _, flag := range []string{"window", "at"} {
			if flagOn(r.Flags, flag) {
				return resetUsageError("--" + flag + " requires the record action")
			}
		}
		return showResets(r, path)
	case len(r.Words) == 2 && strings.EqualFold(strings.TrimSpace(r.Words[1]), "record"):
		return recordReset(ctx, r, path)
	default:
		return resetUsageError("use resets by itself or with the record action")
	}
}

func resetUsageError(cause string) error {
	return failure.New("usage resets", cause).Misuse().WithHint("ax usage %s", ResetUsage)
}

func recordReset(ctx context.Context, r Request, path string) error {
	now := time.Now
	if r.Base.Now != nil {
		now = r.Base.Now
	}
	at := now()
	reset := usage.GiftedReset{
		Account: strings.TrimSpace(r.Flags["account"]),
		Window:  strings.TrimSpace(r.Flags["window"]),
		At:      at,
	}
	if text, ok := r.Flags["at"]; ok {
		var err error
		reset.At, err = time.Parse(time.RFC3339, text)
		if err != nil || reset.At.After(at) {
			return resetUsageError("--at needs a past or current RFC3339 timestamp, such as 2026-10-12T14:30:00Z")
		}
	}
	reset.At = reset.At.UTC()
	if err := reset.Validate(); err != nil {
		return resetUsageError(err.Error())
	}
	if err := usage.RecordGiftedReset(ctx, path, reset); err != nil {
		return failure.During("record gifted reset", err)
	}
	if flagOn(r.Flags, "json") || r.Out.Caps().JSON {
		return writeSafeJSON(r.Out, reset)
	}
	r.Out.Line(fmt.Sprintf("Recorded gifted reset for %s, %s, at %s", report.Clean(reset.Account), report.Clean(reset.Window), reset.At.Format(time.RFC3339)))
	return nil
}

func showResets(r Request, path string) error {
	resets, err := usage.ReadGiftedResets(path)
	if err != nil {
		return failure.During("list gifted resets", err)
	}
	if flagOn(r.Flags, "account") {
		var matching []usage.GiftedReset
		for _, reset := range resets {
			if reset.Account == r.Flags["account"] {
				matching = append(matching, reset)
			}
		}
		resets = matching
	}
	if flagOn(r.Flags, "json") || r.Out.Caps().JSON {
		if resets == nil {
			resets = []usage.GiftedReset{}
		}
		return writeSafeJSON(r.Out, map[string][]usage.GiftedReset{"resets": resets})
	}
	if len(resets) == 0 {
		r.Out.Note("no gifted resets recorded")
		return nil
	}
	rows := make([][]string, 0, len(resets))
	for _, reset := range resets {
		rows = append(rows, []string{report.Clean(reset.Account), report.Clean(reset.Window), reset.At.Format(time.RFC3339)})
	}
	r.Out.Table([]string{"account", "window", "observed at"}, rows)
	return nil
}
