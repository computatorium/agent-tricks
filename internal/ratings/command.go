package ratings

import (
	"fmt"
	"io"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"agenttricks/internal/failure"
	"agenttricks/internal/ui"
)

// Command runs a model-evidence command with the default staleness window and
// the notice on standard error. Callers that read models.stale_after use Run.
func Command(args []string, out io.Writer) error {
	return Run(args, out, os.Stderr, DefaultStaleAfter)
}

// Run runs a model-evidence command. When the evidence is older than staleAfter
// (models.stale_after; 0 turns the notice off) it writes one line to notices,
// never to out, so JSON and tables on out stay clean.
func Run(args []string, out, notices io.Writer, staleAfter time.Duration) error {
	if len(args) == 0 {
		return failure.WrongArguments("models", strings.Join(evidenceCommands, "|"))
	}
	err := dispatch(args, out)
	if err == nil && staleAfter > 0 && !slices.Contains(args, "--help") {
		if notice := StaleNotice(time.Now(), staleAfter); notice != "" {
			newPrinter(notices).Note(notice)
		}
	}
	return err
}

// evidenceCommands are the subcommands of `ax models` that Run handles.
var evidenceCommands = []string{"scores", "recommend", "ladder", "prices", "cost"}

func dispatch(args []string, out io.Writer) error {
	switch args[0] {
	case "prices", "cost":
		return priceCommand(args[0], args[1:], out)
	case "ladder":
		return ladderCommand(args[1:], out)
	case "scores", "recommend":
		return scoreCommand(args[0], args[1:], out)
	default:
		return failure.UnknownSubcommand("models", args[0], evidenceCommands)
	}
}

const (
	generalIndex = "AA Intelligence Index v5.0.1"
	codingIndex  = "AA Coding Agent Index v2.1"
)

type taskEvidence struct{ Metric, Relation string }

func workflowEvidence(name string) (taskEvidence, bool) {
	switch strings.ToLower(name) {
	case "build", "builder", "implementation", "coding", "debug", "debugging", "bugfix", "fix", "fixer", "repair", "integration", "integrate", "integrator", "refactor", "refactoring", "test", "testing", "prototype", "prototyping", "frontend", "full-stack", "systems", "cli", "compiler", "web", "feature", "update", "rewrite", "bootstrap", "oneshot", "one-shot", "script":
		return taskEvidence{codingIndex, "coding-agent task completion"}, true
	case "review", "reviewer", "code-review", "adversarial", "security", "security-review", "audit", "defensive-security", "defensive-security-review":
		return taskEvidence{codingIndex, "coding-agent proxy for review, with no separate measurement of vulnerability detection"}, true
	case "orchestration", "orchestrator", "coordinate", "coordinator", "coordination", "tools", "automation":
		return taskEvidence{"AutomationBench", "tool-use proxy for coordinating work"}, true
	case "data", "extract":
		return taskEvidence{"Terminal-Bench-Science 0.1", "scientific terminal task proxy for working with data"}, true
	case "research", "researcher", "science":
		return taskEvidence{"Terminal-Bench-Science 0.1", "scientific terminal tasks"}, true
	case "grading", "grade", "critic", "critique", "critical-grading", "expert-grading", "critical-expert-grading", "expert", "grade-critical", "explore", "reasoning", "design", "architecture", "planning", "plan", "general":
		return taskEvidence{generalIndex, "general reasoning proxy for the requested workflow"}, true
	case "vision", "visual":
		return taskEvidence{"Chartography no tools", "visual chart understanding"}, true
	case "knowledge":
		return taskEvidence{"HLE with tools", "knowledge-intensive tasks with tools"}, true
	}
	return taskEvidence{}, false
}

type scoreView struct {
	Task         string              `json:"task,omitempty"`
	Relation     string              `json:"evidence_type,omitempty"`
	Mode         string              `json:"meta,omitempty"`
	Metrics      []string            `json:"metrics"`
	Ranking      []Rank              `json:"ranking,omitempty"`
	Missing      map[string][]string `json:"missing_metrics,omitempty"`
	Measurements []Score             `json:"measurements"`
	Excluded     []string            `json:"excluded_by_budget,omitempty"`
}

func attachBindings(ranks []Rank, ladder []ladderEntry) {
	indices := make(map[modelConfiguration]int, len(ranks))
	for i, r := range ranks {
		indices[r.configuration] = i
	}
	for _, entry := range ladder {
		if entry.Inventory == "registry" || entry.Archived {
			continue
		}
		coverage := make(map[int]map[string]bool)
		for _, measurement := range entry.Benchmarks {
			i, ok := indices[measurement.configuration()]
			if !ok || !ranks[i].metrics[measurement.Metric] {
				continue
			}
			if coverage[i] == nil {
				coverage[i] = make(map[string]bool)
			}
			coverage[i][measurement.Metric] = true
		}
		for i, measured := range coverage {
			if len(measured) != ranks[i].Measures {
				continue
			}
			b := Binding{Selector: entry.Route + "/" + entry.ID, Status: entry.Status, Source: entry.Source}
			if !slices.Contains(ranks[i].Bindings, b) {
				ranks[i].Bindings = append(ranks[i].Bindings, b)
			}
		}
	}
	for _, r := range ranks {
		sort.Slice(r.Bindings, func(i, j int) bool {
			a, b := r.Bindings[i], r.Bindings[j]
			directA, directB := strings.HasPrefix(a.Selector, r.Provider+"/"), strings.HasPrefix(b.Selector, r.Provider+"/")
			if directA != directB {
				return directA
			}
			return a.Selector < b.Selector
		})
	}
}

// metascoreExplanations say how each metascore mode combines the scores.
var metascoreExplanations = map[string]string{"mean": "arithmetic mean of the selected scores", "balanced": "equal-weight mean of discipline averages", "floor": "lowest discipline average"}

func writeScoreView(out io.Writer, v scoreView) error {
	p := newPrinter(out)
	if v.Task != "" {
		p.Line("Workflow  %s", v.Task)
		if v.Relation != "" {
			p.Line("Evidence  %s", v.Relation)
		}
	}
	if v.Mode != "" {
		writeRanking(p, v)
	}
	if len(v.Excluded) > 0 {
		p.Line("No qualifying measured cost/time for %s.", strings.Join(v.Excluded, ", "))
	}
	p.Line("")
	rows := make([][]string, 0, len(v.Measurements))
	for _, r := range v.Measurements {
		rows = append(rows, []string{r.Model, known(r.ModelVersion), r.Metric, fmt.Sprintf("%g", r.Score), observedValue(r.CostUSD), observedValue(r.Minutes), known(r.Harness), known(r.configuration().effort), r.Date, r.Source})
	}
	p.Table([]string{"MODEL", "VERSION", "TEST", "SCORE", "USD/TASK", "MIN/TASK", "HARNESS", "EFFORT", "AS OF", "SOURCE"}, rows)
	return p.Err()
}

func writeRanking(p *ui.Printer, v scoreView) {
	p.Line("Metascore  %s (%s)", v.Mode, metascoreExplanations[v.Mode])
	p.Line("Tests  %s", strings.Join(v.Metrics, ", "))
	if len(v.Ranking) == 0 {
		p.Line("No model configuration has observations for every required test within these limits.")
	} else {
		headers := []string{"MODEL", "VERSION", "PROVIDER", "SCORE / 100", "TESTS", "TESTED EFFORT", "HARNESS"}
		if v.Task != "" {
			headers = append(headers, "PUBLISHED ROUTE")
		}
		rows := make([][]string, 0, len(v.Ranking))
		for _, r := range v.Ranking {
			row := []string{r.Model, known(r.ModelVersion), r.Provider, fmt.Sprintf("%.2f", r.Score), strconv.Itoa(r.Measures), strings.Join(r.Efforts, " / "), known(r.Harness)}
			if v.Task != "" {
				row = append(row, publishedRoute(r.Bindings))
			}
			rows = append(rows, row)
		}
		p.Table(headers, rows)
	}
	if len(v.Missing) > 0 {
		p.Line("Incomplete benchmark coverage for %d model configurations. --json lists each missing test.", len(v.Missing))
	}
}

func publishedRoute(bindings []Binding) string {
	if len(bindings) == 0 {
		return "unknown"
	}
	b := bindings[0]
	route := b.Selector
	if b.Status != "" {
		route += " (" + b.Status + ")"
	}
	if len(bindings) > 1 {
		route += fmt.Sprintf(" (+%d)", len(bindings)-1)
	}
	return route
}

func observedValue(v *float64) string {
	if v == nil {
		return "unknown"
	}
	return strconv.FormatFloat(*v, 'f', -1, 64)
}
func known(v string) string {
	if v == "" {
		return "unknown"
	}
	return v
}
