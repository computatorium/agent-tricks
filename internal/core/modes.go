package core

import "agenttricks/internal/enum"

// CountMode says whether a shape's counts apply per owner or across all owners.
type CountMode string

const (
	CountEach  CountMode = "each"
	CountTotal CountMode = "total"
)

// ParseCountMode accepts each or total; the error lists both.
func ParseCountMode(text string) (CountMode, error) {
	return enum.Parse("count mode", text, []CountMode{CountEach, CountTotal})
}

// ReviewMode is the stance a reviewer takes.
type ReviewMode string

const (
	ReviewConstructive ReviewMode = "constructive"
	ReviewAdversarial  ReviewMode = "adversarial"
)

// ParseReviewMode accepts constructive or adversarial; the error lists both.
func ParseReviewMode(text string) (ReviewMode, error) {
	return enum.Parse("review mode", text, []ReviewMode{ReviewConstructive, ReviewAdversarial})
}
