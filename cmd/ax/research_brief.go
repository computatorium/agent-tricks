package main

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"agenttricks/internal/failure"
	"agenttricks/internal/record"
	"agenttricks/internal/research"
	"agenttricks/internal/ui"
)

// list is ax research list: the saved briefs, newest first.
func (c researchCall) list(_ context.Context) error {
	a, o := c.app, c.app.o
	if len(c.args) != 0 || o.task != nil || o.has("format") && !c.json() {
		return c.wrongUse()
	}
	store, err := a.store()
	if err != nil {
		return err
	}
	st, err := store.Read()
	if err != nil {
		return err
	}
	type entry struct {
		ID       string `json:"id"`
		Question string `json:"question"`
	}
	items := []entry{}
	for _, b := range slices.Backward(st.Research) {
		items = append(items, entry{b.ID, b.Question})
		if !c.json() {
			a.printer().Print(b.ID, strings.Join(strings.Fields(b.Question), " "))
		}
	}
	if c.json() {
		return a.writeJSON(items)
	}
	if len(items) == 0 {
		a.printer().Print("No saved research briefs.")
	}
	return nil
}

// onBrief runs the subcommands that work on one saved brief.
func (c researchCall) onBrief(ctx context.Context) error {
	store, err := c.app.store()
	if err != nil {
		return err
	}
	st, err := store.Read()
	if err != nil {
		return err
	}
	args := c.args
	if c.op == "find" && len(args) > 1 && c.app.o.task == nil {
		c.app.o.task, args = args[1:], args[:1]
	}
	if len(args) != 1 && !(c.op == "read" && len(args) == 2) {
		return c.wrongUse()
	}
	b, err := st.ResearchBrief(args[0])
	if err != nil {
		return err
	}
	switch c.op {
	case "find":
		return c.find(b)
	case "show":
		if c.app.o.task != nil {
			return c.wrongUse()
		}
		return c.writeBrief(*b)
	case "read":
		return c.read(ctx, store, b, args)
	}
	return c.extend(ctx, store, b)
}

// find searches the saved evidence offline.
func (c researchCall) find(b *research.Brief) error {
	a, o := c.app, c.app.o
	if strings.TrimSpace(o.text()) == "" || !contains("md markdown json", string(c.format)) {
		return c.wrongUse()
	}
	limit, err := o.integer("limit", 6)
	if err != nil || limit < 1 || limit > research.MaxResults {
		return failure.Newf("cannot use --limit", "it must be between 1 and %d", research.MaxResults).Misuse().WithHint("--limit 6")
	}
	matches := b.Matches(o.text(), limit)
	if c.json() {
		return a.writeJSON(matches)
	}
	if len(matches) == 0 {
		a.printer().Print("No matching sources in this brief.")
	}
	dot := a.printer().Glyph(ui.GlyphDot)
	for _, m := range matches {
		a.printer().Line("[S%d] %s %s %s\n%s", m.Citation, m.Title, dot, m.Provider, m.URL)
		if m.Preview != "" {
			a.printer().Line("%s %s %s", m.Provenance, dot, m.Preview)
		}
		if m.PassageURL != "" {
			a.printer().Print(m.Location, m.PassageURL)
		}
	}
	return nil
}

// read saves a passage from one source of the brief.
func (c researchCall) read(ctx context.Context, store record.Store, b *research.Brief, args []string) error {
	a, o := c.app, c.app.o
	if len(args) != 2 || o.task != nil {
		return c.wrongUse()
	}
	id := b.ID // Resolve "latest" before network I/O or waiting for the write lock.
	n, err := strconv.Atoi(args[1])
	if err != nil || n < 1 || n > len(b.Sources) {
		return failure.Newf("cannot read source "+strconv.Quote(args[1]), "the brief has %d sources", len(b.Sources)).Misuse().WithHint("ax research show %s", id)
	}
	p, err := research.Read(ctx, c.client(), b.Sources[n-1], o.get("match", ""))
	if err != nil {
		return failure.During("read source "+args[1], err)
	}
	err = store.UpdateContext(ctx, func(st *record.State) error {
		brief, err := st.ResearchBrief(id)
		if err != nil {
			return err
		}
		b = brief
		return brief.AddPassage(n, p)
	})
	if err != nil {
		return err
	}
	if o.has("format") || o.has("json") {
		return c.writeBrief(*b)
	}
	a.printer().Line("%s\n%s\n%s", p.Location, p.Text, p.URL)
	return a.printer().Err()
}

// extend adds a follow-up search or a note to the brief.
func (c researchCall) extend(ctx context.Context, store record.Store, b *research.Brief) error {
	a, o := c.app, c.app.o
	id := b.ID
	var search research.Search
	var found []research.Source
	var searchErr error
	var limit int
	if c.op == "follow" {
		var err error
		search, limit, err = c.searchFor(o.text())
		if err != nil {
			return err
		}
		search, found, searchErr = research.FindCandidates(ctx, c.client(), search, limit, len(b.Sources))
		if searchErr != nil && len(search.Issues) == 0 {
			return failure.During("follow-up search", searchErr)
		}
	}
	err := store.UpdateContext(ctx, func(current *record.State) error {
		brief, err := current.ResearchBrief(id)
		if err != nil {
			return err
		}
		b = brief
		if c.op == "note" {
			return brief.AddNote(o.get("kind", "finding"), o.text(), o.values["cite"])
		}
		brief.AppendLimited(search, found, limit)
		return nil
	})
	if err != nil {
		return err
	}
	if c.op == "note" && !o.has("format") && !o.has("json") {
		a.printer().Print("Saved note to", id)
		return nil
	}
	return joinFailures(c.writeBrief(*b), searchErr)
}
