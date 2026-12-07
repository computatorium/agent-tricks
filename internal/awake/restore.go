package awake

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
)

var schemeGUID = regexp.MustCompile(`(?i)\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b`)

func (m *Manager) activeScheme(ctx context.Context) (string, error) {
	out, err := m.Output(ctx, []string{"powercfg", "/getactivescheme"})
	if err != nil {
		return "", fmt.Errorf("read active Windows power plan: %w", err)
	}
	scheme := schemeGUID.FindString(string(out))
	if scheme == "" {
		return "", errors.New("read active Windows power plan: powercfg returned no scheme GUID")
	}
	return scheme, nil
}

func (m *Manager) lidValues(ctx context.Context, scheme string) (string, string, error) {
	out, err := m.Output(ctx, []string{"powercfg", "/query", scheme, "SUB_BUTTONS", "LIDACTION"})
	if err != nil {
		return "", "", fmt.Errorf("read lid action for %s: %w", scheme, err)
	}
	return parseLidIndexes(string(out))
}

func (m *Manager) applyLid(ctx context.Context, r *record) error {
	scheme, err := m.activeScheme(ctx)
	if err != nil {
		return err
	}
	ac, dc, err := m.lidValues(ctx, scheme)
	if err != nil {
		return err
	}
	r.Restore = lidCommands(scheme, ac, dc)
	if err := m.save(*r); err != nil {
		return err
	}
	err = m.setLid(ctx, lidCommands(scheme, "0", "0"))
	r.LidApplied = err == nil
	return err
}

func (m *Manager) setLid(ctx context.Context, steps [][]string) error {
	if len(steps) != 2 || len(steps[0]) != 6 || len(steps[1]) != 6 || schemeGUID.FindString(steps[0][2]) != steps[0][2] || steps[0][2] == "" || steps[0][2] != steps[1][2] {
		return errors.New("original power plan is unknown; identify it before restoring the lid action")
	}
	scheme := steps[0][2]
	for _, step := range lidCommands(scheme, steps[0][5], steps[1][5]) {
		if err := m.Run(ctx, step); err != nil {
			return fmt.Errorf("set lid action for %s: %w", scheme, err)
		}
	}
	active, err := m.activeScheme(ctx)
	if err != nil {
		return err
	}
	if strings.EqualFold(active, scheme) {
		if err := m.Run(ctx, []string{"powercfg", "/setactive", "SCHEME_CURRENT"}); err != nil {
			return fmt.Errorf("refresh current power plan: %w", err)
		}
	}
	ac, dc, err := m.lidValues(ctx, scheme)
	if err != nil {
		return err
	}
	if ac != steps[0][5] || dc != steps[1][5] {
		return fmt.Errorf("powercfg did not confirm the lid action for %s", scheme)
	}
	return nil
}

// Off drops every owner, stops the holder and undoes elevated steps.
func (m *Manager) Off(ctx context.Context) error {
	if _, err := os.Stat(m.Dir); os.IsNotExist(err) {
		return nil // nothing was ever held; do not create state just to clear it
	}
	return m.locked(ctx, func() error {
		r, err := m.load()
		if err != nil {
			// A damaged record must not trap the user: off still releases.
			r = record{}
		}
		return m.shutdown(ctx, r, true)
	})
}

// shutdown stops the holder and undoes elevated steps. Only the foreground
// ax awake off (foreground true) may run sudo, because only it has a terminal
// for the password prompt; a hook or the holder leaves sudo steps recorded and
// the record says the exact command. A step stays recorded until the setting
// is confirmed restored, so a later off can finish the job.
func (m *Manager) shutdown(ctx context.Context, r record, foreground bool) error {
	if m.holderRunning(r) {
		if err := m.Kill(r.Holder); err != nil {
			return fmt.Errorf("stop keep-awake holder %d: %w", r.Holder, err)
		}
	}
	pending, failure := m.restore(ctx, r.Restore, foreground)
	if len(pending) == 0 {
		m.clear()
		return nil
	}
	saveErr := m.save(record{Restore: pending})
	if !foreground {
		return saveErr // the pending commands are in the record and in ax awake status
	}
	if legacyLid(pending) {
		return errors.Join(saveErr, failure)
	}
	return errors.Join(saveErr,
		fmt.Errorf("keep awake released but a system setting is not restored%s: run %s yourself, or ax awake off again; the undo stays recorded until it works",
			reason(failure), joinCommands(pending)))
}

func legacyLid(steps [][]string) bool {
	for _, step := range steps {
		if len(step) > 2 && step[0] == "powercfg" && strings.EqualFold(step[2], "SCHEME_CURRENT") {
			return true
		}
	}
	return false
}

func reason(err error) string {
	if err == nil {
		return ""
	}
	return " (" + err.Error() + ")"
}

func joinCommands(steps [][]string) string {
	parts := make([]string, len(steps))
	for i, s := range steps {
		parts[i] = joinArgs(s)
	}
	return strings.Join(parts, " && ")
}

// restore runs the undo commands and returns those not yet done. A sudo step
// is left alone unless foreground. A step counts as done only after its
// effect is confirmed.
func (m *Manager) restore(ctx context.Context, steps [][]string, foreground bool) (pending [][]string, failure error) {
	if len(steps) > 0 && len(steps[0]) > 0 && steps[0][0] == "powercfg" {
		if err := m.setLid(ctx, steps); err != nil {
			return steps, err
		}
		return nil, nil
	}
	for _, step := range steps {
		if step[0] == sudoCommand && !foreground {
			pending = append(pending, step)
			continue
		}
		err := m.Run(ctx, step)
		if err == nil {
			err = m.confirm(ctx, step)
		}
		if err != nil {
			pending = append(pending, step)
			failure = errors.Join(failure, fmt.Errorf("undo with %s: %w", step[0], err))
		}
	}
	return pending, failure
}

var sleepDisabledRE = regexp.MustCompile(`(?m)^\s*SleepDisabled\s+(\d)`)

// sleepDisabled reads pmset's SleepDisabled: 1, 0, or -1 when unknown.
func (m *Manager) sleepDisabled(ctx context.Context) int {
	out, err := m.Output(ctx, []string{"pmset", "-g"})
	if err != nil {
		return -1
	}
	match := sleepDisabledRE.FindSubmatch(out)
	if match == nil {
		return -1
	}
	return int(match[1][0] - '0')
}

// confirm checks that an undo step did what it says. A setting that cannot be
// read back is taken at the command's word; one read back as unchanged is not.
func (m *Manager) confirm(ctx context.Context, step []string) error {
	if len(step) >= 5 && step[0] == sudoCommand && step[1] == "pmset" && step[3] == "disablesleep" {
		if want := int(step[4][0] - '0'); m.sleepDisabled(ctx) == 1-want {
			return errors.New("pmset still reports the old disablesleep value")
		}
	}
	return nil
}
