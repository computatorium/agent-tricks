package research

import (
	"context"
	"encoding/xml"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Catalogues often supply only a year, or bracket an inferred date.
func catalogDate(label string) string {
	label = strings.Trim(strings.TrimSpace(label), "[]. ")
	for _, layout := range []string{"2006", "2006-01", time.DateOnly} {
		if _, err := time.Parse(layout, label); err == nil {
			return label
		}
	}
	return ""
}

func locRecordDate(created string, related []string) string {
	date := catalogDate(created)
	if len(related) == 1 {
		label := related[0]
		if stamp, err := time.Parse(time.RFC3339, label); err == nil {
			label = stamp.Format(time.DateOnly)
		}
		facet := catalogDate(label)
		if date == "" || facet != "" && strings.HasPrefix(date, facet) {
			date = facet
		}
	}
	// The LOC index may pad a year-only date to January 1.
	if strings.HasSuffix(date, "-01-01") {
		return date[:4]
	}
	return date
}

func searchLOC(ctx context.Context, client *http.Client, s Search, count int) ([]Source, error) {
	q := url.Values{"q": {s.Query}, "fo": {"json"}, "at": {"results"}, "fa": {"access-restricted:false"}, "c": {strconv.Itoa(count)}}
	if s.Since != "" || s.Until != "" {
		start, end := "0001", "9999"
		if s.Since != "" {
			start = s.Since[:4]
		}
		if s.Until != "" {
			end = s.Until[:4]
		}
		q.Set("dates", start+"/"+end)
	}
	var page struct {
		Results []struct {
			Title, URL, Date string
			Dates            []string
			AccessRestricted bool `json:"access_restricted"`
		}
	}
	if err := indexJSON(ctx, client, "https://www.loc.gov/books/", q, &page); err != nil {
		return nil, err
	}
	if page.Results == nil {
		return nil, errors.New("missing Library of Congress results")
	}
	var found []Source
	for _, item := range page.Results {
		if item.AccessRestricted {
			continue
		}
		found = append(found, Source{Provider: "loc", Kind: "Library of Congress book record", Title: item.Title,
			URL: item.URL, Date: locRecordDate(item.Date, item.Dates)})
	}
	return found, nil
}

func searchWellcome(ctx context.Context, client *http.Client, s Search, count int) ([]Source, error) {
	q := url.Values{"query": {s.Query}, "pageSize": {strconv.Itoa(count)}, "include": {"production"}, "availabilities": {"online"}}
	if s.Since != "" {
		q.Set("production.dates.from", s.Since)
	}
	if s.Until != "" {
		q.Set("production.dates.to", s.Until)
	}
	var page struct {
		Results []struct {
			ID, Title  string
			Production []struct {
				Dates []struct{ Label string }
			}
		}
	}
	if err := indexJSON(ctx, client, "https://api.wellcomecollection.org/catalogue/v2/works", q, &page); err != nil {
		return nil, err
	}
	if page.Results == nil {
		return nil, errors.New("missing Wellcome Collection results")
	}
	var found []Source
	for _, item := range page.Results {
		if item.ID == "" || strings.ContainsAny(item.ID, "/.") {
			continue
		}
		var date string
		if len(item.Production) == 1 && len(item.Production[0].Dates) == 1 {
			date = catalogDate(item.Production[0].Dates[0].Label)
		}
		found = append(found, Source{Provider: "wellcome", Kind: "Wellcome Collection catalogue record", Title: item.Title,
			URL: "https://wellcomecollection.org/works/" + url.PathEscape(item.ID), Date: date})
	}
	return found, nil
}

func searchHarvard(ctx context.Context, client *http.Client, s Search, count int) ([]Source, error) {
	q := url.Values{"q": {s.Query}, "source": {"MH:ALMA"}, "limit": {strconv.Itoa(count)}}
	if s.Since != "" {
		q.Set("dates.start", s.Since[:4])
	}
	if s.Until != "" {
		q.Set("dates.end", s.Until[:4])
	}
	data, err := get(ctx, client, "https://api.lib.harvard.edu/v2/items", q, "application/xml")
	if err != nil {
		return nil, err
	}
	var page struct {
		XMLName xml.Name `xml:"results"`
		Total   *int     `xml:"pagination>numFound"`
		Records []struct {
			Titles []harvardTitle `xml:"titleInfo"`
			ID     string         `xml:"recordInfo>recordIdentifier"`
			Dates  []harvardDate  `xml:"originInfo>dateIssued"`
		} `xml:"items>mods"`
	}
	if err = xml.Unmarshal(data, &page); err != nil {
		return nil, err
	}
	if page.Total == nil || *page.Total > 0 && len(page.Records) == 0 {
		return nil, errors.New("missing Harvard LibraryCloud results")
	}
	var found []Source
	for _, record := range page.Records {
		if _, err := strconv.ParseUint(record.ID, 10, 64); err != nil {
			continue
		}
		title, date := harvardCatalogTitle(record.Titles), harvardIssued(record.Dates)
		found = append(found, Source{Provider: "harvard", Kind: "Harvard Library catalogue record", Title: title,
			URL: "https://id.lib.harvard.edu/alma/" + record.ID + "/catalog", Date: date,
			Summary: "Metadata from Harvard Library, OCLC, and the Library of Congress."})
	}
	return found, nil
}

type harvardTitle struct {
	Type     string `xml:"type,attr"`
	Article  string `xml:"nonSort"`
	Title    string `xml:"title"`
	Subtitle string `xml:"subTitle"`
}

type harvardDate struct {
	Point     string `xml:"point,attr"`
	Qualifier string `xml:"qualifier,attr"`
	Value     string `xml:",chardata"`
}

// harvardCatalogTitle picks the main title, not an alternative or translated one.
func harvardCatalogTitle(titles []harvardTitle) string {
	for _, entry := range titles {
		if entry.Type == "" && entry.Title != "" {
			title := strings.TrimSpace(strings.TrimSpace(entry.Article) + " " + entry.Title)
			if entry.Subtitle != "" {
				title += ": " + entry.Subtitle
			}
			return title
		}
	}
	return ""
}

// harvardIssued picks the first plain issue date, not a range or a qualified guess.
func harvardIssued(dates []harvardDate) string {
	for _, issued := range dates {
		if issued.Point == "" && issued.Qualifier == "" {
			if date := catalogDate(issued.Value); date != "" {
				return date
			}
		}
	}
	return ""
}
