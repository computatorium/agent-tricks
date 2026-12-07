package account

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"

	"agenttricks/internal/usage/provider"
)

const (
	requestTimeout = 8 * time.Second
	maxResponse    = 4 << 20
)

// Wordings shown to people; none contains a credential.
const (
	msgNotSignedIn  = "not signed in; sign in with the provider CLI"
	msgDenied       = "sign-in expired or quota access denied; sign in again with the provider CLI"
	msgUnreachable  = "account endpoint unavailable"
	msgUnrecognized = "unrecognized account response"
)

// Unavailable is a failed query whose message is safe to show.
type Unavailable struct{ Message string }

func (e Unavailable) Error() string { return e.Message }

func unavailable(format string, args ...any) error {
	return Unavailable{Message: fmt.Sprintf(format, args...)}
}

// errRedirect is returned by CheckRedirect so no credential follows a redirect.
var errRedirect = errors.New("redirect refused")

// refuseRedirects returns a copy of client that never follows a redirect.
func refuseRedirects(client *http.Client) *http.Client {
	if client == nil {
		client = &http.Client{Timeout: requestTimeout}
	}
	copied := *client
	copied.CheckRedirect = func(*http.Request, []*http.Request) error { return errRedirect }
	return &copied
}

// request describes one call to a provider.
type request struct {
	provider string
	login    bool // the call is made with a CLI login's token, to the provider's login host
	method   string
	path     string
	token    string
	// keyHeader names the header that carries the token; "" sends it as
	// Authorization: Bearer.
	keyHeader string
	headers   map[string]string
	query     url.Values
	body      any
}

// endpointURL builds the URL and checks it points at the provider's
// registered host; only a test base URL override may point elsewhere.
func (t *Tracker) endpointURL(r request) (string, error) {
	info, ok := provider.Lookup(r.provider)
	if !ok {
		return "", fmt.Errorf("unknown provider %q", r.provider)
	}
	host := info.Host
	if r.login {
		host = info.LoginHost
	}
	base := "https://" + host
	override := t.opts.BaseURL[r.provider]
	if override != "" {
		base = strings.TrimRight(override, "/")
	}
	target, err := url.Parse(base + r.path)
	if err != nil {
		return "", fmt.Errorf("build %s endpoint: %w", r.provider, err)
	}
	if override == "" && (host == "" || target.Hostname() != host || target.Scheme != "https") {
		return "", fmt.Errorf("%s credentials may only go to %q", r.provider, host)
	}
	if len(r.query) > 0 {
		target.RawQuery = r.query.Encode()
	}
	return target.String(), nil
}

// call sends one authenticated request and decodes a JSON object.
func (t *Tracker) call(ctx context.Context, r request) (map[string]any, error) {
	if r.token == "" {
		return nil, unavailable("%s", msgNotSignedIn)
	}
	target, err := t.endpointURL(r)
	if err != nil {
		return nil, fmt.Errorf("query account: %w", err)
	}
	var payload io.Reader
	if r.body != nil {
		data, err := json.Marshal(r.body)
		if err != nil {
			return nil, fmt.Errorf("encode request: %w", err)
		}
		payload = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, r.method, target, payload)
	if err != nil {
		return nil, fmt.Errorf("build request: %w", err)
	}
	if r.keyHeader != "" {
		req.Header.Set(r.keyHeader, r.token)
	} else {
		req.Header.Set("Authorization", "Bearer "+r.token)
	}
	req.Header.Set("Content-Type", "application/json")
	for name, value := range r.headers {
		req.Header.Set(name, value)
	}
	return t.send(req)
}

func (t *Tracker) send(req *http.Request) (map[string]any, error) {
	resp, err := t.client.Do(req)
	if err != nil {
		return nil, unavailable("%s", msgUnreachable)
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return nil, unavailable("%s", msgDenied)
	case resp.StatusCode < 200 || resp.StatusCode > 299:
		return nil, unavailable("account endpoint returned HTTP %d", resp.StatusCode)
	}
	var doc map[string]any
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxResponse)).Decode(&doc); err != nil || doc == nil {
		return nil, unavailable("%s", msgUnrecognized)
	}
	return doc, nil
}

// object returns v as a JSON object, or nil.
func object(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

// number returns v when it is a finite JSON number.
func number(v any) (float64, bool) {
	f, ok := v.(float64)
	return f, ok && !math.IsNaN(f) && !math.IsInf(f, 0)
}

func text(v any) string {
	s, _ := v.(string)
	return s
}

// timestamp reads seconds or milliseconds since the epoch, or RFC 3339; the
// zero time when it is neither.
func timestamp(v any) time.Time {
	switch value := v.(type) {
	case float64:
		if math.IsNaN(value) || math.IsInf(value, 0) || value <= 0 {
			return time.Time{}
		}
		if value > 1e11 {
			return time.UnixMilli(int64(value))
		}
		return time.Unix(int64(value), int64((value-math.Floor(value))*1e9))
	case string:
		if parsed, err := time.Parse(time.RFC3339Nano, value); err == nil {
			return parsed
		}
	}
	return time.Time{}
}
