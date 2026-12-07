package app

import (
	"fmt"

	"agenttricks/internal/notify"
	"agenttricks/internal/usage"
	"agenttricks/internal/usage/report"
)

// AlertMessage is the notification for a budget threshold crossed.
func AlertMessage(a usage.BudgetAlert) notify.Message {
	s := a.Status
	title := fmt.Sprintf("ax %s budget at %d%%", s.Period, a.Percent)
	// Only the alert for the full limit says exceeded; a lower threshold
	// crossed in the same reading keeps its own percentage.
	if s.Level == usage.BudgetExceeded && a.Percent >= 100 {
		title = fmt.Sprintf("ax %s budget exceeded", s.Period)
	}
	urgency := notify.UrgencyNormal
	if a.Percent >= 100 {
		urgency = notify.UrgencyCritical
	}
	body := fmt.Sprintf("%s of %s spent; on course for %s by the end of the period.",
		report.Money(s.Spent), report.Money(s.Limit), report.Money(s.Forecast))
	return notify.Message{Event: notify.EventBudget, Title: title, Body: body, Urgency: urgency, Group: "budget-" + string(s.Period)}
}
