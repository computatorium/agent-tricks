package ratings

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"slices"
	"sort"
	"strings"

	"agenttricks/internal/catalog"
	"agenttricks/internal/failure"
)

// scoreOptions are the settings of `ax models scores` and `recommend`.
type scoreOptions struct {
	source, provider, family, generation, discipline, model string
	workflow, mode, harness, format                         string
	maxCost, maxMinutes                                     float64
	asJSON                                                  bool
	metrics                                                 []string
}

var scoreUsage = "[--metric NAME] [--discipline NAME] [--meta " + strings.Join(metascoreModes, "|") + "] [--provider NAME] [--family NAME] [--generation VERSION] [--model NAME] [--harness NAME] [--max-cost USD] [--max-minutes N] [--source FILE] [--json]"

func scoreCommand(cmd string, args []string, out io.Writer) error {
	opts, err := parseScoreOptions(cmd, args)
	if errors.Is(err, flag.ErrHelp) {
		suffix := ""
		if cmd == "recommend" {
			suffix = " [WORKFLOW]"
		}
		newPrinter(out).Line("ax models %s%s %s", cmd, suffix, scoreUsage)
		return nil
	}
	if err != nil {
		return err
	}
	rows, err := Read(opts.source)
	if err != nil {
		return err
	}
	view := scoreView{Task: opts.workflow, Mode: opts.mode, Measurements: []Score{}, Missing: map[string][]string{}}
	if cmd == "recommend" {
		if err := opts.resolveWorkflow(rows, &view); err != nil {
			return err
		}
	}
	opts.chooseMetrics(rows)
	view.Metrics = opts.metrics
	if err := opts.rank(cmd, rows, &view); err != nil {
		return err
	}
	if opts.asJSON {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		return enc.Encode(view)
	}
	return writeScoreView(out, view)
}

func parseScoreOptions(cmd string, args []string) (scoreOptions, error) {
	var o scoreOptions
	fs := newFlagSet(cmd)
	for _, item := range []struct {
		name string
		dest *string
	}{
		{"source", &o.source}, {"provider", &o.provider}, {"family", &o.family}, {"generation", &o.generation}, {"discipline", &o.discipline}, {"model", &o.model}, {"task", &o.workflow}, {"workflow", &o.workflow}, {"meta", &o.mode}, {"mode", &o.mode}, {"preset", &o.mode}, {"harness", &o.harness}, {"format", &o.format},
	} {
		fs.StringVar(item.dest, item.name, "", "")
	}
	fs.Func("metric", "", func(s string) error {
		for m := range strings.SplitSeq(s, ",") {
			m = strings.TrimSpace(m)
			if m != "" && !slices.Contains(o.metrics, m) {
				o.metrics = append(o.metrics, m)
			}
		}
		return nil
	})
	fs.Float64Var(&o.maxCost, "max-cost", -1, "")
	fs.Float64Var(&o.maxMinutes, "max-minutes", -1, "")
	fs.BoolVar(&o.asJSON, "json", false, "")
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") && cmd == "recommend" {
		o.workflow = args[0]
		args = args[1:]
	}
	if err := parseFlags(fs, cmd, args); err != nil {
		return o, err
	}
	if fs.NArg() != 0 {
		return o, failure.New("unexpected arguments "+strings.Join(fs.Args(), " "), "ax models "+cmd+" takes options only").Misuse().WithHint("ax help models %s", cmd)
	}
	if err := o.validate(fs); err != nil {
		return o, err
	}
	o.asJSON = o.asJSON || o.format == "json"
	return o, nil
}

func (o scoreOptions) validate(fs *flag.FlagSet) error {
	if formats := []string{"json", "table", "text"}; o.format != "" && !slices.Contains(formats, o.format) {
		return failure.UnknownValue("output format", o.format, formats)
	}
	var err error
	fs.Visit(func(f *flag.Flag) {
		var v float64
		switch f.Name {
		case "max-cost":
			v = o.maxCost
		case "max-minutes":
			v = o.maxMinutes
		default:
			return
		}
		if v < 0 || math.IsNaN(v) || math.IsInf(v, 0) {
			err = failure.New("invalid value for --"+f.Name, "it must be finite and nonnegative").Misuse().WithHint("--%s 1", f.Name)
		}
	})
	return err
}

// resolveWorkflow picks the metrics or discipline that evidence a workflow
// and the default metascore mode for a recommendation.
func (o *scoreOptions) resolveWorkflow(rows []Score, view *scoreView) error {
	if o.workflow == "" {
		o.workflow = "build"
		view.Task = o.workflow
	}
	if len(o.metrics) == 0 && o.discipline == "" {
		if basis, ok := workflowEvidence(o.workflow); ok {
			o.metrics = []string{basis.Metric}
			view.Relation = basis.Relation
		} else {
			for _, r := range rows {
				if strings.EqualFold(r.Discipline, o.workflow) {
					o.discipline = r.Discipline
					break
				}
			}
			if o.discipline == "" {
				return failure.New(fmt.Sprintf("no benchmark mapping for workflow %q", o.workflow), "ax has no evidence recorded for it").Misuse().WithHint("--metric NAME or --discipline NAME")
			}
		}
	}
	if o.mode == "" {
		o.mode = metascoreModes[0]
		view.Mode = o.mode
	}
	return nil
}

func (o *scoreOptions) chooseMetrics(rows []Score) {
	if len(o.metrics) == 0 && o.mode != "" && o.discipline == "" {
		o.metrics = []string{generalIndex, codingIndex}
	}
	if len(o.metrics) == 0 {
		for _, r := range rows {
			if (o.discipline == "" || strings.EqualFold(o.discipline, r.Discipline)) && !slices.Contains(o.metrics, r.Metric) {
				o.metrics = append(o.metrics, r.Metric)
			}
		}
	}
	sort.Strings(o.metrics)
}

type scoreCandidate struct {
	label   string
	metrics []string
}

type budgetSelection struct {
	modelConfiguration
	metric string
}

func (o scoreOptions) matchesFilters(r Score) bool {
	if o.provider != "" && !strings.EqualFold(o.provider, r.Provider) || o.family != "" && !strings.EqualFold(o.family, r.Family) || o.generation != "" && o.generation != r.Generation {
		return false
	}
	if o.model != "" && !strings.EqualFold(o.model, r.Model) && !strings.EqualFold(o.model, r.ModelGroup) && !strings.EqualFold(o.model, r.ModelVersion) {
		return false
	}
	return o.harness == "" || strings.EqualFold(o.harness, r.Harness)
}

func (o scoreOptions) overBudget(r Score) bool {
	return o.maxCost >= 0 && (r.CostUSD == nil || *r.CostUSD > o.maxCost) || o.maxMinutes >= 0 && (r.Minutes == nil || *r.Minutes > o.maxMinutes)
}

func (o scoreOptions) budgetKey(r Score) budgetSelection {
	key := budgetSelection{modelConfiguration: r.configuration()}
	if o.mode == "" {
		key.metric = r.Metric
	}
	return key
}

// rank selects the measurements, drops those over budget and, in a metascore
// mode, ranks the model configurations that have every test.
func (o scoreOptions) rank(cmd string, rows []Score, view *scoreView) error {
	selected, candidates, observed := o.selectScores(rows)
	if len(selected) == 0 {
		return failure.New("no matching measured scores", "the selected model, discipline, metric or harness has none").WithHint("ax models scores --json lists what is measured")
	}
	sortScores(selected)
	for _, r := range selected {
		if _, excluded := observed[o.budgetKey(r)]; !excluded {
			view.Measurements = append(view.Measurements, r)
		}
	}
	for _, label := range observed {
		view.Excluded = append(view.Excluded, label)
	}
	sort.Strings(view.Excluded)
	if o.mode != "" {
		var err error
		if view.Ranking, err = RankModels(view.Measurements, o.metrics, "", "", "", "", o.mode); err != nil {
			return err
		}
		for _, c := range candidates {
			for _, m := range o.metrics {
				if !slices.Contains(c.metrics, m) {
					view.Missing[c.label] = append(view.Missing[c.label], m)
				}
			}
		}
	}
	if cmd == "recommend" && len(view.Ranking) > 0 {
		prices, err := ReadPrices("")
		if err != nil {
			return err
		}
		attachBindings(view.Ranking, buildLadder(prices, catalog.Models(), view.Measurements, true))
	}
	return nil
}

func (o scoreOptions) selectScores(rows []Score) ([]Score, map[modelConfiguration]scoreCandidate, map[budgetSelection]string) {
	candidates := map[modelConfiguration]scoreCandidate{}
	observed := map[budgetSelection]string{}
	var selected []Score
	for _, r := range rows {
		if !o.matchesFilters(r) {
			continue
		}
		key := r.configuration()
		c := candidates[key]
		if c.label == "" {
			c.label = r.configurationLabel()
			candidates[key] = c
		}
		if o.discipline != "" && !strings.EqualFold(o.discipline, r.Discipline) || !slices.Contains(o.metrics, r.Metric) {
			continue
		}
		selected = append(selected, r)
		c.metrics = append(c.metrics, r.Metric)
		candidates[key] = c
		if o.overBudget(r) {
			exclusion := o.budgetKey(r)
			label := c.label
			if exclusion.metric != "" {
				label += " (" + exclusion.metric + ")"
			}
			observed[exclusion] = label
		}
	}
	return selected, candidates, observed
}

func sortScores(scores []Score) {
	sort.Slice(scores, func(i, j int) bool {
		a, b := scores[i], scores[j]
		if a.Metric != b.Metric {
			return a.Metric < b.Metric
		}
		if a.Score != b.Score {
			return a.Score > b.Score
		}
		return a.Model < b.Model
	})
}
