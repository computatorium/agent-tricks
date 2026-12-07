package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"agenttricks/internal/failure"
	"agenttricks/internal/record"
	"agenttricks/internal/research"
)

// scrapeMode reads research.scrape, which says whether results pages may be read.
func (a app) scrapeMode() (research.ScrapeMode, error) {
	text := a.cfg.Option("research.scrape")
	mode, err := research.ParseScrapeMode(text)
	if err != nil {
		return "", failure.UnknownValue("research.scrape", text, []string{"off", "open", "all"}).Wrapping(err)
	}
	return mode, nil
}

// search is ax research [search]: one question, one brief, or a research team.
func (c researchCall) search(ctx context.Context) error {
	a, o := c.app, c.app.o
	if len(c.args) > 0 && o.task != nil {
		return c.wrongUse()
	}
	question := strings.Join(c.args, " ")
	if o.task != nil {
		question = o.text()
	}
	if strings.TrimSpace(question) == "" {
		return failure.New("cannot search", "no question was given").Misuse().WithHint(`ax research "incremental parsing"`)
	}
	count, err := c.teamSize()
	if err != nil {
		return err
	}
	search, limit, err := c.searchFor(o.get("query", question))
	if err != nil {
		return err
	}
	store, err := a.store()
	if err != nil {
		return err
	}
	brief := research.Brief{ID: record.ID(), Question: question}
	if count > 0 {
		return c.searchWithTeam(ctx, store, brief, search, limit, count)
	}
	httpClient := c.client()
	found, search, searchErr := c.findWithProgress(ctx, search, limit)
	if searchErr != nil && len(search.Issues) == 0 {
		return failure.During("search", searchErr)
	}
	ids := brief.Append(search, found)
	if o.has("extract") && len(ids) > 0 {
		if err := c.extractTop(ctx, &brief, ids[0], httpClient); err != nil {
			return err
		}
	}
	if err := saveResearchBrief(ctx, store, brief); err != nil {
		return err
	}
	return joinFailures(c.writeBrief(brief), searchErr)
}

// teamSize validates --agents and the flags that only a team accepts.
func (c researchCall) teamSize() (int, error) {
	a, o := c.app, c.app.o
	count, err := o.integer("agents", 0)
	if err != nil {
		return 0, err
	}
	if count == 0 && o.has("agents") {
		return 0, failure.New("cannot use --agents 0", "a research team has at least one researcher").Misuse().WithHint("--agents 2")
	}
	if o.has("extract") && !a.cfg.Enabled("research.read") {
		return 0, failure.SwitchedOff("research --extract", "research.read")
	}
	if count == 0 && (o.has("model") || o.has("effort") || o.has("max-parallel")) {
		return 0, failure.New("cannot choose a team model or concurrency", "no team was asked for").Misuse().WithHint("--agents 2")
	}
	return count, nil
}

// searchFor builds the search from --source, the dates and --limit under research.scrape.
func (c researchCall) searchFor(terms string) (research.Search, int, error) {
	a := c.app
	mode, err := a.scrapeMode()
	if err != nil {
		return research.Search{}, 0, err
	}
	s, err := research.NewSearchWith(terms, a.o.values["source"], a.o.get("since", ""), a.o.get("until", ""), research.SearchOptions{Scrape: mode})
	if err != nil {
		return s, 0, failure.New("cannot search", err.Error()).Misuse().WithHint("ax research sources").Wrapping(err)
	}
	limit, err := a.o.integer("limit", 6)
	if err != nil {
		return s, 0, err
	}
	if limit < 1 || limit > research.MaxResults {
		return s, 0, failure.Newf("cannot use --limit "+fmt.Sprint(limit), "it must be between 1 and %d", research.MaxResults).Misuse().WithHint("--limit 6")
	}
	return s, limit, nil
}

// findWithProgress searches while the terminal shows which sources have answered.
func (c researchCall) findWithProgress(ctx context.Context, search research.Search, limit int) ([]research.Source, research.Search, error) {
	status := newSearchStatus(len(search.Providers))
	stop := c.app.logPrinter().ProgressLive(status.label)
	defer stop()
	search, found, err := research.Find(research.WithProgress(ctx, status.update), c.client(), search, limit)
	return found, search, err
}

// searchStatus is the live line "Searching 3/7: wikipedia, arxiv ...".
type searchStatus struct {
	mu      sync.Mutex
	total   int
	done    int
	waiting []string
}

func newSearchStatus(total int) *searchStatus { return &searchStatus{total: total} }

func (s *searchStatus) update(p research.Progress) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !p.Done {
		s.waiting = append(s.waiting, p.Source)
		return
	}
	s.done++
	for i, name := range s.waiting {
		if name == p.Source {
			s.waiting = append(s.waiting[:i], s.waiting[i+1:]...)
			break
		}
	}
}

func (s *searchStatus) label() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	line := fmt.Sprintf("Searching %d/%d sources", s.done, max(s.total, s.done))
	if len(s.waiting) > 0 {
		line += ", waiting for " + strings.Join(s.waiting[:min(3, len(s.waiting))], ", ")
	}
	return line
}

// extractTop saves a passage from the first result; a failure becomes a gap in the brief.
func (c researchCall) extractTop(ctx context.Context, brief *research.Brief, id int, client *http.Client) error {
	readCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	p, err := research.Read(readCtx, client, brief.Sources[id-1], "")
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		brief.Searches[0].Issues = append(brief.Searches[0].Issues, fmt.Sprintf("read S%d: %v", id, err))
		return nil
	}
	return brief.AddPassage(id, p)
}

// searchWithTeam saves the search as a template and hands the brief to a team of researchers.
func (c researchCall) searchWithTeam(ctx context.Context, store record.Store, brief research.Brief, search research.Search, limit, count int) error {
	a, o := c.app, c.app.o
	team, err := a.researchRunner(count, brief.Question, "")
	if err != nil {
		return err
	}
	_, teamConfig, err := team.preparePlan("run")
	if err != nil {
		return err
	}
	if !teamConfig.Enabled("research.show") {
		return failure.SwitchedOff("research --agents", "research.show")
	}
	// An explicit public query can omit private context from the research question.
	if !o.has("query") {
		search.Query = ""
	}
	search.Searched, search.Limit = "", limit
	brief.SearchTemplate = &search
	if err := saveResearchBrief(ctx, store, brief); err != nil {
		return err
	}
	return c.runTeam(ctx, team, store, brief.ID)
}

func (c researchCall) runTeam(ctx context.Context, team app, store record.Store, id string) error {
	c.app.logPrinter().Print("Research brief", id)
	team.o.values["research"] = []string{id}
	team.out = io.Discard
	if err := team.plan(ctx, "run"); err != nil {
		return err
	}
	st, err := store.Read()
	if err != nil {
		return err
	}
	b, err := st.ResearchBrief(id)
	if err != nil {
		return err
	}
	return c.writeBrief(*b)
}

func (c researchCall) writeBrief(b research.Brief) error {
	if c.json() {
		return c.app.writeJSON(b)
	}
	c.app.printer().Text(b.Render(c.format == researchLaTeX || c.format == researchTeX))
	return c.app.printer().Err()
}

func joinFailures(errs ...error) error { return errors.Join(errs...) }

func saveResearchBrief(ctx context.Context, store record.Store, brief research.Brief) error {
	return store.UpdateContext(ctx, func(st *record.State) error {
		st.Research = append(st.Research, brief)
		return nil
	})
}
