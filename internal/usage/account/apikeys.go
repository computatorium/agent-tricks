package account

import (
	"context"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"agenttricks/internal/usage"
)

// keyQuery asks a provider's documented endpoints about one API key. The
// registry (internal/usage/provider) says which providers have such endpoints;
// a test keeps the two lists equal.
type keyQuery func(ctx context.Context, t *Tracker, key string, now time.Time) (usage.Reading, error)

var keyQueries = map[string]keyQuery{
	"anthropic":  anthropicCosts,
	"openai":     openaiCosts,
	"openrouter": openrouterCredits,
	"deepseek":   deepseekBalance,
	"moonshot":   moonshotBalance,
}

func (t *Tracker) get(ctx context.Context, providerID, path, key string, query url.Values, headers map[string]string) (map[string]any, error) {
	return t.call(ctx, request{provider: providerID, method: http.MethodGet, path: path, token: key, query: query, headers: headers})
}

// anthropicVersion is the version header the Usage and Cost API page's examples send.
const anthropicVersion = "2026-10-21"

// monthStart is midnight UTC on the first of now's month, where cost reports begin.
func monthStart(now time.Time) time.Time {
	utc := now.UTC()
	return time.Date(utc.Year(), utc.Month(), 1, 0, 0, 0, 0, time.UTC)
}

// decimal reads a decimal given as a JSON string or number.
func decimal(v any) (float64, bool) {
	if s, ok := v.(string); ok {
		parsed, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
		return parsed, err == nil && !math.IsNaN(parsed) && !math.IsInf(parsed, 0)
	}
	return number(v)
}

// anthropicCosts reads the organization cost report: amounts are decimal
// strings in cents.
func anthropicCosts(ctx context.Context, t *Tracker, key string, now time.Time) (usage.Reading, error) {
	query := url.Values{"starting_at": {monthStart(now).Format(time.RFC3339)}, "bucket_width": {"1d"}, "limit": {"31"}}
	doc, err := t.call(ctx, request{provider: "anthropic", method: http.MethodGet, path: "/v1/organizations/cost_report",
		token: key, keyHeader: "x-api-key", query: query, headers: map[string]string{"anthropic-version": anthropicVersion}})
	if err != nil {
		return usage.Reading{}, err
	}
	buckets, ok := doc["data"].([]any)
	if !ok {
		return usage.Reading{}, unavailable("%s", msgUnrecognized)
	}
	var reading usage.Reading
	for _, entry := range buckets {
		bucket := object(entry)
		report := usage.CostReport{Start: timestamp(bucket["starting_at"]), End: timestamp(bucket["ending_at"])}
		results, _ := bucket["results"].([]any)
		for _, item := range results {
			cents, ok := decimal(object(item)["amount"])
			if !ok {
				continue
			}
			report.Amount += cents / 100
			report.Currency = strings.ToUpper(text(object(item)["currency"]))
		}
		if report.Currency != "" {
			reading.Costs = append(reading.Costs, report)
		}
	}
	if doc["has_more"] == true {
		reading.Notes = append(reading.Notes, "The cost report has more days than one page; later days are not shown.")
	}
	return reading, nil
}

// openaiCosts reads the organization costs endpoint: daily buckets whose
// results carry amount.value and a lower-case currency.
func openaiCosts(ctx context.Context, t *Tracker, key string, now time.Time) (usage.Reading, error) {
	query := url.Values{"start_time": {strconv.FormatInt(monthStart(now).Unix(), 10)}, "bucket_width": {"1d"}, "limit": {"31"}}
	doc, err := t.get(ctx, "openai", "/v1/organization/costs", key, query, nil)
	if err != nil {
		return usage.Reading{}, err
	}
	buckets, ok := doc["data"].([]any)
	if !ok {
		return usage.Reading{}, unavailable("%s", msgUnrecognized)
	}
	var reading usage.Reading
	for _, entry := range buckets {
		bucket := object(entry)
		report := usage.CostReport{Start: timestamp(bucket["start_time"]), End: timestamp(bucket["end_time"])}
		results, _ := bucket["results"].([]any)
		for _, item := range results {
			amount := object(object(item)["amount"])
			value, ok := number(amount["value"])
			if !ok {
				continue
			}
			report.Amount += value
			report.Currency = strings.ToUpper(text(amount["currency"]))
		}
		if report.Currency != "" {
			reading.Costs = append(reading.Costs, report)
		}
	}
	if doc["has_more"] == true {
		reading.Notes = append(reading.Notes, "The costs report has more days than one page; later days are not shown.")
	}
	return reading, nil
}

// openrouterCredits reads the key's own spend and limit, and the account's
// purchased credits when the key is a management key.
func openrouterCredits(ctx context.Context, t *Tracker, key string, _ time.Time) (usage.Reading, error) {
	doc, err := t.get(ctx, "openrouter", "/api/v1/key", key, nil, nil)
	if err != nil {
		return usage.Reading{}, err
	}
	data := object(doc["data"])
	if data == nil {
		return usage.Reading{}, unavailable("%s", msgUnrecognized)
	}
	credit := usage.Credit{Kind: usage.CreditUsage, Unit: "USD", Note: "this key's spend"}
	credit.Used, credit.HasUsed = number(data["usage"])
	credit.Limit, credit.HasLimit = number(data["limit"])
	credit.Balance, credit.HasBalance = number(data["limit_remaining"])
	if reset := text(data["limit_reset"]); reset != "" && credit.HasLimit {
		credit.Note += "; limit resets " + reset
	}
	reading := usage.Reading{Credits: []usage.Credit{credit}}
	if data["is_free_tier"] == true {
		reading.Notes = append(reading.Notes, "Free tier key.")
	}
	if data["is_management_key"] != true {
		return reading, nil
	}
	account, err := t.get(ctx, "openrouter", "/api/v1/credits", key, nil, nil)
	if err != nil {
		return usage.Reading{}, err
	}
	totals := object(account["data"])
	bought, okBought := number(totals["total_credits"])
	spent, okSpent := number(totals["total_usage"])
	if !okBought || !okSpent {
		return usage.Reading{}, unavailable("%s", msgUnrecognized)
	}
	reading.Credits = append(reading.Credits, usage.Credit{Kind: usage.CreditPrepaid, Unit: "USD",
		Used: spent, HasUsed: true, Limit: bought, HasLimit: true, Balance: bought - spent, HasBalance: true,
		Note: "credits bought and used since the account began"})
	return reading, nil
}

// deepseekBalance reads the balance per currency, splitting the granted part.
func deepseekBalance(ctx context.Context, t *Tracker, key string, _ time.Time) (usage.Reading, error) {
	doc, err := t.get(ctx, "deepseek", "/user/balance", key, nil, nil)
	if err != nil {
		return usage.Reading{}, err
	}
	infos, ok := doc["balance_infos"].([]any)
	if !ok {
		return usage.Reading{}, unavailable("%s", msgUnrecognized)
	}
	var reading usage.Reading
	for _, entry := range infos {
		info := object(entry)
		unit := strings.ToUpper(text(info["currency"]))
		topped, okTopped := decimal(info["topped_up_balance"])
		granted, okGranted := decimal(info["granted_balance"])
		if unit == "" || !okTopped && !okGranted {
			continue
		}
		reading.Credits = append(reading.Credits,
			usage.Credit{Kind: usage.CreditPrepaid, Unit: unit, Balance: topped, HasBalance: okTopped, Note: "topped-up balance"},
			usage.Credit{Kind: usage.CreditGrant, Unit: unit, Balance: granted, HasBalance: okGranted, Note: "unexpired granted balance; expiry is not reported"})
	}
	if doc["is_available"] == false {
		reading.Notes = append(reading.Notes, "DeepSeek reports the balance as too low for API calls.")
	}
	return reading, nil
}

// moonshotBalance reads the cash and voucher balances, in USD.
func moonshotBalance(ctx context.Context, t *Tracker, key string, _ time.Time) (usage.Reading, error) {
	doc, err := t.get(ctx, "moonshot", "/v1/users/me/balance", key, nil, nil)
	if err != nil {
		return usage.Reading{}, err
	}
	if code, ok := number(doc["code"]); ok && code != 0 {
		return usage.Reading{}, unavailable("account endpoint reported code %d", int(code))
	}
	data := object(doc["data"])
	cash, okCash := number(data["cash_balance"])
	voucher, okVoucher := number(data["voucher_balance"])
	if !okCash && !okVoucher {
		return usage.Reading{}, unavailable("%s", msgUnrecognized)
	}
	return usage.Reading{Credits: []usage.Credit{
		{Kind: usage.CreditPrepaid, Unit: "USD", Balance: cash, HasBalance: okCash, Note: "cash balance; can be negative"},
		{Kind: usage.CreditGrant, Unit: "USD", Balance: voucher, HasBalance: okVoucher, Note: "voucher balance; expiry is not reported"},
	}}, nil
}
