package account

import (
	"path/filepath"
	"slices"

	"agenttricks/internal/usage"
	"agenttricks/internal/usage/provider"
)

type resolveKey struct{ harness, root, provider string }

type resolution struct {
	key     string
	billing usage.Billing
}

// Resolve names the account behind requests a harness made from one data
// directory to one provider. An empty key means the account is unidentified.
// BillingUnknown means the payment method is uncertain.
func (t *Tracker) Resolve(harness, root, providerID string) (string, usage.Billing) {
	id := resolveKey{harness, root, providerID}
	t.mu.Lock()
	defer t.mu.Unlock()
	if cached, ok := t.resolved[id]; ok {
		return cached.key, cached.billing
	}
	key, billing := t.resolve(harness, filepath.Clean(root), providerID)
	t.resolved[id] = resolution{key, billing}
	return key, billing
}

func (t *Tracker) resolve(harness, root, providerID string) (string, usage.Billing) {
	info, _ := provider.Lookup(providerID)
	keyed := slices.ContainsFunc(info.KeyEnv, t.has)
	for _, kind := range loginKinds {
		if kind.harness != harness || kind.provider != providerID {
			continue
		}
		key := t.dirKey(kind, root)
		switch state := kind.state(t, root, kind.marker); {
		case state == loginKey || state == loginNone && keyed:
			return "", usage.BillingMetered
		case state == loginNone:
			return "", usage.BillingUnknown
		case state == loginUncertain || keyed || !kind.plan:
			// The session may have run on the key, or the login may be a free tier.
			return key, usage.BillingUnknown
		}
		return key, usage.BillingSubscription
	}
	if keyed {
		return "", usage.BillingMetered // a harness with no login of its own runs on a key
	}
	return "", usage.BillingUnknown
}
