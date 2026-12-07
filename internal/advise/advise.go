// Package advise suggests a better model or reasoning effort when the current
// choice fits the task poorly (CLAUDE.md R9). It uses task text and the built-in
// catalog without refreshing provider data.
package advise

import (
	"strings"
	"unicode"

	"agenttricks/internal/catalog"
)

// Input is what is known about the work and the current choice. Unknown
// fields stay empty.
type Input struct {
	Task   string // the prompt or task text
	Role   string // ax role such as builder or reviewer, when known
	Host   string // harness name
	Model  string // current model ID
	Effort string // current effort: low, medium, high or xhigh
	// Efforts lists the effort levels the model supports. Nil means look the
	// model up in the built-in catalog; an unknown model gets no effort advice.
	Efforts []string
}

// Suggestion is a recommended change and the reason for it.
type Suggestion struct {
	Model  string `json:"model,omitempty"`  // empty when the model is fine
	Effort string `json:"effort,omitempty"` // empty when the effort is fine
	Reason string `json:"reason"`           // one sentence a user can act on
}

// Difficulty is how demanding the task text reads.
type Difficulty string

const (
	Simple   Difficulty = "simple"
	Ordinary Difficulty = "ordinary"
	Hard     Difficulty = "hard"
)

// hardSignals and simpleSignals are matched against whole words of the task,
// never substrings: "prove" must not fire on "improve" and "add a log" must not
// fire on "add a login page". A signal is a word or a phrase of words; a word
// ending in * matches any word with that prefix ("migrat*"). They are
// deliberately few: a suggestion must be clearly right.
var hardSignals = []string{
	"architecture", "design a", "race condition", "race conditions", "deadlock", "deadlocks", "concurren*", "distributed",
	"security", "vulnerab*", "threat model", "migrat*", "rewrite", "intermittent", "root cause",
	"performance regression", "memory leak", "prove", "algorithm", "algorithms", "across the codebase", "end to end",
}

var simpleSignals = []string{
	"typo", "typos", "rename", "reformat", "format the", "docstring", "docstrings", "lint", "bump the version",
	"bump version", "one line", "fix spelling", "readme", "changelog", "whitespace",
	"add a comment", "add comments", "fix the comment", "fix a comment", "update the comment", "update the comments",
	"add a log line", "add a log message", "add a log statement",
}

// words splits text into lower-case words of letters and digits.
func words(text string) []string {
	return strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
}

// hasSignal reports whether the word list contains the signal as consecutive
// whole words.
func hasSignal(text []string, signal string) bool {
	sig := strings.Fields(signal)
	for i := 0; i+len(sig) <= len(text); i++ {
		match := true
		for j, w := range sig {
			if p, ok := strings.CutSuffix(w, "*"); ok {
				match = strings.HasPrefix(text[i+j], p)
			} else {
				match = text[i+j] == w
			}
			if !match {
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

// Classify reads the task text. Hard signals win over simple ones: "rename the
// module across the codebase" is not a trivial edit.
func Classify(task string) Difficulty {
	text := words(task)
	for _, signal := range hardSignals {
		if hasSignal(text, signal) {
			return Hard
		}
	}
	for _, signal := range simpleSignals {
		if len(text) <= 40 && hasSignal(text, signal) {
			return Simple
		}
	}
	return Ordinary
}

// place finds the model's family and size class in the catalog, the one list
// of families. A model the catalog does not track gets no model advice.
func place(id string) (catalog.Placement, bool) { return catalog.Place(id) }

// demandingRole identifies work where an ordinary task still needs judgment.
func demandingRole(role string) bool {
	switch role {
	case "reviewer", "orchestrator", "integrator":
		return true
	}
	return false
}

// Suggest returns a suggestion and true when a different model or effort
// would clearly fit the task better, and false when the current choice is
// reasonable or too little is known to say.
func Suggest(in Input) (Suggestion, bool) {
	difficulty := Classify(in.Task)
	if demandingRole(in.Role) && difficulty == Ordinary {
		difficulty = Hard
	}
	if difficulty == Ordinary {
		return Suggestion{}, false
	}
	effort, err := catalog.ParseEffort(in.Effort)
	effortKnown := err == nil
	placement, known := place(in.Model)
	var s Suggestion
	supported := supportedEfforts(in)
	switch difficulty {
	case Hard:
		suggestHard(&s, in, effort, effortKnown && supported[string(catalog.EffortHigh)], placement, known)
	case Simple:
		suggestSimple(&s, effort, effortKnown && supported[string(catalog.EffortLow)], placement, known)
	}
	if s.Model == "" && s.Effort == "" {
		return Suggestion{}, false
	}
	return s, true
}

func suggestHard(s *Suggestion, in Input, effort catalog.Effort, known bool, at catalog.Placement, placed bool) {
	what := "This task looks hard"
	if demandingRole(in.Role) {
		what = "A " + in.Role + " needs judgement"
	}
	if known && effort.Rank() < catalog.EffortHigh.Rank() {
		s.Effort = string(catalog.EffortHigh)
		s.Reason = what + ", and " + string(effort) + " effort may miss problems; try high effort."
	}
	if placed && at.Tier == catalog.TierSmall && at.Stronger != "" {
		s.Model = at.Stronger
		if s.Reason == "" {
			s.Reason = what + ", and a small model may miss problems; try " + at.Stronger + "."
		} else {
			s.Reason = strings.TrimSuffix(s.Reason, ".") + ", or move to " + at.Stronger + "."
		}
	}
}

func suggestSimple(s *Suggestion, effort catalog.Effort, known bool, at catalog.Placement, placed bool) {
	if known && effort.Rank() > catalog.EffortMedium.Rank() {
		s.Effort = string(catalog.EffortLow)
		s.Reason = "This looks like a small edit, and " + string(effort) + " effort spends time and tokens it does not need; try low effort."
	}
	if placed && at.Tier == catalog.TierTop && at.Lighter != "" {
		s.Model = at.Lighter
		if s.Reason == "" {
			s.Reason = "This looks like a small edit; " + at.Lighter + " does it for less."
		} else {
			s.Reason = strings.TrimSuffix(s.Reason, ".") + ", or use " + at.Lighter + "."
		}
	}
}

// Text formats a suggestion as one line for plan output, hooks and
// notifications.
func (s Suggestion) Text() string {
	var change []string
	if s.Model != "" {
		change = append(change, "model "+s.Model)
	}
	if s.Effort != "" {
		change = append(change, "effort "+s.Effort)
	}
	return s.Reason + " (" + strings.Join(change, ", ") + ")"
}

// supportedEfforts is the set of effort levels the model accepts. A suggestion
// to change effort is only useful when the target level exists for the model.
func supportedEfforts(in Input) map[string]bool {
	set := make(map[string]bool)
	if in.Efforts != nil {
		for _, e := range in.Efforts {
			set[strings.ToLower(e)] = true
		}
		return set
	}
	id := strings.ToLower(in.Model)
	if id == "" {
		return set
	}
	for _, m := range catalog.Models() {
		mid := strings.ToLower(m.ID)
		if mid == id || strings.HasSuffix(mid, "/"+id) {
			for e, native := range m.Efforts {
				if native != "" {
					set[e] = true
				}
			}
			break
		}
	}
	return set
}
