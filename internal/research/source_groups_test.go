package research

import (
	"net/http"
	"slices"
	"strings"
	"testing"
)

func TestResearchSourceGroupsAndAccountOptIn(t *testing.T) {
	t.Setenv("TAVILY_API_KEY", "")
	for _, group := range []string{"all", "general", "papers", ""} {
		var selection []string
		if group != "" {
			selection = []string{group}
		}
		s, err := NewSearch("topic", selection, "", "")
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"openalex", "preprints", "semantic"} {
			if slices.Contains(s.Providers, name) {
				t.Fatalf("%q implicitly selected OpenAlex mode %s", group, name)
			}
		}
		for _, idx := range Indexes {
			if idx.Availability == ExplicitOnly && slices.Contains(s.Providers, idx.Name) {
				t.Fatalf("%q implicitly selected %s", group, idx.Name)
			}
		}
		if got := slices.Contains(s.Providers, "wikipedia"); got != (group != "papers") {
			t.Fatalf("group %q: %v", group, s.Providers)
		}
		if got := slices.Contains(s.Providers, "tavily"); got != (group != "papers") {
			t.Fatalf("group %q: %v", group, s.Providers)
		}
	}
	t.Setenv("TAVILY_API_KEY", "test-key")
	for _, selection := range [][]string{nil, {"all"}, {"general"}} {
		s, err := NewSearch("topic", selection, "", "")
		if err != nil || slices.Contains(s.Providers, "tavily") || slices.Contains(s.Providers, "tavily-account") {
			t.Fatal(s, err)
		}
	}
	s, err := NewSearch("topic", []string{"tavily,semantic,tavily-account"}, "", "")
	if err != nil || !slices.Equal(s.Providers, []string{"semantic", "tavily-account"}) {
		t.Fatal(s, err)
	}
}

func TestBrokerResumesOldPaperGroupWithoutOpenAlex(t *testing.T) {
	b := Broker{SearchEnabled: true, Client: &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Hostname() == "api.openalex.org" {
			t.Error("resumed paper group contacted OpenAlex")
		}
		return response(r, 503, "text/plain", "unavailable"), nil
	})}}
	base := Search{Providers: []string{"arxiv", "preprints", "openalex", "crossref", "datacite", "europepmc"}}
	logged, _, _ := b.Search(t.Context(), base, "follow-up query")
	if !slices.Equal(logged.Providers, []string{"arxiv", "crossref", "datacite", "europepmc"}) || len(base.Providers) != 6 {
		t.Fatal(logged.Providers, base.Providers)
	}
}

func TestGOVUKSearch(t *testing.T) {
	client := &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "www.gov.uk" || r.URL.Query().Get("filter_public_timestamp") != "from:2023-01-01,to:2023-03-31" {
			t.Errorf("unexpected GOV.UK request %s", r.URL)
		}
		return response(r, 200, "application/json", `{"results":[{"title":"Heat pump guidance","link":"/energy/heat-pumps","public_timestamp":"2023-03-01T00:00:00Z"},{"title":"External","link":"//other.test/"}]}`), nil
	})}
	s, _ := NewSearch("heat pumps", []string{"govuk"}, "2023-01-01", "2023-03-31")
	_, items, err := Find(t.Context(), client, s, 2)
	if err != nil || len(items) != 1 || items[0].URL != "https://www.gov.uk/energy/heat-pumps" || items[0].Date != "2023-03-01" {
		t.Fatal(items, err)
	}
}

func TestGOVUKReadKeepsOriginalAndReuseNotice(t *testing.T) {
	client := &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		return response(r, 200, "text/plain", "Check local guidance before installing a heat pump."), nil
	})}
	s := Source{URL: "https://www.gov.uk/check-heat-pump"}
	p, err := Read(t.Context(), client, s, "heat pump")
	if err != nil || p.URL != s.URL || !strings.Contains(p.Location, "Open Government Licence v3.0 where indicated") || !strings.Contains(p.Location, "third-party notices") {
		t.Fatal(p, err)
	}
}
