package main

import (
	"context"
	"slices"
	"strings"

	"agenttricks/internal/failure"
	"agenttricks/internal/record"
	"agenttricks/internal/ui"
	"agenttricks/internal/workflow"
)

func (a app) goal(ctx context.Context) error {
	s, err := a.store()
	if err != nil {
		return err
	}
	words := a.o.words
	sub := words[0]
	checks := a.o.values["check"]
	clear := a.o.has("clear-checks")
	if clear && (sub != "update" || len(checks) != 0) {
		return failure.New("cannot use --clear-checks", "it applies only to updates without --check").
			Misuse().WithHint("ax goal update --clear-checks")
	}
	switch sub {
	case "status", "handoff":
		if len(words) != 1 || len(checks) != 0 || a.o.task != nil {
			return failure.WrongArguments("goal "+sub, "goal "+sub+" [--json]")
		}
		return a.showGoal(s, sub == "handoff")
	case "set", "update", "evidence":
		text := strings.Join(slices.Concat(words[1:], a.o.task), " ")
		textGiven := len(words) > 1 || a.o.task != nil
		if strings.TrimSpace(text) == "" {
			if textGiven || sub != "update" {
				return failure.New("cannot run ax goal "+sub, "the text is empty").
					Misuse().WithHint("ax help goal")
			}
			if len(checks) == 0 && !clear {
				return failure.New("cannot update the goal", "no outcome or check changes were given").
					Misuse().WithHint("ax help goal")
			}
		}
		if sub != "evidence" {
			if err := workflow.ValidateChecks(checks); err != nil {
				return failure.New("cannot save goal checks", err.Error()).Wrapping(err).
					Misuse().WithHint("ax help goals")
			}
		}
		if clear {
			checks = []string{}
		}
		return s.UpdateContext(ctx, func(st *record.State) error {
			switch sub {
			case "update":
				return st.Goal.Revise(text, checks)
			case "evidence":
				return st.Goal.AddEvidence(text, checks)
			}
			st.Goal = record.Goal{Outcome: text, Checks: checks}
			return nil
		})
	default:
		return a.showUsage("goal")
	}
}

func (a app) showGoal(s record.Store, handoff bool) error {
	st, err := s.Read()
	if err != nil {
		return err
	}
	goal := st.Goal.View()
	if a.o.has("json") {
		return a.writeJSON(goal)
	}
	p := a.printer()
	if goal.Outcome == "" {
		p.Print("No goal set.")
		return nil
	}
	p.Print(goal.Outcome)
	if handoff {
		slices.SortStableFunc(goal.Checks, func(left, right record.GoalCheck) int {
			switch {
			case len(left.Evidence) == 0 && len(right.Evidence) != 0:
				return -1
			case len(left.Evidence) != 0 && len(right.Evidence) == 0:
				return 1
			default:
				return 0
			}
		})
	}
	for _, check := range goal.Checks {
		if len(check.Evidence) == 0 {
			p.Print("pending check", check.Command)
		} else {
			printGoalCheck(p, "check evidence", check)
		}
	}
	for _, evidence := range goal.Evidence {
		p.Print("evidence", evidence)
	}
	for _, check := range goal.PreviousChecks {
		printGoalCheck(p, "previous check evidence", check)
	}
	if handoff {
		p.Print()
		p.Note("Continue with ax plan --goal.")
	}
	return nil
}

func printGoalCheck(p *ui.Printer, label string, check record.GoalCheck) {
	p.Print(label, check.Command)
	for _, evidence := range check.Evidence {
		p.Print(" ", evidence)
	}
}

func (a app) goalPlan(task string, checks []string) (string, []string, error) {
	if !a.o.has("goal") {
		return task, checks, nil
	}
	s, err := a.store()
	if err != nil {
		return "", nil, err
	}
	st, err := s.Read()
	if err != nil {
		return "", nil, err
	}
	if st.Goal.Outcome == "" {
		return "", nil, failure.New("cannot use the project goal", "no goal is set").
			WithHint("ax goal set OUTCOME")
	}
	taskText := st.Goal.Outcome
	if strings.TrimSpace(task) != "" {
		taskText = task + "\nProject goal: " + taskText
	}
	return taskText, slices.Concat(st.Goal.Checks, checks), nil
}
