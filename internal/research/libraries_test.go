package research

import (
	"context"
	"net/http"
	"testing"
)

func TestLibraryCatalogueSearches(t *testing.T) {
	tests := []struct {
		search                                              func(context.Context, *http.Client, Search, int) ([]Source, error)
		path, queryParam, limitParam, dateParam, dateFilter string
		body, title, date, link, summary                    string
	}{
		{searchLOC, "/books/", "q", "c", "dates", "1860/2020",
			`{"results":[{"title":"Railway atlas","url":"https://www.loc.gov/item/111/","date":"1870-01-01","dates":["1870"],"description":["Digitized map."]},{"title":"Restricted","access_restricted":true}]}`,
			"Railway atlas", "1870", "https://www.loc.gov/item/111/", ""},
		{searchWellcome, "/catalogue/v2/works", "query", "pageSize", "production.dates.from", "1860-01-01",
			`{"results":[{"title":"Anatomy","id":"rn119b22","production":[{"dates":[{"label":"[1920]."}]}],"description":"<p>Anatomical figures</p>"},{"title":"No identifier"}]}`,
			"Anatomy", "1920", "https://wellcomecollection.org/works/rn119b22", ""},
		{searchHarvard, "/v2/items", "q", "limit", "dates.end", "2020",
			`<results xmlns:mods="http://www.loc.gov/mods/v3"><pagination><numFound>1</numFound></pagination><items><mods:mods>
			<mods:titleInfo type="alternative"><mods:title>Alternative</mods:title></mods:titleInfo>
			<mods:titleInfo><mods:nonSort>The </mods:nonSort><mods:title>Telegraph</mods:title><mods:subTitle>a history</mods:subTitle></mods:titleInfo>
			<mods:originInfo><mods:dateIssued point="start">1860</mods:dateIssued><mods:dateIssued>1947</mods:dateIssued></mods:originInfo>
			<mods:recordInfo><mods:recordIdentifier source="MH:ALMA">990014788640203941</mods:recordIdentifier></mods:recordInfo>
			</mods:mods></items></results>`,
			"The Telegraph: a history", "1947", "https://id.lib.harvard.edu/alma/990014788640203941/catalog", "Metadata from Harvard Library, OCLC, and the Library of Congress."},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			query := Search{Query: "maps & books", Since: "1860-01-01", Until: "2020-12-31"}
			client := &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
				q := r.URL.Query()
				if r.URL.Path != tt.path || q.Get(tt.queryParam) != query.Query || q.Get(tt.limitParam) != "3" || q.Get(tt.dateParam) != tt.dateFilter {
					t.Fatalf("unexpected catalogue request %s", r.URL)
				}
				return response(r, 200, r.Header.Get("Accept"), tt.body), nil
			})}
			found, err := tt.search(t.Context(), client, query, 3)
			if err != nil || len(found) != 1 {
				t.Fatalf("%v, error %v", found, err)
			}
			s := found[0]
			if s.Title != tt.title || s.Date != tt.date || s.URL != tt.link || s.Summary != tt.summary {
				t.Errorf("unexpected record %+v", s)
			}
		})
	}
}

func TestLOCRecordDate(t *testing.T) {
	for _, tt := range []struct{ created, facet, want string }{
		{"1870-01-01", "1870", "1870"},
		{"1916", "1916-01-01T00:00:00Z", "1916"},
		{"", "1916-01-01T00:00:00Z", "1916"},
		{"1916-10-30", "1916-10-30T00:00:00Z", "1916-10-30"},
	} {
		if got := locRecordDate(tt.created, []string{tt.facet}); got != tt.want {
			t.Errorf("locRecordDate(%q, %q) = %q, want %q", tt.created, tt.facet, got, tt.want)
		}
	}
}
