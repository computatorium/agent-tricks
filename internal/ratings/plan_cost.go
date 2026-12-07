package ratings

import (
	"fmt"
	"io"
	"math"
	"math/big"
	"slices"
	"strconv"
	"strings"

	"agenttricks/internal/core"
	"agenttricks/internal/failure"
	"agenttricks/internal/ui"
)

type PlanCost struct {
	Usage       TokenUsage    `json:"usage_per_session"`
	Required    PlanCostTotal `json:"required"`
	Conditional PlanCostTotal `json:"conditional"`
	All         PlanCostTotal `json:"all"`
	Rows        []PlanCostRow `json:"roles"`
	Assumptions []string      `json:"assumptions"`
}

type PlanCostTotal struct {
	Sessions        int      `json:"sessions"`
	UnknownSessions int      `json:"unknown_sessions"`
	KnownUSD        float64  `json:"known_subtotal_usd"`
	TotalUSD        *float64 `json:"estimated_total_usd"`

	amount *big.Rat
}

type PlanCostRow struct {
	Role        string        `json:"role"`
	ModelID     string        `json:"model_id"`
	Route       string        `json:"route"`
	Root        bool          `json:"root"`
	Conditional bool          `json:"conditional"`
	Totals      PlanCostTotal `json:"totals"`
	Unavailable []string      `json:"unavailable_rates,omitempty"`
	Source      string        `json:"source,omitempty"`
	Official    string        `json:"official,omitempty"`
	Date        string        `json:"as_of,omitempty"`
}

func QuotePlan(plan core.Plan, usage TokenUsage) (PlanCost, error) {
	prices, err := ReadPrices("")
	if err != nil {
		return PlanCost{}, err
	}
	return quotePlan(plan, usage, prices)
}

type routeModel struct{ route, model string }

func quotePlan(plan core.Plan, usage TokenUsage, prices []Price) (PlanCost, error) {
	if usage.Requests == 0 {
		usage.Requests = 1
	}
	if err := validateTokenUsage(usage); err != nil {
		return PlanCost{}, err
	}
	if plan.Root.ID == "" {
		return PlanCost{}, failure.New("cannot estimate the plan cost", "the plan has no resolved root assignment").WithHint("ax plan resolves the root before it prices the plan")
	}
	quote := PlanCost{Usage: usage, Assumptions: []string{
		"Applies the supplied token budget and request count to each session, including the root.",
		"Uses published base API rates. Actual billing depends on provider tiers, tools, account terms, and usage.",
		"The all-sessions figure estimates the full plan including every conditional session. The cost check is a preflight estimate.",
	}}
	if !plan.Root.Fresh {
		quote.Assumptions = append(quote.Assumptions, "The root estimate covers this job's additional usage in the existing session.")
	}
	quote.Rows = planCostRows(plan)
	byModel := make(map[routeModel]Price, len(prices))
	for _, p := range prices {
		byModel[routeModel{p.Route, p.ID}] = p
	}
	for i := range quote.Rows {
		row := &quote.Rows[i]
		if err := quote.priceRow(row, usage, byModel); err != nil {
			return PlanCost{}, err
		}
		if len(row.Unavailable) > 0 {
			row.Totals.UnknownSessions = row.Totals.Sessions
		}
		if row.Conditional {
			quote.Conditional.add(row.Totals)
		} else {
			quote.Required.add(row.Totals)
		}
		row.Totals.finish()
	}
	quote.All.add(quote.Required)
	quote.All.add(quote.Conditional)
	quote.Required.finish()
	quote.Conditional.finish()
	quote.All.finish()
	if math.IsInf(quote.All.KnownUSD, 0) {
		return PlanCost{}, failure.New("cannot estimate the plan cost", "the estimate exceeds the supported numeric range").WithHint("lower the token budget")
	}
	return quote, nil
}

// planCostRows groups a plan's sessions by role, model, route and whether
// they are the root or conditional.
func planCostRows(plan core.Plan) []PlanCostRow {
	type lane struct {
		role, id, route   string
		root, conditional bool
	}
	var rows []PlanCostRow
	index := make(map[lane]int)
	add := func(n core.Assignment, root bool) {
		key := lane{n.Role, n.Model.ID, n.Model.Route, root, n.Conditional && !root}
		if i, ok := index[key]; ok {
			rows[i].Totals.Sessions++
			return
		}
		index[key] = len(rows)
		rows = append(rows, PlanCostRow{Role: key.role, ModelID: key.id, Route: key.route, Root: root,
			Conditional: key.conditional, Totals: PlanCostTotal{Sessions: 1}})
	}
	add(plan.Root, true)
	for _, node := range plan.Nodes {
		add(node, false)
	}
	return rows
}

// priceRow fills a row's cost from the published rate of its model and route.
func (quote *PlanCost) priceRow(row *PlanCostRow, usage TokenUsage, byModel map[routeModel]Price) error {
	route, id := row.Route, row.ModelID
	if row.Root && route == "current-session" {
		if billingRoute, model, qualified := strings.Cut(id, "/"); qualified {
			route, id = billingRoute, model
		}
	}
	p, found := byModel[routeModel{route, id}]
	switch {
	case !found:
		row.Unavailable = []string{"no published rate for the resolved model and billing route"}
	case usage.Requests > math.MaxInt64/int64(row.Totals.Sessions):
		return failure.New("cannot estimate the plan cost", fmt.Sprintf("the request count for role %q exceeds the supported range", row.Role)).WithHint("lower the request count")
	default:
		perRow := usage
		perRow.Requests *= int64(row.Totals.Sessions)
		estimate, err := EstimateCost(p, perRow)
		if err != nil {
			return fmt.Errorf("estimate %s on %s: %w", row.ModelID, row.Route, err)
		}
		row.Source, row.Official, row.Date = p.Source, p.Official, p.Date
		row.Totals.amount = estimate.amount
		row.Unavailable = estimate.Unavailable
		for _, note := range estimate.Assumptions[1:] {
			if !slices.Contains(quote.Assumptions, note) {
				quote.Assumptions = append(quote.Assumptions, note)
			}
		}
	}
	return nil
}

func (t *PlanCostTotal) add(other PlanCostTotal) {
	t.Sessions += other.Sessions
	t.UnknownSessions += other.UnknownSessions
	if other.amount != nil {
		if t.amount == nil {
			t.amount = new(big.Rat)
		}
		t.amount.Add(t.amount, other.amount)
	}
}

func (t *PlanCostTotal) finish() {
	if t.amount != nil {
		t.KnownUSD, _ = t.amount.Float64()
	}
	if t.UnknownSessions == 0 {
		total := t.KnownUSD
		t.TotalUSD = &total
	}
}

func WritePlanCost(out io.Writer, quote PlanCost) error {
	p := newPrinter(out)
	dot := " " + p.Glyph(ui.GlyphDot) + " "
	p.Line("Cost estimate  %d input + %d output tokens per request %s %d request(s) per session",
		quote.Usage.Input, quote.Usage.Output, p.Glyph(ui.GlyphMultiply), quote.Usage.Requests)
	if quote.Usage.CacheRead > 0 || quote.Usage.CacheWrite > 0 {
		p.Line("Included in input  %d cache read + %d cache write tokens per request",
			quote.Usage.CacheRead, quote.Usage.CacheWrite)
	}
	rows := make([][]string, 0, len(quote.Rows))
	for _, row := range quote.Rows {
		lane := "required"
		if row.Root {
			lane = "root"
		} else if row.Conditional {
			lane = "conditional"
		}
		rows = append(rows, []string{lane, row.Role, row.Route + "/" + row.ModelID, strconv.Itoa(row.Totals.Sessions), planCostText(row.Totals)})
	}
	p.Table([]string{"LANE", "ROLE", "ROUTE / MODEL", "SESSIONS", "ESTIMATED COST"}, rows)
	p.Line("Required  %s%sConditional  %s%sAll sessions  %s",
		planCostText(quote.Required), dot, planCostText(quote.Conditional), dot, planCostText(quote.All))
	for _, row := range quote.Rows {
		if len(row.Unavailable) != 0 {
			p.Line("%s/%s  %s", row.Route, row.ModelID, strings.Join(row.Unavailable, ", "))
		}
	}
	for _, note := range quote.Assumptions {
		p.Line("%s", note)
	}
	printed := make(map[string]bool)
	for _, row := range quote.Rows {
		if row.Source == "" {
			continue
		}
		source := row.Source
		if row.Official != "" && row.Official != row.Source {
			source += dot + row.Official
		}
		line := "Rates  " + row.Date + dot + source
		if !printed[line] {
			p.Line("%s", line)
			printed[line] = true
		}
	}
	return p.Err()
}

func planCostText(t PlanCostTotal) string {
	if t.TotalUSD != nil {
		return usdText(t.TotalUSD)
	}
	return fmt.Sprintf("USD %.9g known (%d unpriced)", t.KnownUSD, t.UnknownSessions)
}
