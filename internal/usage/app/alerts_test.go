package app

import (
	"strings"
	"testing"

	"agenttricks/internal/notify"
	"agenttricks/internal/usage"
)

// One reading over the limit raises the warning and the limit alert together;
// each must say which threshold it is.
func TestAlertMessageNamesItsOwnThreshold(t *testing.T) {
	over := usage.BudgetStatus{Period: "daily", Limit: 10, Spent: 12, Level: usage.BudgetExceeded}
	tests := []struct {
		percent int
		title   string
		urgency notify.Urgency
	}{
		{50, "ax daily budget at 50%", notify.UrgencyNormal},
		{100, "ax daily budget exceeded", notify.UrgencyCritical},
	}
	for _, test := range tests {
		m := AlertMessage(usage.BudgetAlert{Status: over, Percent: test.percent})
		if m.Title != test.title || m.Urgency != test.urgency || !strings.Contains(m.Body, "12") {
			t.Errorf("alert at %d%% = %+v, want title %q", test.percent, m, test.title)
		}
	}
}
