package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"agenttricks/internal/research"
)

func TestResearchSourcesListByGroupAndScrapeMode(t *testing.T) {
	isolate(t)
	t.Chdir(t.TempDir())
	var out bytes.Buffer
	if err := runCLI(t.Context(), []string{"research", "sources", "--json"}, &out, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	var rows []research.SourceStatus
	if err := json.Unmarshal(out.Bytes(), &rows); err != nil || len(rows) == 0 {
		t.Fatal(err, out.String())
	}
	last := -1
	for _, row := range rows {
		g, err := research.ParseGroup(row.Group)
		if err != nil || int(g) < last || row.Method == "" || row.Availability == "" {
			t.Fatalf("row %+v out of group order or incomplete: %v", row, err)
		}
		last = int(g)
	}
	out.Reset()
	if err := runCLI(t.Context(), []string{"research", "sources"}, &out, &bytes.Buffer{}); err != nil || !strings.Contains(out.String(), "reference") {
		t.Fatal(err, out.String())
	}
}

func TestResearchErrorsHaveTheSharedShape(t *testing.T) {
	isolate(t)
	t.Chdir(t.TempDir())
	tests := []struct {
		name  string
		args  []string
		first string
		hint  string
	}{
		{"unknown option", []string{"research", "show", "latest", "--limit", "3"}, "ax: unknown option --limit for ax research show", "hint: "},
		{"no question", []string{"research", "search"}, "ax: cannot search: no question was given", `hint: ax research "incremental parsing"`},
		{"unknown source", []string{"research", "--source", "nowhere", "--", "topic"}, "ax: cannot search: unknown research source", "hint: ax research sources"},
		{"team size", []string{"research", "--agents", "0", "--", "topic"}, "ax: cannot use --agents 0", "hint: --agents 2"},
	}
	for _, tc := range tests {
		_, stderr, status := failed(t, tc.args...)
		lines := strings.Split(strings.TrimSpace(stderr), "\n")
		if !strings.HasPrefix(lines[0], tc.first) || len(lines) < 2 || !strings.HasPrefix(lines[1], tc.hint) || status != 2 {
			t.Errorf("%s: status %d, got %q", tc.name, status, stderr)
		}
	}
}

func TestSourcesGuideListsEverySourceFromTheRegistry(t *testing.T) {
	isolate(t)
	var out bytes.Buffer
	if err := runCLI(t.Context(), []string{"help", "sources"}, &out, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	for _, row := range research.Catalog(research.ScrapeAll, time.Time{}) {
		if !strings.Contains(out.String(), row.Name+" ") {
			t.Errorf("the sources guide lacks %s", row.Name)
		}
	}
	if strings.Contains(out.String(), "{{") {
		t.Error("an unrendered placeholder is left in the guide")
	}
}
