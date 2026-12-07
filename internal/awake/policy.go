package awake

import (
	"context"
	"errors"
	"strings"
)

// ownerPlan merges the targets each live owner requests on the current power source.
func (m *Manager) ownerPlan(ctx context.Context, r *record, pid int) Plan {
	probe := m.Power
	if probe == nil {
		probe = m.readPower
	}
	power, err := probe(ctx)
	if err != nil {
		power = PowerState{}
	}
	r.OnBattery = power.OnBattery
	wanted := map[Target]bool{}
	elevate := false
	pause := ""
	add := func(c Config) {
		switch {
		case power.OnBattery && c.Power == PowerAC:
			pause = "on battery"
			return
		case power.OnBattery && c.BatteryFloor > 0 && power.Percent >= 0 && power.Percent < c.BatteryFloor:
			pause = "battery below floor"
			return
		}
		for _, t := range c.Targets {
			wanted[t] = true
			if t == TargetLid && c.Elevate {
				elevate = true
			}
		}
	}
	if len(r.Owners) == 0 {
		add(r.Config)
	} else {
		for _, owner := range r.Owners {
			add(r.Policies[owner.Name])
		}
	}
	var targets []Target
	for _, t := range Targets() {
		if wanted[t] {
			targets = append(targets, t)
		}
	}
	if len(targets) > 0 {
		pause = ""
	}
	plan := BuildPlan(m.Platform, targets, PlanOptions{HolderPID: pid, Reason: "ax: agents are working", Elevate: elevate, Has: m.Has})
	r.Targets, r.Unsupported, r.Notes, r.Paused = plan.Supported, plan.Unsupported, plan.Notes, pause
	return plan
}

// A Windows lid change belongs only to owners who requested elevation and lid together.
func (m *Manager) reconcileLid(ctx context.Context, r *record, plan Plan) error {
	if m.Platform != PlatformWindows {
		return nil
	}
	if plan.ChangeLid {
		if len(r.Restore) == 0 {
			return m.applyLid(ctx, r)
		}
		scheme, err := m.activeScheme(ctx)
		if err != nil {
			r.LidApplied = false
			return err
		}
		if legacyLid(r.Restore) || len(r.Restore[0]) < 3 || !strings.EqualFold(scheme, r.Restore[0][2]) {
			r.LidApplied = false
			return errors.New("lid override belongs to a different power plan")
		}
		if !r.LidApplied {
			err = m.setLid(ctx, lidCommands(scheme, "0", "0"))
			r.LidApplied = err == nil
		}
		return err
	}
	r.LidApplied = false
	if len(r.Restore) > 0 {
		pending, err := m.restore(ctx, r.Restore, false)
		r.Restore = pending
		return err
	}
	return nil
}
