package workflow

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"agenttricks/internal/core"
	"agenttricks/internal/record"
	"agenttricks/internal/research"
)

var researchFacets = []string{
	"comparative evaluation", "implementation details", "limitations", "reproducibility",
	"independent validation", "failure cases", "systematic review", "measurement methods",
	"scalability", "foundational evidence", "deployment experience", "alternative approaches",
	"recent work", "design tradeoffs", "benchmark datasets", "negative results",
	"performance costs", "robustness", "formal analysis", "practical adoption",
}

type evidencePacket struct {
	text     string
	sources  []int
	passages []int
	public   []string
	focus    string
}

type groupResearch struct {
	broker        *research.Broker
	clarification bool
	packets       map[string]evidencePacket
	seed          evidencePacket
}

func (g groupResearch) evidence(id, root string) evidencePacket {
	p := g.packets[id]
	if id == root || g.seed.text == "" {
		return p
	}
	p.text += "\nExisting saved brief context\n" + g.seed.text
	p.sources = append(slices.Clone(p.sources), g.seed.sources...)
	p.passages = append(slices.Clone(p.passages), g.seed.passages...)
	return p
}

type publicQuery struct {
	id    string
	terms string
	focus string
}

func (x *execution) prepareResearch(store record.Store, file string) ([]core.Assignment, error) {
	if x.plan.ResearchID == "" || !isResearchWorkflow(x.plan.Workflow) {
		return nil, nil
	}
	st, err := store.Read()
	if err != nil {
		return nil, err
	}
	b, err := st.ResearchBrief(x.plan.ResearchID)
	if err != nil {
		return nil, err
	}
	x.plan.ResearchID = b.ID
	var disclosedPassages []int
	x.plan.Research, x.researchRefs, disclosedPassages = b.HandoffEvidence()
	if x.cp.ResearchVersion != 1 {
		// Older checkpoints cannot prove which source rows were in the worker prompt.
		clear(x.cp.Sessions)
		clear(x.cp.Files)
		x.cp.ResearchVersion = 1
		x.cp.ResearchTemplate, x.cp.ResearchSeed = researchTemplate(*b)
		if len(b.Sources) > 0 {
			x.cp.SavedResearchHandoff, x.cp.SavedResearchSources = x.plan.Research, x.researchRefs
			x.cp.SavedResearchPassages = disclosedPassages
		}
		if err := saveCheckpoint(file, x.cp); err != nil {
			return nil, err
		}
	}
	if len(x.plan.Nodes) == 0 {
		return nil, nil
	}
	if x.plan.Root.Role != "orchestrator" || slices.ContainsFunc(x.plan.Nodes, func(a core.Assignment) bool {
		return a.Role != "researcher" || a.Owner != x.plan.Root.ID
	}) {
		return nil, errors.New("brokered research requires one lead and its direct researchers; use a .xN research plan without additional roles or phases")
	}
	broker := x.opts.ResearchBroker
	if broker == nil {
		broker = research.NewBroker(true)
	}
	x.opts.ReadOnly = true
	x.group = &groupResearch{
		broker:  broker,
		packets: make(map[string]evidencePacket),
		seed: evidencePacket{
			text: x.cp.SavedResearchHandoff, sources: x.cp.SavedResearchSources, passages: x.cp.SavedResearchPassages,
		},
	}
	x.plan.Research = ""
	x.children = nil
	x.group.clarification = needsResearchClarification(x.cp.ResearchSeed)
	return x.plan.Nodes, nil
}

func researchTemplate(b research.Brief) (research.Search, string) {
	var template research.Search
	if b.SearchTemplate != nil {
		template = *b.SearchTemplate
	} else {
		for _, search := range slices.Backward(b.Searches) {
			if search.Origin == "" {
				template = search
				break
			}
		}
	}
	seed := template.Query
	if seed == "" {
		// Multiline questions can carry project context. Ask for a public seed.
		if strings.ContainsAny(strings.TrimSpace(b.Question), "\r\n") {
			return template, ""
		}
		seed = b.Question
	}
	return template, strings.Join(strings.FieldsFunc(seed, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	}), " ")
}

func isResearchWorkflow(workflow string) bool {
	switch strings.ToLower(strings.TrimSpace(workflow)) {
	case "research":
		return true
	}
	return false
}

func needsResearchClarification(seed string) bool {
	seed = strings.Trim(seed, " .?!")
	switch strings.ToLower(seed) {
	case "", "this", "that", "it", "research", "research this", "research that", "research it",
		"look into this", "look into that", "look into it", "find out more", "learn more":
		return true
	}
	return false
}

func (x *execution) researchGroup(ctx context.Context, store record.Store, workers []core.Assignment, file string) error {
	lead := []core.Assignment{x.plan.Root}
	if x.group.clarification {
		return x.wave(ctx, lead, file)
	}
	if _, accepted := x.cp.Sessions[x.plan.Root.ID]; accepted {
		// The accepted synthesis already bound its notes to the delivered packet.
		return nil
	}
	if err := x.roleAllowed(x.plan.Root.Role); err != nil {
		return err
	}
	for _, a := range workers {
		if _, accepted := x.cp.Sessions[a.ID]; !accepted {
			if err := x.roleAllowed(a.Role); err != nil {
				return err
			}
		}
	}
	queried := make(map[string]bool)
	for i := 0; i < len(workers); {
		end := i + 1
		for end < len(workers) && workers[end].Wave == workers[i].Wave {
			end++
		}
		var queries []publicQuery
		for index, a := range workers[i:end] {
			terms, focus := workerQuery(x.cp.ResearchSeed, i+index)
			queries = append(queries, publicQuery{id: a.ID, terms: terms, focus: focus})
			queried[terms] = true
		}
		packets, err := x.brokerPackets(ctx, store, queries)
		if err != nil {
			return err
		}
		for j, q := range queries {
			packets[j].focus = q.focus
			x.group.packets[q.id] = packets[j]
		}
		if err := x.wave(ctx, workers[i:end], file); err != nil {
			return err
		}
		i = end
	}
	var followed []publicQuery
	for _, a := range workers {
		if focus := x.cp.Sessions[a.ID].FollowUp; focus != "" {
			terms := publicTerms(x.cp.ResearchSeed, "additional sources for "+focus)
			if !queried[terms] {
				followed = append(followed, publicQuery{id: a.ID + "/follow", terms: terms})
				queried[terms] = true
			}
		}
	}
	followPackets, err := x.brokerPackets(ctx, store, followed)
	if err != nil {
		return err
	}
	x.group.packets[x.plan.Root.ID] = x.synthesisPacket(workers, followPackets)
	return x.wave(ctx, lead, file)
}

func workerQuery(seed string, i int) (terms, focus string) {
	if i == 0 {
		return boundedText(seed, research.MaxBrokerQuery), "the primary source and its baseline claims"
	}
	focus = researchFacets[i%len(researchFacets)]
	for i >= len(researchFacets) {
		i = i/len(researchFacets) - 1
		focus += " " + researchFacets[i%len(researchFacets)]
	}
	return publicTerms(seed, focus), focus
}

// publicTerms joins the seed and focus within MaxBrokerQuery runes. The focus
// is counted in runes, not bytes, and is cut first if it alone is too long, so
// the room left for the seed is never negative.
func publicTerms(seed, focus string) string {
	focus = boundedText(focus, research.MaxBrokerQuery-1)
	return strings.TrimSpace(boundedText(seed, research.MaxBrokerQuery-utf8.RuneCountInString(focus)-1) + " " + focus)
}

func boundedText(s string, limit int) string {
	r := []rune(strings.Join(strings.Fields(s), " "))
	return string(r[:max(0, min(len(r), limit))])
}

func (x *execution) saveResearch(ctx context.Context, store record.Store, nodes []core.Assignment) (research.Brief, error) {
	var saved research.Brief
	err := store.UpdateContext(ctx, func(st *record.State) error {
		b, err := st.ResearchBrief(x.plan.ResearchID)
		if err != nil {
			return err
		}
		for _, a := range nodes {
			s := x.cp.Sessions[a.ID]
			if x.group != nil && a.ID == x.plan.Root.ID {
				b.Clarification = s.Clarification
				if s.Clarification == "" {
					b.Synthesis = s.Notes
				}
				continue
			}
			for _, n := range s.Notes {
				var refs []string
				for _, i := range n.Cites {
					refs = append(refs, strconv.Itoa(i))
				}
				if err := b.AddNote(n.Kind, n.Text, refs); err != nil {
					return err
				}
			}
		}
		saved = *b
		return nil
	})
	return saved, err
}
