package research

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

func searchPubMed(ctx context.Context, client *http.Client, s Search, count int) ([]Source, error) {
	params := url.Values{"db": {"pubmed"}, "term": {s.Query}, "retmax": {strconv.Itoa(count)}, "retmode": {"json"}, "sort": {"relevance"}}
	if dated(s) {
		since, until := bounds(s, "1000-01-01", "3000-12-31")
		params.Set("datetype", "pdat")
		params.Set("mindate", strings.ReplaceAll(since, "-", "/"))
		params.Set("maxdate", strings.ReplaceAll(until, "-", "/"))
	}
	var found struct {
		Result *struct{ IDList []string } `json:"esearchresult"`
	}
	const base = "https://eutils.ncbi.nlm.nih.gov/entrez/eutils/"
	if err := indexJSON(ctx, client, base+"esearch.fcgi", params, &found); err != nil {
		return nil, err
	}
	if found.Result == nil || found.Result.IDList == nil {
		return nil, errors.New("missing PubMed results")
	}
	if len(found.Result.IDList) == 0 {
		return nil, nil
	}
	// The result object mixes the "uids" list with one record per id.
	var sums struct{ Result map[string]json.RawMessage }
	sumParams := url.Values{"db": {"pubmed"}, "id": {strings.Join(found.Result.IDList, ",")}, "retmode": {"json"}}
	if err := indexJSON(ctx, client, base+"esummary.fcgi", sumParams, &sums); err != nil {
		return nil, err
	}
	var out []Source
	for _, id := range found.Result.IDList {
		var rec struct{ Title, Source, PubDate string }
		if json.Unmarshal(sums.Result[id], &rec) != nil || rec.Title == "" {
			continue
		}
		out = append(out, Source{Provider: "pubmed", Kind: "biomedical article", Title: plainMetadata(rec.Title),
			URL: "https://pubmed.ncbi.nlm.nih.gov/" + url.PathEscape(id) + "/", Date: pubMedDate(rec.PubDate), Summary: rec.Source})
	}
	return clip(out, count), nil
}

// pubMedDate reads "2026 Nov 19", "2020 Mar" and "2019"; seasons and ranges keep only the year.
func pubMedDate(label string) string {
	fields := strings.Fields(label)
	for _, layout := range []string{"2006 Jan 2", "2006 Jan"} {
		if len(strings.Fields(layout)) != len(fields) {
			continue
		}
		if t, err := time.Parse(layout, strings.Join(fields, " ")); err == nil {
			if len(fields) == 2 {
				return t.Format("2006-01")
			}
			return t.Format(time.DateOnly)
		}
	}
	if len(fields) > 0 {
		return catalogDate(fields[0])
	}
	return ""
}

func searchDOAJ(ctx context.Context, client *http.Client, s Search, count int) ([]Source, error) {
	query := s.Query
	if dated(s) {
		since, until := bounds(s, "0000", "9999")
		query = "(" + query + ") AND bibjson.year:[" + since[:4] + " TO " + until[:4] + "]"
	}
	var page struct {
		Results []struct {
			ID      string
			Bibjson struct {
				Title, Year, Month, Abstract string
				Link                         []struct{ Type, URL string }
			}
		}
	}
	if err := indexJSON(ctx, client, "https://doaj.org/api/search/articles/"+url.PathEscape(query), url.Values{"pageSize": {strconv.Itoa(count)}}, &page); err != nil {
		return nil, err
	}
	if page.Results == nil {
		return nil, errors.New("missing DOAJ results")
	}
	var found []Source
	for _, r := range page.Results {
		b := r.Bibjson
		link := "https://doaj.org/article/" + url.PathEscape(r.ID)
		for _, l := range b.Link {
			if l.Type == "fulltext" && WebURL(l.URL) {
				link = l.URL
				break
			}
		}
		found = append(found, Source{Provider: "doaj", Kind: "open access article", Title: plainMetadata(b.Title), URL: link,
			Date: doajDate(b.Year, b.Month), Summary: excerpt(plainMetadata(b.Abstract), 300)})
	}
	return clip(inWindow(s, found), count), nil
}

func doajDate(year, month string) string {
	if catalogDate(year) == "" {
		return ""
	}
	if m, err := strconv.Atoi(month); err == nil && m >= 1 && m <= 12 {
		return fmt.Sprintf("%s-%02d", year, m)
	}
	return year
}

func searchHAL(ctx context.Context, client *http.Client, s Search, count int) ([]Source, error) {
	params := url.Values{"q": {s.Query}, "wt": {"json"}, "rows": {strconv.Itoa(count)}, "fl": {"title_s,uri_s,producedDate_s"}}
	if dated(s) {
		since, until := bounds(s, "0001-01-01", "9999-12-31")
		params.Set("fq", "producedDate_tdate:["+since+"T00:00:00Z TO "+until+"T23:59:59Z]")
	}
	var page struct {
		Response *struct {
			Docs []struct {
				Title []string `json:"title_s"`
				URI   string   `json:"uri_s"`
				Date  string   `json:"producedDate_s"`
			}
		}
	}
	if err := indexJSON(ctx, client, "https://api.archives-ouvertes.fr/search/", params, &page); err != nil {
		return nil, err
	}
	if page.Response == nil || page.Response.Docs == nil {
		return nil, errors.New("missing HAL results")
	}
	var found []Source
	for _, d := range page.Response.Docs {
		if len(d.Title) == 0 || !WebURL(d.URI) {
			continue
		}
		found = append(found, Source{Provider: "hal", Kind: "open archive record", Title: plainMetadata(d.Title[0]), URL: d.URI, Date: catalogDate(d.Date)})
	}
	return clip(inWindow(s, found), count), nil
}

func searchZenodo(ctx context.Context, client *http.Client, s Search, count int) ([]Source, error) {
	query := s.Query
	if dated(s) {
		since, until := bounds(s, "*", "*")
		query = "(" + query + ") AND publication_date:[" + since + " TO " + until + "]"
	}
	var page struct {
		Hits *struct {
			Hits []struct {
				DOIURL string `json:"doi_url"`
				Links  struct {
					HTML string `json:"self_html"`
				}
				Metadata struct {
					Title           string
					PublicationDate string                `json:"publication_date"`
					ResourceType    struct{ Type string } `json:"resource_type"`
				}
			}
		}
	}
	params := url.Values{"q": {query}, "size": {strconv.Itoa(count)}, "sort": {"bestmatch"}}
	if err := indexJSON(ctx, client, "https://zenodo.org/api/records", params, &page); err != nil {
		return nil, err
	}
	if page.Hits == nil || page.Hits.Hits == nil {
		return nil, errors.New("missing Zenodo results")
	}
	var found []Source
	for _, h := range page.Hits.Hits {
		link := h.Links.HTML
		if !WebURL(link) {
			link = h.DOIURL
		}
		kind := h.Metadata.ResourceType.Type
		if kind == "" || kind == "other" {
			kind = "record"
		}
		if h.Metadata.Title == "" || !WebURL(link) {
			continue
		}
		found = append(found, Source{Provider: "zenodo", Kind: kind, Title: plainMetadata(h.Metadata.Title), URL: link, Date: dateOnly(h.Metadata.PublicationDate)})
	}
	return clip(found, count), nil
}
