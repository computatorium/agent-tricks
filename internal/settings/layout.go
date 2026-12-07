package settings

import (
	"context"
	"errors"
	"fmt"

	"agenttricks/internal/dash/layout"
	"agenttricks/internal/failure"
)

// ErrLayoutChanged marks a save based on a layout that is no longer current.
var ErrLayoutChanged = errors.New("dashboard layout changed")

// ErrLayoutOverridden marks a layout shadowed by a higher-priority setting.
var ErrLayoutOverridden = errors.New("dashboard layout is overridden")

// WriteLayoutContext saves a layout only if expected is still the effective
// value. The comparison and replacement share the user settings write lock.
func WriteLayoutContext(ctx context.Context, project, profile, host, expected, value string) error {
	spec, _ := Lookup(layout.Setting) // the layout setting is registered
	expected, err := normalizeValue(spec, expected)
	if err != nil {
		return err
	}
	value, err = normalizeValue(spec, value)
	if err != nil {
		return err
	}
	return changeSettingChecked(ctx, project, profile, layout.Setting, &value, true, func(next document) (bool, error) {
		docs, err := readDocuments(project)
		if err != nil {
			return false, err
		}
		current, err := resolveLayers(docs, profile, "", host)
		if err != nil {
			return false, err
		}
		if current.Option(layout.Setting) != expected {
			return false, failure.New("cannot save dashboard layout", "another editor changed it").
				WithHint("reopen the dashboard layout editor and apply the change again").Wrapping(ErrLayoutChanged)
		}
		if value == expected {
			return false, nil
		}
		// Preserve the path recorded in sources, including when the settings
		// writer resolved a symlink before taking the lock.
		next.path = docs[0].path
		docs[0] = next
		candidate, err := resolveLayers(docs, profile, "", host)
		if err != nil {
			return false, err
		}
		if candidate.Option(layout.Setting) != value {
			return false, failure.New("cannot save dashboard layout", fmt.Sprintf("a higher-priority setting keeps the layout from %s", candidate.Sources[layout.Setting])).
				WithHint("ax config get dash.layout").Wrapping(ErrLayoutOverridden)
		}
		return true, nil
	})
}
