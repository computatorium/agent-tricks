package reset

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// Runner runs a command and returns its stdout; tests inject a fake.
type Runner func(ctx context.Context, argv []string) ([]byte, error)

// Running returns the confirmed live harnesses for a preview.
func Running(ctx context.Context, goos OS, run Runner, names []string) []string {
	var live []string
	for _, name := range names {
		if found, _ := IsRunning(ctx, goos, run, name); found {
			live = append(live, name)
		}
	}
	return live
}

// IsRunning distinguishes an idle harness from an unavailable process probe.
func IsRunning(ctx context.Context, goos OS, run Runner, name string) (bool, error) {
	h, err := Lookup(name)
	if err != nil {
		return false, err
	}
	var probes [][]string
	for _, binary := range h.Processes {
		if goos == OSWindows {
			probes = append(probes, []string{"tasklist", "/FI", "IMAGENAME eq " + binary + ".exe", "/NH", "/FO", "CSV"})
		} else {
			probes = append(probes, []string{"pgrep", "-xi", binary})
		}
	}
	if goos != OSWindows {
		for _, pattern := range h.CommandLines {
			probes = append(probes, []string{"pgrep", "-fi", pattern})
		}
	}
	var probeErr error
	for _, argv := range probes {
		output, err := run(ctx, argv)
		if err != nil {
			var exit interface{ ExitCode() int }
			if ctx.Err() == nil && argv[0] == "pgrep" && errors.As(err, &exit) && exit.ExitCode() == 1 {
				continue // pgrep uses status 1 for a successful search with no matches
			}
			probeErr = fmt.Errorf("check %s with %s: %w", name, argv[0], err)
			continue
		}
		if argv[0] == "tasklist" {
			image := strings.TrimPrefix(argv[2], "IMAGENAME eq ")
			if strings.Contains(strings.ToLower(string(output)), strings.ToLower(image)) {
				return true, nil
			}
		} else if strings.TrimSpace(string(output)) != "" {
			return true, nil
		}
	}
	return false, probeErr
}
