package app

import (
	"bufio"
	"context"
	"fmt"
	"strings"

	"agenttricks/internal/usage"
	"agenttricks/internal/usage/report"
)

// signInAnswer says whether a line answers the sign-in question with yes.
func signInAnswer(line string) bool {
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return true
	}
	return false
}

// setup prints each harness's status. In an interactive online session it offers to run the
// sign-in command of an installed harness that has no usage yet; elsewhere
// it prints the command as a hint.
func setup(ctx context.Context, r Request, s usage.Snapshot) error {
	offer := !r.Base.Offline && !flagOn(r.Flags, "offline") && r.Interactive && r.Login != nil && r.In != nil
	harnesses := s.Harnesses
	if offer {
		// The offer replaces the printed hint.
		harnesses = append([]usage.HarnessStatus(nil), harnesses...)
		for i := range harnesses {
			if report.StatusOf(harnesses[i]) == report.SetupNoUsage {
				harnesses[i].Login = nil
			}
		}
	}
	report.Setup(r.Out, harnesses)
	if !offer {
		return nil
	}
	reader := bufio.NewReader(r.In)
	for _, h := range s.Harnesses {
		if report.StatusOf(h) != report.SetupNoUsage || len(h.Login) == 0 {
			continue
		}
		r.Out.Line("  Sign in to %s by running %s? [y/N]", h.Name, strings.Join(h.Login, " "))
		answer, err := reader.ReadString('\n')
		if !signInAnswer(answer) {
			if err != nil {
				return nil // the input ended: stop asking
			}
			continue
		}
		path, lookErr := r.Base.withLookPath()(h.Login[0])
		if lookErr != nil {
			r.Progress.Note(fmt.Sprintf("note: could not find %s: %v", h.Login[0], lookErr))
			continue
		}
		if err := r.Login(ctx, append([]string{path}, h.Login[1:]...)); err != nil {
			r.Progress.Note(fmt.Sprintf("note: could not run %s: %v", strings.Join(h.Login, " "), err))
		}
	}
	return nil
}
