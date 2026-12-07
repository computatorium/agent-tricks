package research

import "testing"

func TestFuzzyBriefFindsTopicsAndKeepsPassageProvenance(t *testing.T) {
	b := Brief{Sources: []Source{
		{Title: "Coral bleaching across the Great Barrier Reef", Summary: "A marine ecology study."},
		{Title: "Great Barrier Reef", URL: "https://en.wikipedia.org/wiki/Great_Barrier_Reef"},
		{Title: "An unrelated place", Summary: "A different site."},
	}}
	p := Passage{URL: "https://example.org/ecology#coral", Location: "Coral survey", Text: "The café lies near the reef."}
	if err := b.AddPassage(1, p); err != nil {
		t.Fatal(err)
	}
	for _, terms := range []string{"Great Barier Reef", "Great Barrire Reef", "Great Barr Reef"} {
		results := b.Matches(terms, 2)
		if len(results) != 2 || results[0].Citation != 2 || results[1].Citation != 1 {
			t.Fatalf("%q: %+v", terms, results)
		}
	}
	results := b.Matches("cafe", 3)
	if len(results) != 1 || results[0].PassageURL != p.URL || results[0].Location != p.Location ||
		results[0].Preview != p.Text || results[0].Provenance != "retrieved passage" {
		t.Fatal(results)
	}
	results = b.Matches("different", 1)
	if len(results) != 1 || results[0].Citation != 3 || results[0].Provenance != "index summary" {
		t.Fatal(results)
	}
	for _, text := range []string{"zzz", "...", "C++"} {
		if matches := b.Matches(text, 5); len(matches) != 0 {
			t.Fatalf("%q: %+v", text, matches)
		}
	}
}

func TestDiscoveryKeepsOneCitationForTrackingAndTextFragments(t *testing.T) {
	b := Brief{}
	original := Source{URL: "https://www.nist.gov/ocean?lang=en", Title: "Ocean depth"}
	ids := b.Append(Search{}, []Source{
		original, {URL: "https://www.nist.gov/ocean?utm_source=engine&lang=en#:~:text=depth"}, {URL: "http://www.nist.gov:80/ocean?lang=en"},
		{URL: "https://nist.gov/ocean?lang=en", Title: "Ocean depth"}, {URL: "https://www.nist.gov/ocean?lang=es"}, {URL: "https://www.nist.gov/ocean?lang=en#section"},
	})
	if len(ids) != 3 || b.Sources[0].URL != original.URL {
		t.Fatal(ids, b.Sources)
	}
	ids = b.Append(Search{}, []Source{{URL: "https://www.nist.gov/ocean?lang=en#section:~:text=sound"}})
	if len(ids) != 1 || ids[0] != 3 {
		t.Fatal(ids)
	}
}
