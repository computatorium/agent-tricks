package ratings

import (
	"io"
	"strconv"
	"strings"

	"agenttricks/internal/ui"
)

func writeLadder(out io.Writer, rows []ladderEntry, order string) error {
	p := newPrinter(out)
	dot := " " + p.Glyph(ui.GlyphDot) + " "
	p.Line("Model routes %d%ssorted by %s%sbase prices in USD per million text tokens%s? means unknown", len(rows), dot, order, dot, dot)
	if order == "speed" {
		p.Line("Speed sorting uses the route's published throughput or the fastest measured model configuration with throughput evidence.")
	}
	headers := []string{"ROUTE / MODEL", "FAMILY", "GEN", "RELEASE", "STATUS", "TIER", "IN/OUT", "TOK/S", "FIRST TOK SEC", "FIRST ANSWER SEC", "TASK MIN", "CONTEXT", "TOOLS/JSON/REASON/OPEN"}
	table := make([][]string, 0, len(rows))
	for _, row := range rows {
		table = append(table, ladderRow(row))
	}
	p.Table(headers, table)
	return p.Err()
}

func ladderRow(row ladderEntry) []string {
	context := "?"
	if row.ContextWindow > 0 {
		context = strconv.FormatInt(row.ContextWindow, 10)
	}
	status := row.Status
	if row.Archived {
		status = "archived"
	} else if status == "" && row.Inventory == "registry" {
		status = "registry"
	}
	var throughputs, firstAnswers, benchTimes []string
	if row.OutputTokensPerSecond != nil {
		throughputs = append(throughputs, ladderRate(row.OutputTokensPerSecond))
	}
	for _, score := range row.Benchmarks {
		if score.Speed != nil {
			throughputs = append(throughputs, ladderRate(score.Speed)+" "+speedBenchmarkLabel(score))
		}
		if score.FirstAnswerSeconds != nil {
			firstAnswers = append(firstAnswers, ladderRate(score.FirstAnswerSeconds)+" "+speedBenchmarkLabel(score))
		}
		if score.Minutes != nil {
			benchTimes = append(benchTimes, strings.TrimSpace(ladderRate(score.Minutes)+" "+score.Harness))
		}
	}
	return []string{row.Route + "/" + row.ID,
		ladderValue(row.primaryFamily()), ladderValue(row.Generation), ladderValue(row.ReleaseDate), ladderValue(status), ladderValue(row.Tier),
		ladderRate(row.Input) + "/" + ladderRate(row.Output), ladderValue(strings.Join(throughputs, ", ")), ladderRate(row.TimeToFirstTokenSeconds),
		ladderValue(strings.Join(firstAnswers, ", ")), ladderValue(strings.Join(benchTimes, ", ")), context,
		ladderBool(row.ToolCall) + "/" + ladderBool(row.StructuredOutput) + "/" + ladderBool(row.Reasoning) + "/" + ladderBool(row.OpenWeights)}
}

func speedBenchmarkLabel(score Score) string {
	source := score.SpeedSource
	if source == "" {
		source = score.Source
	}
	domain, _, _ := strings.Cut(strings.TrimPrefix(source, "https://"), "/")
	configuration := score.Provider
	if score.Effort != "" {
		configuration += " " + score.Effort
	}
	return "(" + domain + " benchmark, " + configuration + ")"
}

func ladderRate(value *float64) string {
	if value == nil {
		return "?"
	}
	return rateText(value)
}

func ladderValue(value string) string {
	if value == "" {
		return "?"
	}
	return value
}

func ladderBool(value *bool) string {
	if value == nil {
		return "?"
	}
	if *value {
		return "yes"
	}
	return "no"
}
