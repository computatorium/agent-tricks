package research

import (
	"errors"
	"net/http"
	"net/mail"
	"net/url"
	"os"
	"strings"
)

func wikipediaHost(host string) bool {
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	return host == "wikipedia.org" || strings.HasSuffix(host, ".wikipedia.org")
}

// Add the operator contact only to the transport's private copy. A client
// following a redirect to another site must never forward the contact there.
func wikipediaRequest(req *http.Request) (*http.Request, error) {
	if req.URL.Scheme != "https" || (req.URL.Port() != "" && req.URL.Port() != "443") {
		return nil, errors.New("use the public HTTPS origin for Wikipedia reads")
	}
	if req.URL.Path == "/w/api.php" {
		return wikipediaAPIRequest(req), nil
	}
	if !strings.HasPrefix(req.URL.Path, "/wiki/") || req.URL.RawQuery != "" || req.URL.ForceQuery {
		return nil, errors.New("use the canonical Wikipedia article URL under /wiki/ without query parameters")
	}
	contact := os.Getenv("AX_WIKIMEDIA_CONTACT")
	if !validContact(contact) {
		return nil, errors.New("set AX_WIKIMEDIA_CONTACT to your public contact URL (HTTPS) or email address for direct Wikipedia reads")
	}
	req = req.Clone(req.Context())
	req.Header.Set("User-Agent", agentToken+"/0.1 ("+contact+")")
	return req, nil
}

// Searching is an API call, not a page read: it works without the operator's
// contact, which Wikimedia only asks for when it is known.
func wikipediaAPIRequest(req *http.Request) *http.Request {
	contact := os.Getenv("AX_WIKIMEDIA_CONTACT")
	if !validContact(contact) {
		return req
	}
	req = req.Clone(req.Context())
	req.Header.Set("User-Agent", agentToken+"/0.1 ("+contact+")")
	return req
}

func validContact(contact string) bool {
	u, err := url.Parse(contact)
	website := err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.RawQuery == "" && u.Fragment == ""
	mailbox, err := mail.ParseAddress(contact)
	email := err == nil && mailbox.Address == contact
	return (website || email) && !strings.ContainsAny(contact, "()\\") &&
		!strings.ContainsFunc(contact, func(r rune) bool { return r <= ' ' || r >= 127 })
}
