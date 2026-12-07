package settings

import "agenttricks/internal/catalog"

type Role struct {
	Model  string `json:"model,omitempty"`
	Effort string `json:"effort,omitempty"`
}

type Config struct {
	Inventory     catalog.InventorySource `json:"inventory"`
	PlanFormat    string                  `json:"plan_format"`
	ExpandFormat  string                  `json:"expand_format"`
	OnModelChange string                  `json:"on_model_change_history"`
	CountMode     string                  `json:"counts"`
	Headcount     *int                    `json:"agents,omitempty"`
	Profile       string                  `json:"profile"`
	Provider      string                  `json:"provider"`
	Harness       string                  `json:"harness"`
	MaxParallel   int                     `json:"max_parallel"`
	Repairs       int                     `json:"repairs"`
	Preview       bool                    `json:"preview"`
	Phases        []string                `json:"phases,omitempty"`
	Roles         map[string]Role         `json:"roles"`
	Features      map[string]bool         `json:"features"`
	Aliases       map[string]string       `json:"aliases"`
	Routes        map[string]string       `json:"routes"`
	Abbreviations map[string]string       `json:"abbreviations"`
	Options       map[string]string       `json:"options,omitempty"` // registered settings by name; see Specs
	Sources       map[string]string       `json:"sources"`
}
