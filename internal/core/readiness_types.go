package core

// Warning is something that would stop or weaken the work, with the fix.
type Warning struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Fix     string `json:"fix,omitempty"`
}

// AssignmentEstimate is the estimate for one assignment.
type AssignmentEstimate struct {
	ID           string   `json:"id"`
	InputTokens  int      `json:"input_tokens"`
	OutputTokens int      `json:"output_tokens"`
	CostUSD      *float64 `json:"cost_usd,omitempty"`
	Seconds      int      `json:"seconds"`
}

// Estimates are marked as estimates wherever they are shown.
type Estimates struct {
	Assignments  []AssignmentEstimate `json:"assignments,omitempty"`
	InputTokens  int                  `json:"input_tokens"`
	OutputTokens int                  `json:"output_tokens"`
	CostUSD      *float64             `json:"cost_usd,omitempty"`
	Seconds      int                  `json:"seconds"`
	Estimated    bool                 `json:"estimated"`
	// Unpriced counts required sessions whose model has no published price.
	Unpriced int `json:"unpriced,omitempty"`
	// Overridden says --input-tokens and --output-tokens replaced the defaults.
	Overridden bool `json:"overridden,omitempty"`
	// Conditional* is what the repair and re-review sessions would add; the totals leave it out.
	ConditionalInputTokens  int `json:"conditional_input_tokens,omitempty"`
	ConditionalOutputTokens int `json:"conditional_output_tokens,omitempty"`
}
