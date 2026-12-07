package research

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

func searchFederalRegister(ctx context.Context, client *http.Client, s Search, count int) ([]Source, error) {
	params := url.Values{"conditions[term]": {s.Query}, "per_page": {strconv.Itoa(count)}, "order": {"relevance"},
		"fields[]": {"title", "html_url", "publication_date", "abstract", "type"}}
	if s.Since != "" {
		params.Set("conditions[publication_date][gte]", s.Since)
	}
	if s.Until != "" {
		params.Set("conditions[publication_date][lte]", s.Until)
	}
	var page struct {
		Results []struct {
			Title, Type, Abstract string
			URL                   string `json:"html_url"`
			Date                  string `json:"publication_date"`
		}
	}
	if err := indexJSON(ctx, client, "https://www.federalregister.gov/api/v1/documents.json", params, &page); err != nil {
		return nil, err
	}
	if page.Results == nil {
		return nil, errors.New("missing Federal Register results")
	}
	var found []Source
	for _, d := range page.Results {
		if d.Title == "" || !WebURL(d.URL) {
			continue
		}
		found = append(found, Source{Provider: "federalregister", Kind: "federal register " + strings.ToLower(d.Type), Title: plainMetadata(d.Title), URL: d.URL,
			Date: dateOnly(d.Date), Summary: excerpt(plainMetadata(d.Abstract), 300)})
	}
	return clip(found, count), nil
}

// NVD only filters by date in windows of 120 days, so wider limits are applied here.
func searchNVD(ctx context.Context, client *http.Client, s Search, count int) ([]Source, error) {
	var page struct {
		Vulnerabilities []struct {
			CVE struct {
				ID, Published string
				Descriptions  []struct{ Lang, Value string }
			}
		}
	}
	params := url.Values{"keywordSearch": {s.Query}, "resultsPerPage": {strconv.Itoa(count)}}
	if err := indexJSON(ctx, client, "https://services.nvd.nist.gov/rest/json/cves/2.0", params, &page); err != nil {
		return nil, err
	}
	if page.Vulnerabilities == nil {
		return nil, errors.New("missing NVD results")
	}
	var found []Source
	for _, v := range page.Vulnerabilities {
		if v.CVE.ID == "" {
			continue
		}
		var summary string
		for _, d := range v.CVE.Descriptions {
			if d.Lang == "en" {
				summary = excerpt(d.Value, 300)
				break
			}
		}
		found = append(found, Source{Provider: "nvd", Kind: "vulnerability record", Title: v.CVE.ID, URL: "https://nvd.nist.gov/vuln/detail/" + url.PathEscape(v.CVE.ID),
			Date: dateOnly(v.CVE.Published), Summary: summary})
	}
	return clip(inWindow(s, found), count), nil
}
