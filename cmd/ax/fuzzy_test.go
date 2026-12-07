package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"agenttricks/internal/research"
)

func TestExtractAndFindOffline(t *testing.T) {
	a, store := researchFixture(t)
	var out bytes.Buffer
	a.out = &out
	var err error
	a.o, err = parse([]string{"search", "--source", "arxiv", "--extract", "--", "reef"})
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Transport: researchFixtureTransport(func(r *http.Request) (*http.Response, error) {
		content, kind := "<feed><entry><id>https://arxiv.org/abs/42</id><title>Reef</title></entry></feed>", "application/atom+xml"
		if r.URL.Host == "arxiv.org" {
			content, kind = "<main><h2>Results</h2><p>The surveyed habitat contained a remarkable diversity of corals.</p></main>", "text/html"
		}
		return &http.Response{StatusCode: 200, Request: r, Header: http.Header{"Content-Type": {kind}}, Body: io.NopCloser(strings.NewReader(content))}, nil
	})}
	if err = a.researchWithClient(t.Context(), func() *http.Client { return client }); err != nil {
		t.Fatal(err)
	}
	state, err := store.Read()
	if err != nil || len(state.Research) != 1 || len(state.Research[0].Notes) != 1 {
		t.Fatal(state.Research, err)
	}
	out.Reset()
	a.o, err = parse([]string{"find", "latest", "--json", "habitatt"})
	if err != nil {
		t.Fatal(err)
	}
	if err = a.researchWithClient(t.Context(), func() *http.Client { t.Fatal("offline find requested a client"); return nil }); err != nil {
		t.Fatal(err)
	}
	var matches []research.Match
	if err = json.Unmarshal(out.Bytes(), &matches); err != nil || len(matches) != 1 || matches[0].Citation != 1 || matches[0].Location != "Results" {
		t.Fatal(out.String(), err)
	}
}
