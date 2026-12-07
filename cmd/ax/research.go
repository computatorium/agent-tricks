package main

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"time"

	"agenttricks/internal/failure"
	"agenttricks/internal/research"
)

// researchFlags lists the flags each subcommand accepts besides the shared ones.
var researchFlags = map[string]string{
	"search":  "query source since until limit extract agents model effort max-parallel format json",
	"follow":  "source since until limit format json",
	"read":    "match format json",
	"find":    "limit format json",
	"note":    "kind cite format json",
	"show":    "format json",
	"list":    "format json",
	"sources": "json",
}

// researchCall is one ax research invocation: what to do, with which words, and
// how to reach the network.
type researchCall struct {
	app    app
	op     string
	args   []string
	format researchFormat
	client func() *http.Client
}

func (a app) research(ctx context.Context) error {
	return a.researchWithClient(ctx, research.PublicClient)
}

func (a app) researchWithClient(ctx context.Context, client func() *http.Client) error {
	o := a.o
	c := researchCall{app: a, op: o.words[0], args: o.words[1:], client: client}
	parsed, err := parseResearchFormat(o.get("format", "markdown"))
	if err != nil {
		return err
	}
	if o.has("json") {
		parsed = researchJSON
	}
	c.format = parsed
	if err := c.checkFlags(); err != nil {
		return err
	}
	switch c.op {
	case "sources":
		return c.sources()
	case "search":
		return c.search(ctx)
	case "list":
		return c.list(ctx)
	}
	return c.onBrief(ctx)
}

// checkFlags refuses a flag the subcommand does not take, naming the nearest one.
func (c researchCall) checkFlags() error {
	known := strings.Fields(researchFlags[c.op])
	for key := range c.app.o.values {
		if !isShared(key) && !slices.Contains(known, key) {
			return failure.UnknownOption("research "+c.op, key, known)
		}
	}
	return nil
}

func (c researchCall) json() bool { return c.format == researchJSON }

// wrongUse is the usage error for this subcommand's syntax.
func (c researchCall) wrongUse() error { return c.app.showUsage("research") }

// sources lists every source by group with its method, availability, whether
// research.scrape lets it run, and any pause.
func (c researchCall) sources() error {
	o := c.app.o
	if len(c.args) != 0 || o.task != nil || o.has("format") && !c.json() {
		return c.wrongUse()
	}
	mode, err := c.app.scrapeMode()
	if err != nil {
		return err
	}
	rows := research.Catalog(mode, time.Now())
	if c.json() {
		return c.app.writeJSON(rows)
	}
	p := c.app.printer()
	p.Print("Use --source NAME, a group (" + groupNames() + "), general or all. Explicit sources must be named.")
	group := ""
	for _, row := range rows {
		if row.Group != group {
			group = row.Group
			p.Line("\n%s", group)
		}
		p.Line("  %-14s %-5s %-9s %s", row.Name, row.Method, row.Availability, row.Description)
		if row.Note != "" {
			p.Line("  %-14s %s", "", row.Note)
		}
	}
	return p.Err()
}

func groupNames() string {
	var names []string
	for _, g := range research.Groups() {
		names = append(names, g.String())
	}
	return strings.Join(names, ", ")
}
