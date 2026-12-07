package main

import "agenttricks/internal/enum"

// researchFormat is a --format value of ax research.
type researchFormat string

const (
	researchMarkdown researchFormat = "markdown"
	researchMD       researchFormat = "md"
	researchLaTeX    researchFormat = "latex"
	researchTeX      researchFormat = "tex"
	researchJSON     researchFormat = "json"
)

func researchFormats() []researchFormat {
	return []researchFormat{researchMarkdown, researchMD, researchLaTeX, researchTeX, researchJSON}
}

// matrixFormat is a --format value of ax models matrix.
type matrixFormat string

const (
	matrixText     matrixFormat = "text"
	matrixMarkdown matrixFormat = "markdown"
	matrixJSON     matrixFormat = "json"
)

func matrixFormats() []matrixFormat { return []matrixFormat{matrixText, matrixMarkdown, matrixJSON} }

// parseResearchFormat accepts any case and surrounding space, like every enum.
func parseResearchFormat(text string) (researchFormat, error) {
	return enum.Parse("research format", text, researchFormats())
}

func parseMatrixFormat(text string) (matrixFormat, error) {
	return enum.Parse("models matrix format", text, matrixFormats())
}

// planFormat is a --format value of ax plan and ax expand.
type planFormat string

const (
	planCompact  planFormat = "compact"
	planTable    planFormat = "table"
	planText     planFormat = "text"
	planMarkdown planFormat = "markdown"
	planMD       planFormat = "md"
	planPrompt   planFormat = "prompt"
	planPlain    planFormat = "plain"
	planJSON     planFormat = "json"
)

func planFormats() []planFormat {
	return []planFormat{planCompact, planTable, planText, planMarkdown, planMD, planPrompt, planPlain, planJSON}
}

// isExport says the format is the prompt a delegate reads, not a table.
func (f planFormat) isExport() bool {
	return f == planMarkdown || f == planMD || f == planPrompt || f == planPlain
}

func parsePlanFormat(text string) (planFormat, error) {
	return enum.Parse("plan format", text, planFormats())
}
