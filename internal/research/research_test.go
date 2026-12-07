package research

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
)

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func response(r *http.Request, status int, media, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {media}}, Body: io.NopCloser(strings.NewReader(body)), Request: r}
}

func TestPublicSearchKeepsOlderSourcesAndPartialFailures(t *testing.T) {
	client := &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host {
		case "export.arxiv.org":
			if !strings.Contains(r.URL.Query().Get("search_query"), `all:"parsing"`) {
				t.Errorf("arXiv query %s", r.URL)
			}
			return response(r, 200, "application/atom+xml", `<feed><entry><id>http://arxiv.org/abs/old</id><title>Older foundation</title><published>2004-01-02T00:00:00Z</published></entry><entry><id>http://arxiv.org/abs/new</id><title>Recent advance</title><published>2026-10-20T00:00:00Z</published></entry></feed>`), nil
		case "api.openalex.org":
			filter := r.URL.Query().Get("filter")
			if !strings.Contains(filter, "is_oa:true") {
				t.Error("missing open-access filter")
			}
			return response(r, 200, "application/json", `{"results":[{"title":"Open preprint","type":"preprint","publication_date":"2025-11-01","open_access":{"oa_url":"https://example.org/paper"},"abstract_inverted_index":{"public":[0],"evidence":[1]}}]}`), nil
		case "api.github.com":
			return response(r, 403, "text/html", "access wall"), nil
		}
		return nil, fmt.Errorf("unexpected request %s", r.URL)
	})}
	s, err := NewSearch("incremental parsing", []string{"arxiv,github,openalex"}, "", "")
	if err != nil {
		t.Fatal(err)
	}
	s, found, err := Find(t.Context(), client, s, 6)
	if err != nil || len(found) != 3 || len(s.Issues) != 1 || !strings.Contains(s.Issues[0], "403") || found[2].Title != "Older foundation" {
		t.Fatal(s, found, err)
	}
	b := Brief{}
	b.Append(s, found)
	b.Append(s, found)
	if len(b.Sources) != 3 || len(b.Searches) != 2 {
		t.Fatal(b)
	}
	s, err = NewSearch("parsing", []string{"arxiv,preprints"}, "2026-10-01", "2026-11-17")
	if err != nil {
		t.Fatal(err)
	}
	_, found, err = Find(t.Context(), client, s, 6)
	if err != nil || len(found) != 1 || found[0].Title != "Recent advance" {
		t.Fatal(found, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err = Find(ctx, client, s, 1); err != context.Canceled {
		t.Fatalf("cancellation: %v", err)
	}
}

func TestPassagesAndCitationsSurviveBothFormats(t *testing.T) {
	const url = "https://example.org/p?q=a%20b#sec"
	client := &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		return response(r, 200, "text/html", `<html><title>Test</title><main><h2>§2 tradeoffs</h2><p>Our measured result for the chosen workload is 45% with an explicit limit.</p></main></html>`), nil
	})}
	b := Brief{ID: "id", Question: "What about a_b, {x} & 10%?", Sources: []Source{{Title: "A_B", URL: url, Provider: "openalex"}}}
	p, err := Read(t.Context(), client, b.Sources[0], "chosen workload")
	if err != nil || p.Location != "§2 tradeoffs" || !strings.Contains(p.Text, "45%") {
		t.Fatal(p, err)
	}
	if err = b.AddNote("finding", "45% on this workload", []string{"1", url}); err != nil {
		t.Fatal(err)
	}
	if err = b.AddNote("finding", "45% on this workload", []string{"1"}); err != nil {
		t.Fatal(err)
	}
	if len(b.Notes) != 1 || !slices.Equal(b.Notes[0].Cites, []int{1}) {
		t.Fatal(b)
	}
	if err = b.AddNote("finding", "bad", []string{"https://other.example/x", "55"}); err == nil || len(b.Sources) != 1 {
		t.Fatal("partial append on invalid cite")
	}
	for _, want := range []string{`a\_b, \{x\} \& 10\%`, `\cite{s1}`, `\bibitem{s1}`, `\end{document}`} {
		if !strings.Contains(b.Render(true), want) {
			t.Fatal(b.Render(true))
		}
	}
	for _, want := range []string{url, "45% on this workload", "## Sources"} {
		if !strings.Contains(b.Render(false), want) {
			t.Fatal(b.Render(false))
		}
	}
	if !strings.Contains(b.Handoff(), "[S1] "+url) {
		t.Fatal(b.Handoff())
	}
	for _, code := range []int{200, 401, 403, 429} {
		client.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
			return response(r, code, "text/html", `<html><title>Just a moment...</title><p>Verify you are human before accessing this page.</p></html>`), nil
		})
		if _, err = Read(t.Context(), client, b.Sources[0], ""); err == nil {
			t.Fatalf("accepted wall %d", code)
		}
	}
}
