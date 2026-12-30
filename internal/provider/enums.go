package provider

import "agenttricks/internal/enum"

// Funding is how a provider is paid for.
type Funding string

const (
	FundingSubscription Funding = "subscription" // a flat monthly plan with limit windows
	FundingPrepaid      Funding = "prepaid"      // a balance bought in advance and drawn down
	FundingPostpaid     Funding = "postpaid"     // usage invoiced after the fact
)

// Fundings lists every Funding.
func Fundings() []Funding { return []Funding{FundingSubscription, FundingPrepaid, FundingPostpaid} }

// ParseFunding parses a funding model.
func ParseFunding(text string) (Funding, error) { return enum.Parse("funding", text, Fundings()) }

// CacheRule is how prompt caching is priced.
type CacheRule string

const (
	CacheUnspecified   CacheRule = "unspecified"    // not checked against the provider's pricing page
	CacheReadAndWrite  CacheRule = "read-and-write" // reads cost less than input; writes cost more than input
	CacheReadDiscount  CacheRule = "read-discount"  // reads cost less than input; no separate write price
	CacheReadAndStored CacheRule = "read-and-store" // reads cost less than input; explicit caches also pay hourly storage
)

// CacheRules lists every CacheRule.
func CacheRules() []CacheRule {
	return []CacheRule{CacheUnspecified, CacheReadAndWrite, CacheReadDiscount, CacheReadAndStored}
}

// ParseCacheRule parses a cache pricing rule.
func ParseCacheRule(text string) (CacheRule, error) {
	return enum.Parse("cache rule", text, CacheRules())
}

// LongContext is how a prompt's size changes its price.
type LongContext string

const (
	LongContextUnspecified LongContext = "unspecified" // not checked
	LongContextFlat        LongContext = "flat"        // one price at every size the model accepts
	LongContextTiered      LongContext = "tiered"      // prompts above a threshold pay higher prices
)

// LongContexts lists every LongContext.
func LongContexts() []LongContext {
	return []LongContext{LongContextUnspecified, LongContextFlat, LongContextTiered}
}

// ParseLongContext parses a long-context pricing rule.
func ParseLongContext(text string) (LongContext, error) {
	return enum.Parse("long-context rule", text, LongContexts())
}

// TierEffect is how a service tier changes the standard price.
type TierEffect string

const (
	TierPremium  TierEffect = "premium"  // costs more than standard for faster or reserved service
	TierDiscount TierEffect = "discount" // costs less than standard for slower or deferred service
)

// TierEffects lists every TierEffect.
func TierEffects() []TierEffect { return []TierEffect{TierPremium, TierDiscount} }

// ParseTierEffect parses a service tier effect.
func ParseTierEffect(text string) (TierEffect, error) {
	return enum.Parse("tier effect", text, TierEffects())
}

// EndpointKind is what a provider endpoint reports.
type EndpointKind string

const (
	EndpointCost    EndpointKind = "cost"    // money charged per period
	EndpointBalance EndpointKind = "balance" // prepaid balance and grants
	EndpointKeyInfo EndpointKind = "key"     // a key's own spend and limit
)

// EndpointKinds lists every EndpointKind.
func EndpointKinds() []EndpointKind {
	return []EndpointKind{EndpointCost, EndpointBalance, EndpointKeyInfo}
}

// ParseEndpointKind parses an endpoint kind.
func ParseEndpointKind(text string) (EndpointKind, error) {
	return enum.Parse("endpoint kind", text, EndpointKinds())
}

// KeyKind is the sort of key an endpoint needs.
type KeyKind string

const (
	KeyStandard KeyKind = "standard" // an ordinary API key
	KeyAdmin    KeyKind = "admin"    // an organization admin key
	KeyManage   KeyKind = "manage"   // a management key that can read billing
)

// KeyKinds lists every KeyKind.
func KeyKinds() []KeyKind { return []KeyKind{KeyStandard, KeyAdmin, KeyManage} }

// ParseKeyKind parses a key kind.
func ParseKeyKind(text string) (KeyKind, error) { return enum.Parse("key kind", text, KeyKinds()) }

// MatchKind says where in a model name a family text must appear.
type MatchKind string

const (
	MatchPrefix   MatchKind = "prefix"
	MatchContains MatchKind = "contains"
)

// MatchKinds lists every MatchKind.
func MatchKinds() []MatchKind { return []MatchKind{MatchPrefix, MatchContains} }

// ParseMatchKind parses a match kind.
func ParseMatchKind(text string) (MatchKind, error) {
	return enum.Parse("match kind", text, MatchKinds())
}
