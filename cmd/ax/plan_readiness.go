package main

import (
	"context"
	"time"

	"agenttricks/internal/core"
	"agenttricks/internal/planning"
	"agenttricks/internal/usage"
	usageapp "agenttricks/internal/usage/app"
)

func (a app) assess(ctx context.Context, p *core.Plan) error {
	readings, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	return planning.Assess(ctx, a.dir, a.cfg.Harness, p, a.tokenOverride(), a.localPlans(readings), time.Now())
}

func (a app) localPlans(ctx context.Context) []usage.Plan {
	conf := usageapp.Config{Offline: true, UseCache: true}.WithSettings(a.cfg)
	session, err := usageapp.Open(conf)
	if err != nil {
		return nil // no usage data means no limit warning
	}
	defer session.Close() // the cache is an optimisation only
	if _, err := session.Refresh(ctx, nil); err != nil {
		return nil
	}
	return session.Snapshot(usage.Filter{}).Plans
}

// tokenOverride is --input-tokens and --output-tokens per session, when both
// are given; preparePlan has already refused one without the other.
func (a app) tokenOverride() *core.Tokens {
	if !a.o.has("input-tokens") || !a.o.has("output-tokens") {
		return nil
	}
	in, inErr := a.o.integer("input-tokens", 0)
	out, outErr := a.o.integer("output-tokens", 0)
	if inErr != nil || outErr != nil {
		return nil // the caller reports the malformed number
	}
	return &core.Tokens{Input: in, Output: out}
}
