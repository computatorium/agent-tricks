package catalog

import (
	"fmt"
	"strings"

	"agenttricks/internal/ui"
)

type MatrixTable struct {
	Columns []string   `json:"columns"`
	Rows    [][]string `json:"rows"`
}

func MatrixData(ids bool, discovered []Model) MatrixTable {
	rows := matrixRows(ids, false, false, discovered)
	return MatrixTable{Columns: rows[0], Rows: rows[1:]}
}

func Matrix(ids bool, discovered []Model) string {
	var output strings.Builder
	rows := matrixRows(ids, false, true, discovered)
	ui.New(&output, ui.Caps{Width: 80}).Table(rows[0], rows[1:])
	output.WriteString("\n* Preview opt-in required by the default catalog.\n")
	return output.String()
}

func MatrixMarkdown(ids bool, discovered []Model) string {
	var output strings.Builder
	rows := matrixRows(ids, true, true, discovered)
	fmt.Fprintf(&output, "| %s |\n", strings.Join(rows[0], " | "))
	output.WriteString("|" + strings.Repeat(" --- |", len(rows[0])) + "\n")
	for _, row := range rows[1:] {
		fmt.Fprintf(&output, "| %s |\n", strings.Join(row, " | "))
	}
	output.WriteString("\n\\* Preview opt-in required by the default catalog. Anthropic Mythos is an explicit selection that requires account access. Use `model = \"opus\"` for a builder upgrade, `model = \"sonnet\"` for review, or `model = \"luna\"` with `effort = \"xhigh\"` for a bounded build.\n")
	return output.String()
}

func matrixRows(ids, docs, markPreview bool, discovered []Model) [][]string {
	header := []string{"Provider"}
	for _, role := range roles {
		header = append(header, strings.ToUpper(role[:1])+role[1:])
	}
	if docs {
		header = append(header, "Model catalog")
	}
	rows := [][]string{header}
	models := inventoryModels(discovered)
	for _, p := range catalogData().Providers {
		row := []string{p.Name}
		for _, role := range roles {
			family := CuratedFamily(p.ID, role)
			if d, ok := DefaultFor(p.ID, role); ok {
				family = d.Family
			}
			candidates, _, _ := nameCandidates(family+"@latest", Options{Preview: true}, models)
			candidates = onRoute(candidates, p.ID)
			if len(candidates) == 0 {
				row = append(row, "")
				continue
			}
			best := latestRelease(candidates, true)
			value := best.Name
			if ids || value == "" {
				value = best.ID
			}
			if markPreview && best.Preview {
				value += "*"
			}
			row = append(row, value)
		}
		if docs {
			row = append(row, "[Provider docs]("+p.Docs+")")
		}
		rows = append(rows, row)
	}
	return rows
}
