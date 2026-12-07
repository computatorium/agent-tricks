package research

import (
	"net/http"
	"strings"
	"testing"
)

func paperCases() []apiCase {
	pubmed := []Source{
		{Provider: "pubmed", Kind: "biomedical article", Title: "Mammalian development, recorded and decoded.", URL: "https://pubmed.ncbi.nlm.nih.gov/43056472/", Date: "2026-11-19", Summary: "Science"},
		{Provider: "pubmed", Kind: "biomedical article", Title: "OSTM1 restrains B-cell lymphomagenesis by promoting PDE3B degradation and activating cAMP/PKA/CREB signaling.", URL: "https://pubmed.ncbi.nlm.nih.gov/43056163/", Date: "2026-11-19", Summary: "J Clin Invest"},
	}
	doaj := []Source{
		{Provider: "doaj", Kind: "open access article", Title: "Fishing, predation, and temperature drive herring decline in a large marine ecosystem", URL: "https://doi.org/10.1002/ece3.8411", Date: "2021-12",
			Summary: "Abstract Since 1960, landings of Atlantic herring have been the greatest of any marine species in Canada, surpassing Atl"},
		{Provider: "doaj", Kind: "open access article", Title: "Berlin Pankow: a 15-min city for everyone? A case study combining accessibility, traffic noise, air pollution, and socio-structural data", URL: "https://doi.org/10.1186/s12544-023-00577-2", Date: "2023-03",
			Summary: "Abstract Cars are dominating urban traffic in cities around the world, even though daily trips in many cities are often"},
	}
	hal := []Source{
		{Provider: "hal", Kind: "open archive record", Title: "Iterative training of neural networks for intra prediction", URL: "https://hal.science/hal-02494047v1", Date: "2020-03-02"},
		{Provider: "hal", Kind: "open archive record", Title: "Taming Binarized Neural Networks and Mixed-Integer Programs", URL: "https://hal.science/hal-04925416v1", Date: "2024-03-24"},
	}
	zenodo := []Source{
		{Provider: "zenodo", Kind: "dataset", Title: "EVIDENT H2020– Environmental data for Sweden cities Dataset", URL: "https://zenodo.org/records/7912833", Date: "2023-05-09"},
		{Provider: "zenodo", Kind: "record", Title: "Dataset of code metrics", URL: "https://zenodo.org/records/6800385", Date: "2022-07-05"},
	}
	later := map[string]string{"/entrez/eutils/esummary.fcgi": "pubmed-summary.json"}
	const eutils = "/entrez/eutils/esearch.fcgi"
	return []apiCase{
		{name: "pubmed", search: searchPubMed, fixture: "pubmed-search.json", later: later, query: Search{Query: "crispr"}, count: 2,
			host: "eutils.ncbi.nlm.nih.gov", path: eutils, params: map[string]string{"db": "pubmed", "term": "crispr", "retmax": "2", "retmode": "json"}, want: pubmed},
		{name: "pubmed dated", search: searchPubMed, fixture: "pubmed-search.json", later: later, query: Search{Query: "crispr", Since: "2020-01-01", Until: "2020-12-31"}, count: 2,
			host: "eutils.ncbi.nlm.nih.gov", path: eutils, params: map[string]string{"datetype": "pdat", "mindate": "2020/01/01", "maxdate": "2020/12/31"}, want: pubmed},
		{name: "doaj", search: searchDOAJ, fixture: "doaj.json", query: Search{Query: "climate change"}, count: 2,
			host: "doaj.org", path: "/api/search/articles/climate change", params: map[string]string{"pageSize": "2"}, want: doaj},
		{name: "doaj dated keeps only fitting months", search: searchDOAJ, fixture: "doaj.json", query: Search{Query: "climate", Since: "2021-01-01", Until: "2021-12-31"}, count: 2,
			host: "doaj.org", path: "/api/search/articles/(climate) AND bibjson.year:[2021 TO 2021]", want: doaj[:1]},
		{name: "hal", search: searchHAL, fixture: "hal.json", query: Search{Query: "neural networks"}, count: 2,
			host: "api.archives-ouvertes.fr", path: "/search/", params: map[string]string{"q": "neural networks", "rows": "2", "wt": "json"}, want: hal},
		{name: "hal dated", search: searchHAL, fixture: "hal.json", query: Search{Query: "neural networks", Since: "2020-01-01", Until: "2024-12-31"}, count: 2,
			host: "api.archives-ouvertes.fr", path: "/search/", params: map[string]string{"fq": "producedDate_tdate:[2020-01-01T00:00:00Z TO 2024-12-31T23:59:59Z]"}, want: hal},
		{name: "zenodo", search: searchZenodo, fixture: "zenodo.json", query: Search{Query: "climate dataset"}, count: 2,
			host: "zenodo.org", path: "/api/records", params: map[string]string{"q": "climate dataset", "size": "2"}, want: zenodo},
		{name: "zenodo dated", search: searchZenodo, fixture: "zenodo.json", query: Search{Query: "climate", Since: "2022-01-01"}, count: 2,
			host: "zenodo.org", path: "/api/records", params: map[string]string{"q": "(climate) AND publication_date:[2022-01-01 TO *]"}, want: zenodo},
	}
}

func TestPaperSources(t *testing.T) {
	runAPICases(t, paperCases())
}

func TestPaperSourceFailures(t *testing.T) {
	runAPIFailures(t, paperCases())
}

func TestPubMedDate(t *testing.T) {
	for label, want := range map[string]string{
		"2026 Nov 19": "2026-11-19", "2020 Mar": "2020-03", "2019": "2019", "2020 Jan-Feb": "2020", "2018 Winter": "2018", "": "", "soon": "",
	} {
		if got := pubMedDate(label); got != want {
			t.Errorf("pubMedDate(%q) = %q, want %q", label, got, want)
		}
	}
}

func TestPubMedSummaryFailure(t *testing.T) {
	client := &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/entrez/eutils/esearch.fcgi" {
			return response(r, 200, "application/json", readAPIFixture(t, "pubmed-search.json")), nil
		}
		return response(r, 429, "text/plain", "slow down"), nil
	})}
	if got, err := searchPubMed(t.Context(), client, Search{Query: "crispr"}, 2); err == nil || !strings.Contains(err.Error(), "HTTP 429") || got != nil {
		t.Fatal(got, err)
	}
}
