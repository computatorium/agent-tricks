package dash

import (
	"sync"

	"agenttricks/internal/enum"
)

// screenID names a screen; the values are the dash.screen setting's.
type screenID string

const (
	screenOverview  screenID = "overview"
	screenAgents    screenID = "agents"
	screenProviders screenID = "providers"
	screenAccounts  screenID = "accounts"
	screenModels    screenID = "models"
	screenSessions  screenID = "sessions"
	screenPlans     screenID = "plans"
	screenSettings  screenID = "settings"
)

// screenProjects is the sessions screen showing projects; it has its own
// table, sort and selection but no tab of its own.
const screenProjects screenID = "projects"

// screenKind is how a screen reacts to the movement keys.
type screenKind int

const (
	kindStatic screenKind = iota // nothing to move
	kindTable                    // a table with a selected row
	kindScroll                   // text that scrolls
	kindList                     // the settings list
)

// screenSpec is one row of the screen table: its tab, its letter key, how it
// moves, and the question it answers, which heads its help.
type screenSpec struct {
	id       screenID
	title    string
	letter   rune
	kind     screenKind
	question string
}

// screenList is the one table of screens, in tab order. It is built once.
var screenList = sync.OnceValue(func() []screenSpec {
	return []screenSpec{
		{screenOverview, "overview", 'o', kindScroll, "How much am I spending, what is running, and what should I do next?"},
		{screenAgents, "agents", 'g', kindScroll, "Which sessions and ax runs are working, waiting for me or unfinished?"},
		{screenProviders, "providers", 'p', kindTable, "Which providers do I spend with, and on what terms?"},
		{screenAccounts, "accounts", 'a', kindTable, "Which logins and keys are in use, and what did each report?"},
		{screenModels, "models", 'm', kindTable, "Which models cost the most?"},
		{screenSessions, "sessions", 'e', kindTable, "Which sessions and projects cost the most?"},
		{screenPlans, "plans & limits", 'n', kindScroll, "How close am I to each plan's limits, and what will the month cost?"},
		{screenSettings, "settings", 'c', kindList, "What is configured? Enter edits in place."},
	}
})

func screenIDs() []screenID {
	specs := screenList()
	ids := make([]screenID, len(specs))
	for i, spec := range specs {
		ids[i] = spec.id
	}
	return ids
}

func parseScreen(text string) (screenID, error) { return enum.Parse("screen", text, screenIDs()) }

func screenIndex(id screenID) int {
	for i, spec := range screenList() {
		if spec.id == id {
			return i
		}
	}
	return 0
}

func screenSpecOf(id screenID) screenSpec { return screenList()[screenIndex(id)] }
