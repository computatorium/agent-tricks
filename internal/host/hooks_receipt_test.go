package host

import (
	"context"
	"slices"
	"testing"
	"time"

	"agenttricks/internal/activity"
	"agenttricks/internal/awake"
)

// TestActivitySeesInstalledHooks pins the receipt format the activity reader
// decodes on its own to the one install writes, through on and off.
func TestActivitySeesInstalledHooks(t *testing.T) {
	fakeAX(t)
	isolateHome(t)
	dir, err := IntegrationStateDir()
	if err != nil {
		t.Fatal(err)
	}
	reader := activity.NewReader(activity.Options{StateDir: t.TempDir(), HookDir: t.TempDir(), ReceiptDir: dir,
		Now: time.Now, Awake: func(context.Context) (awake.State, error) { return awake.State{}, nil }})
	hooks := func() []string {
		t.Helper()
		o, err := reader.Read(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return o.Hooks
	}
	events, _ := HookSupport("claude")
	if _, err := InstallHooks(t.Context(), "claude", events, false); err != nil {
		t.Fatal(err)
	}
	if got := hooks(); !slices.Equal(got, []string{"claude"}) {
		t.Errorf("after ax hook on: hooks = %v", got)
	}
	if _, err := RemoveHooks(t.Context(), "claude", false); err != nil {
		t.Fatal(err)
	}
	if got := hooks(); len(got) != 0 {
		t.Errorf("after ax hook off: hooks = %v", got)
	}
}
