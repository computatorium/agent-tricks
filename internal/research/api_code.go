package research

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

func searchGitLab(ctx context.Context, client *http.Client, s Search, count int) ([]Source, error) {
	params := url.Values{"search": {s.Query}, "per_page": {strconv.Itoa(count)}, "order_by": {"last_activity_at"}}
	if s.Since != "" {
		params.Set("last_activity_after", s.Since+"T00:00:00Z")
	}
	if s.Until != "" {
		params.Set("last_activity_before", s.Until+"T23:59:59Z")
	}
	var projects []struct {
		Name        string `json:"name_with_namespace"`
		URL         string `json:"web_url"`
		Description string
		Activity    string `json:"last_activity_at"`
	}
	if err := indexJSON(ctx, client, "https://gitlab.com/api/v4/projects", params, &projects); err != nil {
		return nil, err
	}
	var found []Source
	for _, p := range projects {
		// A project queued for deletion keeps answering searches until it is removed.
		if !WebURL(p.URL) || strings.Contains(p.URL, "deletion_scheduled") {
			continue
		}
		found = append(found, Source{Provider: "gitlab", Kind: "repository", Title: p.Name, URL: p.URL, Date: dateOnly(p.Activity), Summary: p.Description})
	}
	return clip(found, count), nil
}

func searchNPM(ctx context.Context, client *http.Client, s Search, count int) ([]Source, error) {
	var page struct {
		Objects []struct {
			Package struct {
				Name, Version, Description, Date string
				Links                            struct {
					NPM string `json:"npm"`
				}
			}
		}
	}
	if err := indexJSON(ctx, client, "https://registry.npmjs.org/-/v1/search", url.Values{"text": {s.Query}, "size": {strconv.Itoa(count)}}, &page); err != nil {
		return nil, err
	}
	if page.Objects == nil {
		return nil, errors.New("missing npm results")
	}
	var found []Source
	for _, o := range page.Objects {
		p := o.Package
		if p.Name == "" {
			continue
		}
		link := p.Links.NPM
		if !WebURL(link) {
			link = "https://www.npmjs.com/package/" + p.Name
		}
		found = append(found, Source{Provider: "npm", Kind: "JavaScript package", Title: p.Name + " " + p.Version, URL: link, Date: dateOnly(p.Date), Summary: p.Description})
	}
	return clip(inWindow(s, found), count), nil
}

func searchCrates(ctx context.Context, client *http.Client, s Search, count int) ([]Source, error) {
	var page struct {
		Crates []struct {
			Name, Description string
			Updated           string `json:"updated_at"`
			Version           string `json:"newest_version"`
		}
	}
	if err := indexJSON(ctx, client, "https://crates.io/api/v1/crates", url.Values{"q": {s.Query}, "per_page": {strconv.Itoa(count)}}, &page); err != nil {
		return nil, err
	}
	if page.Crates == nil {
		return nil, errors.New("missing crates.io results")
	}
	var found []Source
	for _, c := range page.Crates {
		if c.Name == "" {
			continue
		}
		found = append(found, Source{Provider: "crates", Kind: "Rust crate", Title: strings.TrimSpace(c.Name + " " + c.Version),
			URL: "https://crates.io/crates/" + url.PathEscape(c.Name), Date: dateOnly(c.Updated), Summary: c.Description})
	}
	return clip(inWindow(s, found), count), nil
}

func searchMaven(ctx context.Context, client *http.Client, s Search, count int) ([]Source, error) {
	var page struct {
		Response *struct {
			Docs []struct {
				Group     string `json:"g"`
				Artifact  string `json:"a"`
				Version   string `json:"latestVersion"`
				Timestamp int64
			}
		}
	}
	params := url.Values{"q": {s.Query}, "rows": {strconv.Itoa(count)}, "wt": {"json"}}
	if err := indexJSON(ctx, client, "https://search.maven.org/solrsearch/select", params, &page); err != nil {
		return nil, err
	}
	if page.Response == nil || page.Response.Docs == nil {
		return nil, errors.New("missing Maven Central results")
	}
	var found []Source
	for _, d := range page.Response.Docs {
		if d.Group == "" || d.Artifact == "" {
			continue
		}
		link := "https://central.sonatype.com/artifact/" + url.PathEscape(d.Group) + "/" + url.PathEscape(d.Artifact)
		if d.Version != "" {
			link += "/" + url.PathEscape(d.Version)
		}
		found = append(found, Source{Provider: "maven", Kind: "Java library", Title: d.Group + ":" + d.Artifact + " " + d.Version, URL: link,
			Date: unixDate(d.Timestamp / int64(time.Second/time.Millisecond))})
	}
	return clip(inWindow(s, found), count), nil
}

func searchDockerHub(ctx context.Context, client *http.Client, s Search, count int) ([]Source, error) {
	if dated(s) {
		return nil, nil // image listings carry no publication date
	}
	var page struct {
		Results []struct {
			Name        string `json:"repo_name"`
			Description string `json:"short_description"`
			Official    bool   `json:"is_official"`
		}
	}
	if err := indexJSON(ctx, client, "https://hub.docker.com/v2/search/repositories/", url.Values{"query": {s.Query}, "page_size": {strconv.Itoa(count)}}, &page); err != nil {
		return nil, err
	}
	if page.Results == nil {
		return nil, errors.New("missing Docker Hub results")
	}
	var found []Source
	for _, r := range page.Results {
		if r.Name == "" {
			continue
		}
		link, note := "https://hub.docker.com/r/"+r.Name, ""
		if r.Official {
			link, note = "https://hub.docker.com/_/"+r.Name, "official image"
		}
		found = append(found, Source{Provider: "dockerhub", Kind: "container image", Title: r.Name, URL: link, Summary: spaced(note, r.Description)})
	}
	return clip(found, count), nil
}
