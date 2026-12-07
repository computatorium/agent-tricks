package usage

import "testing"

func TestFilterAllows(t *testing.T) {
	tests := []struct {
		name   string
		filter Filter
		dim    Dimension
		value  string
		want   bool
	}{
		{"no terms allow everything", Filter{}, DimProvider, "openai", true},
		{"a matching provider", Filter{Providers: []string{"openai"}}, DimProvider, "openai", true},
		{"another provider", Filter{Providers: []string{"openai"}}, DimProvider, "anthropic", false},
		{"an excluded provider", Filter{Providers: []string{"!openai"}}, DimProvider, "openai", false},
		{"only exclusions allow the rest", Filter{Providers: []string{"!openai"}}, DimProvider, "anthropic", true},
		{"other dimensions do not limit providers", Filter{Models: []string{"opus*"}}, DimProvider, "openai", true},
		{"wildcard matches a Unicode character", Filter{Accounts: []string{"andr?"}}, DimAccount, "André", true},
		{"a model term", Filter{Models: []string{"opus*"}}, DimModel, "claude-opus-4", true},
		{"a dimension without names", Filter{Providers: []string{"x"}}, DimRange, "7d", true},
	}
	for _, tc := range tests {
		if got := tc.filter.Allows(tc.dim, tc.value); got != tc.want {
			t.Errorf("%s: Allows(%s, %q) = %v, want %v", tc.name, tc.dim, tc.value, got, tc.want)
		}
	}
}
