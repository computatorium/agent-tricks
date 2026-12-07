package research

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestWikipediaSearchNeedsNoContact(t *testing.T) {
	t.Setenv("AX_CACHE_DIR", t.TempDir())
	for _, tt := range []struct{ contact, wantAgent string }{
		{"", "ax-research/0.1"},
		{"not a contact", "ax-research/0.1"},
		{"operator@example.org", "ax-research/0.1 (operator@example.org)"},
	} {
		t.Run(tt.contact, func(t *testing.T) {
			t.Setenv("AX_WIKIMEDIA_CONTACT", tt.contact)
			req, err := http.NewRequest(http.MethodGet, "https://en.wikipedia.org/w/api.php?action=query&list=search&srsearch=go", nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("User-Agent", "ax-research/0.1")
			got, err := wikipediaRequest(req)
			if err != nil || got.UserAgent() != tt.wantAgent {
				t.Fatalf("agent %q, error %v", got.UserAgent(), err)
			}
		})
	}
	req, _ := http.NewRequest(http.MethodGet, "https://en.wikipedia.org/w/index.php?search=go", nil)
	if _, err := wikipediaRequest(req); err == nil {
		t.Fatal("accepted a Wikipedia address that is neither the API nor an article")
	}
}

func TestWikipediaReadContactAndAttribution(t *testing.T) {
	t.Setenv("AX_CACHE_DIR", t.TempDir())
	t.Setenv("AX_WIKIMEDIA_CONTACT", "")
	const article = "https://en.wikipedia.org/wiki/Ada_Lovelace"
	const contact = "operator@example.org"
	wikiCalls := 0
	client := RespectSources(&http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		wiki := r.URL.Hostname() == "en.wikipedia.org"
		if wiki {
			wikiCalls++
		}
		if wiki != strings.Contains(r.UserAgent(), contact) {
			t.Fatalf("wrong User-Agent on %s", r.URL)
		}
		if r.URL.Path == "/robots.txt" {
			return response(r, 200, "text/plain", "User-agent: *\nDisallow: /wiki/Special:"), nil
		}
		if r.URL.Path == "/to-wikipedia" || r.URL.Path == "/wiki/Redirect" {
			res := response(r, 302, "text/plain", "")
			dst := article
			if wiki {
				dst = "https://en.wikipedia.org.example.net/elsewhere"
			}
			res.Header.Set("Location", dst)
			return res, nil
		}
		return response(r, 200, "text/html", "<main><h1>Biography</h1><p>Ada Lovelace wrote about the Analytical Engine.</p></main>"), nil
	})})
	client.Transport.(*sourceTransport).gap = func(string) time.Duration { return 0 }
	for _, value := range []string{"", "trailing\nheader", "https://user:secret@example.org"} {
		t.Setenv("AX_WIKIMEDIA_CONTACT", value)
		if _, err := Read(t.Context(), client, Source{URL: article}, ""); err == nil || !strings.Contains(err.Error(), "AX_WIKIMEDIA_CONTACT") || wikiCalls != 0 {
			t.Fatal(err, wikiCalls)
		}
	}
	t.Setenv("AX_WIKIMEDIA_CONTACT", contact)
	p, err := Read(t.Context(), client, Source{URL: "https://example.org/to-wikipedia"}, "Engine")
	if err != nil || wikiCalls != 2 || p.URL != article || !strings.Contains(p.Location, "Wikipedia contributors") ||
		!strings.Contains(p.Location, "https://creativecommons.org/licenses/by-sa/4.0/") || !strings.Contains(p.Location, "Biography") {
		t.Fatal(p, err, wikiCalls)
	}
	p, err = Read(t.Context(), client, Source{URL: "https://en.wikipedia.org/wiki/Redirect"}, "")
	if err != nil || p.URL != "https://en.wikipedia.org.example.net/elsewhere" || strings.Contains(p.Location, "Wikipedia") {
		t.Fatal(p, err)
	}
	if _, err := Read(t.Context(), client, Source{URL: "https://en.wikipedia.org/wiki/Special:Search"}, ""); err == nil || !strings.Contains(err.Error(), "robots.txt") {
		t.Fatal(err)
	}
}
