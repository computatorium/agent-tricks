package research

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// The two successful indexes return equal-ranked papers in reverse provider order.
func delayedIndex(r *http.Request) (*http.Response, error) {
	var delay time.Duration
	var body string
	switch r.URL.Hostname() {
	case "export.arxiv.org":
		delay, body = 400*time.Millisecond, `<feed><entry><id>https://arxiv.org/abs/example</id><title>First paper</title><published>2020-01-01T00:00:00Z</published></entry></feed>`
	case "api.crossref.org":
		delay, body = 50*time.Millisecond, `{"message":{"items":[{"title":["Second paper"],"URL":"https://doi.org/10.1000/example","published":{"date-parts":[[2020,1,1]]}}]}}`
	default:
		delay = 6 * time.Second
	}
	select {
	case <-r.Context().Done():
		return nil, r.Context().Err()
	case <-time.After(delay):
	}
	if body == "" {
		return response(r, http.StatusServiceUnavailable, "text/plain", ""), nil
	}
	return response(r, http.StatusOK, "", body), nil
}

func BenchmarkSearchWithStalledIndex(b *testing.B) {
	for _, tc := range []struct {
		name  string
		limit int
	}{{"full", 2}, {"partial", 6}} {
		b.Run(tc.name, func(b *testing.B) { benchmarkStalledIndex(b, tc.limit) })
	}
}

func benchmarkStalledIndex(b *testing.B, limit int) {
	client := &http.Client{Transport: transportFunc(delayedIndex)}
	s := Search{Query: "parsing", Providers: []string{"arxiv", "crossref", "github"}, Automatic: true}
	for b.Loop() {
		logged, found, err := Find(b.Context(), client, s, limit)
		if err != nil || len(found) != 2 || len(logged.Issues) != 1 || found[0].Provider != "arxiv" || found[1].Provider != "crossref" {
			b.Fatal(logged, found, err)
		}
	}
}

func TestSearchReturnsPartialResultsWithoutWaitingForStalledIndex(t *testing.T) {
	for _, tc := range []struct {
		name      string
		automatic bool
		elapsed   time.Duration
		issue     string
	}{
		{"automatic", true, 2 * time.Second, "still pending"},
		{"explicit", false, 5 * time.Second, "no answer within"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				client := &http.Client{Transport: transportFunc(delayedIndex)}
				s := Search{Query: "parsing", Providers: []string{"arxiv", "crossref", "github"}, Automatic: tc.automatic}
				start := time.Now()
				logged, hits, err := Find(t.Context(), client, s, 6)
				if elapsed := time.Since(start); err != nil || len(hits) != 2 || elapsed != tc.elapsed {
					t.Fatal(logged, hits, err, elapsed)
				}
				if len(logged.Issues) != 1 || !strings.HasPrefix(logged.Issues[0], "github: "+tc.issue) {
					t.Fatal(logged.Issues)
				}
			})
		})
	}
}

func TestSearchWaitsForUsableCandidates(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := Search{Query: "parsing", Since: "2020-01-01", Providers: []string{"crossref", "arxiv", "github"}, Automatic: true}
		client := &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
			switch r.URL.Hostname() {
			case "api.crossref.org":
				return response(r, 200, "", `{"message":{"items":[{"title":["Too old"],"URL":"https://example.org/old","published":{"date-parts":[[1999]]}},{"title":["One"],"URL":"https://EXAMPLE.org/one","published":{"date-parts":[[2021]]}},{"title":["Duplicate"],"URL":"https://example.org/one","published":{"date-parts":[[2021]]}}]}}`), nil
			case "export.arxiv.org":
				time.Sleep(4 * time.Second)
				return response(r, 200, "", `<feed><entry><id>https://arxiv.org/abs/two</id><title>Two</title><published>2021-01-01T00:00:00Z</published></entry></feed>`), nil
			default:
				<-r.Context().Done()
				return nil, r.Context().Err()
			}
		})}
		start := time.Now()
		logged, hits, err := Find(t.Context(), client, s, 2)
		if err != nil || len(hits) != 2 || len(logged.Issues) != 1 || !strings.HasPrefix(logged.Issues[0], "github:") || time.Since(start) != 4300*time.Millisecond {
			t.Fatal(logged, hits, err, time.Since(start))
		}
	})
}

func TestSearchGraceForWikipedia(t *testing.T) {
	for _, tc := range []struct {
		query     string
		providers []string
		limit     int
		elapsed   time.Duration
	}{
		{"Eiffle Tower", []string{"wikipedia", "github"}, 1, 1400 * time.Millisecond},
		{"Eiffle Tower", []string{"wikipedia", "github"}, 6, 2 * time.Second},
		{"landmark", []string{"wikipedia", "github"}, 1, 2 * time.Second},
		{"landmark", []string{"arxiv", "crossref", "wikipedia", "github"}, 1, 1400 * time.Millisecond},
	} {
		synctest.Test(t, func(t *testing.T) {
			client := &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
				if r.URL.Host != "en.wikipedia.org" {
					return delayedIndex(r)
				}
				time.Sleep(1100 * time.Millisecond)
				return response(r, 200, "", `{"query":{"search":[{"title":"Eiffel Tower","snippet":""}]}}`), nil
			})}
			start := time.Now()
			s := Search{Query: tc.query, Providers: tc.providers, Automatic: true}
			logged, hits, err := Find(t.Context(), client, s, tc.limit)
			if elapsed := time.Since(start); err != nil || len(hits) != 1 || len(logged.Issues) != 1 || elapsed != tc.elapsed {
				t.Fatal(tc, logged, hits, err, elapsed)
			}
		})
	}
}

func TestSearchWaveDeadlines(t *testing.T) {
	for _, automatic := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			s := Search{Query: "parsing", Providers: []string{"arxiv"}, Automatic: automatic}
			client := &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
				<-r.Context().Done()
				return nil, r.Context().Err()
			})}
			start := time.Now()
			logged, hits, err := Find(context.Background(), client, s, 1)
			if err == nil || len(hits) != 0 || len(logged.Issues) != len(logged.Providers) || time.Since(start) != 12*time.Second {
				t.Fatal(logged, hits, err, time.Since(start))
			}
			if added := !slices.Equal(logged.Providers, s.Providers); added != automatic {
				t.Fatal("fallback selection", logged.Providers)
			}
		})
	}
}

func TestCallerCanCancelWithResultsInFlight(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := Search{Query: "parsing", Providers: []string{"arxiv", "crossref", "github"}, Automatic: true}
		ctx, cancel := context.WithCancel(t.Context())
		time.AfterFunc(500*time.Millisecond, cancel)
		logged, hits, err := Find(ctx, &http.Client{Transport: transportFunc(delayedIndex)}, s, 2)
		if err != context.Canceled || len(hits) != 0 || !slices.Equal(logged.Providers, s.Providers) {
			t.Fatal(logged, hits, err)
		}
	})
}

func TestExplicitLibraryOfCongressBudget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client := &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
			select {
			case <-time.After(17 * time.Second):
				return response(r, http.StatusOK, "application/json", `{"results":[{"title":"Maps","url":"https://www.loc.gov/item/007/"}]}`), nil
			case <-r.Context().Done():
				return nil, r.Context().Err()
			}
		})}
		s, err := NewSearch("maps", []string{"loc"}, "", "")
		if err != nil {
			t.Fatal(err)
		}
		_, hits, err := Find(t.Context(), client, s, 1)
		if err != nil || len(hits) != 1 {
			t.Fatal(hits, err)
		}
	})
}
