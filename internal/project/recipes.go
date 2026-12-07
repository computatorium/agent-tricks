package project

import (
	"strings"
	"sync"

	"agenttricks/internal/prompts"
)

type Recipe struct {
	Name      string `json:"name"`
	Direction string `json:"direction"`
}

// RecipeList returns the workflow recipes, reading the prompt defaults on
// first use rather than at program start.
var RecipeList = sync.OnceValue(func() []Recipe {
	set := prompts.Defaults()
	var recipes []Recipe
	for _, key := range set.Keys() {
		if name, ok := strings.CutPrefix(key, "workflow."); ok {
			recipes = append(recipes, Recipe{name, set[key].Text})
		}
	}
	return recipes
})

func Guidance(name string) string {
	return prompts.Set(nil).Get(prompts.WorkflowKey(name)).Text
}
