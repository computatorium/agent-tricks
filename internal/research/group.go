package research

import (
	"fmt"
	"strings"
)

// Group says what kind of material a source holds; the pipeline picks groups
// from the question and --source can name one.
type Group int

const (
	GroupReference Group = iota
	GroupPapers
	GroupCode
	GroupPackages
	GroupStandards
	GroupDocs
	GroupWeb
	GroupNews
	GroupDiscussion
	GroupGovernment
	GroupData
)

var groupNames = [...]string{"reference", "papers", "code", "packages", "standards", "docs", "web", "news", "discussion", "government", "data"}

func (g Group) String() string {
	if g < 0 || int(g) >= len(groupNames) {
		return "unknown"
	}
	return groupNames[g]
}

// Groups lists every group in display order.
func Groups() []Group {
	all := make([]Group, len(groupNames))
	for i := range all {
		all[i] = Group(i)
	}
	return all
}

// ParseGroup accepts a group name in any case.
func ParseGroup(s string) (Group, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	for i, name := range groupNames {
		if name == s {
			return Group(i), nil
		}
	}
	return 0, fmt.Errorf("unknown source group %q (valid: %s)", s, strings.Join(groupNames[:], ", "))
}

// generalGroups is what the older "general" selector covers.
var generalGroups = []Group{GroupReference, GroupCode, GroupStandards, GroupGovernment, GroupWeb}

// Method says how a result was retrieved.
type Method int

const (
	// MethodAPI is a documented programmatic endpoint.
	MethodAPI Method = iota
	// MethodPage is a results page read like a person would, governed by research.scrape.
	MethodPage
)

func (m Method) String() string {
	if m == MethodPage {
		return "page"
	}
	return "api"
}

// ParseMethod accepts api or page.
func ParseMethod(s string) (Method, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "api":
		return MethodAPI, nil
	case "page":
		return MethodPage, nil
	}
	return 0, fmt.Errorf("unknown retrieval method %q (valid: api, page)", s)
}
