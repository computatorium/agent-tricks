package measure

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"agenttricks/internal/failure"
	"agenttricks/internal/record"
	"agenttricks/internal/ui"
)

func Eval(a, b record.Run, out io.Writer) error {
	if a.Task != b.Task {
		return failure.New("cannot compare runs "+a.ID+" and "+b.ID, "they have different task text").WithHint("compare two runs of the same task")
	}
	if a.Base != b.Base {
		return failure.New("cannot compare runs "+a.ID+" and "+b.ID, "they have different base revisions").WithHint("compare two runs started from the same revision")
	}
	if a.Base == "" {
		return failure.New("cannot compare runs "+a.ID+" and "+b.ID, "they have no recorded base revision").WithHint("run both inside a git repository so ax records the revision")
	}
	p := ui.New(out, ui.Detect(out, os.Getenv, ui.ModeAuto))
	p.Print("Base revision", a.Base)
	p.Table([]string{"Metric", a.ID, b.ID, "B minus A"}, [][]string{
		{"Profile", profile(a), profile(b)},
		{"Host", a.Host, b.Host},
		{"Status", a.Status, b.Status},
		durationRow("Wall time", a.Duration, b.Duration),
		durationRow("Reviewer session time", a.ReviewTime, b.ReviewTime),
		countRow("Host sessions recorded", &a.Calls, &b.Calls),
		countRow("Model calls", a.ModelCalls, b.ModelCalls),
		countRow("Completed repair sessions", a.RepairSessions, b.RepairSessions),
		countRow("Input tokens", a.InputTokens, b.InputTokens),
		countRow("Output tokens", a.OutputTokens, b.OutputTokens),
		{"Passed checks recorded", strconv.Itoa(len(a.Checks)), strconv.Itoa(len(b.Checks))},
	})
	writeChecks(p, a, b)
	return p.Err()
}

// writeChecks says whether the two runs recorded the same passing checks.
func writeChecks(p *ui.Printer, a, b record.Run) {
	checksA, checksB := slices.Clone(a.Checks), slices.Clone(b.Checks)
	slices.Sort(checksA)
	slices.Sort(checksB)
	switch {
	case len(checksA) == 0 && len(checksB) == 0:
		p.Print("\nCorrectness evidence is unavailable for both runs.")
	case slices.Equal(checksA, checksB):
		p.Print("\nBoth runs recorded passing checks for", strings.Join(checksA, ", "))
	default:
		p.Line("\nThe recorded checks differ.")
		p.Line("%s  %s", a.ID, checkList(checksA))
		p.Line("%s  %s", b.ID, checkList(checksB))
	}
}

func profile(r record.Run) string {
	var p struct {
		Profile string `json:"profile"`
	}
	if json.Unmarshal(r.Plan, &p) == nil && p.Profile != "" {
		return p.Profile
	}
	return "unavailable"
}

func checkList(checks []string) string {
	if len(checks) == 0 {
		return "unavailable"
	}
	return strings.Join(checks, ", ")
}

func durationRow(name string, a, b time.Duration) []string {
	text := func(d time.Duration) string {
		if d <= 0 {
			return "unavailable"
		}
		return d.Round(time.Millisecond).String()
	}
	delta := "unavailable"
	if a > 0 && b > 0 {
		change := (b - a).Round(time.Millisecond)
		delta = change.String()
		if change > 0 {
			delta = "+" + delta
		}
	}
	return []string{name, text(a), text(b), delta}
}

func countRow(name string, a, b *int) []string {
	text := func(n *int) string {
		if n == nil {
			return "unavailable"
		}
		return strconv.Itoa(*n)
	}
	delta := "unavailable"
	if a != nil && b != nil {
		delta = fmt.Sprintf("%+d", *b-*a)
	}
	return []string{name, text(a), text(b), delta}
}
