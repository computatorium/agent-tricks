package research

import (
	"net/http"
	"strings"
	"testing"
)

func TestSemanticSearchUsesOpenAlexEmbeddingsAndExactDates(t *testing.T) {
	const query = "reusing partial syntax trees"
	const payload = `{"results":[
		{"title":"Outside the requested date window","publication_date":"2025-04-01","open_access":{"is_oa":true,"oa_url":"https://example.org/old"}},
		{"title":"Incremental Parsing","type":"article","publication_date":"2025-06-17","open_access":{"is_oa":true,"oa_url":"https://example.org/paper"},"abstract_inverted_index":{"unrequested":[0]}},
		{"title":"Reusing Partial Syntax Trees","type":"preprint","publication_date":"2025-08-01","open_access":{"is_oa":true},"best_oa_location":{"landing_page_url":"https://example.org/preprint"}},
		{"title":"Closed paper","publication_date":"2025-06-17","open_access":{"is_oa":false,"oa_url":"https://example.org/pay"}}
	]}`
	client := &http.Client{Transport: transportFunc(func(req *http.Request) (*http.Response, error) {
		q := req.URL.Query()
		if req.Method != "GET" || req.URL.Host != "api.openalex.org" || req.URL.Path != "/works" ||
			q.Get("search.semantic") != query || q.Has("search") || q.Get("filter") != "is_oa:true,publication_year:2025" ||
			q.Get("per_page") != "50" || strings.Contains(q.Get("select"), "abstract") {
			t.Errorf("unexpected semantic search request %s %s", req.Method, req.URL)
		}
		return response(req, 200, "application/json", payload), nil
	})}
	search, err := NewSearch(query, []string{"semantic"}, "2025-04-02", "2025-08-01")
	if err != nil {
		t.Fatal(err)
	}
	_, found, err := Find(t.Context(), client, search, 12)
	if err != nil || len(found) != 2 {
		t.Fatal(found, err)
	}
	if found[0] != (Source{Provider: "semantic", Kind: "article", Title: "Incremental Parsing", URL: "https://example.org/paper", Date: "2025-06-17", Method: "api"}) ||
		found[1] != (Source{Provider: "semantic", Kind: "preprint", Title: "Reusing Partial Syntax Trees", URL: "https://example.org/preprint", Date: "2025-08-01", Method: "api"}) {
		t.Fatal(found)
	}
}

func TestSemanticSearchRejectsOversizedQueries(t *testing.T) {
	for _, q := range []string{strings.Repeat("x", 2001), strings.Repeat("🦉", 1000)} {
		found, err := searchSemantic(t.Context(), nil, Search{Query: q}, 12)
		if found != nil || err == nil || !strings.Contains(err.Error(), "OpenAlex semantic") {
			t.Fatal(found, err)
		}
	}
}
