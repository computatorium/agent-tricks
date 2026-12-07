package research

import (
	"slices"
	"strings"
)

// Mix is the choice of source groups for a question, with the reason in one line.
type Mix struct {
	Groups []Group
	Reason string
}

type mixRule struct {
	group Group
	cues  []string
}

// Each matching rule adds its group and the related groups in mixAlso.
var mixRules = []mixRule{
	{GroupPapers, []string{"paper", "study", "studies", "evidence", "trial", "survey", "theory", "research", "meta-analysis", "doi", "arxiv", "clinical"}},
	{GroupCode, []string{"github", "implement", "library", "framework", "repo", "source code", "function", "compiler", "algorithm", "bug", "error", "cli", "sdk"}},
	{GroupPackages, []string{"package", "npm", "crate", "module", "dependency", "pypi", "maven"}},
	{GroupStandards, []string{"rfc", "standard", "protocol", "specification", "spec", "w3c", "ietf", "iso"}},
	{GroupDocs, []string{"docs", "documentation", "reference", "manual", "api", "how to", "tutorial"}},
	{GroupNews, []string{"news", "latest", "announced", "announcement", "today", "this week", "breaking", "release"}},
	{GroupDiscussion, []string{"opinion", "discussion", "why", "versus", "vs", "best way", "experience", "recommend"}},
	{GroupGovernment, []string{"law", "regulation", "policy", "legal", "act", "federal", "government", "tax", "gov"}},
	{GroupData, []string{"dataset", "statistics", "data", "census", "open data"}},
}

// mixAlso lists groups that usually help when the key group is chosen.
var mixAlso = map[Group][]Group{
	GroupCode:       {GroupPackages, GroupDiscussion},
	GroupPackages:   {GroupCode},
	GroupStandards:  {GroupDocs},
	GroupGovernment: {GroupData},
}

// ChooseMix picks the groups that suit the question. Reference works and the
// open web always take part: they answer the plain "what is" questions.
func ChooseMix(question string) Mix {
	text := " " + strings.ToLower(strings.Join(strings.Fields(question), " ")) + " "
	groups := []Group{GroupReference, GroupWeb}
	var cues []string
	for _, rule := range mixRules {
		for _, cue := range rule.cues {
			if !cueIn(text, cue) {
				continue
			}
			cues = append(cues, cue)
			for _, g := range append([]Group{rule.group}, mixAlso[rule.group]...) {
				if !slices.Contains(groups, g) {
					groups = append(groups, g)
				}
			}
			break
		}
	}
	if len(cues) == 0 {
		groups = append(groups, GroupPapers)
		return Mix{groups, "no topic cue in the question, so reference works, the open web and papers"}
	}
	names := make([]string, len(groups))
	for i, g := range groups {
		names[i] = g.String()
	}
	return Mix{groups, strings.Join(names, ", ") + " because the question mentions " + quoteList(cues)}
}

// cueIn matches a space-delimited cue, including forms ending in s or es.
func cueIn(text, cue string) bool {
	for _, form := range []string{" " + cue + " ", " " + cue + "s ", " " + cue + "es "} {
		if strings.Contains(text, form) {
			return true
		}
	}
	return false
}

func quoteList(items []string) string {
	quoted := make([]string, len(items))
	for i, s := range items {
		quoted[i] = `"` + s + `"`
	}
	return strings.Join(quoted, ", ")
}

// Contains reports whether the mix includes the group.
func (m Mix) Contains(g Group) bool { return slices.Contains(m.Groups, g) }

func (m Mix) reasonFor(providers []string) string {
	var groups []string
	for _, name := range providers {
		if idx, ok := indexNamed(name); ok && !slices.Contains(groups, idx.Group.String()) {
			groups = append(groups, idx.Group.String())
		}
	}
	_, reason, ok := strings.Cut(m.Reason, " because ")
	if !ok {
		reason = "the question has no topic cue"
	}
	return strings.Join(groups, ", ") + " because " + reason
}
