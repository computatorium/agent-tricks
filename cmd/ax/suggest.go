package main

import (
	"context"
	"strings"

	"agenttricks/internal/advise"
	"agenttricks/internal/catalog"
	"agenttricks/internal/failure"
	"agenttricks/internal/ui"
)

var suggestCommand = command{
	name:     "suggest",
	category: categoryModels,
	summary:  "Suggest a better model or reasoning effort for a task.",
	usage:    "[--role ROLE] [--model ID] [--effort LEVEL] [--json] [--] TASK",
	flags: []flagSpec{
		{"role", "ROLE", "Which role the work is for; default builder"},
		{"model", "ID", "The model in use; default is the configured model for the role"},
		{"effort", "LEVEL", "The effort in use; default is the configured effort for the role"},
		{"json", "", "Write JSON"},
	},
	run: runSuggest,
}

type suggestResult struct {
	Role       string             `json:"role"`
	Model      string             `json:"model,omitempty"`
	Effort     string             `json:"effort,omitempty"`
	Difficulty advise.Difficulty  `json:"difficulty"`
	Suggestion *advise.Suggestion `json:"suggestion,omitempty"`
}

func runSuggest(_ context.Context, e *env, o options) error {
	task := o.text()
	if task == "" {
		task = strings.Join(o.words, " ")
	}
	if strings.TrimSpace(task) == "" {
		return failure.WrongArguments("suggest", "suggest [--role ROLE] -- TASK")
	}
	role := o.get("role", "builder")
	model, effort := o.get("model", ""), o.get("effort", "")
	if model == "" || effort == "" {
		cfg, err := e.config()
		if err != nil {
			return err
		}
		models, err := (app{cfg: cfg, o: o}).inventoryModels()
		if err != nil {
			return err
		}
		chosen, err := catalog.Resolve(role, cfg.RoleOptions(role, models))
		if err != nil {
			return err
		}
		if model == "" {
			model = chosen.ID
		}
		if effort == "" {
			effort = chosen.Effort
		}
	}
	result := suggestResult{Role: role, Model: model, Effort: effort, Difficulty: advise.Classify(task)}
	if s, ok := advise.Suggest(advise.Input{Task: task, Role: role, Host: e.host, Model: model, Effort: effort}); ok {
		result.Suggestion = &s
	}
	if o.has("json") {
		e.ui.JSON(result)
		return nil
	}
	e.ui.Pairs([][2]string{{"Role", role}, {"Using", model + ", effort " + effort}, {"Task reads as", string(result.Difficulty)}})
	if result.Suggestion == nil {
		e.ui.Status(ui.StateOK, "the current model and effort fit this task")
		return nil
	}
	e.ui.Status(ui.StateWarn, result.Suggestion.Text())
	return nil
}
