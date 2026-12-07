package workflow

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"agenttricks/internal/record"
	"agenttricks/internal/research"
)

type brokerResult struct {
	search   research.Search
	sources  []research.Source
	passages []research.Passage
}

const publicQueryTimeout = 30 * time.Second

var errPublicQueryTimeout = errors.New("public query time budget exhausted")

func (x *execution) brokerPackets(ctx context.Context, store record.Store, queries []publicQuery) ([]evidencePacket, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	st, err := store.Read()
	if err != nil {
		return nil, err
	}
	b, err := st.ResearchBrief(x.plan.ResearchID)
	if err != nil {
		return nil, err
	}
	packets := make([]evidencePacket, len(queries))
	if !x.group.broker.SearchEnabled {
		return packets, nil
	}
	pending := x.reusePackets(b, queries, packets)
	if len(pending) == 0 {
		return packets, nil
	}
	results, err := x.retrieveAll(ctx, queries, pending)
	if err != nil {
		return nil, err
	}
	err = store.UpdateContext(ctx, func(st *record.State) error {
		current, err := st.ResearchBrief(x.plan.ResearchID)
		if err != nil {
			return err
		}
		for _, i := range pending {
			if packets[i], err = recordResult(current, results[i]); err != nil {
				return err
			}
		}
		return ctx.Err()
	})
	return packets, err
}

// reusePackets fills packets from searches this run already recorded and
// returns the indexes of the queries still to be retrieved.
func (x *execution) reusePackets(b *research.Brief, queries []publicQuery, packets []evidencePacket) []int {
	var pending []int
	for i, q := range queries {
		origin := x.run.ID + "/" + q.id
		// Older rounds may have recorded an expanded seed or a shortlist without its limit.
		if k := slices.IndexFunc(b.Searches, func(s research.Search) bool {
			return s.Origin == origin && s.Query == q.terms && s.Limit > 0
		}); k >= 0 {
			packets[i] = packetForSearch(*b, b.Searches[k])
			continue
		}
		pending = append(pending, i)
	}
	return pending
}

func (x *execution) retrieveAll(ctx context.Context, queries []publicQuery, pending []int) ([]brokerResult, error) {
	results := make([]brokerResult, len(queries))
	var wg sync.WaitGroup
	// Initial batches fit the plan's wave. Reuse that concurrency bound for follow-ups.
	for start := 0; start < len(pending); start += max(1, x.plan.MaxParallel-1) {
		end := min(len(pending), start+max(1, x.plan.MaxParallel-1))
		for _, i := range pending[start:end] {
			wg.Go(func() { results[i] = x.retrievePublic(ctx, queries[i]) })
		}
		wg.Wait()
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	return results, nil
}

func recordResult(current *research.Brief, r brokerResult) (evidencePacket, error) {
	// Assign IDs in the order Find ranked the deduplicated hits.
	sourceIDs := current.Append(r.search, r.sources)
	for k, p := range r.passages {
		if p.Text == "" {
			continue
		}
		if err := current.AddPassage(sourceIDs[k], p); err != nil {
			return evidencePacket{}, err
		}
	}
	return packetForSearch(*current, current.Searches[len(current.Searches)-1]), nil
}

func (x *execution) retrievePublic(ctx context.Context, q publicQuery) brokerResult {
	ctx, cancel := context.WithTimeoutCause(ctx, publicQueryTimeout, errPublicQueryTimeout)
	defer cancel()
	b := x.group.broker
	s, found, err := b.Search(ctx, x.cp.ResearchTemplate, q.terms)
	s.Origin = x.run.ID + "/" + q.id
	if s.Query == "" {
		s.Query = q.terms
	}
	if err != nil && len(s.Issues) == 0 {
		s.Issues = append(s.Issues, err.Error())
	}
	result := brokerResult{search: s, sources: found}
	if b.ReadEnabled && len(found) > 0 {
		result.readPassages(ctx, b)
	}
	if context.Cause(ctx) == errPublicQueryTimeout {
		issue := fmt.Sprintf("Public query exceeded its %s time budget for search and passage retrieval", publicQueryTimeout)
		result.search.Issues = append([]string{issue}, result.search.Issues...)
	}
	return result
}

// candidate is one source being read: its host, whether a read started and how it ended.
type candidate struct {
	host    string
	started bool
	err     error
}

type reading struct {
	index   int
	passage research.Passage
	err     error
}

func (r *brokerResult) readPassages(ctx context.Context, b *research.Broker) {
	reads := make([]candidate, len(r.sources))
	for i, host := range sourceHosts(r.sources) {
		reads[i].host = host
	}
	r.passages = make([]research.Passage, len(reads))
	ready := make(chan reading, research.BrokerPassageLimit)
	active := make(map[string]int)
	end := min(len(reads), research.BrokerPassageLimit)
	finish := func(opened reading) {
		read := &reads[opened.index]
		delete(active, read.host)
		read.err = opened.err
		if opened.err != nil {
			end = min(end+1, len(reads))
		} else {
			r.passages[opened.index] = opened.passage
		}
	}
collect:
	for {
		// Every unresolved candidate inside the window reserves one passage slot.
		// Only a failed read opens the window to another ranked source.
		for i := range end {
			read := &reads[i]
			if _, busy := active[read.host]; busy || read.started || ctx.Err() != nil {
				continue
			}
			read.started, active[read.host] = true, i
			src := r.sources[i]
			go func() {
				if err := ctx.Err(); err != nil {
					ready <- reading{index: i, err: err}
					return
				}
				p, err := b.Read(ctx, src, "")
				ready <- reading{index: i, passage: p, err: err}
			}()
		}
		if len(active) == 0 {
			break
		}
		select {
		case opened := <-ready:
			finish(opened)
		case <-ctx.Done():
			select {
			case opened := <-ready:
				finish(opened)
			default:
				break collect
			}
		}
	}
	for _, i := range active {
		reads[i].err = ctx.Err()
	}
	r.reportUnread(reads)
}

func (r *brokerResult) reportUnread(reads []candidate) {
	for i, read := range reads {
		if read.err != nil {
			r.search.Issues = append(r.search.Issues, "Could not open "+boundedText(r.sources[i].Title, 120)+": "+read.err.Error())
		}
	}
}

// sourceHosts returns each source's lower-case host name.
func sourceHosts(sources []research.Source) []string {
	hosts := make([]string, len(sources))
	for i, src := range sources {
		// Find has already validated these public URLs. The transport also
		// enforces pacing at each actual origin, including after redirects.
		u, _ := url.ParseRequestURI(src.URL) // a URL that fails to parse has no host, which only loses pacing
		hosts[i] = strings.ToLower(u.Hostname())
	}
	return hosts
}
