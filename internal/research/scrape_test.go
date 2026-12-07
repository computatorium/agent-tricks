package research

import (
	"agenttricks/internal/settings"
	"net/http"
	"slices"
	"testing"
)

func TestScrapeModeRunsPageRowsByPolicy(t *testing.T) {
	api := Index{Method: MethodAPI}
	open := Index{Method: MethodPage, Automation: true}
	closed := Index{Method: MethodPage}
	tests := []struct {
		mode             ScrapeMode
		api, open, close bool
	}{
		{ScrapeOff, true, false, false},
		{ScrapeOpen, true, true, false},
		{ScrapeAll, true, true, true},
	}
	for _, tc := range tests {
		if api.Runs(tc.mode) != tc.api || open.Runs(tc.mode) != tc.open || closed.Runs(tc.mode) != tc.close {
			t.Errorf("mode %s misapplied", tc.mode)
		}
	}
}

func TestScrapeModeMatchesRegistry(t *testing.T) {
	spec, ok := settings.Lookup("research.scrape")
	if !ok || spec.Default != string(ScrapeOpen) {
		t.Fatal(spec, ok)
	}
	for _, v := range spec.Values {
		if _, err := ParseScrapeMode(v); err != nil {
			t.Error(err)
		}
	}
	if len(spec.Values) != len(scrapeModes) || !slices.Contains(spec.Values, "all") {
		t.Fatal(spec.Values)
	}
	if _, err := ParseScrapeMode("most"); err == nil {
		t.Fatal("accepted an unknown mode")
	}
}

func TestNamedAndBrokerPageSourcesRespectScrapeMode(t *testing.T) {
	for _, mode := range scrapeModes {
		for _, name := range []string{"bing", "duckduckgo"} {
			idx, _ := indexNamed(name)
			s, err := NewSearchWith("example", []string{name}, "", "", SearchOptions{Scrape: mode})
			if (err == nil) != idx.Runs(mode) {
				t.Fatalf("%s %s: %v", mode, name, err)
			}
			calls := 0
			b := Broker{SearchEnabled: true, Client: &http.Client{Transport: transportFunc(func(req *http.Request) (*http.Response, error) {
				calls++
				return response(req, 200, "text/html", `<div class="no-results">There are no results for</div>`), nil
			})}}
			_, _, _ = b.Search(t.Context(), s, "example")
			if (calls == 1) != idx.Runs(mode) {
				t.Fatalf("%s %s: %d broker requests", mode, name, calls)
			}
		}
	}
}

func TestAutomaticStandardsSearchIncludesSpecialists(t *testing.T) {
	s, err := NewSearch("RFC protocol reference", nil, "", "")
	if err != nil || !slices.Contains(s.Providers, "ietf") || !slices.Contains(s.Providers, "mdn") {
		t.Fatalf("%v: %v", s, err)
	}
	general := make(chan struct{})
	client := &http.Client{Transport: transportFunc(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Hostname() {
		case "en.wikipedia.org":
			select {
			case <-general:
			default:
				close(general)
			}
			return response(req, 200, "application/json", `{"query":{"search":[{"title":"Protocol","pageid":42}]}}`), nil
		case "datatracker.ietf.org":
			select {
			case <-general:
			case <-req.Context().Done():
				return nil, req.Context().Err()
			}
			return response(req, 200, "application/json", `{"objects":[{"title":"RFC protocol reference","name":"rfc1234","time":"2026-01-01"}]}`), nil
		default:
			return response(req, 503, "text/plain", "unavailable"), nil
		}
	})}
	_, hits, err := Find(t.Context(), client, s, 3)
	if err != nil || !slices.ContainsFunc(hits, func(source Source) bool { return source.Provider == "ietf" }) {
		t.Fatalf("%v %v", hits, err)
	}

}
